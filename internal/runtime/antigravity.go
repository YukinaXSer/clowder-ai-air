package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
)

// AntigravityRunner invokes `agy --print --input-format stream-json --output-format stream-json`
// with a bidirectional stdin pipe so mid-turn Steer() messages are queued live.
type AntigravityRunner struct {
	Binary string // defaults to "agy"
}

type agyRunHandle struct {
	events <-chan Event

	mu           sync.Mutex
	stdin        io.WriteCloser
	closed       bool
	pendingTurns int
}

func (h *agyRunHandle) Events() <-chan Event { return h.events }

func marshalAgyUserFrame(text string, attachments []Attachment) ([]byte, error) {
	full := composePromptWithSystemAndImages(text, "", false, attachments)
	payload := map[string]any{
		"event": "user",
		"message": map[string]any{
			"role": "user",
			"content": []map[string]any{
				{"type": "text", "text": full},
			},
		},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func (h *agyRunHandle) Steer(ctx context.Context, text string, attachments ...Attachment) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	frame, err := marshalAgyUserFrame(text, attachments)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.stdin == nil {
		return ErrSteerClosed
	}
	if _, err := h.stdin.Write(frame); err != nil {
		return err
	}
	h.pendingTurns++
	return nil
}

func (h *agyRunHandle) onTurnResult() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pendingTurns > 0 {
		h.pendingTurns--
	}
	if h.pendingTurns == 0 && !h.closed {
		h.closed = true
		if h.stdin != nil {
			_ = h.stdin.Close()
		}
	}
}

func (h *agyRunHandle) closeStdin() {
	h.mu.Lock()
	if !h.closed {
		h.closed = true
		if h.stdin != nil {
			_ = h.stdin.Close()
		}
	}
	h.mu.Unlock()
}

func buildAntigravityArgs(req RunRequest) []string {
	// NOTE: `agy --print` takes a string value (not a bool flag); `--print=` must
	// carry an explicit empty value so `--input-format` / `--output-format` aren't
	// consumed as the prompt argument.
	args := []string{
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--print=",
		"--dangerously-skip-permissions",
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		args = append(args, "--model", model)
	}
	if effort := strings.TrimSpace(req.ReasoningEffort); effort != "" {
		args = append(args, "--effort", effort)
	}
	if req.SessionID != "" {
		args = append(args, "--resume", req.SessionID)
	}
	for _, dir := range req.AdditionalDirs {
		if d := strings.TrimSpace(dir); d != "" {
			args = append(args, "--add-dir", d)
		}
	}
	return args
}

func (r *AntigravityRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin := r.Binary
	if bin == "" {
		bin = "agy"
	}

	args := buildAntigravityArgs(req)
	fullPrompt := composePromptWithSystemAndImages(req.Prompt, req.SystemPrompt, req.SessionID == "", req.Attachments)

	env := sanitizeEnv(req.Cwd, nil, req.Env)
	proc, err := startManagedProcess(ctx, bin, args, req.Cwd, env, nil)
	if err != nil {
		return nil, err
	}

	initialFrame, err := marshalAgyUserFrame(fullPrompt, nil)
	if err != nil {
		_ = proc.stdin.Close()
		_ = proc.waitAndFinish()
		return nil, err
	}

	ch := make(chan Event, 64)
	handle := &agyRunHandle{
		events:       ch,
		stdin:        proc.stdin,
		pendingTurns: 1,
	}

	if _, err := proc.stdin.Write(initialFrame); err != nil {
		handle.closeStdin()
		_ = proc.waitAndFinish()
		return nil, fmt.Errorf("write agy initial prompt: %w", err)
	}

	parser := &agyStreamParser{
		emittedTools:   map[int]string{},
		completedTools: map[int]bool{},
	}

	go func() {
		defer close(ch)
		defer handle.closeStdin()

		emit := func(ev Event) {
			select {
			case ch <- ev:
			case <-ctx.Done():
			}
		}

		scanner := bufio.NewScanner(proc.stdout)
		scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
		var sawError bool
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			isResult := parser.HandleLine(line, func(ev Event) {
				if ev.Kind == EventError {
					sawError = true
				}
				emit(ev)
			})
			if isResult {
				handle.onTurnResult()
			}
		}

		waitErr := proc.waitAndFinish()
		if ctx.Err() != nil {
			emit(Event{Kind: EventError, Err: "已取消执行"})
			emit(Event{Kind: EventDone})
			return
		}
		if waitErr != nil && !sawError {
			msg := waitErr.Error()
			if tail := proc.stderrTail.String(); tail != "" {
				msg = fmt.Sprintf("%s: %s", msg, tail)
			}
			emit(Event{Kind: EventError, Err: msg})
		}
		emit(Event{Kind: EventDone})
	}()

	return handle, nil
}

type agyStreamParser struct {
	sessionEmitted bool
	streamedText   bool
	model          string
	emittedTools   map[int]string
	completedTools map[int]bool
}

// HandleLine parses one AGY stream-json NDJSON line (`init` | `step_update` | `result`)
// and falls back gracefully if an older build emits Claude-style `type` envelopes or plain text.
// Returns true when a terminal `result` event is observed.
func (p *agyStreamParser) HandleLine(line []byte, emit func(Event)) bool {
	if p.emittedTools == nil {
		p.emittedTools = map[int]string{}
	}
	if p.completedTools == nil {
		p.completedTools = map[int]bool{}
	}

	var probe struct {
		Event string `json:"event"`
		Type  string `json:"type"`
	}
	if err := json.Unmarshal(line, &probe); err != nil {
		emit(Event{Kind: EventTextDelta, Text: string(line) + "\n"})
		return false
	}

	if probe.Event == "" {
		if probe.Type != "" {
			parseClaudeLine(line, emit)
			return probe.Type == "result"
		}
		return false
	}

	switch probe.Event {
	case "init":
		var env struct {
			Init *struct {
				ConversationID string `json:"conversation_id"`
				Model          string `json:"model"`
			} `json:"init"`
		}
		if json.Unmarshal(line, &env) == nil && env.Init != nil {
			if m := strings.TrimSpace(env.Init.Model); m != "" {
				p.model = m
			}
			if env.Init.ConversationID != "" && !p.sessionEmitted {
				p.sessionEmitted = true
				emit(Event{Kind: EventSessionInit, SessionID: env.Init.ConversationID, Model: p.model})
			}
		}
		return false

	case "step_update":
		var env struct {
			Step *struct {
				ConversationID string `json:"conversation_id"`
				Model          string `json:"model"`
				StepIndex      int    `json:"step_index"`
				State          string `json:"state"`
				StepType       string `json:"step_type"`
				TextDelta      string `json:"text_delta"`
				ThoughtDelta   string `json:"thought_delta"`
				ThinkingDelta  string `json:"thinking_delta"`
				ToolName       string `json:"tool_name"`
				ToolInfo       *struct {
					Parameters json.RawMessage `json:"parameters"`
					Output     string          `json:"output"`
					Error      *struct {
						Message string `json:"message"`
					} `json:"error"`
				} `json:"tool_info"`
				Usage *struct {
					InputTokens      int `json:"input_tokens"`
					OutputTokens     int `json:"output_tokens"`
					CacheReadTokens  int `json:"cache_read_tokens"`
					CacheWriteTokens int `json:"cache_write_tokens"`
					ThinkingTokens   int `json:"thinking_tokens"`
				} `json:"usage"`
			} `json:"step_update"`
		}
		if err := json.Unmarshal(line, &env); err != nil || env.Step == nil {
			return false
		}
		st := env.Step
		if m := strings.TrimSpace(st.Model); m != "" {
			p.model = m
		}

		if st.ConversationID != "" && !p.sessionEmitted {
			p.sessionEmitted = true
			emit(Event{Kind: EventSessionInit, SessionID: st.ConversationID, Model: p.model})
		}

		if st.Usage != nil && (st.Usage.InputTokens > 0 || st.Usage.OutputTokens > 0 || st.Usage.CacheReadTokens > 0 || st.Usage.CacheWriteTokens > 0) {
			emit(Event{
				Kind:             EventUsage,
				Model:            p.model,
				InputTokens:      st.Usage.InputTokens,
				OutputTokens:     st.Usage.OutputTokens,
				CacheReadTokens:  st.Usage.CacheReadTokens,
				CacheWriteTokens: st.Usage.CacheWriteTokens,
				ReasoningTokens:  st.Usage.ThinkingTokens,
			})
		}

		if st.ThoughtDelta != "" {
			emit(Event{Kind: EventThinkingDelta, Text: st.ThoughtDelta})
		}
		if st.ThinkingDelta != "" {
			emit(Event{Kind: EventThinkingDelta, Text: st.ThinkingDelta})
		}

		stepType := strings.ToLower(strings.TrimSpace(st.StepType))
		if st.TextDelta != "" {
			if strings.Contains(stepType, "think") || strings.Contains(stepType, "thought") {
				emit(Event{Kind: EventThinkingDelta, Text: st.TextDelta})
			} else {
				p.streamedText = true
				emit(Event{Kind: EventTextDelta, Text: st.TextDelta})
			}
		}

		// Tool call lifecycle tracked by step_index.
		toolName := strings.TrimSpace(st.ToolName)
		if toolName != "" || stepType == "tool" {
			if toolName == "" {
				toolName = p.emittedTools[st.StepIndex]
			}
			if toolName != "" {
				toolID := fmt.Sprintf("agy-step-%d", st.StepIndex)
				if _, seen := p.emittedTools[st.StepIndex]; !seen {
					p.emittedTools[st.StepIndex] = toolName
					var inputStr string
					if st.ToolInfo != nil {
						inputStr = compactJSONOrEmpty(st.ToolInfo.Parameters)
					}
					emit(Event{
						Kind:      EventToolUse,
						ToolUseID: toolID,
						ToolName:  toolName,
						ToolInput: inputStr,
					})
				}
				if (st.State == "DONE" || st.State == "ERROR") && !p.completedTools[st.StepIndex] {
					p.completedTools[st.StepIndex] = true
					status := "ok"
					var output string
					if st.ToolInfo != nil {
						output = st.ToolInfo.Output
						if st.ToolInfo.Error != nil && strings.TrimSpace(st.ToolInfo.Error.Message) != "" {
							status = "error"
							output = st.ToolInfo.Error.Message
						}
					}
					if st.State == "ERROR" {
						status = "error"
					}
					emit(Event{
						Kind:       EventToolResult,
						ToolUseID:  toolID,
						ToolName:   toolName,
						ToolOutput: output,
						ToolStatus: status,
					})
				}
			}
		}
		return false

	case "result":
		var env struct {
			Result *struct {
				ConversationID  string  `json:"conversation_id"`
				Model           string  `json:"model"`
				Status          string  `json:"status"`
				Response        string  `json:"response"`
				Error           string  `json:"error"`
				DurationSeconds float64 `json:"duration_seconds"`
				DeniedActions   []struct {
					Action      string `json:"action"`
					DisplayName string `json:"display_name"`
				} `json:"denied_actions"`
				Usage *struct {
					InputTokens      int `json:"input_tokens"`
					OutputTokens     int `json:"output_tokens"`
					CacheReadTokens  int `json:"cache_read_tokens"`
					CacheWriteTokens int `json:"cache_write_tokens"`
					ThinkingTokens   int `json:"thinking_tokens"`
				} `json:"usage"`
			} `json:"result"`
		}
		if err := json.Unmarshal(line, &env); err != nil || env.Result == nil {
			return true
		}
		res := env.Result
		if m := strings.TrimSpace(res.Model); m != "" {
			p.model = m
		}
		if res.ConversationID != "" && !p.sessionEmitted {
			p.sessionEmitted = true
			emit(Event{Kind: EventSessionInit, SessionID: res.ConversationID, Model: p.model})
		}
		if !p.streamedText && strings.TrimSpace(res.Response) != "" {
			emit(Event{Kind: EventTextDelta, Text: res.Response})
		}
		if res.Usage != nil && (res.Usage.InputTokens > 0 || res.Usage.OutputTokens > 0 || res.Usage.CacheReadTokens > 0 || res.Usage.CacheWriteTokens > 0) {
			emit(Event{
				Kind:             EventUsage,
				Model:            p.model,
				InputTokens:      res.Usage.InputTokens,
				OutputTokens:     res.Usage.OutputTokens,
				CacheReadTokens:  res.Usage.CacheReadTokens,
				CacheWriteTokens: res.Usage.CacheWriteTokens,
				ReasoningTokens:  res.Usage.ThinkingTokens,
				DurationMS:       int64(res.DurationSeconds * 1000),
			})
		}
		if len(res.DeniedActions) > 0 {
			var names []string
			for _, d := range res.DeniedActions {
				if d.DisplayName != "" {
					names = append(names, d.DisplayName)
				} else if d.Action != "" {
					names = append(names, d.Action)
				}
			}
			emit(Event{Kind: EventError, Err: "Antigravity 权限被拒: " + strings.Join(names, ", ")})
		} else if strings.TrimSpace(res.Error) != "" {
			emit(Event{Kind: EventError, Err: strings.TrimSpace(res.Error)})
		} else if st := strings.ToUpper(strings.TrimSpace(res.Status)); st != "" && st != "SUCCESS" && st != "OK" {
			emit(Event{Kind: EventError, Err: "Antigravity 执行失败: " + res.Status})
		}
		// Reset streamedText for any subsequent steered turn on the same process.
		p.streamedText = false
		return true

	case "error":
		var env struct {
			Message string          `json:"message"`
			Error   json.RawMessage `json:"error"`
		}
		if json.Unmarshal(line, &env) == nil {
			msg := strings.TrimSpace(env.Message)
			if msg == "" && len(env.Error) > 0 && string(env.Error) != "null" {
				var s string
				if json.Unmarshal(env.Error, &s) == nil {
					msg = strings.TrimSpace(s)
				} else {
					var obj struct {
						Message string `json:"message"`
					}
					if json.Unmarshal(env.Error, &obj) == nil {
						msg = strings.TrimSpace(obj.Message)
					}
				}
			}
			if msg == "" {
				msg = "Antigravity 执行失败"
			}
			emit(Event{Kind: EventError, Err: msg})
		}
		return false
	}

	return false
}
