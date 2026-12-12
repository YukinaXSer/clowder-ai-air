package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// ClaudeRunner invokes `claude -p --output-format stream-json` with stdin prompt.
type ClaudeRunner struct {
	Binary string // defaults to "claude"
}

func (r *ClaudeRunner) Run(ctx context.Context, req RunRequest) (<-chan Event, error) {
	bin := r.Binary
	if bin == "" {
		bin = "claude"
	}

	args := []string{
		"-p",
		"--output-format", "stream-json",
		"--include-partial-messages",
		"--verbose",
		"--permission-mode", "bypassPermissions",
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if req.SessionID != "" {
		args = append(args, "--resume", req.SessionID)
	}

	var tmpPath string
	if strings.TrimSpace(req.SystemPrompt) != "" {
		f, err := os.CreateTemp("", "clowder-claude-sys-*.md")
		if err != nil {
			return nil, fmt.Errorf("create system prompt temp file: %w", err)
		}
		tmpPath = f.Name()
		if _, err := f.WriteString(req.SystemPrompt); err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
			return nil, err
		}
		_ = f.Close()
		args = append(args, "--system-prompt-file", tmpPath)
	}

	env := sanitizeEnv(req.Cwd, []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT"}, nil)
	parser := &claudeStreamParser{streamedMsgIDs: map[string]bool{}}

	return runStreamingCLI(ctx, bin, args, req.Cwd, env, req.Prompt, func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}, parser.HandleLine)
}

type claudeStreamParser struct {
	currentMsgID   string
	streamedMsgIDs map[string]bool
}

func (p *claudeStreamParser) HandleLine(line []byte, emit func(Event)) {
	var env struct {
		Type      string `json:"type"`
		Subtype   string `json:"subtype"`
		SessionID string `json:"session_id"`
		IsError   bool   `json:"is_error"`
		Result    string `json:"result"`
		Errors    []string `json:"errors"`
		TotalCost float64  `json:"total_cost_usd"`
		Usage     *struct {
			InputTokens              int `json:"input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			OutputTokens             int `json:"output_tokens"`
		} `json:"usage"`
		Event *struct {
			Type    string `json:"type"`
			Message *struct {
				ID string `json:"id"`
			} `json:"message"`
			Delta *struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Thinking string `json:"thinking"`
			} `json:"delta"`
		} `json:"event"`
		Message *struct {
			ID      string `json:"id"`
			Content []struct {
				Type  string          `json:"type"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Text  string          `json:"text"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
		} `json:"message"`
	}

	if err := json.Unmarshal(line, &env); err != nil {
		return
	}

	switch env.Type {
	case "system":
		if env.Subtype == "init" && env.SessionID != "" {
			emit(Event{Kind: EventSessionInit, SessionID: env.SessionID})
		}
	case "stream_event":
		if env.Event == nil {
			return
		}
		switch env.Event.Type {
		case "message_start":
			if env.Event.Message != nil {
				p.currentMsgID = env.Event.Message.ID
			}
		case "content_block_delta":
			if env.Event.Delta == nil {
				return
			}
			switch env.Event.Delta.Type {
			case "text_delta":
				if env.Event.Delta.Text != "" {
					if p.currentMsgID != "" {
						p.streamedMsgIDs[p.currentMsgID] = true
					}
					emit(Event{Kind: EventTextDelta, Text: env.Event.Delta.Text})
				}
			case "thinking_delta":
				if env.Event.Delta.Thinking != "" {
					emit(Event{Kind: EventThinkingDelta, Text: env.Event.Delta.Thinking})
				}
			}
		}
	case "assistant":
		if env.Message == nil {
			return
		}
		alreadyStreamed := env.Message.ID != "" && p.streamedMsgIDs[env.Message.ID]
		for _, blk := range env.Message.Content {
			switch blk.Type {
			case "tool_use":
				emit(Event{
					Kind:      EventToolUse,
					ToolUseID: blk.ID,
					ToolName:  blk.Name,
					ToolInput: string(blk.Input),
				})
			case "text":
				if !alreadyStreamed && blk.Text != "" {
					emit(Event{Kind: EventTextDelta, Text: blk.Text})
				}
			}
		}
	case "result":
		if env.Usage != nil {
			emit(Event{
				Kind:         EventUsage,
				InputTokens:  env.Usage.InputTokens + env.Usage.CacheReadInputTokens + env.Usage.CacheCreationInputTokens,
				OutputTokens: env.Usage.OutputTokens,
				CostUSD:      env.TotalCost,
			})
		}
		if env.IsError || (env.Subtype != "" && env.Subtype != "success") {
			msg := env.Result
			if msg == "" && len(env.Errors) > 0 {
				msg = strings.Join(env.Errors, "; ")
			}
			if msg == "" {
				msg = "claude execution failed"
			}
			emit(Event{Kind: EventError, Err: msg})
		}
	}
}
