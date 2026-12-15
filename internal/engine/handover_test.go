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

func TestEngineChainedMultiGenerationHandover(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	stA, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store A: %v", err)
	}
	defer stA.Close()
	stB, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store B: %v", err)
	}
	defer stB.Close()
	stC, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store C: %v", err)
	}
	defer stC.Close()

	started := make(chan struct{})
	steeredText := make(chan string, 1)

	mockA := runtime.NewMockRunner()
	mockA.SteerHandler = func(ctx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-a"})
		close(started)
		select {
		case s := <-steerCh:
			steeredText <- s
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "chained steer: " + s})
		case <-ctx.Done():
			emit(runtime.Event{Kind: runtime.EventError, Err: "canceled"})
		}
	}
	regA := runtime.NewDefaultRegistry()
	regA.Register("mock", mockA)
	engA := New(stA, regA)

	engB := New(stB, runtime.NewDefaultRegistry())
	engC := New(stC, runtime.NewDefaultRegistry())

	ag, err := stA.CreateAgent(context.Background(), store.Agent{
		Name: "cat1", DisplayName: "Cat1", Adapter: "mock", Available: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tp, err := stA.CreateTopic(context.Background(), store.Topic{
		Title:             "Chained Bridge Test",
		PreferredAgentIDs: []string{ag.ID},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := engA.PostUserMessage(context.Background(), PostInput{
		TopicID: tp.ID,
		Content: "@cat1 long task",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for A turn to start")
	}

	sockDir, err := os.MkdirTemp("/tmp", "clowder-br3-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	// Hop 1: A -> B
	bsA, err := handoff.StartBridgeServer(filepath.Join(sockDir, "ba"), engA.NewDrainBridgeHandler())
	if err != nil {
		t.Fatalf("StartBridgeServer A: %v", err)
	}
	engA.EnterDrainMode(bsA)
	localA, upA := engA.SnapshotHandover()
	if len(localA) != 1 || len(upA) != 0 {
		t.Fatalf("unexpected snapshot from A: local=%+v up=%+v", localA, upA)
	}

	ctxB, cancelB := context.WithCancel(context.Background())
	engB.AttachUpstreams(ctxB, handoff.Meta{
		BridgeSock:  bsA.SockPath(),
		ActiveSlots: localA,
		Upstreams:   upA,
	}.AllBridges())

	// Hop 2: B -> C while A is still draining (and B has 0 local turns).
	bsB, err := handoff.StartBridgeServer(filepath.Join(sockDir, "bb"), engB.NewDrainBridgeHandler())
	if err != nil {
		t.Fatalf("StartBridgeServer B: %v", err)
	}
	engB.EnterDrainMode(bsB)
	localB, upB := engB.SnapshotHandover()
	if len(localB) != 0 || len(upB) != 1 || len(upB[0].ActiveSlots) != 1 {
		t.Fatalf("unexpected snapshot from B: local=%+v up=%+v", localB, upB)
	}

	sseC, unsubC := engC.Broker().Subscribe(tp.ID)
	defer unsubC()
	ctxC, cancelC := context.WithCancel(context.Background())
	defer cancelC()
	engC.AttachUpstreams(ctxC, handoff.Meta{
		BridgeSock:  bsB.SockPath(),
		ActiveSlots: localB,
		Upstreams:   upB,
	}.AllBridges())

	// B exits cleanly after handing over to C: must NOT mark A's streaming message interrupted!
	cancelB()
	bsB.Close()
	time.Sleep(60 * time.Millisecond)

	msgsAfterBExit, err := stC.ListMessages(context.Background(), tp.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgsAfterBExit {
		if m.Status == store.StatusInterrupted || m.Status == store.StatusError {
			t.Fatalf("B exiting prematurely marked A's message %+v", m)
		}
	}
	if active := engC.ActiveAgents(tp.ID); len(active) != 1 || active[0] != ag.ID {
		t.Fatalf("expected C to keep tracking A's active agent %s, got %v", ag.ID, active)
	}

	// Steer sent to C reaches A directly and finishes A's turn cleanly.
	res, err := engC.PostUserMessage(context.Background(), PostInput{
		TopicID: tp.ID,
		Content: "finish cleanly",
	})
	if err != nil {
		t.Fatalf("PostUserMessage on C: %v", err)
	}
	if len(res.Routing.SteeredAgentIDs) != 1 || res.Routing.SteeredAgentIDs[0] != ag.ID {
		t.Fatalf("expected steer on C to route to A, got %+v", res.Routing)
	}
	select {
	case got := <-steeredText:
		if !strings.Contains(got, "finish cleanly") {
			t.Fatalf("unexpected steered text: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for steer on A")
	}

	engA.Wait()
	time.Sleep(60 * time.Millisecond)
	bsA.Close()

	gotDone := false
	deadline := time.After(3 * time.Second)
	for !gotDone {
		select {
		case ev := <-sseC:
			if ev.Type == "message_done" {
				gotDone = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for mirrored message_done on C")
		}
	}
	time.Sleep(80 * time.Millisecond)
	if active := engC.ActiveAgents(tp.ID); len(active) != 0 {
		t.Fatalf("expected 0 active agents on C after A drained, got %v", active)
	}
}

func TestEngineUpstreamDropDoesNotInterruptHealthySibling(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	stA, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store A: %v", err)
	}
	defer stA.Close()
	stB, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store B: %v", err)
	}
	defer stB.Close()
	stC, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store C: %v", err)
	}
	defer stC.Close()

	startedA := make(chan struct{})
	releaseA := make(chan struct{})
	mockA := runtime.NewMockRunner()
	mockA.SteerHandler = func(ctx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-a"})
		close(startedA)
		select {
		case <-releaseA:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "A finished"})
		case <-ctx.Done():
			emit(runtime.Event{Kind: runtime.EventError, Err: "canceled"})
		}
	}
	regA := runtime.NewDefaultRegistry()
	regA.Register("mock", mockA)
	engA := New(stA, regA)

	startedB := make(chan struct{})
	releaseB := make(chan struct{})
	mockB := runtime.NewMockRunner()
	mockB.SteerHandler = func(ctx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-b"})
		close(startedB)
		select {
		case <-releaseB:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "B finished"})
		case <-ctx.Done():
			emit(runtime.Event{Kind: runtime.EventError, Err: "canceled"})
		}
	}
	regB := runtime.NewDefaultRegistry()
	regB.Register("mock", mockB)
	engB := New(stB, regB)

	engC := New(stC, runtime.NewDefaultRegistry())

	ag1, err := stA.CreateAgent(context.Background(), store.Agent{
		Name: "cat1", DisplayName: "Cat1", Adapter: "mock", Available: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ag2, err := stA.CreateAgent(context.Background(), store.Agent{
		Name: "cat2", DisplayName: "Cat2", Adapter: "mock", Available: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tp, err := stA.CreateTopic(context.Background(), store.Topic{
		Title:             "Sibling Upstream Drop Test",
		PreferredAgentIDs: []string{ag1.ID, ag2.ID},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := engA.PostUserMessage(context.Background(), PostInput{
		TopicID: tp.ID,
		Content: "@cat1 long task",
	}); err != nil {
		t.Fatal(err)
	}
	<-startedA

	sockDir, err := os.MkdirTemp("/tmp", "clowder-sib-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	bsA, err := handoff.StartBridgeServer(filepath.Join(sockDir, "ba"), engA.NewDrainBridgeHandler())
	if err != nil {
		t.Fatal(err)
	}
	engA.EnterDrainMode(bsA)
	slotsA, _ := engA.SnapshotHandover()

	// Mirror real handover chain A -> B -> C: B tracks A's remote slot while running cat2 locally.
	ctxB, cancelB := context.WithCancel(context.Background())
	defer cancelB()
	engB.AttachUpstreams(ctxB, []handoff.UpstreamBridge{
		{BridgeSock: bsA.SockPath(), ActiveSlots: slotsA},
	})

	if _, err := engB.PostUserMessage(context.Background(), PostInput{
		TopicID: tp.ID,
		Content: "@cat2 short task",
	}); err != nil {
		t.Fatal(err)
	}
	<-startedB

	bsB, err := handoff.StartBridgeServer(filepath.Join(sockDir, "bb"), engB.NewDrainBridgeHandler())
	if err != nil {
		t.Fatal(err)
	}
	// Do NOT call EnterDrainMode on B so B drops its bridge without emitting slot_drained,
	// simulating an upstream closing right after its local turn finalized in SQLite.
	slotsB := engB.LocalActiveSlots()

	ctxC, cancelC := context.WithCancel(context.Background())
	defer cancelC()
	engC.AttachUpstreams(ctxC, []handoff.UpstreamBridge{
		{BridgeSock: bsA.SockPath(), ActiveSlots: slotsA},
		{BridgeSock: bsB.SockPath(), ActiveSlots: slotsB},
	})

	// B finishes its turn cleanly in SQLite, then drops its bridge without slot_drained.
	close(releaseB)
	engB.Wait()
	bsB.Close()
	time.Sleep(100 * time.Millisecond)

	// Healthy sibling A on bsA MUST remain streaming and active, and topic must stay working!
	msgs, err := stC.ListMessages(context.Background(), tp.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var cat1Status, cat2Status store.MessageStatus
	for _, m := range msgs {
		if m.AgentID == ag1.ID {
			cat1Status = m.Status
		} else if m.AgentID == ag2.ID {
			cat2Status = m.Status
		}
	}
	if cat1Status != store.StatusStreaming {
		t.Fatalf("expected healthy sibling cat1 to stay streaming, got %q", cat1Status)
	}
	if cat2Status != store.StatusComplete {
		t.Fatalf("expected finished cat2 to stay complete, got %q", cat2Status)
	}
	tpNow, err := stC.GetTopic(context.Background(), tp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if tpNow.Status != store.TopicWorking {
		t.Fatalf("expected topic to stay working while cat1 is healthy, got %q (%q)", tpNow.Status, tpNow.StatusNote)
	}
	if active := engC.ActiveAgents(tp.ID); len(active) != 1 || active[0] != ag1.ID {
		t.Fatalf("expected cat1 still active, got %v", active)
	}

	// Finish A cleanly too.
	close(releaseA)
	engA.Wait()
	time.Sleep(60 * time.Millisecond)
	bsA.Close()
	time.Sleep(80 * time.Millisecond)
	if active := engC.ActiveAgents(tp.ID); len(active) != 0 {
		t.Fatalf("expected 0 active agents after A finishes, got %v", active)
	}
}
