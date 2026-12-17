package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/procutil"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
)

const defaultHookTimeout = 15 * time.Second

// HookRequest is written as JSON to the plugin hook process's stdin.
// Any language (Node.js, Python, Go, Rust, Shell, etc.) can implement this protocol.
type HookRequest struct {
	Action    string `json:"action"`
	PluginID  string `json:"pluginId"`
	PluginDir string `json:"pluginDir"`
	OS        string `json:"os"`
	BinPath   string `json:"binPath,omitempty"`
	ConfigDir string `json:"configDir,omitempty"`
	Payload   any    `json:"payload,omitempty"`
}

// HookResponse is read as JSON from the plugin hook process's stdout.
type HookResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

func (h *HookSpec) resolveCommand(pluginDir string) []string {
	if h == nil {
		return nil
	}
	var cmd []string
	if len(h.CommandByOS) > 0 {
		if osCmd := h.CommandByOS[goruntime.GOOS]; len(osCmd) > 0 {
			cmd = osCmd
		} else if goruntime.GOOS != "windows" {
			if unixCmd := h.CommandByOS["unix"]; len(unixCmd) > 0 {
				cmd = unixCmd
			}
		}
	}
	if len(cmd) == 0 {
		cmd = h.Command
	}
	if len(cmd) == 0 {
		return nil
	}
	out := make([]string, len(cmd))
	copy(out, cmd)
	if pluginDir != "" && len(out) > 0 {
		first := strings.TrimSpace(out[0])
		if first != "" && !filepath.IsAbs(first) {
			cand := filepath.Join(pluginDir, filepath.FromSlash(first))
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				out[0] = cand
			} else if resolved, ok := runtime.ResolveCLIBinary(first); ok && resolved != "" {
				out[0] = resolved
			}
		}
	}
	return out
}

// invokeHook executes a language-agnostic plugin hook via stdin/stdout JSON.
func invokeHook(ctx context.Context, pluginDir, pluginID string, spec *HookSpec, req HookRequest) (json.RawMessage, error) {
	if spec == nil {
		return nil, errors.New("hook not configured")
	}
	cmdArgs := spec.resolveCommand(pluginDir)
	if len(cmdArgs) == 0 {
		return nil, errors.New("hook command is empty")
	}
	timeout := defaultHookTimeout
	if spec.TimeoutSeconds > 0 {
		timeout = time.Duration(spec.TimeoutSeconds) * time.Second
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req.PluginID = pluginID
	req.PluginDir = pluginDir
	req.OS = goruntime.GOOS
	inputBytes, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	inputBytes = append(inputBytes, '\n')

	cmd := procutil.CommandContext(tctx, cmdArgs[0], cmdArgs[1:]...)
	cmd.Dir = pluginDir
	cmd.Stdin = bytes.NewReader(inputBytes)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout.String())
		}
		if errMsg != "" {
			if len(errMsg) > 400 {
				errMsg = errMsg[:400]
			}
			return nil, fmt.Errorf("plugin hook %s(%s) failed: %v: %s", pluginID, req.Action, err, errMsg)
		}
		return nil, fmt.Errorf("plugin hook %s(%s) failed: %w", pluginID, req.Action, err)
	}

	rawOut := bytes.TrimSpace(stdout.Bytes())
	if len(rawOut) == 0 {
		return nil, fmt.Errorf("plugin hook %s(%s) returned empty output", pluginID, req.Action)
	}
	// Tolerate diagnostic lines before the final JSON object line.
	var resp HookResponse
	if err := json.Unmarshal(rawOut, &resp); err != nil {
		lines := bytes.Split(rawOut, []byte("\n"))
		parsed := false
		for i := len(lines) - 1; i >= 0; i-- {
			ln := bytes.TrimSpace(lines[i])
			if len(ln) == 0 || ln[0] != '{' {
				continue
			}
			if json.Unmarshal(ln, &resp) == nil {
				parsed = true
				break
			}
		}
		if !parsed {
			return nil, fmt.Errorf("plugin hook %s(%s) returned invalid JSON: %w", pluginID, req.Action, err)
		}
	}
	if !resp.OK {
		if strings.TrimSpace(resp.Error) != "" {
			return nil, errors.New(strings.TrimSpace(resp.Error))
		}
		return nil, fmt.Errorf("plugin hook %s(%s) returned ok=false", pluginID, req.Action)
	}
	return resp.Result, nil
}
