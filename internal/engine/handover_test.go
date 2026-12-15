//go:build darwin || linux

package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/handoff"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestEngineDrainBridgeSteerAndSSEMirroring(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	stOld, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open old store: %v", err)
	}
	defer stOld.Close()

	stNew, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open new store: %v", err)
	}
	defer stNew.Close()

	started := make(chan struct{})
	steeredText := make(chan string, 1)
	release := make(chan struct{})

	oldMock := runtime.NewMockRunner()
	oldMock.SteerHandler = func(ctx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-old"})
		close(started)
		select {
		case s := <-steerCh:
			steeredText <- s
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "received steer: " + s})
		case <-release:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "done without steer"})
		case <-ctx.Done():
			emit(runtime.Event{Kind: runtime.EventError, Err: "canceled"})
		}
	}
	oldReg := runtime.NewDefaultRegistry()
	oldReg.Register("mock", oldMock)
	engOld := New(stOld, oldReg)

	newMock := runtime.NewMockRunner()
	newReg := runtime.NewDefaultRegistry()
	newReg.Register("mock", newMock)
	engNew := New(stNew, newReg)

	ag, err := stOld.CreateAgent(context.Background(), store.Agent{
		Name: "cat1", DisplayName: "Cat1", Adapter: "mock", Available: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tp, err := stOld.CreateTopic(context.Background(), store.Topic{
		Title:             "Bridge Test",
		PreferredAgentIDs: []string{ag.ID},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := engOld.PostUserMessage(context.Background(), PostInput{
		TopicID: tp.ID,
		Content: "@cat1 start long task",
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for old agent turn to start")
	}

	// Wire bridge between old (draining) and new (successor).
	// Use /tmp so the Unix socket path stays well within macOS sun_path (104B).
	sockDir, err := os.MkdirTemp("/tmp", "clowder-br-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sock := filepath.Join(sockDir, "b")
	bs, err := handoff.StartBridgeServer(sock, engOld.NewDrainBridgeHandler())
	if err != nil {
		t.Fatalf("StartBridgeServer: %v", err)
	}
	engOld.EnterDrainMode(bs)

	slots := engOld.ActiveSlots()
	if len(slots) != 1 || slots[0].TopicID != tp.ID || slots[0].AgentID != ag.ID {
		t.Fatalf("unexpected active slots: %+v", slots)
	}

	// Subscribe to SSE on the NEW engine before steering.
	sseCh, unsub := engNew.Broker().Subscribe(tp.ID)
	defer unsub()

	bc := handoff.NewBridgeClient(sock)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	engNew.AttachPredecessor(ctx, slots, bc)

	// New engine should report the draining agent as active.
	if active := engNew.ActiveAgents(tp.ID); len(active) != 1 || active[0] != ag.ID {
		t.Fatalf("expected new engine to see remote active agent %s, got %v", ag.ID, active)
	}

	// Post a mid-turn interjection to NEW engine -> must Steer into OLD engine!
	res, err := engNew.PostUserMessage(context.Background(), PostInput{
		TopicID: tp.ID,
		Content: "please also check edge cases",
	})
	if err != nil {
		t.Fatalf("PostUserMessage on new engine: %v", err)
	}
	if len(res.Routing.SteeredAgentIDs) != 1 || res.Routing.SteeredAgentIDs[0] != ag.ID {
		t.Fatalf("expected message to steer remote active agent, got routing %+v", res.Routing)
	}

	select {
	case got := <-steeredText:
		if !strings.Contains(got, "please also check edge cases") {
			t.Fatalf("unexpected steered text: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for steer to reach old engine")
	}

	// Old engine finishes its turn cleanly; wait for mirrored message_done on NEW engine's SSE!
	engOld.Wait()
	time.Sleep(60 * time.Millisecond)
	bs.Close()

	gotDone := false
	deadline := time.After(3 * time.Second)
	for !gotDone {
		select {
		case ev := <-sseCh:
			if ev.Type == "message_done" {
				gotDone = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for mirrored message_done SSE event on new engine")
		}
	}

	// After drain completes, new engine should no longer report remote active agents.
	time.Sleep(80 * time.Millisecond)
	if active := engNew.ActiveAgents(tp.ID); len(active) != 0 {
		t.Fatalf("expected 0 active agents after drain, got %v", active)
	}
}
