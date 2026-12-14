package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestClassifyRuntimeError(t *testing.T) {
	cases := []struct {
		name           string
		err            error
		errText        string
		wantKind       RuntimeErrorKind
		wantRetryable  bool
		wantSessExpire bool
	}{
		{
			name:          "agy transient 404 requested entity not found",
			errText:       `⚠ NOT_FOUND (code 404): Requested entity was not found.`,
			wantKind:      ErrorKindTransient,
			wantRetryable: true,
		},
		{
			name:          "agy full transport 404 log line",
			errText:       `agent executor error: generating and executing: transport error (NotFound, HTTP 404): Requested entity was not found.: NOT_FOUND (code 404): Requested entity was not found.`,
			wantKind:      ErrorKindTransient,
			wantRetryable: true,
		},
		{
			name:          "tls handshake timeout",
			errText:       `Post "https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse": net/http: TLS handshake timeout`,
			wantKind:      ErrorKindTransient,
			wantRetryable: true,
		},
		{
			name:          "oauth eof",
			errText:       `Post "https://oauth2.googleapis.com/token": EOF`,
			wantKind:      ErrorKindTransient,
			wantRetryable: true,
		},
		{
			name:          "http 503 service unavailable",
			errText:       `upstream returned HTTP 503: service unavailable`,
			wantKind:      ErrorKindTransient,
			wantRetryable: true,
		},
		{
			name:          "anthropic overloaded rate limit",
			errText:       `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`,
			wantKind:      ErrorKindRateLimit,
			wantRetryable: true,
		},
		{
			name:          "transient 429 rate limit",
			errText:       `HTTP 429 Too Many Requests: please try again later`,
			wantKind:      ErrorKindRateLimit,
			wantRetryable: true,
		},
		{
			name:          "hard quota exhaustion with 429 must not retry",
			errText:       `HTTP 429: insufficient_quota - You exceeded your current quota, please check your plan and billing details.`,
			wantKind:      ErrorKindQuotaExhausted,
			wantRetryable: false,
		},
		{
			name:           "agy conversation id not found is session expired",
			errText:        `conversation "d3c7567a-28be-42da-b002-694b5a4b8675" not found`,
			wantKind:       ErrorKindSessionExpired,
			wantSessExpire: true,
		},
		{
			name:           "wrapped ErrSessionExpired",
			err:            fmt.Errorf("%w: codex thread/resume failed", runtime.ErrSessionExpired),
			wantKind:       ErrorKindSessionExpired,
			wantSessExpire: true,
		},
		{
			name:           "session id does not exist",
			errText:        `session 'sess-123' does not exist`,
			wantKind:       ErrorKindSessionExpired,
			wantSessExpire: true,
		},
		{
			name:          "agy invalid model must not retry",
			errText:       `invalid model selection (--model "bad"): model bad is not recognized as a known model`,
			wantKind:      ErrorKindInvalidModel,
			wantRetryable: false,
		},
		{
			name:          "gemini model not found must not retry",
			errText:       `models/gemini-bad is not found for API version v1beta`,
			wantKind:      ErrorKindInvalidModel,
			wantRetryable: false,
		},
		{
			name:          "auth not logged in must not retry",
			errText:       `error getting token source: You are not logged into Antigravity.`,
			wantKind:      ErrorKindAuth,
			wantRetryable: false,
		},
		{
			name:          "grok not signed in must not retry",
			errText:       `Not signed in. To authenticate without a browser, run: grok login --device-code`,
			wantKind:      ErrorKindAuth,
			wantRetryable: false,
		},
		{
			name:          "grok authentication required must not retry",
			errText:       `Authentication required: no auth method id provided`,
			wantKind:      ErrorKindAuth,
			wantRetryable: false,
		},
		{
			name:          "devin revoked token must not retry",
			errText:       `Logged in (via Devin). Invalid token, try logging out and logging in again.`,
			wantKind:      ErrorKindAuth,
			wantRetryable: false,
		},
		{
			name:          "agy pool quota exhausted must not retry",
			errText:       `transport error (ResourceExhausted, HTTP 429): Individual quota reached. Resets in 12h.`,
			wantKind:      ErrorKindQuotaExhausted,
			wantRetryable: false,
		},
		{
			name:          "claude temporary usage page throttle is retryable rate limit",
			errText:       `HTTP 429: Claude is temporarily limiting requests to the usage page (not your usage limit)`,
			wantKind:      ErrorKindRateLimit,
			wantRetryable: true,
		},
		{
			name:          "cli missing must not retry",
			errText:       `CLI "agy" not found in PATH: exec: "agy": executable file not found in $PATH`,
			wantKind:      ErrorKindPermission,
			wantRetryable: false,
		},
		{
			name:          "unknown error must not retry",
			errText:       `exit status 1: unexpected panic in local script`,
			wantKind:      ErrorKindUnknown,
			wantRetryable: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyRuntimeError(tc.err, tc.errText)
			if got.Kind != tc.wantKind {
				t.Fatalf("Kind = %q, want %q (err=%v text=%q)", got.Kind, tc.wantKind, tc.err, tc.errText)
			}
			if got.Retryable != tc.wantRetryable {
				t.Fatalf("Retryable = %v, want %v", got.Retryable, tc.wantRetryable)
			}
			if got.SessionExpired != tc.wantSessExpire {
				t.Fatalf("SessionExpired = %v, want %v", got.SessionExpired, tc.wantSessExpire)
			}
		})
	}
}

func TestTransientErrorBeforeOutputAutoRetries(t *testing.T) {
	var calls atomic.Int32
	var seenPrompts []string
	var mu sync.Mutex

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		n := calls.Add(1)
		mu.Lock()
		seenPrompts = append(seenPrompts, req.Prompt)
		mu.Unlock()
		if n == 1 {
			emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "temp-broken-sess"})
			emit(runtime.Event{Kind: runtime.EventError, Err: "NOT_FOUND (code 404): Requested entity was not found."})
			return
		}
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "fresh-ok-sess"})
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "重试后成功返回结论"})
	}, nil)
	eng.SetTransientRetryDelays([]time.Duration{5 * time.Millisecond, 5 * time.Millisecond})

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "瞬时404首轮重试"}, nil)

	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 检查一下架构"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	eng.Wait()

	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
	mu.Lock()
	p0, p1 := seenPrompts[0], seenPrompts[1]
	mu.Unlock()
	if p0 != p1 {
		t.Fatalf("expected pre-output retry to preserve original prompt, got:\n1: %s\n2: %s", p0, p1)
	}

	tpAfter, _ := st.GetTopic(ctx, tp.ID)
	if tpAfter.Status != store.TopicIdle {
		t.Fatalf("expected idle topic after transient recovery, got %+v", tpAfter)
	}
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	last := msgs[len(msgs)-1]
	if last.Status != store.StatusComplete || last.ErrorText != "" {
		t.Fatalf("expected clean complete message, got status=%q err=%q", last.Status, last.ErrorText)
	}
	if !strings.Contains(last.Content, "重试后成功返回结论") {
		t.Fatalf("unexpected content: %q", last.Content)
	}
	hasRetryStep := false
	for _, ev := range last.ToolEvents {
		if ev.ToolName == "自动重试" && ev.Type == "tool_result" && ev.Status == "ok" {
			hasRetryStep = true
		}
	}
	if !hasRetryStep {
		t.Fatalf("expected visible retry step in ToolEvents, got %+v", last.ToolEvents)
	}
	sess, _ := st.GetAgentSession(ctx, tp.ID, "claude")
	if sess.CLISessionID != "fresh-ok-sess" {
		t.Fatalf("expected saved session fresh-ok-sess, got %+v", sess)
	}
}

func TestTransientErrorMidTurnContinuesOnSameSessionAndAccumulatesUsage(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	var secondReq runtime.RunRequest

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		n := calls.Add(1)
		if n == 1 {
			emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "agy-conv-42", Model: "gemini-4-neon"})
			emit(runtime.Event{Kind: runtime.EventThinkingDelta, Text: "先读文件"})
			emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: "agy-step-1", ToolName: "read_file", ToolInput: `{"path":"a.go"}`})
			emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: "agy-step-1", ToolName: "read_file", ToolOutput: "package main", ToolStatus: "ok"})
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "前半段分析已完成"})
			emit(runtime.Event{Kind: runtime.EventUsage, Model: "gemini-4-neon", InputTokens: 1000, OutputTokens: 200, CostUSD: 0.01})
			emit(runtime.Event{Kind: runtime.EventError, Err: "transport error (NotFound, HTTP 404): Requested entity was not found.: NOT_FOUND (code 404): Requested entity was not found."})
			return
		}
		mu.Lock()
		secondReq = req
		mu.Unlock()
		emit(runtime.Event{Kind: runtime.EventThinkingDelta, Text: "接着收尾"})
		// Intentionally reuse the same ToolUseID to verify attempt-scoped de-duplication.
		emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: "agy-step-1", ToolName: "edit_file", ToolInput: `{"path":"a.go"}`})
		emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: "agy-step-1", ToolName: "edit_file", ToolOutput: "updated", ToolStatus: "ok"})
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "后半段修改已落盘"})
		emit(runtime.Event{Kind: runtime.EventUsage, Model: "gemini-4-neon", InputTokens: 500, OutputTokens: 150, CostUSD: 0.005})
	}, nil)
	eng.SetTransientRetryDelays([]time.Duration{5 * time.Millisecond, 5 * time.Millisecond})

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "中途404自动续跑"}, nil)

	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 改一下 a.go"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	eng.Wait()

	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}
	mu.Lock()
	req2 := secondReq
	mu.Unlock()
	if req2.SessionID != "agy-conv-42" {
		t.Fatalf("expected mid-turn retry to resume agy-conv-42, got %q", req2.SessionID)
	}
	if !strings.Contains(req2.Prompt, "系统自动恢复") {
		t.Fatalf("expected continuation prompt, got: %s", req2.Prompt)
	}

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	last := msgs[len(msgs)-1]
	if last.Status != store.StatusComplete {
		t.Fatalf("expected StatusComplete, got %q (err=%q)", last.Status, last.ErrorText)
	}
	if !strings.Contains(last.Content, "前半段分析已完成\n\n后半段修改已落盘") {
		t.Fatalf("expected cleanly joined mid-turn content, got: %q", last.Content)
	}
	if last.Usage == nil || last.Usage.InputTokens != 1500 || last.Usage.OutputTokens != 350 {
		t.Fatalf("expected accumulated usage across retries (1500/350), got %+v", last.Usage)
	}

	// Verify tool IDs from attempt 1 and attempt 2 did not collide.
	seenToolIDs := map[string]int{}
	for _, ev := range last.ToolEvents {
		if ev.Type == "tool_use" && ev.ToolName != "自动重试" {
			seenToolIDs[ev.ID]++
		}
	}
	if len(seenToolIDs) != 2 {
		t.Fatalf("expected 2 distinct tool_use IDs across attempts, got %+v", seenToolIDs)
	}
}

func TestTransientErrorMidTurnWithoutSessionIDDoesNotDuplicate(t *testing.T) {
	var calls atomic.Int32
	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		calls.Add(1)
		emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: "t1", ToolName: "shell", ToolInput: "rm -rf build"})
		emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: "t1", ToolName: "shell", ToolOutput: "ok", ToolStatus: "ok"})
		emit(runtime.Event{Kind: runtime.EventError, Err: "NOT_FOUND (code 404): Requested entity was not found."})
	}, nil)
	eng.SetTransientRetryDelays([]time.Duration{5 * time.Millisecond, 5 * time.Millisecond})

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "无SessionID不盲重试"}, nil)

	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 跑个脚本"})
	eng.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 attempt without SessionID after tool execution, got %d", got)
	}
	tpAfter, _ := st.GetTopic(ctx, tp.ID)
	if tpAfter.Status != store.TopicError {
		t.Fatalf("expected TopicError, got %+v", tpAfter)
	}
}

func TestTransientErrorBoundedExhaustionSurfacesErrorAndPreservesSession(t *testing.T) {
	var calls atomic.Int32
	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		n := calls.Add(1)
		if n == 1 {
			emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "agy-conv-99"})
			emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: "step-1", ToolName: "read_file", ToolInput: "main.go"})
			emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: "step-1", ToolName: "read_file", ToolOutput: "ok", ToolStatus: "ok"})
		}
		emit(runtime.Event{Kind: runtime.EventError, Err: "NOT_FOUND (code 404): Requested entity was not found."})
	}, nil)
	eng.SetTransientRetryDelays([]time.Duration{5 * time.Millisecond, 5 * time.Millisecond})

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "有界重试耗尽"}, nil)

	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 帮我看一下"})
	eng.Wait()

	if got := calls.Load(); got != 3 {
		t.Fatalf("expected bounded 3 total attempts (1 initial + 2 retries), got %d", got)
	}

	tpAfter, _ := st.GetTopic(ctx, tp.ID)
	if tpAfter.Status != store.TopicError {
		t.Fatalf("expected TopicError after exhausting retries, got %+v", tpAfter)
	}
	if !strings.Contains(tpAfter.StatusNote, "已重试 2 次") {
		t.Fatalf("expected retry count in StatusNote, got %q", tpAfter.StatusNote)
	}

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	last := msgs[len(msgs)-1]
	if last.Status != store.StatusError || !strings.Contains(last.ErrorText, "已自动重试 2 次仍失败") {
		t.Fatalf("expected formatted exhaustion error, got status=%q err=%q", last.Status, last.ErrorText)
	}

	// Session ID must be preserved so user follow-up ("继续") can resume prior tool work.
	sess, _ := st.GetAgentSession(ctx, tp.ID, "claude")
	if sess.CLISessionID != "agy-conv-99" {
		t.Fatalf("expected session agy-conv-99 to be preserved after mid-turn error, got %+v", sess)
	}
}

func TestFatalErrorDoesNotRetry(t *testing.T) {
	var calls atomic.Int32
	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		calls.Add(1)
		emit(runtime.Event{Kind: runtime.EventError, Err: "You are not logged into Antigravity."})
	}, nil)
	eng.SetTransientRetryDelays([]time.Duration{5 * time.Millisecond, 5 * time.Millisecond})

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "鉴权错误不重试"}, nil)

	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 测试"})
	eng.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected fatal auth error not to retry, got %d calls", got)
	}
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	last := msgs[len(msgs)-1]
	if !strings.Contains(last.ErrorText, "登录或鉴权失效") {
		t.Fatalf("expected human hint in errorText, got %q", last.ErrorText)
	}
}

func TestAgyConversationIDNotFoundRebuildsFullHistory(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	var rebuiltPrompt string

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		n := calls.Add(1)
		switch n {
		case 1:
			emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "agy-old-id"})
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "首轮 AGY 结论"})
		case 2:
			// Exact error string produced by `agy --resume <missing>`
			emit(runtime.Event{Kind: runtime.EventError, Err: `conversation "agy-old-id" not found`})
		case 3:
			mu.Lock()
			rebuiltPrompt = req.Prompt
			mu.Unlock()
			emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "agy-new-id"})
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "重建会话后继续回答"})
		}
	}, nil)
	eng.SetTransientRetryDelays([]time.Duration{5 * time.Millisecond})

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "AGY会话丢失自动重建"}, nil)

	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 第一问"})
	eng.Wait()
	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 第二问"})
	eng.Wait()

	if got := calls.Load(); got != 3 {
		t.Fatalf("expected 3 calls (init + stale resume + fresh rebuild), got %d", got)
	}
	mu.Lock()
	gotPrompt := rebuiltPrompt
	mu.Unlock()
	if !strings.Contains(gotPrompt, "首轮 AGY 结论") {
		t.Fatalf("expected rebuilt full history prompt, got:\n%s", gotPrompt)
	}
	sess, _ := st.GetAgentSession(ctx, tp.ID, "claude")
	if sess.CLISessionID != "agy-new-id" {
		t.Fatalf("expected updated session agy-new-id, got %+v", sess)
	}
}

func TestCancelDuringTransientBackoffStopsImmediately(t *testing.T) {
	var calls atomic.Int32
	enteredBackoff := make(chan struct{})

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		calls.Add(1)
		emit(runtime.Event{Kind: runtime.EventError, Err: "NOT_FOUND (code 404): Requested entity was not found."})
		go func() {
			time.Sleep(20 * time.Millisecond)
			select {
			case enteredBackoff <- struct{}{}:
			default:
			}
		}()
	}, nil)
	eng.SetTransientRetryDelays([]time.Duration{10 * time.Second})

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "退避等待期间取消"}, nil)

	start := time.Now()
	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 测试取消"})
	<-enteredBackoff
	eng.Cancel(tp.ID, "")
	eng.Wait()

	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("expected immediate cancellation during backoff, took %v", elapsed)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected no second attempt after cancel, got %d", got)
	}
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	last := msgs[len(msgs)-1]
	if last.Status != store.StatusInterrupted {
		t.Fatalf("expected StatusInterrupted, got %q", last.Status)
	}
}

func TestDeciderRetriesOnceOnTransientHTTP503(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"service unavailable"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(DecisionOutput{
			Action:     "wake",
			Targets:    []string{"claude"},
			Mode:       ModeExecute,
			Confidence: 0.9,
			Reason:     "need review",
		})
	}))
	defer srv.Close()

	dec := &OpenAICompatDecider{
		Client:     srv.Client(),
		RetryDelay: 5 * time.Millisecond,
	}
	out, err := dec.Decide(context.Background(), store.DecisionAPIConfig{
		Enabled: true,
		BaseURL: srv.URL,
		Model:   "test-model",
	}, DecisionInput{
		Topic:  store.Topic{Title: "t"},
		Agents: []store.Agent{{ID: "claude", DisplayName: "Claude", Available: true}},
		Trigger: store.Message{
			Content: "帮我看看代码",
		},
	})
	if err != nil {
		t.Fatalf("expected transient 503 retry to succeed, got err: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 HTTP attempts, got %d", hits.Load())
	}
	if out.Action != "wake" || len(out.Targets) != 1 || out.Targets[0] != "claude" {
		t.Fatalf("unexpected decision output: %+v", out)
	}
}

func TestSyncRunErrTransientRetriesOnce(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var calls atomic.Int32
	mock := runtime.NewMockRunner()
	mock.BeforeRun = func(req runtime.RunRequest) error {
		if calls.Add(1) == 1 {
			return errors.New("Post https://daily-cloudcode-pa.googleapis.com: net/http: TLS handshake timeout")
		}
		return nil
	}
	mock.Handler = func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "启动重试成功"})
	}

	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)
	eng := New(st, reg, nil)
	eng.SetTransientRetryDelays([]time.Duration{5 * time.Millisecond})

	ctx := context.Background()
	if _, err := st.CreateAgent(ctx, store.Agent{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Available: true}); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "同步启动瞬时重试"}, nil)

	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 测试"})
	eng.Wait()

	if calls.Load() != 2 {
		t.Fatalf("expected 2 attempts on sync transient error, got %d", calls.Load())
	}
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	if last := msgs[len(msgs)-1]; last.Status != store.StatusComplete || !strings.Contains(last.Content, "启动重试成功") {
		t.Fatalf("expected recovery after sync transient error, got %+v", last)
	}
}

func TestAuthErrorPublishesEventAndRetryAgent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var calls atomic.Int32
	mock := runtime.NewMockRunner()
	mock.Handler = func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		if calls.Add(1) == 1 {
			emit(runtime.Event{Kind: runtime.EventError, Err: "Not signed in. Run grok login."})
			return
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "登录后正常回复"})
	}

	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)
	eng := New(st, reg, nil)

	ctx := context.Background()
	if _, err := st.CreateAgent(ctx, store.Agent{ID: "grok", Name: "Grok", DisplayName: "Grok", Adapter: "mock", Available: true}); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "登录引导测试"}, nil)

	ch, unsub := eng.Broker().Subscribe(tp.ID)
	defer unsub()

	_, err = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@Grok 你好"})
	if err != nil {
		t.Fatalf("PostUserMessage: %v", err)
	}
	eng.Wait()

	var sawAuthEvent bool
	drain := true
	for drain {
		select {
		case ev := <-ch:
			if ev.Type == "auth_required" {
				sawAuthEvent = true
			}
		default:
			drain = false
		}
	}
	if !sawAuthEvent {
		t.Fatalf("expected auth_required SSE event on auth error")
	}

	if err := eng.RetryAgent(ctx, tp.ID, "grok"); err != nil {
		t.Fatalf("RetryAgent failed: %v", err)
	}
	eng.Wait()

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	var humanCount int
	for _, m := range msgs {
		if m.SenderType == store.SenderUser {
			humanCount++
		}
	}
	if humanCount != 1 {
		t.Fatalf("RetryAgent should not inject synthetic human messages, got %d", humanCount)
	}
	if last := msgs[len(msgs)-1]; last.Status != store.StatusComplete || !strings.Contains(last.Content, "登录后正常回复") {
		t.Fatalf("expected successful reply after RetryAgent, got %+v", last)
	}
}
