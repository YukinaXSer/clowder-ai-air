package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestClaudeStreamParser(t *testing.T) {
	p := &claudeStreamParser{streamedMsgIDs: map[string]bool{}}
	var events []Event
	emit := func(e Event) { events = append(events, e) }

	lines := []string{
		`{"type":"system","subtype":"init","session_id":"sess-abc"}`,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg-1"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"plan"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello "}}}`,
		`{"type":"assistant","message":{"id":"msg-1","content":[{"type":"text","text":"Hello "},{"type":"tool_use","id":"tu-1","name":"Bash","input":{"cmd":"ls"}}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.01,"usage":{"input_tokens":10,"cache_read_input_tokens":5,"output_tokens":3}}`,
	}
	var sawResult bool
	for _, l := range lines {
		if p.HandleLine([]byte(l), emit) {
			sawResult = true
		}
	}

	if !sawResult {
		t.Fatalf("expected result line to return true")
	}
	// Expect: SessionInit, ThinkingDelta, TextDelta (only once, not duplicated by assistant), ToolUse, Usage.
	if len(events) != 5 {
		t.Fatalf("expected 5 events, got %d: %+v", len(events), events)
	}
	if events[0].Kind != EventSessionInit || events[0].SessionID != "sess-abc" {
		t.Fatalf("unexpected event[0]: %+v", events[0])
	}
	if events[1].Kind != EventThinkingDelta || events[1].Text != "plan" {
		t.Fatalf("unexpected event[1]: %+v", events[1])
	}
	if events[2].Kind != EventTextDelta || events[2].Text != "Hello " {
		t.Fatalf("unexpected event[2]: %+v", events[2])
	}
	if events[3].Kind != EventToolUse || events[3].ToolName != "Bash" {
		t.Fatalf("unexpected event[3]: %+v", events[3])
	}
	if events[4].Kind != EventUsage || events[4].InputTokens != 15 || events[4].OutputTokens != 3 {
		t.Fatalf("unexpected event[4]: %+v", events[4])
	}
}

func TestCodexAppServerParser(t *testing.T) {
	p := &codexAppServerParser{streamedItems: map[string]bool{}}
	var events []Event
	emit := func(e Event) { events = append(events, e) }

	type notif struct {
		method string
		params string
	}
	notifs := []notif{
		{"thread/started", `{"thread":{"id":"th-99"}}`},
		{"item/started", `{"item":{"id":"c1","type":"commandExecution","command":"go test ./..."}}`},
		{"item/completed", `{"item":{"id":"c1","type":"commandExecution","aggregatedOutput":"ok","exitCode":0,"status":"completed"}}`},
		{"item/agentMessage/delta", `{"itemId":"m1","delta":"First "}`},
		{"item/agentMessage/delta", `{"itemId":"m1","delta":"para"}`},
		{"item/completed", `{"item":{"id":"m1","type":"agentMessage","text":"First para"}}`},
		{"item/completed", `{"item":{"id":"m2","type":"agentMessage","text":"Second para"}}`},
		{"error", `{"message":"Reconnecting... 1/3"}`},
		{"thread/tokenUsage/updated", `{"tokenUsage":{"last":{"inputTokens":100,"cachedInputTokens":20,"outputTokens":40}}}`},
		{"turn/completed", `{"turn":{"id":"turn-1","status":"completed"}}`},
	}

	var done bool
	for _, n := range notifs {
		if p.HandleNotification(n.method, json.RawMessage(n.params), emit) {
			done = true
		}
	}

	if !done {
		t.Fatalf("expected turn/completed to signal done")
	}
	// SessionInit, ToolUse, ToolResult, TextDelta("First "), TextDelta("para"), TextDelta("\n\nSecond para"), Usage.
	if len(events) != 7 {
		t.Fatalf("expected 7 events (deduped streamed m1 & ignored reconnect), got %d: %+v", len(events), events)
	}
	if events[0].SessionID != "th-99" {
		t.Fatalf("unexpected session init: %+v", events[0])
	}
	if events[2].Kind != EventToolResult || events[2].ToolStatus != "ok" {
		t.Fatalf("unexpected tool result: %+v", events[2])
	}
	if events[5].Text != "\n\nSecond para" {
		t.Fatalf("expected paragraph separator, got %q", events[5].Text)
	}
	if events[6].InputTokens != 120 || events[6].OutputTokens != 40 {
		t.Fatalf("unexpected usage: %+v", events[6])
	}
}

func TestMockRunnerSteerAndUnsupported(t *testing.T) {
	// 1. Static handler returns ErrSteerUnsupported.
	m1 := NewMockRunner()
	m1.Handler = func(ctx context.Context, req RunRequest, emit func(Event)) {
		emit(Event{Kind: EventTextDelta, Text: "plain"})
	}
	h1, err := m1.Run(context.Background(), RunRequest{AgentID: "a1"})
	if err != nil {
		t.Fatalf("run m1: %v", err)
	}
	if err := h1.Steer(context.Background(), "hello"); !errors.Is(err, ErrSteerUnsupported) {
		t.Fatalf("expected ErrSteerUnsupported, got %v", err)
	}
	for range h1.Events() {
	}

	// 2. SteerHandler receives mid-turn injected message.
	m2 := NewMockRunner()
	ready := make(chan struct{})
	m2.SteerHandler = func(ctx context.Context, req RunRequest, steerCh <-chan string, emit func(Event)) {
		close(ready)
		select {
		case msg := <-steerCh:
			emit(Event{Kind: EventTextDelta, Text: "got:" + msg})
		case <-time.After(2 * time.Second):
			emit(Event{Kind: EventError, Err: "timeout"})
		}
	}
	h2, err := m2.Run(context.Background(), RunRequest{AgentID: "a2"})
	if err != nil {
		t.Fatalf("run m2: %v", err)
	}
	<-ready
	if err := h2.Steer(context.Background(), "switch-to-omega"); err != nil {
		t.Fatalf("steer m2: %v", err)
	}
	var got string
	for ev := range h2.Events() {
		if ev.Kind == EventTextDelta {
			got += ev.Text
		}
	}
	if got != "got:switch-to-omega" {
		t.Fatalf("unexpected steered output: %q", got)
	}
}

func TestBuildClaudeArgsWithAdditionalDirs(t *testing.T) {
	args := buildClaudeArgs(RunRequest{
		Model:          "claude-opus-4-6",
		AdditionalDirs: []string{"/tmp/ref-a", " ", "/tmp/ref-b"},
	}, "/tmp/sys.md")

	var addDirs []string
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--add-dir" {
			addDirs = append(addDirs, args[i+1])
		}
	}
	if len(addDirs) != 2 || addDirs[0] != "/tmp/ref-a" || addDirs[1] != "/tmp/ref-b" {
		t.Fatalf("expected two --add-dir flags, got %v (full args: %v)", addDirs, args)
	}
}

func TestBuildDevinArgs(t *testing.T) {
	// Default: uses dangerous permission mode (no --sandbox required) and skips workspace trust prompts.
	args := buildDevinArgs(RunRequest{}, "/tmp/prompt.txt")
	want := []string{
		"--print",
		"--permission-mode", "dangerous",
		"--respect-workspace-trust", "false",
		"--prompt-file", "/tmp/prompt.txt",
	}
	if len(args) != len(want) {
		t.Fatalf("unexpected default args: got %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("arg[%d] = %q, want %q (full: %v)", i, args[i], want[i], args)
		}
	}

	// Legacy placeholder "devin-default" must not be forwarded as --model.
	legacyArgs := buildDevinArgs(RunRequest{Model: "devin-default"}, "/tmp/prompt.txt")
	for _, a := range legacyArgs {
		if a == "--model" || a == "devin-default" {
			t.Fatalf("expected legacy devin-default model to be omitted, got %v", legacyArgs)
		}
	}

	// Real model and session resume flags are forwarded.
	fullArgs := buildDevinArgs(RunRequest{Model: "swe-2.1", SessionID: "sess-42"}, "/tmp/prompt.txt")
	wantFull := append(append([]string{}, want...), "--model", "swe-2.1", "--resume", "sess-42")
	if len(fullArgs) != len(wantFull) {
		t.Fatalf("unexpected full args: got %v, want %v", fullArgs, wantFull)
	}
	for i := range wantFull {
		if fullArgs[i] != wantFull[i] {
			t.Fatalf("full arg[%d] = %q, want %q (full: %v)", i, fullArgs[i], wantFull[i], fullArgs)
		}
	}
}
