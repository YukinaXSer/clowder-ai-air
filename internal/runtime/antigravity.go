package runtime

import (
	"context"
	"strings"
)

var antigravityParentEnvStrip = []string{
	"ANTIGRAVITY_AGENT",
	"ANTIGRAVITY_TRAJECTORY_ID",
	"ANTIGRAVITY_CONVERSATION_ID",
	"ANTIGRAVITY_ROOT_CONVERSATION_ID",
	"ANTIGRAVITY_AGENTAPI_EXE",
	"ANTIGRAVITY_CSRF_TOKEN",
	"ANTIGRAVITY_LS_ADDRESS",
	"ANTIGRAVITY_LS_VERSION",
	"ANTIGRAVITY_PROJECT_ID",
	"ANTIGRAVITY_SOURCE_METADATA",
	"JETSKI_APP_DATA_DIR",
}

// AntigravityRunner invokes `agy acp` over JSON-RPC stdio via ACPRunner,
// passing system instructions via `_meta.antigravity.systemPrompt.append`,
// resuming sessions via `session/load`, and cancelling cleanly via `session/cancel`.
type AntigravityRunner struct {
	Binary string // defaults to "agy"
}

func buildAntigravityArgs(req RunRequest) []string {
	args := []string{
		"acp",
		"--dangerously-skip-permissions",
	}
	for _, dir := range req.AdditionalDirs {
		if d := strings.TrimSpace(dir); d != "" {
			args = append(args, "--add-dir", d)
		}
	}
	return args
}

func (r *AntigravityRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin := strings.TrimSpace(r.Binary)
	if bin == "" {
		bin = "agy"
	}
	acp := &ACPRunner{
		Binary:    bin,
		BuildArgs: buildAntigravityArgs,
		EnvStrip:  antigravityParentEnvStrip,
	}
	return acp.Run(ctx, req)
}
