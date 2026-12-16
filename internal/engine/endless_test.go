package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func TestEndlessModeLoopsThroughDoneAndStopsOnlyOnCancel(t *testing.T) {
	var mu sync.Mutex
	var roundsSeen []int
	var prompts []string
	var sessions []string
	var engRef *Engine
	var stRef *store.Store
	var topicID string
	var callNum int

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		mu.Lock()
		callNum++
		n := callNum
		prompts = append(prompts, req.Prompt)
		sessions = append(sessions, req.SessionID)
		mu.Unlock()

		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: fmt.Sprintf("sess-%d", n)})
		emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: fmt.Sprintf("t-%d", n), ToolName: "shell", ToolInput: "echo step"})
		emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: fmt.Sprintf("t-%d", n), ToolName: "shell", ToolOutput: "ok", ToolStatus: "ok"})

		// Try calling PingHuman mid-turn; endless mode must hard-block it.
		if n == 2 {
			if _, pErr := engRef.PingHuman(context.Background(), PingHumanInput{
				TopicID:     topicID,
				FromAgentID: req.AgentID,
				Reason:      "能帮我确认一下吗？",
			}); pErr == nil {
				t.Errorf("expected PingHuman to fail in endless mode")
			}
		}

		// Even when the coordinator outputs a final summary + `done`, endless mode must keep going.
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: fmt.Sprintf("第 %d 轮阶段汇报完成。\n```clowder-action\n{\"action\":\"done\"}\n```", n)})

		tpNow, _ := stRef.GetTopic(context.Background(), topicID)
		mu.Lock()
		roundsSeen = append(roundsSeen, tpNow.EndlessRounds)
		mu.Unlock()

		// Once we hit round 3, simulate human clicking Stop (Cancel).
		if n >= 3 {
			go func() {
				time.Sleep(15 * time.Millisecond)
				engRef.Cancel(topicID, "")
			}()
		}
	})
	engRef = eng
	stRef = st
	eng.SetEndlessTuningForTest([]time.Duration{5 * time.Millisecond}, 10*time.Millisecond, 5*time.Millisecond, 3)

	ctx := context.Background()
	tp, err := st.CreateTopic(ctx, store.Topic{
		Title:       "无穷模式测试",
		LeadAgentID: "claude",
		EndlessMode: true,
	}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	topicID = tp.ID

	if _, err := eng.PostUserMessage(ctx, PostInput{
		TopicID: tp.ID,
		Content: "开始持续跑实验",
	}); err != nil {
		t.Fatalf("post user message: %v", err)
	}

	waitUntil(t, 4*time.Second, func() bool {
		cur, gErr := st.GetTopic(ctx, tp.ID)
		return gErr == nil && !cur.EndlessMode && cur.Status == store.TopicIdle
	}, "topic canceled and settled to idle")

	eng.Wait()

	mu.Lock()
	defer mu.Unlock()
	if callNum < 3 {
		t.Fatalf("expected at least 3 autonomous rounds before Cancel, got %d", callNum)
	}
	// Session reset every 3 rounds: round 1 has "", round 2 resumes sess-1, round 3 resets to "".
	if sessions[0] != "" || sessions[1] != "sess-1" || sessions[2] != "" {
		t.Fatalf("unexpected CLI session progression (expected reset on round 3): sessions=%q rounds=%v", sessions, roundsSeen)
	}
	if !strings.Contains(prompts[1], "第 2 轮自动续推") {
		t.Fatalf("expected round 2 continuation prompt, got:\n%s", prompts[1])
	}
	if !strings.Contains(prompts[2], "系统自动换气") {
		t.Fatalf("expected round 3 fresh-session notice, got:\n%s", prompts[2])
	}

	// Ensure no synthetic human messages were injected.
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	humanCount := 0
	for _, m := range msgs {
		if m.SenderType == store.SenderUser {
			humanCount++
		}
	}
	if humanCount != 1 {
		t.Fatalf("expected exactly 1 real human message, got %d", humanCount)
	}
	cur, _ := st.GetTopic(ctx, tp.ID)
	if cur.NeedsReplyNote != "" {
		t.Fatalf("expected empty NeedsReplyNote in endless mode, got %q", cur.NeedsReplyNote)
	}
}

func TestEndlessModeLongBackoffRetriesUntilSuccess(t *testing.T) {
	var attempts atomic.Int32
	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		n := attempts.Add(1)
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-retry"})
		if n <= 4 {
			// Exceeds normal bounded retry limit (2), must keep backing off until 5th attempt succeeds.
			emit(runtime.Event{Kind: runtime.EventError, Err: "HTTP 429 Too Many Requests: rate limit exceeded"})
			return
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "限流恢复，继续执行成功。"})
	})
	eng.SetEndlessTuningForTest([]time.Duration{5 * time.Millisecond, 5 * time.Millisecond}, 5*time.Millisecond, 5*time.Millisecond, 0)

	ctx := context.Background()
	tp, err := st.CreateTopic(ctx, store.Topic{
		Title:       "429 长退避测试",
		LeadAgentID: "claude",
		EndlessMode: true,
	}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "死磕跑通"}); err != nil {
		t.Fatalf("post: %v", err)
	}

	waitUntil(t, 4*time.Second, func() bool {
		return attempts.Load() >= 5
	}, "5th attempt after 4x 429 retries")

	// Turn off endless mode gracefully so the test terminates after the 5th attempt finishes.
	cur, _ := st.GetTopic(ctx, tp.ID)
	cur.EndlessMode = false
	_, _ = st.UpdateTopic(ctx, cur)
	eng.Wait()

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	var foundSuccess bool
	for _, m := range msgs {
		if m.SenderType == store.SenderAgent && m.Status == store.StatusComplete && strings.Contains(m.Content, "限流恢复") {
			foundSuccess = true
			if len(m.ToolEvents) < 8 {
				t.Fatalf("expected 4 pairs of retry tool events recorded, got %d", len(m.ToolEvents))
			}
		}
	}
	if !foundSuccess {
		t.Fatalf("expected completed agent reply after long backoff retries")
	}
}

func TestEndlessModeAuthFailureStillStops(t *testing.T) {
	var attempts atomic.Int32
	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		attempts.Add(1)
		emit(runtime.Event{Kind: runtime.EventError, Err: "HTTP 401 Unauthorized: invalid api key"})
	})
	eng.SetEndlessTuningForTest([]time.Duration{5 * time.Millisecond}, 5*time.Millisecond, 5*time.Millisecond, 0)

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{
		Title:       "鉴权失败必停测试",
		LeadAgentID: "claude",
		EndlessMode: true,
	}, nil)
	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "开始"})
	eng.Wait()

	if attempts.Load() != 1 {
		t.Fatalf("expected auth error to fail immediately without endless looping, got %d attempts", attempts.Load())
	}
	cur, _ := st.GetTopic(ctx, tp.ID)
	if cur.Status != store.TopicError {
		t.Fatalf("expected TopicError on auth failure, got %q", cur.Status)
	}
}

func TestEndlessModePromptHidesPingAndInjectsIronRules(t *testing.T) {
	lead := store.Agent{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "claude", Available: true}
	peer := store.Agent{ID: "codex", Name: "codex", DisplayName: "Codex", Adapter: "codex", Available: true}
	tp := store.Topic{ID: "t1", LeadAgentID: "claude", EndlessMode: true, EndlessRounds: 4}

	sysLead := BuildSystemPrompt(lead, tp, []store.Agent{lead, peer}, true, nil)
	if strings.Contains(sysLead, "主动 @ 人类") || strings.Contains(sysLead, `"$CLOWDER_BIN" ping`) {
		t.Fatalf("expected ping protocol hidden in endless mode system prompt, got:\n%s", sysLead)
	}
	if !strings.Contains(sysLead, "无穷模式运行铁律") {
		t.Fatalf("expected endless iron rules in coordinator prompt")
	}

	sysPeer := BuildSystemPrompt(peer, tp, []store.Agent{lead, peer}, true, nil)
	if strings.Contains(sysPeer, `"$CLOWDER_BIN" ping`) {
		t.Fatalf("expected peer prompt in endless mode to also hide ping command")
	}
}

func TestRecoverEndlessTopicsOnColdStart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "recover.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	_, _ = st.CreateAgent(ctx, store.Agent{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Available: true})

	// Topic 1: interrupted during cold shutdown -> MUST auto-resume.
	tpInterrupted, _ := st.CreateTopic(ctx, store.Topic{
		Title:       "冷重启续跑话题",
		LeadAgentID: "claude",
		EndlessMode: true,
		Status:      store.TopicWorking,
	}, nil)
	_, _ = st.CreateMessage(ctx, store.Message{
		TopicID:    tpInterrupted.ID,
		SenderType: store.SenderUser,
		Content:    "持续巡检",
		Status:     store.StatusComplete,
	})
	_, _ = st.CreateMessage(ctx, store.Message{
		TopicID:    tpInterrupted.ID,
		SenderType: store.SenderAgent,
		AgentID:    "claude",
		Status:     store.StatusStreaming,
	})

	// Topic 2: halted due to auth error -> must NOT auto-resume on boot.
	tpAuthErr, _ := st.CreateTopic(ctx, store.Topic{
		Title:       "鉴权错误话题",
		LeadAgentID: "claude",
		EndlessMode: true,
		Status:      store.TopicError,
		StatusNote:  "Claude 执行出错（登录或鉴权失效）：401",
	}, nil)
	_, _ = st.CreateMessage(ctx, store.Message{
		TopicID:    tpAuthErr.ID,
		SenderType: store.SenderUser,
		Content:    "开始",
		Status:     store.StatusComplete,
	})

	// Simulate cold boot cleanup.
	if _, err := st.MarkInterruptedStreamingMessages(ctx); err != nil {
		t.Fatalf("mark interrupted: %v", err)
	}

	var resumed atomic.Int32
	var engRef *Engine
	mock := runtime.NewMockRunner()
	mock.Handler = func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		resumed.Add(1)
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "冷重启后自动恢复推进！"})
		go func() {
			time.Sleep(10 * time.Millisecond)
			engRef.Cancel(tpInterrupted.ID, "")
		}()
	}
	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)
	eng := New(st, reg)
	engRef = eng
	eng.SetEndlessTuningForTest([]time.Duration{5 * time.Millisecond}, 5*time.Millisecond, 5*time.Millisecond, 0)

	count := eng.RecoverEndlessTopics(ctx)
	if count != 1 {
		t.Fatalf("expected exactly 1 endless topic recovered, got %d", count)
	}
	eng.Wait()

	if resumed.Load() < 1 {
		t.Fatalf("expected recovered topic to execute coordinator turn")
	}
	curAuth, _ := st.GetTopic(ctx, tpAuthErr.ID)
	if curAuth.Status != store.TopicError {
		t.Fatalf("expected auth-failed topic to remain in TopicError, got %q", curAuth.Status)
	}
}

func TestEngineCancelAllCancelsEndlessTimerAndPreservesMode(t *testing.T) {
	ctx := context.Background()
	started := make(chan struct{}, 1)
	eng, st := setupTestEngine(t, func(runCtx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-runCtx.Done()
	})
	eng.SetEndlessTuningForTest([]time.Duration{10 * time.Minute}, 10*time.Minute, 10*time.Minute, 0)

	tp, err := st.CreateTopic(ctx, store.Topic{
		Title:       "关停取消无穷计时器",
		LeadAgentID: "claude",
		EndlessMode: true,
	}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	trigger, err := st.CreateMessage(ctx, store.Message{
		TopicID:    tp.ID,
		SenderType: store.SenderUser,
		Content:    "继续",
		Status:     store.StatusComplete,
	})
	if err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	// Schedule a long sleeping endless cooldown timer AND a blocked running slot.
	eng.scheduleEndlessDispatch(tp.ID, "claude", "宪宪", trigger, 2, false, 10*time.Minute, 0)
	if _, err := eng.PostUserMessage(ctx, PostInput{
		TopicID: tp.ID,
		Content: "@宪宪 开始",
	}); err != nil {
		t.Fatalf("PostUserMessage: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("mock agent did not start")
	}

	eng.CancelAll()
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := eng.WaitContext(waitCtx); err != nil {
		t.Fatalf("WaitContext did not unblock after CancelAll: %v", err)
	}

	// Persisted EndlessMode must remain enabled so RecoverEndlessTopics can resume after restart.
	got, err := st.GetTopic(ctx, tp.ID)
	if err != nil {
		t.Fatalf("GetTopic: %v", err)
	}
	if !got.EndlessMode {
		t.Fatalf("expected EndlessMode to remain true after shutdown CancelAll")
	}
}
