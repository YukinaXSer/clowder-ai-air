package engine

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func setupTestEngine(t *testing.T, handler func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event))) (*Engine, *store.Store, *runtime.MockRunner) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	for _, a := range []store.Agent{
		{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Aliases: []string{"claude", "opus", "布偶"}, Available: true},
		{ID: "codex", Name: "codex", DisplayName: "Codex", Adapter: "mock", Aliases: []string{"codex", "gpt"}, Available: true},
		{ID: "opus-45", Name: "opus-45", DisplayName: "Opus 4.5", Adapter: "mock", Aliases: []string{"opus-45"}, Available: true},
	} {
		if _, err := st.CreateAgent(ctx, a); err != nil {
			t.Fatalf("create agent: %v", err)
		}
	}

	mock := runtime.NewMockRunner()
	mock.Handler = handler
	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)

	return New(st, reg), st, mock
}

func TestMentionParsingBoundaryAndCodeStrip(t *testing.T) {
	agents := []store.Agent{
		{ID: "claude", Name: "claude", Aliases: []string{"opus"}, Available: true},
		{ID: "opus-45", Name: "opus-45", Aliases: []string{"opus-45"}, Available: true},
		{ID: "codex", Name: "codex", Aliases: []string{"codex"}, Available: true},
	}

	// Code block, inline code, and email should be ignored; longest-first should match @opus-45 not @opus.
	input := "```\n@codex inside code\n```\n`@claude` foo@opus.com 请 @opus-45 看下"
	got := ParseUserMentions(input, agents, nil)
	if len(got) != 1 || got[0] != "opus-45" {
		t.Fatalf("expected [opus-45], got %v", got)
	}
}

func TestA2ALineStartAndPingPongBreaker(t *testing.T) {
	var mu sync.Mutex
	calls := 0

	eng, st, _ := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		mu.Lock()
		calls++
		mu.Unlock()
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-" + req.AgentID})
		if req.AgentID == "claude" {
			// Line-start mention triggers codex; short non-substantive reply to trip ping-pong breaker.
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "好的\n@codex 你看呢？"})
		} else {
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "收到\n@claude 你再看下"})
		}
	})

	ctx := context.Background()
	th, err := st.CreateThread(ctx, store.Thread{Title: "A2A Test", ProjectPath: "/tmp"})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	if _, err := eng.PostUserMessage(ctx, PostInput{ThreadID: th.ID, Content: "@claude 开始"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	eng.Wait()

	msgs, err := st.ListMessages(ctx, th.ID, 0)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}

	// Ping-pong breaker should halt at streak 4 and write a system stop notice.
	var foundBreaker bool
	for _, m := range msgs {
		if m.SenderType == store.SenderSystem && strings.Contains(m.Content, "截断") {
			foundBreaker = true
		}
	}
	if !foundBreaker {
		t.Fatalf("expected ping-pong breaker system notice, got messages: %+v", msgs)
	}
	if calls > 6 {
		t.Fatalf("ping-pong breaker did not stop early, calls=%d", calls)
	}
}

func TestA2AIgnoresMidSentenceAndSelfMention(t *testing.T) {
	agents := []store.Agent{
		{ID: "claude", Name: "claude", Aliases: []string{"claude"}, Available: true},
		{ID: "codex", Name: "codex", Aliases: []string{"codex"}, Available: true},
	}

	reply := "刚才和 @codex 讨论过，结论如下：\n@claude 自己提自己不触发\n> - @codex 行首引用列表触发"
	got := ParseA2ALineStartMentions(reply, "claude", agents)
	if len(got) != 1 || got[0] != "codex" {
		t.Fatalf("expected [codex], got %v", got)
	}
}

func TestIncrementalCrossAgentContext(t *testing.T) {
	var mu sync.Mutex
	seenPrompts := map[string][]string{}

	eng, st, _ := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		mu.Lock()
		seenPrompts[req.AgentID] = append(seenPrompts[req.AgentID], req.Prompt)
		mu.Unlock()
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "sess-" + req.AgentID})
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "来自 " + req.AgentID + " 的回复"})
	})

	ctx := context.Background()
	th, _ := st.CreateThread(ctx, store.Thread{Title: "Context Test"})

	// Turn 1: user talks to claude.
	_, _ = eng.PostUserMessage(ctx, PostInput{ThreadID: th.ID, Content: "@claude 第一句"})
	eng.Wait()

	// Turn 2: user talks to codex; codex should see claude's reply in incremental history.
	_, _ = eng.PostUserMessage(ctx, PostInput{ThreadID: th.ID, Content: "@codex 第二句"})
	eng.Wait()

	if len(seenPrompts["codex"]) != 1 || !strings.Contains(seenPrompts["codex"][0], "来自 claude 的回复") {
		t.Fatalf("expected codex prompt to include claude reply, got: %v", seenPrompts["codex"])
	}
}

func TestCancelRunningAgent(t *testing.T) {
	started := make(chan struct{})
	eng, st, _ := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		close(started)
		select {
		case <-ctx.Done():
			emit(runtime.Event{Kind: runtime.EventError, Err: "已取消执行"})
		case <-time.After(5 * time.Second):
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "too late"})
		}
	})

	ctx := context.Background()
	th, _ := st.CreateThread(ctx, store.Thread{Title: "Cancel Test"})
	_, _ = eng.PostUserMessage(ctx, PostInput{ThreadID: th.ID, Content: "@claude 跑个长任务"})

	<-started
	eng.Cancel(th.ID, "claude")
	eng.Wait()

	msgs, _ := st.ListMessages(ctx, th.ID, 0)
	if len(msgs) != 2 || msgs[1].Status != store.StatusInterrupted {
		t.Fatalf("expected interrupted agent message, got: %+v", msgs)
	}
}
