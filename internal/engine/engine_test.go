package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

type stubDecider struct {
	fn func(ctx context.Context, cfg store.DecisionAPIConfig, in DecisionInput) (DecisionOutput, error)
}

func (s *stubDecider) Decide(ctx context.Context, cfg store.DecisionAPIConfig, in DecisionInput) (DecisionOutput, error) {
	return s.fn(ctx, cfg, in)
}

func setupTestEngine(t *testing.T, handler func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)), decider Decider) (*Engine, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	for _, a := range []store.Agent{
		{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Aliases: []string{"claude", "opus"}, Available: true},
		{ID: "codex", Name: "codex", DisplayName: "Codex", Adapter: "mock", Aliases: []string{"codex", "gpt"}, Available: true},
		{ID: "gemini", Name: "gemini", DisplayName: "Gemini", Adapter: "mock", Aliases: []string{"gemini"}, Available: true},
	} {
		if _, err := st.CreateAgent(ctx, a); err != nil {
			t.Fatalf("create agent: %v", err)
		}
	}

	mock := runtime.NewMockRunner()
	mock.Handler = handler
	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)

	return New(st, reg, decider), st
}

func TestLayer1HandoffAndAskHumanResolution(t *testing.T) {
	var mu sync.Mutex
	var calls []string

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		mu.Lock()
		calls = append(calls, req.AgentID)
		callCount := len(calls)
		mu.Unlock()

		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-" + req.AgentID})
		switch {
		case req.AgentID == "claude" && callCount == 1:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "实现完毕，请审校。\n```clowder-action\n{\"action\":\"handoff\",\"targets\":[\"codex\"],\"goal\":\"审校安全边界\"}\n```"})
		case req.AgentID == "codex" && callCount == 2:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "发现一处取舍需要拍板。\n```clowder-action\n{\"action\":\"ask_human\",\"question\":\"刷新窗口设几天？\",\"options\":[\"7 天\",\"30 天\"]}\n```"})
		default:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已按拍板落地。"})
		}
	}, nil)

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "鉴权改造"}, nil)

	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 改鉴权"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	eng.Wait()

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user + claude + codex), got %d", len(msgs))
	}
	// Action fence must be stripped from visible content.
	if strings.Contains(msgs[1].Content, "clowder-action") {
		t.Fatalf("action fence leaked into visible text: %q", msgs[1].Content)
	}
	if msgs[2].Decision == nil || msgs[2].Decision.Question != "刷新窗口设几天？" {
		t.Fatalf("expected ask_human decision card on codex reply, got %+v", msgs[2].Decision)
	}

	// Human resolves decision card -> wakes codex to finish.
	if _, err := eng.ResolveDecision(ctx, tp.ID, msgs[2].ID, "7 天", "政东"); err != nil {
		t.Fatalf("resolve decision: %v", err)
	}
	eng.Wait()

	finalMsgs, _ := st.ListMessages(ctx, tp.ID, 0)
	if len(finalMsgs) != 5 || !strings.Contains(finalMsgs[4].Content, "已按拍板落地") {
		t.Fatalf("expected resumed codex reply after decision, got %+v", finalMsgs)
	}
}

func TestLayer1ParallelBarrier(t *testing.T) {
	var mu sync.Mutex
	var order []string

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		if req.AgentID == "codex" {
			time.Sleep(25 * time.Millisecond)
		}
		mu.Lock()
		order = append(order, req.AgentID)
		n := len(order)
		mu.Unlock()

		if req.AgentID == "claude" && n == 1 {
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "兵分两路\n```clowder-action\n{\"action\":\"parallel\",\"targets\":[\"codex\",\"gemini\"],\"goal\":\"各自检查\",\"thenNotify\":\"claude\"}\n```"})
			return
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: req.AgentID + " 完成"})
	}, nil)

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "并行屏障"}, nil)
	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 并行查一下"})
	eng.Wait()

	// Expect claude first, then codex & gemini in parallel, then claude notified last!
	if len(order) != 4 || order[0] != "claude" || order[3] != "claude" {
		t.Fatalf("unexpected barrier order: %v", order)
	}
}

func TestLayer2DecisionAPIFailClosedAndWake(t *testing.T) {
	var confidence float64 = 0.5
	dec := &stubDecider{
		fn: func(ctx context.Context, cfg store.DecisionAPIConfig, in DecisionInput) (DecisionOutput, error) {
			return DecisionOutput{
				Action:     "wake",
				Targets:    []string{"gemini"},
				Mode:       ModeExecute,
				Confidence: confidence,
				Reason:     "暗色模式样式问题",
			}, nil
		},
	}

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已调整暗色对比度"})
	}, dec)

	ctx := context.Background()
	_, _ = st.SaveDecisionConfig(ctx, store.DecisionAPIConfig{
		Enabled:             true,
		BaseURL:             "http://mock",
		ConfidenceThreshold: 0.75,
		MaxAutoHops:         6,
	})
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "样式调整"}, nil)

	// Case 1: confidence 0.50 < 0.75 -> Fail-Closed, zero agent woken.
	_, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "感觉有点怪"})
	if err != nil {
		t.Fatalf("post low conf: %v", err)
	}
	eng.Wait()
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	if len(msgs) != 1 {
		t.Fatalf("expected Fail-Closed (only user msg), got %d messages", len(msgs))
	}

	// Case 2: confidence 0.92 >= 0.75 -> wakes gemini with transparent routingNote.
	confidence = 0.92
	_, err = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "暗色模式文字太暗了"})
	if err != nil {
		t.Fatalf("post high conf: %v", err)
	}
	eng.Wait()
	msgs, _ = st.ListMessages(ctx, tp.ID, 0)
	if len(msgs) != 3 || msgs[2].AgentID != "gemini" || !strings.Contains(msgs[2].RoutingNote, "Decision API") {
		t.Fatalf("expected gemini woken with routingNote, got %+v", msgs)
	}
}

func TestSixHopAutoFuse(t *testing.T) {
	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		next := "codex"
		if req.AgentID == "codex" {
			next = "claude"
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "接力\n```clowder-action\n{\"action\":\"handoff\",\"targets\":[\"" + next + "\"]}\n```"})
	}, nil)

	ctx := context.Background()
	_, _ = st.SaveDecisionConfig(ctx, store.DecisionAPIConfig{MaxAutoHops: 2})
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "保险丝测试"}, nil)
	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 开始"})
	eng.Wait()

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	last := msgs[len(msgs)-1]
	if last.Decision == nil || !strings.Contains(last.Decision.Question, "2 步") {
		t.Fatalf("expected fuse decision card after 2 hops, got last msg: %+v", last)
	}
}

func TestInspectProjectsDiffsRealGitRepo(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, out)
		}
	}
	run("init")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("line1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "hello.txt")
	run("commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	diffs := InspectProjectsDiffs(context.Background(), []store.Project{{ID: "p1", Name: "demo", Path: dir}})
	if len(diffs) != 1 || diffs[0].Path != "hello.txt" || diffs[0].Added != 1 {
		t.Fatalf("unexpected git diffs: %+v", diffs)
	}
}

func TestLeadAgentContextPromptInjection(t *testing.T) {
	agents := []store.Agent{
		{ID: "claude", Name: "claude", DisplayName: "林深", Adapter: "claude", Model: "claude-opus-4-6", Available: true},
		{ID: "codex", Name: "codex", DisplayName: "老K", Adapter: "codex", Model: "gpt-5.3-codex", Available: true},
	}
	topic := store.Topic{Title: "方案设计", LeadAgentID: "claude"}

	leadPrompt := BuildSystemPrompt(agents[0], topic, agents, nil)
	if !strings.Contains(leadPrompt, "主责（综合执笔人）") || !strings.Contains(leadPrompt, "唯一一份清晰方案") {
		t.Fatalf("expected lead synthesis rules in lead prompt, got:\n%s", leadPrompt)
	}

	peerPrompt := BuildSystemPrompt(agents[1], topic, agents, nil)
	if !strings.Contains(peerPrompt, "主责**是 **林深（`claude`）") || !strings.Contains(peerPrompt, "提出明确异议") {
		t.Fatalf("expected peer collaboration & objection rules in peer prompt, got:\n%s", peerPrompt)
	}
}
