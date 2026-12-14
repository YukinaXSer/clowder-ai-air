package runtime

import (
	"context"
	"os"
	"strings"
)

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

	fullPrompt := composePromptWithSystemAndImages(req.Prompt, req.SystemPrompt, req.SessionID == "", req.Attachments)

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

func parsePlainTextLine(line []byte, emit func(Event)) {
	emit(Event{Kind: EventTextDelta, Text: string(line) + "\n"})
}
