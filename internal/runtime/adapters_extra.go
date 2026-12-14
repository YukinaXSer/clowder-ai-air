package runtime

import (
	"context"
	"encoding/json"
	"os"
	"strings"
)

// AntigravityRunner invokes the Antigravity CLI (`agy --print --output-format stream-json`).
type AntigravityRunner struct {
	Binary string // defaults to "agy"
}

func buildAntigravityArgs(req RunRequest) []string {
	args := []string{
		"--print",
		"--output-format", "stream-json",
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

	fullPrompt := req.Prompt
	if strings.TrimSpace(req.SystemPrompt) != "" && req.SessionID == "" {
		fullPrompt = "<system>\n" + req.SystemPrompt + "\n</system>\n\n" + req.Prompt
	}

	env := sanitizeEnv(req.Cwd, nil, req.Env)
	return runStreamingCLI(ctx, bin, args, req.Cwd, env, fullPrompt, nil, parseJSONOrPlainLine)
}

// DevinRunner invokes the Devin CLI (`devin --print --permission-mode dangerous --respect-workspace-trust false --prompt-file <tmp>`).
type DevinRunner struct {
	Binary string // defaults to "devin"
}

func buildDevinArgs(req RunRequest, promptFile string) []string {
	args := []string{
		"--print",
		"--permission-mode", "dangerous",
		"--respect-workspace-trust", "false",
		"--prompt-file", promptFile,
	}
	if model := strings.TrimSpace(req.Model); model != "" && model != "devin-default" {
		args = append(args, "--model", model)
	}
	if req.SessionID != "" {
		args = append(args, "--resume", req.SessionID)
	}
	return args
}

func (r *DevinRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin := r.Binary
	if bin == "" {
		bin = "devin"
	}

	fullPrompt := req.Prompt
	if strings.TrimSpace(req.SystemPrompt) != "" && req.SessionID == "" {
		fullPrompt = "<system>\n" + req.SystemPrompt + "\n</system>\n\n" + req.Prompt
	}

	tmp, err := os.CreateTemp("", "clowder-devin-prompt-*.txt")
	if err != nil {
		return nil, err
	}
	if _, err := tmp.WriteString(fullPrompt); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	_ = tmp.Close()
	cleanup := func() { _ = os.Remove(tmp.Name()) }

	args := buildDevinArgs(req, tmp.Name())

	env := sanitizeEnv(req.Cwd, nil, req.Env)
	return runStreamingCLI(ctx, bin, args, req.Cwd, env, "", cleanup, parsePlainTextLine)
}

// DeepSeekRunner invokes a local `deepseek` CLI with prompt on stdin.
type DeepSeekRunner struct {
	Binary string // defaults to "deepseek"
}

func (r *DeepSeekRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin := r.Binary
	if bin == "" {
		bin = "deepseek"
	}

	var args []string
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}

	fullPrompt := req.Prompt
	if strings.TrimSpace(req.SystemPrompt) != "" && req.SessionID == "" {
		fullPrompt = "<system>\n" + req.SystemPrompt + "\n</system>\n\n" + req.Prompt
	}

	env := sanitizeEnv(req.Cwd, nil, req.Env)
	return runStreamingCLI(ctx, bin, args, req.Cwd, env, fullPrompt, nil, parseJSONOrPlainLine)
}

func parsePlainTextLine(line []byte, emit func(Event)) {
	emit(Event{Kind: EventTextDelta, Text: string(line) + "\n"})
}

// parseJSONOrPlainLine accepts Claude-compatible stream-json events when emitted as JSON,
// and gracefully falls back to plain text lines otherwise.
func parseJSONOrPlainLine(line []byte, emit func(Event)) {
	var probe struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &probe) == nil && probe.Type != "" {
		parseClaudeLine(line, emit)
		return
	}
	emit(Event{Kind: EventTextDelta, Text: string(line) + "\n"})
}
