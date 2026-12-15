package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuiltinSpecsSingleSourceOfTruth(t *testing.T) {
	reg := NewDefaultRegistry()
	specs := BuiltinSpecs()
	seen := map[string]bool{}
	for _, sp := range specs {
		if sp.ID == "" || sp.Label == "" || sp.Binary == "" || sp.Color == "" {
			t.Fatalf("incomplete spec: %+v", sp)
		}
		if seen[sp.ID] {
			t.Fatalf("duplicate spec ID %q", sp.ID)
		}
		seen[sp.ID] = true
		if _, err := reg.Get(sp.ID); err != nil {
			t.Fatalf("spec %q not registered in NewDefaultRegistry: %v", sp.ID, err)
		}
	}
	if _, err := reg.Get("mock"); err != nil {
		t.Fatalf("mock runner missing: %v", err)
	}
	for _, expected := range []string{"claude", "codex", "antigravity", "pi", "kimi", "opencode", "deepseek", "grok", "devin", "gemini"} {
		if !seen[expected] {
			t.Fatalf("expected built-in spec %q missing", expected)
		}
	}
}

func TestAntigravityACPRunnerAndHelpers(t *testing.T) {
	if got := extractACPExecutorError("partial\n⚠ agent executor error: rate limited\n"); got != "agent executor error: rate limited" {
		t.Fatalf("expected trailing executor error extracted, got %q", got)
	}
	if got := extractACPExecutorError("⚠ failed to construct executor: missing credentials\n"); got != "failed to construct executor: missing credentials" {
		t.Fatalf("expected standalone executor error extracted, got %q", got)
	}
	if got := extractACPExecutorError("normal reply mentioning ⚠ warning"); got != "" {
		t.Fatalf("expected normal text not misclassified, got %q", got)
	}

	// End-to-end fake `agy acp` binary verifying:
	// - `_meta.antigravity.systemPrompt.append` delivered on session/new (and NOT duplicated into prompt)
	// - legacy combined model "gemini-4-hydrogen-low" normalized to "gemini-4-hydrogen" + thought_level="low"
	// - thinking/text/tool_call/usage updates streamed
	// - handle.Steer returns ErrSteerUnsupported
	binDir := t.TempDir()
	fakeAgy := filepath.Join(binDir, "agy")
	logFile := filepath.Join(binDir, "rpc.log")
	script := fmt.Sprintf(`#!/bin/sh
while IFS= read -r line; do
  printf '%%s\n' "$line" >> %q
  id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"_meta":{"antigravity":{"systemPrompt":{"append":true}}}}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"sessionId":"agy-acp-1","configOptions":[{"id":"model","category":"model","currentValue":"gemini-4-neon","options":[{"value":"gemini-4-neon","name":"Gemini 4 Neon"},{"value":"gemini-4-hydrogen","name":"Gemini 4 Hydrogen"}]},{"id":"thought_level","category":"thought_level","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"configOptions":[]}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-acp-1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking..."}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-acp-1","update":{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"read_file","rawInput":{"Path":"a.go"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-acp-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","status":"completed","rawOutput":"package main"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-acp-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Hello AGY ACP"}}}}\n'
      sleep 0.1
      printf '{"jsonrpc":"2.0","id":%%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":120,"cachedReadTokens":30,"outputTokens":25}}}\n' "$id"
      ;;
  esac
done
`, logFile)
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	runner := &AntigravityRunner{Binary: fakeAgy}
	handle, err := runner.Run(ctx, RunRequest{
		Model:        "gemini-4-hydrogen-low",
		SystemPrompt: "CLOWDER_SYS_RULE",
		Prompt:       "turn1",
	})
	if err != nil {
		t.Fatalf("agy acp run failed: %v", err)
	}
	if err := handle.Steer(ctx, "turn2"); !errors.Is(err, ErrSteerUnsupported) {
		t.Fatalf("expected ErrSteerUnsupported from agy acp handle.Steer, got %v", err)
	}

	var sid, model, think, text, tool, toolOut string
	var inTok, cacheRead, outTok int
	for ev := range handle.Events() {
		switch ev.Kind {
		case EventSessionInit:
			sid = ev.SessionID
			model = ev.Model
		case EventThinkingDelta:
			think += ev.Text
		case EventTextDelta:
			text += ev.Text
		case EventToolUse:
			tool = ev.ToolName
		case EventToolResult:
			toolOut = ev.ToolOutput
		case EventUsage:
			inTok, cacheRead, outTok = ev.InputTokens, ev.CacheReadTokens, ev.OutputTokens
		case EventError:
			t.Fatalf("unexpected error: %s", ev.Err)
		}
	}
	if sid != "agy-acp-1" || model != "gemini-4-hydrogen" || think != "thinking..." || text != "Hello AGY ACP" || tool != "read_file" || toolOut != "package main" || inTok != 120 || cacheRead != 30 || outTok != 25 {
		t.Fatalf("unexpected agy acp events: sid=%q model=%q think=%q text=%q tool=%q out=%q usage=%d+%d/%d", sid, model, think, text, tool, toolOut, inTok, cacheRead, outTok)
	}

	rawLog, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read rpc log: %v", err)
	}
	logStr := string(rawLog)
	if !strings.Contains(logStr, `"append":"CLOWDER_SYS_RULE"`) {
		t.Fatalf("expected systemPrompt.append in session/new, got:\n%s", logStr)
	}
	if strings.Contains(logStr, `<system>\nCLOWDER_SYS_RULE`) || strings.Contains(logStr, `<system>`) {
		t.Fatalf("expected system prompt NOT duplicated into user prompt when append capability is active, got:\n%s", logStr)
	}
	if !strings.Contains(logStr, `"configId":"model","sessionId":"agy-acp-1","value":"gemini-4-hydrogen"`) {
		t.Fatalf("expected legacy model normalized to gemini-4-hydrogen, got:\n%s", logStr)
	}
	if !strings.Contains(logStr, `"configId":"thought_level","sessionId":"agy-acp-1","value":"low"`) {
		t.Fatalf("expected inferred effort low applied, got:\n%s", logStr)
	}
}

func TestPiRunnerRPCAndProbe(t *testing.T) {
	// Unit-test probe parser (including unknown/unknown filtering).
	res, ok := parsePiProbeResponses(
		json.RawMessage(`{"thinkingLevel":"high","model":{"provider":"magpie","id":"codex/gpt-6.1-sol","name":"GPT-6.1 Sol"}}`),
		json.RawMessage(`{"models":[{"provider":"unknown","id":"unknown","name":"bad"},{"provider":"magpie","id":"codex/gpt-6.1-sol","name":"GPT-6.1 Sol","reasoning":true},{"provider":"openai-codex","id":"gpt-5.4","name":"GPT 5.4","reasoning":false}]}`),
		json.RawMessage(`{"levels":["low","medium","high","max"]}`),
	)
	if !ok {
		t.Fatalf("expected pi probe parse ok")
	}
	if res.DefaultModel != "magpie/codex/gpt-6.1-sol" || res.DefaultEffort != "high" || len(res.Options) != 2 {
		t.Fatalf("unexpected pi probe result: %+v", res)
	}
	if len(res.Options[0].EffortLevels) != 4 || len(res.Options[1].EffortLevels) != 0 {
		t.Fatalf("expected reasoning effort levels only on reasoning model, got %+v", res.Options)
	}

	// End-to-end fake pi RPC binary verifying get_state + prompt + mid-turn Steer + tool events + usage.
	binDir := t.TempDir()
	fakePi := filepath.Join(binDir, "pi")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"id":"%s","type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-sess-9"}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"id":"%s","type":"response","command":"prompt","success":true,"data":{}}\n' "$id"
      printf '{"type":"message_start","message":{"role":"assistant"}}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"plan"}}\n'
      printf '{"type":"tool_execution_start","toolCallId":"tc-1","toolName":"bash","args":{"cmd":"ls"}}\n'
      printf '{"type":"tool_execution_end","toolCallId":"tc-1","toolName":"bash","result":{"text":"ok.go"},"isError":false}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"hello "}}\n'
      ;;
    *'"type":"steer"'*)
      printf '{"id":"%s","type":"response","command":"steer","success":true,"data":{}}\n' "$id"
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"pi"}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"hello pi"}],"usage":{"input":50,"cacheRead":10,"output":20,"cost":{"total":0.01}}}}\n'
      printf '{"type":"agent_end"}\n'
      exit 0
      ;;
  esac
done
`
	if err := os.WriteFile(fakePi, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	runner := &PiRunner{Binary: fakePi, SessionDir: t.TempDir()}
	handle, err := runner.Run(ctx, RunRequest{Prompt: "hi", Model: "magpie/codex/gpt-6.1-sol", ReasoningEffort: "high"})
	if err != nil {
		t.Fatalf("pi run failed: %v", err)
	}
	if err := handle.Steer(ctx, "add more"); err != nil {
		t.Fatalf("pi steer failed: %v", err)
	}

	var sid, text, think, tool, toolOut string
	var inTok, cacheReadTok, outTok int
	for ev := range handle.Events() {
		switch ev.Kind {
		case EventSessionInit:
			sid = ev.SessionID
		case EventTextDelta:
			text += ev.Text
		case EventThinkingDelta:
			think += ev.Text
		case EventToolUse:
			tool = ev.ToolName
		case EventToolResult:
			toolOut = ev.ToolOutput
		case EventUsage:
			inTok, cacheReadTok, outTok = ev.InputTokens, ev.CacheReadTokens, ev.OutputTokens
		case EventError:
			t.Fatalf("unexpected pi error: %s", ev.Err)
		}
	}
	if sid != "pi-sess-9" || text != "hello pi" || think != "plan" || tool != "bash" || toolOut != "ok.go" || inTok != 50 || cacheReadTok != 10 || outTok != 20 {
		t.Fatalf("unexpected pi events: sid=%q text=%q think=%q tool=%q out=%q usage=%d+%d/%d", sid, text, think, tool, toolOut, inTok, cacheReadTok, outTok)
	}
}

func TestKimiParserAndConfigProbe(t *testing.T) {
	p := &kimiStreamParser{}
	var events []Event
	emit := func(ev Event) { events = append(events, ev) }

	lines := []string{
		`To resume this session: kimi -r kimi-sess-42`,
		`{"role":"assistant","content":[{"type":"thinking","text":"analyze"},{"type":"text","text":"answer"}],"tool_calls":[{"id":"c1","function":{"name":"read","arguments":"{\"path\":\"x\"}"}}],"usage":{"input_tokens":80,"cached_input_tokens":20,"output_tokens":30}}`,
		`{"role":"tool","tool_call_id":"c1","name":"read","content":"file body"}`,
	}
	for _, ln := range lines {
		p.HandleLine([]byte(ln), emit)
	}
	var sid, think, text, tool, toolOut string
	var inTok, cacheReadTok, outTok int
	for _, ev := range events {
		switch ev.Kind {
		case EventSessionInit:
			sid = ev.SessionID
		case EventThinkingDelta:
			think += ev.Text
		case EventTextDelta:
			text += ev.Text
		case EventToolUse:
			tool = ev.ToolName
		case EventToolResult:
			toolOut = ev.ToolOutput
		case EventUsage:
			inTok, cacheReadTok, outTok = ev.InputTokens, ev.CacheReadTokens, ev.OutputTokens
		}
	}
	if sid != "kimi-sess-42" || think != "analyze" || text != "answer" || tool != "read" || toolOut != "file body" || inTok != 80 || cacheReadTok != 20 || outTok != 30 {
		t.Fatalf("unexpected kimi parse: sid=%q think=%q text=%q tool=%q out=%q usage=%d+%d/%d", sid, think, text, tool, toolOut, inTok, cacheReadTok, outTok)
	}

	toml := `
default_model = "kimi-k2-thinking"
[models.kimi-k2-thinking]
provider = "moonshot"
[models."kimi-k2-0905-preview"]
provider = "moonshot"
`
	res, ok := parseKimiConfigToml(toml)
	if !ok || res.DefaultModel != "kimi-k2-thinking" || len(res.Options) != 2 {
		t.Fatalf("unexpected kimi toml probe: ok=%v res=%+v", ok, res)
	}
}

func TestOpenCodeParserConfigAndSkipVersionProbe(t *testing.T) {
	p := &opencodeStreamParser{}
	var events []Event
	emit := func(ev Event) { events = append(events, ev) }

	lines := []string{
		`{"type":"step_start","sessionID":"oc-1","part":{"type":"step-start","modelID":"anthropic/claude-sonnet-4-6"}}`,
		`{"type":"reasoning","sessionID":"oc-1","part":{"type":"reasoning","text":"hmm"}}`,
		`{"type":"tool_use","sessionID":"oc-1","part":{"type":"tool","tool":"grep","callID":"call-1","state":{"status":"completed","input":{"q":"foo"},"output":"found"}}}`,
		`{"type":"step_finish","sessionID":"oc-1","part":{"type":"step-finish","reason":"tool-calls","cost":0.01,"tokens":{"input":40,"output":15,"reasoning":5,"cache":{"read":100,"write":20}}}}`,
		`{"type":"text","sessionID":"oc-1","part":{"type":"text","text":"done!"}}`,
		`{"type":"step_finish","sessionID":"oc-1","part":{"type":"step-finish","reason":"stop","cost":0.02,"tokens":{"input":100,"output":40,"reasoning":10,"cache":{"read":500,"write":50}}}}`,
	}
	for _, ln := range lines {
		p.HandleLine([]byte(ln), emit)
	}

	var sidCount int
	var sid, gotModel, think, text, tool, out string
	var inTok, cacheReadTok, cacheWriteTok, outTok, reasonTok int
	var cost float64
	for _, ev := range events {
		switch ev.Kind {
		case EventSessionInit:
			sidCount++
			sid = ev.SessionID
			if ev.Model != "" {
				gotModel = ev.Model
			}
		case EventThinkingDelta:
			think += ev.Text
		case EventTextDelta:
			text += ev.Text
		case EventToolUse:
			tool = ev.ToolName
		case EventToolResult:
			out = ev.ToolOutput
		case EventUsage:
			inTok, cacheReadTok, cacheWriteTok, outTok, reasonTok, cost = ev.InputTokens, ev.CacheReadTokens, ev.CacheWriteTokens, ev.OutputTokens, ev.ReasoningTokens, ev.CostUSD
			if ev.Model != "" {
				gotModel = ev.Model
			}
		}
	}
	if sidCount != 1 || sid != "oc-1" || gotModel != "anthropic/claude-sonnet-4-6" || think != "hmm" || text != "done!" || tool != "grep" || out != "found" || inTok != 140 || cacheReadTok != 600 || cacheWriteTok != 70 || outTok != 55 || reasonTok != 15 || cost < 0.029 || cost > 0.031 {
		t.Fatalf("unexpected opencode events: sidCount=%d sid=%q model=%q think=%q text=%q tool=%q out=%q usage=%d+%d+%d/%d(r=%d)/%.3f", sidCount, sid, gotModel, think, text, tool, out, inTok, cacheReadTok, cacheWriteTok, outTok, reasonTok, cost)
	}

	cfg := []byte(`{"model":"anthropic/claude-sonnet-4-6","provider":{"openrouter":{"name":"OpenRouter","models":{"deepseek/r1":{"name":"DeepSeek R1"}}}}}`)
	res, ok := parseOpenCodeConfigJSON(cfg)
	if !ok || res.DefaultModel != "anthropic/claude-sonnet-4-6" || len(res.Options) != 2 || res.Options[1].ID != "openrouter/deepseek/r1" {
		t.Fatalf("unexpected opencode config probe: ok=%v res=%+v", ok, res)
	}

	// Verify LL-055 guard: DetectLocalHarnesses must NOT run `opencode --version`.
	binDir := t.TempDir()
	marker := filepath.Join(binDir, "version-called")
	fakeOC := filepath.Join(binDir, "opencode")
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then touch " + marker + "; fi\n"
	if err := os.WriteFile(fakeOC, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("npm_config_cache", "")
	_ = DetectLocalHarnesses(context.Background())
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("expected opencode --version probe to be skipped (LL-055)")
	}
}

func TestACPAndDeepSeekDSHRunner(t *testing.T) {
	binDir := t.TempDir()
	fakeDSH := filepath.Join(binDir, "dsh")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"dsh-sess-1","configOptions":[{"id":"model","category":"model","currentValue":"deepseek-chat","options":[{"value":"deepseek-chat","name":"DeepSeek Chat"},{"value":"deepseek-reasoner","name":"DeepSeek R1"}]},{"id":"thought_level","category":"thought_level","currentValue":"medium","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]}}\n' "$id"
      ;;
    *'"method":"session/load"'*)
      printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32001,"message":"session not found"}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-sess-1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"step1"}}}}\n'
      printf '{"jsonrpc":"2.0","id":"perm-1","method":"session/request_permission","params":{"sessionId":"dsh-sess-1","options":[{"optionId":"allow-1","kind":"allow_once"},{"optionId":"deny-1","kind":"reject_once"}]}}\n'
      read -r permReply
      case "$permReply" in
        *'"optionId":"allow-1"'*)
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"t1","title":"bash","rawInput":{"cmd":"pwd"}}}}\n'
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","content":[{"type":"text","text":"/work"}]}}}\n'
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"hello dsh"}}}}\n'
          printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"dsh-sess-1","update":{"sessionUpdate":"usage_update","inputTokens":70,"outputTokens":12}}}\n'
          printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn"}}\n' "$id"
          ;;
        *)
          printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"permission not approved"}}\n' "$id"
          ;;
      esac
      ;;
  esac
done
`
	if err := os.WriteFile(fakeDSH, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Live ACP model probing.
	probed, ok := probeACPModels(ctx, fakeDSH, []string{"--profile", "acp"})
	if !ok || probed.DefaultModel != "deepseek-chat" || len(probed.Options) != 2 || len(probed.DefaultEffortLevels) != 2 {
		t.Fatalf("unexpected ACP probe result: ok=%v res=%+v", ok, probed)
	}

	// 2. Full DeepSeekRunner (DSH ACP) turn including permission auto-approve.
	runner := &DeepSeekRunner{Binary: fakeDSH}
	handle, err := runner.Run(ctx, RunRequest{Prompt: "hello", Model: "deepseek-reasoner", ReasoningEffort: "high"})
	if err != nil {
		t.Fatalf("dsh run failed: %v", err)
	}
	var sid, think, text, tool, out string
	var inTok, outTok int
	for ev := range handle.Events() {
		switch ev.Kind {
		case EventSessionInit:
			sid = ev.SessionID
		case EventThinkingDelta:
			think += ev.Text
		case EventTextDelta:
			text += ev.Text
		case EventToolUse:
			tool = ev.ToolName
		case EventToolResult:
			out = ev.ToolOutput
		case EventUsage:
			inTok, outTok = ev.InputTokens, ev.OutputTokens
		case EventError:
			t.Fatalf("unexpected dsh error: %s", ev.Err)
		}
	}
	if sid != "dsh-sess-1" || think != "step1" || text != "hello dsh" || tool != "bash" || out != "/work" || inTok != 70 || outTok != 12 {
		t.Fatalf("unexpected dsh events: sid=%q think=%q text=%q tool=%q out=%q usage=%d/%d", sid, think, text, tool, out, inTok, outTok)
	}

	// 3. Stale session resume must return ErrSessionExpired so engine retries with full history.
	if _, err := runner.Run(ctx, RunRequest{SessionID: "stale-id", Prompt: "hello"}); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired on failed ACP session/load, got %v", err)
	}

	// 4. Verify npx cache discovery for @deepseek-ai/dsh (and path-traversal rejection).
	cacheRoot := t.TempDir()
	pkgDir := filepath.Join(cacheRoot, "_npx", "hash1", "node_modules", "@deepseek-ai", "dsh")
	if err := os.MkdirAll(filepath.Join(pkgDir, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(pkgDir, "lib", "bin.js")
	if err := os.WriteFile(entry, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"@deepseek-ai/dsh","bin":{"dsh":"lib/bin.js"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findCachedDSHEntry([]string{cacheRoot}); got != entry {
		t.Fatalf("findCachedDSHEntry = %q, want %q", got, entry)
	}
}

func TestLiveLocalHarnessesAndRunners(t *testing.T) {
	if os.Getenv("CLOWDER_LIVE_SMOKE") != "1" {
		t.Skip("set CLOWDER_LIVE_SMOKE=1 to run against locally installed CLIs")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	harnesses := DetectLocalHarnesses(ctx)
	byID := map[string]DetectedHarness{}
	for _, h := range harnesses {
		byID[h.ID] = h
		t.Logf("harness %-12s installed=%-5v version=%-10s source=%-8s models=%d default=%q efforts=%v steer=%v",
			h.ID, h.Installed, h.Version, h.ModelsSource, len(h.ModelOptions), h.DefaultModel, h.DefaultEffortLevels, h.SupportsSteer)
	}

	if h := byID["pi"]; h.Installed {
		if h.ModelsSource != "live" || len(h.ModelOptions) == 0 {
			t.Fatalf("expected live models for installed pi, got %+v", h)
		}
		pctx, pcancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer pcancel()
		handle, err := (&PiRunner{SessionDir: t.TempDir()}).Run(pctx, RunRequest{
			Cwd:    t.TempDir(),
			Prompt: "Reply with exactly the single word OK.",
		})
		if err != nil {
			t.Fatalf("live pi run failed: %v", err)
		}
		var sid, text string
		for ev := range handle.Events() {
			if ev.Kind == EventSessionInit {
				sid = ev.SessionID
			}
			if ev.Kind == EventTextDelta {
				text += ev.Text
			}
			if ev.Kind == EventError {
				t.Fatalf("live pi error: %s", ev.Err)
			}
		}
		t.Logf("live pi result: session=%q text=%q", sid, strings.TrimSpace(text))
		if strings.TrimSpace(text) == "" {
			t.Fatalf("live pi returned empty text")
		}
	}

	if h := byID["antigravity"]; h.Installed {
		if h.ModelsSource != "live" || len(h.ModelOptions) == 0 {
			t.Fatalf("expected live models for installed antigravity, got %+v", h)
		}
		actx, acancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer acancel()
		handle, err := (&AntigravityRunner{}).Run(actx, RunRequest{
			Cwd:    t.TempDir(),
			Model:  "gemini-4-hydrogen-low",
			Prompt: "Reply with exactly the single word OK.",
		})
		if err != nil {
			t.Fatalf("live agy run failed: %v", err)
		}
		var sid, text string
		for ev := range handle.Events() {
			if ev.Kind == EventSessionInit {
				sid = ev.SessionID
			}
			if ev.Kind == EventTextDelta {
				text += ev.Text
			}
			if ev.Kind == EventError {
				t.Fatalf("live agy error: %s", ev.Err)
			}
		}
		t.Logf("live agy result: session=%q text=%q", sid, strings.TrimSpace(text))
		if strings.TrimSpace(text) == "" {
			t.Fatalf("live agy returned empty text")
		}
	}
}

func TestFormatJSONRPCErrorPreservesDataDetail(t *testing.T) {
	got := formatJSONRPCError(-32603, "Internal error", json.RawMessage(`"NOT_FOUND (code 404): Requested entity was not found."`))
	if !strings.Contains(got, "Internal error") || !strings.Contains(got, "Requested entity was not found") {
		t.Fatalf("expected data detail preserved, got %q", got)
	}

	gotObj := formatJSONRPCError(-32000, "Server error", json.RawMessage(`{"message":"transport error (NotFound, HTTP 404): Requested entity was not found."}`))
	if !strings.Contains(gotObj, "Requested entity was not found") {
		t.Fatalf("expected object data.message preserved, got %q", gotObj)
	}

	gotDedup := formatJSONRPCError(-32603, "already detailed", json.RawMessage(`"already detailed"`))
	if gotDedup != "already detailed" {
		t.Fatalf("expected no duplication, got %q", gotDedup)
	}
}

func TestGeminiParserResultAndTopLevelErrors(t *testing.T) {
	var got []Event
	emit := func(ev Event) { got = append(got, ev) }

	parseGeminiLine([]byte(`{"type":"error","message":"NOT_FOUND (code 404): Requested entity was not found."}`), emit)
	parseGeminiLine([]byte(`{"type":"result","status":"error","error":{"message":"503 Service Unavailable"}}`), emit)

	if len(got) != 2 || got[0].Kind != EventError || !strings.Contains(got[0].Err, "Requested entity was not found") {
		t.Fatalf("unexpected first gemini error event: %+v", got)
	}
	if got[1].Kind != EventError || !strings.Contains(got[1].Err, "503 Service Unavailable") {
		t.Fatalf("unexpected second gemini error event: %+v", got)
	}
}

func TestGrokRunnerAndProbe(t *testing.T) {
	// 1. Verify CLI argument construction and flag ordering (-p last so stdin is always used).
	args := buildGrokArgs(RunRequest{
		Cwd:             "/tmp/repo",
		Model:           "grok-4.6",
		ReasoningEffort: "xhigh",
		SessionID:       "sess-prev",
		AdditionalDirs:  []string{"/tmp/ref1", "/tmp/ref2"},
		SystemPrompt:    "Stay concise.",
	}, false)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--output-format streaming-messages-json",
		"--include-partial-messages",
		"--always-approve",
		"--cwd /tmp/repo",
		"--model grok-4.6",
		"--reasoning-effort xhigh",
		"--resume sess-prev",
		"--add-dir /tmp/ref1",
		"--add-dir /tmp/ref2",
		"--rules Stay concise.",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("buildGrokArgs missing %q in %v", want, args)
		}
	}
	if args[len(args)-1] != "-p" {
		t.Fatalf("expected -p as final flag, got %v", args)
	}
	inlineArgs := buildGrokArgs(RunRequest{SystemPrompt: "huge"}, true)
	if strings.Contains(strings.Join(inlineArgs, " "), "--rules") {
		t.Fatalf("expected --rules omitted when inlineRules=true, got %v", inlineArgs)
	}

	// 2. Verify fallback `grok models` text parser.
	cliModels, ok := parseGrokModelsOutput("You are not authenticated.\n\nDefault model: grok-4.6\n\nAvailable models:\n  * grok-4.6 (default)\n  - grok-4.5\n")
	if !ok || cliModels.DefaultModel != "grok-4.6" || len(cliModels.Options) != 2 || !cliModels.Options[0].IsDefault || cliModels.Options[1].ID != "grok-4.5" {
		t.Fatalf("unexpected parseGrokModelsOutput result: ok=%v %+v", ok, cliModels)
	}

	// 3. End-to-end test against a fake grok binary supporting both ACP initialize probe and streaming-messages-json runs.
	dir := t.TempDir()
	fakeGrok := filepath.Join(dir, "fake-grok.sh")
	script := `#!/bin/sh
if [ "$1" = "agent" ]; then
  while IFS= read -r line; do
    case "$line" in
      *'"method":"initialize"'*)
        id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
        printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"_meta":{"modelState":{"currentModelId":"grok-4.6","availableModels":[{"modelId":"grok-4.6","name":"Grok 4.6","description":"Frontier model","_meta":{"supportsReasoningEffort":true,"reasoningEffort":"high","reasoningEfforts":[{"id":"xhigh","value":"xhigh","default":false},{"id":"high","value":"high","default":true},{"id":"medium","value":"medium","default":false},{"id":"low","value":"low","default":false}]}},{"modelId":"grok-4.5","name":"Grok 4.5","_meta":{"supportsReasoningEffort":true,"reasoningEffort":"high","reasoningEfforts":[{"id":"high","value":"high","default":true},{"id":"low","value":"low","default":false}]}}]}}}}\n' "$id"
        exit 0
        ;;
    esac
  done
  exit 0
fi

stdin_prompt=$(cat)
case "$stdin_prompt" in
  *TRIGGER_AUTH_ERR*)
    printf '%s\n' '{"type":"system","subtype":"init","session_id":"","model":"unknown"}'
    printf '%s\n' '{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["Not signed in. Run grok login."],"usage":{"input_tokens":0,"output_tokens":0}}'
    exit 1
    ;;
esac

printf '%s\n' '{"type":"system","subtype":"init","session_id":"grok-sess-1","model":"grok-4.6"}'
printf '%s\n' '{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_1","model":"grok-4.6"}}}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"checking repo"}}}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello "}}}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Grok"}}}'
printf '%s\n' '{"type":"assistant","message":{"id":"msg_1","model":"grok-4.6","content":[{"type":"thinking","thinking":"checking repo"},{"type":"text","text":"Hello Grok"},{"type":"tool_use","id":"call_1","name":"read_file","input":{"path":"go.mod"}}]}}'
printf '%s\n' '{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"module clowder","is_error":false}]}}'
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"duration_ms":420,"total_cost_usd":0.0042,"session_id":"grok-sess-1","usage":{"input_tokens":120,"output_tokens":35,"cache_read_input_tokens":80,"cache_creation_input_tokens":10,"reasoning_tokens":15}}'
`
	if err := os.WriteFile(fakeGrok, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Probe live models via ACP initialize.
	probed, ok := probeGrokModels(ctx, fakeGrok)
	if !ok || probed.DefaultModel != "grok-4.6" || probed.DefaultModelLabel != "Grok 4.6" || len(probed.Options) != 2 {
		t.Fatalf("unexpected probeGrokModels result: ok=%v %+v", ok, probed)
	}
	if probed.DefaultEffort != "high" || len(probed.Options[0].EffortLevels) != 4 || len(probed.Options[1].EffortLevels) != 2 {
		t.Fatalf("unexpected per-model reasoning efforts: %+v", probed.Options)
	}
	if strings.Join(probed.Options[0].EffortLevels, ",") != "low,medium,high,xhigh" {
		t.Fatalf("expected ascending effort levels, got %v", probed.Options[0].EffortLevels)
	}

	// Stream a full successful turn.
	runner := &GrokRunner{Binary: fakeGrok}
	handle, err := runner.Run(ctx, RunRequest{
		Cwd:             dir,
		Model:           "grok-4.6",
		ReasoningEffort: "high",
		SystemPrompt:    "You are Grok in Clowder.",
		Prompt:          "Say hi",
	})
	if err != nil {
		t.Fatalf("GrokRunner.Run failed: %v", err)
	}
	if err := handle.Steer(ctx, "hi"); !errors.Is(err, ErrSteerUnsupported) {
		t.Fatalf("expected ErrSteerUnsupported, got %v", err)
	}

	var sid, model, text, think, toolName, toolOut string
	var gotIn, gotOut, gotCacheRead, gotCacheWrite, gotReason int
	var gotCost float64
	for ev := range handle.Events() {
		switch ev.Kind {
		case EventSessionInit:
			sid = ev.SessionID
			model = ev.Model
		case EventTextDelta:
			text += ev.Text
		case EventThinkingDelta:
			think += ev.Text
		case EventToolUse:
			toolName = ev.ToolName
		case EventToolResult:
			toolOut = ev.ToolOutput
		case EventUsage:
			gotIn, gotOut = ev.InputTokens, ev.OutputTokens
			gotCacheRead, gotCacheWrite, gotReason = ev.CacheReadTokens, ev.CacheWriteTokens, ev.ReasoningTokens
			gotCost = ev.CostUSD
			if ev.Model != "" {
				model = ev.Model
			}
		case EventError:
			t.Fatalf("unexpected error event: %s", ev.Err)
		}
	}
	if sid != "grok-sess-1" || model != "grok-4.6" || text != "Hello Grok" || think != "checking repo" || toolName != "read_file" || toolOut != "module clowder" {
		t.Fatalf("unexpected streamed output: sid=%q model=%q text=%q think=%q tool=%q out=%q", sid, model, text, think, toolName, toolOut)
	}
	if gotIn != 120 || gotOut != 35 || gotCacheRead != 80 || gotCacheWrite != 10 || gotReason != 15 || gotCost != 0.0042 {
		t.Fatalf("unexpected usage: in=%d out=%d cr=%d cw=%d reason=%d cost=%v", gotIn, gotOut, gotCacheRead, gotCacheWrite, gotReason, gotCost)
	}

	// Verify error reporting ignores placeholder model="unknown" and emits result error cleanly.
	errHandle, err := runner.Run(ctx, RunRequest{Cwd: dir, Prompt: "TRIGGER_AUTH_ERR"})
	if err != nil {
		t.Fatalf("GrokRunner error run start failed: %v", err)
	}
	var errCount int
	var errMsg string
	for ev := range errHandle.Events() {
		if ev.Kind == EventSessionInit && ev.Model == "unknown" {
			t.Fatalf("placeholder model 'unknown' must not be emitted")
		}
		if ev.Kind == EventError {
			errCount++
			errMsg = ev.Err
		}
	}
	if errCount != 1 || !strings.Contains(errMsg, "Not signed in") {
		t.Fatalf("expected single auth error event, got count=%d msg=%q", errCount, errMsg)
	}
}


