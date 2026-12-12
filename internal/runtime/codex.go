package runtime

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// CodexRunner invokes `codex exec [resume <id>] --json` with prompt on stdin.
type CodexRunner struct {
	Binary string // defaults to "codex"
}

func (r *CodexRunner) Run(ctx context.Context, req RunRequest) (<-chan Event, error) {
	bin := r.Binary
	if bin == "" {
		bin = "codex"
	}

	var args []string
	if req.SessionID != "" {
		args = []string{"exec", "resume", req.SessionID, "--json"}
	} else {
		args = []string{"exec", "--json", "--sandbox", "danger-full-access"}
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	args = append(args, "--config", `approval_policy="on-request"`)
	if req.SessionID != "" {
		args = append(args, "--config", `sandbox_mode="danger-full-access"`)
	}
	if strings.TrimSpace(req.SystemPrompt) != "" {
		args = append(args, "--config", "developer_instructions="+strconv.Quote(req.SystemPrompt))
	}
	args = append(args, "--", "-")

	env := sanitizeEnv(req.Cwd, nil, nil)
	parser := &codexStreamParser{}

	return runStreamingCLI(ctx, bin, args, req.Cwd, env, req.Prompt, nil, parser.HandleLine)
}

type codexStreamParser struct {
	emittedAgentMsg bool
}

func (p *codexStreamParser) HandleLine(line []byte, emit func(Event)) {
	var env struct {
		Type     string `json:"type"`
		ThreadID string `json:"thread_id"`
		Message  string `json:"message"`
		Usage    *struct {
			InputTokens       int `json:"input_tokens"`
			CachedInputTokens int `json:"cached_input_tokens"`
			OutputTokens      int `json:"output_tokens"`
		} `json:"usage"`
		Item *struct {
			ID               string `json:"id"`
			Type             string `json:"type"`
			Text             string `json:"text"`
			Command          string `json:"command"`
			AggregatedOutput string `json:"aggregated_output"`
			ExitCode         *int   `json:"exit_code"`
			Changes          []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			} `json:"changes"`
		} `json:"item"`
	}

	if err := json.Unmarshal(line, &env); err != nil {
		return
	}

	switch env.Type {
	case "thread.started":
		if env.ThreadID != "" {
			emit(Event{Kind: EventSessionInit, SessionID: env.ThreadID})
		}
	case "item.started":
		if env.Item != nil && env.Item.Type == "command_execution" {
			emit(Event{
				Kind:      EventToolUse,
				ToolUseID: env.Item.ID,
				ToolName:  "shell",
				ToolInput: env.Item.Command,
			})
		}
	case "item.completed":
		if env.Item == nil {
			return
		}
		switch env.Item.Type {
		case "command_execution":
			status := "ok"
			if env.Item.ExitCode != nil && *env.Item.ExitCode != 0 {
				status = "error"
			}
			emit(Event{
				Kind:       EventToolResult,
				ToolUseID:  env.Item.ID,
				ToolName:   "shell",
				ToolOutput: env.Item.AggregatedOutput,
				ToolStatus: status,
			})
		case "file_change":
			paths := make([]string, 0, len(env.Item.Changes))
			for _, ch := range env.Item.Changes {
				paths = append(paths, ch.Kind+" "+ch.Path)
			}
			emit(Event{
				Kind:      EventToolUse,
				ToolUseID: env.Item.ID,
				ToolName:  "file_change",
				ToolInput: strings.Join(paths, ", "),
			})
		case "agent_message":
			if env.Item.Text != "" {
				txt := env.Item.Text
				if p.emittedAgentMsg {
					txt = "\n\n" + txt
				}
				p.emittedAgentMsg = true
				emit(Event{Kind: EventTextDelta, Text: txt})
			}
		case "reasoning":
			if env.Item.Text != "" {
				emit(Event{Kind: EventThinkingDelta, Text: env.Item.Text})
			}
		}
	case "turn.completed":
		if env.Usage != nil {
			emit(Event{
				Kind:         EventUsage,
				InputTokens:  env.Usage.InputTokens + env.Usage.CachedInputTokens,
				OutputTokens: env.Usage.OutputTokens,
			})
		}
	case "error":
		if strings.HasPrefix(env.Message, "Reconnecting...") {
			return
		}
		msg := env.Message
		if msg == "" {
			msg = "codex execution failed"
		}
		emit(Event{Kind: EventError, Err: msg})
	}
}
