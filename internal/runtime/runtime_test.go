package runtime

import (
	"testing"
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
	for _, l := range lines {
		p.HandleLine([]byte(l), emit)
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

func TestCodexStreamParser(t *testing.T) {
	p := &codexStreamParser{}
	var events []Event
	emit := func(e Event) { events = append(events, e) }

	lines := []string{
		`{"type":"thread.started","thread_id":"th-99"}`,
		`{"type":"item.started","item":{"id":"c1","type":"command_execution","command":"go test ./..."}}`,
		`{"type":"item.completed","item":{"id":"c1","type":"command_execution","aggregated_output":"ok","exit_code":0}}`,
		`{"type":"item.completed","item":{"id":"m1","type":"agent_message","text":"First para"}}`,
		`{"type":"item.completed","item":{"id":"m2","type":"agent_message","text":"Second para"}}`,
		`{"type":"error","message":"Reconnecting... 1/3"}`,
		`{"type":"turn.completed","usage":{"input_tokens":100,"cached_input_tokens":20,"output_tokens":40}}`,
	}
	for _, l := range lines {
		p.HandleLine([]byte(l), emit)
	}

	if len(events) != 6 {
		t.Fatalf("expected 6 events (transient reconnect ignored), got %d: %+v", len(events), events)
	}
	if events[0].SessionID != "th-99" {
		t.Fatalf("unexpected session init: %+v", events[0])
	}
	if events[2].Kind != EventToolResult || events[2].ToolStatus != "ok" {
		t.Fatalf("unexpected tool result: %+v", events[2])
	}
	if events[4].Text != "\n\nSecond para" {
		t.Fatalf("expected paragraph separator, got %q", events[4].Text)
	}
	if events[5].InputTokens != 120 || events[5].OutputTokens != 40 {
		t.Fatalf("unexpected usage: %+v", events[5])
	}
}
