package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const modelProbeTimeout = 8 * time.Second

// ModelOption describes one selectable model returned by a CLI harness.
type ModelOption struct {
	ID            string   `json:"id"`
	Label         string   `json:"label,omitempty"`
	Group         string   `json:"group,omitempty"`
	Description   string   `json:"description,omitempty"`
	IsDefault     bool     `json:"isDefault,omitempty"`
	EffortLevels  []string `json:"effortLevels,omitempty"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
}

type probedModelsResult struct {
	Options             []ModelOption
	DefaultModel        string
	DefaultModelLabel   string
	DefaultEffortLevels []string
	DefaultEffort       string
}

var (
	ansiEscapeRe     = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	devinModelLineRe = regexp.MustCompile(`^\s{2,}(\S+)\s{2,}(.+?)(?:\s{2,}\[(.+)\])?\s*$`)
	devinFamilyRe    = regexp.MustCompile(`^(.+?)\s*\(([^()]+)\)\s*$`)
)

func probeHarnessModels(ctx context.Context, harnessID, binPath string) (probedModelsResult, bool) {
	switch harnessID {
	case "claude":
		return probeClaudeModels(ctx, binPath)
	case "codex":
		return probeCodexModels(ctx, binPath)
	case "antigravity":
		return probeAntigravityModels(ctx, binPath)
	case "devin":
		return probeDevinModels(ctx, binPath)
	default:
		return probedModelsResult{}, false
	}
}

func probeEnv() []string {
	env := append([]string{}, os.Environ()...)
	env = append(env, "CI=1", "NO_COLOR=1", "TERM=dumb")
	return env
}

// startProbeCmd launches a short-lived CLI probe in its own process group so
// cancelling/cleaning up never leaks orphaned child processes.
func startProbeCmd(ctx context.Context, binPath string, args ...string) (*exec.Cmd, func()) {
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = probeEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cleanup := func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
	}
	return cmd, cleanup
}

// probeClaudeModels sends the Claude stream-json `initialize` control request
// to obtain the live account/config-resolved model list and effort levels.
func probeClaudeModels(ctx context.Context, binPath string) (probedModelsResult, bool) {
	tctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()

	cmd, cleanup := startProbeCmd(
		tctx, binPath,
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return probedModelsResult{}, false
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return probedModelsResult{}, false
	}
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		return probedModelsResult{}, false
	}
	defer cleanup()

	req := `{"type":"control_request","request_id":"clowder-probe-init","request":{"subtype":"initialize"}}` + "\n"
	if _, err := stdin.Write([]byte(req)); err != nil {
		return probedModelsResult{}, false
	}

	lineCh := make(chan []byte, 16)
	go func() {
		defer close(lineCh)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			cp := append([]byte(nil), scanner.Bytes()...)
			select {
			case lineCh <- cp:
			case <-tctx.Done():
				return
			}
		}
	}()

	for {
		select {
		case <-tctx.Done():
			return probedModelsResult{}, false
		case line, ok := <-lineCh:
			if !ok {
				return probedModelsResult{}, false
			}
			res, parsed := parseClaudeInitResponse(line)
			if parsed {
				_ = stdin.Close()
				return res, true
			}
		}
	}
}

func parseClaudeInitResponse(line []byte) (probedModelsResult, bool) {
	var env struct {
		Type     string `json:"type"`
		Response struct {
			Subtype   string `json:"subtype"`
			RequestID string `json:"request_id"`
			Response  struct {
				Models []struct {
					Value                 string   `json:"value"`
					ResolvedModel         string   `json:"resolvedModel"`
					DisplayName           string   `json:"displayName"`
					Description           string   `json:"description"`
					SupportsEffort        bool     `json:"supportsEffort"`
					SupportedEffortLevels []string `json:"supportedEffortLevels"`
				} `json:"models"`
			} `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(line), &env); err != nil {
		return probedModelsResult{}, false
	}
	if env.Type != "control_response" || env.Response.Subtype != "success" {
		return probedModelsResult{}, false
	}
	rawModels := env.Response.Response.Models
	if len(rawModels) == 0 {
		return probedModelsResult{}, false
	}

	var res probedModelsResult
	seen := map[string]bool{}
	for _, m := range rawModels {
		id := strings.TrimSpace(m.Value)
		if id == "" {
			continue
		}
		var efforts []string
		if m.SupportsEffort && len(m.SupportedEffortLevels) > 0 {
			efforts = normalizeEffortLevels(m.SupportedEffortLevels)
		}
		if id == "default" {
			res.DefaultModel = strings.TrimSpace(m.ResolvedModel)
			if res.DefaultModel != "" {
				res.DefaultModelLabel = res.DefaultModel
			}
			if len(efforts) > 0 {
				res.DefaultEffortLevels = efforts
			}
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true

		label := strings.TrimSpace(m.DisplayName)
		if label == "" {
			label = id
		}
		desc := strings.TrimSpace(m.Description)
		resolved := strings.TrimSpace(m.ResolvedModel)
		if resolved != "" && resolved != id && resolved != label && !strings.Contains(desc, resolved) {
			if desc == "" {
				desc = resolved
			} else {
				desc = resolved + " · " + desc
			}
		}

		res.Options = append(res.Options, ModelOption{
			ID:           id,
			Label:        label,
			Description:  desc,
			EffortLevels: efforts,
		})
	}
	if len(res.DefaultEffortLevels) == 0 {
		for _, opt := range res.Options {
			if len(opt.EffortLevels) > 0 {
				res.DefaultEffortLevels = append([]string{}, opt.EffortLevels...)
				break
			}
		}
	}
	if len(res.Options) == 0 && res.DefaultModel == "" {
		return probedModelsResult{}, false
	}
	return res, true
}

// probeCodexModels invokes `codex app-server --stdio` and calls `model/list`
// to retrieve live models and per-model supported reasoning effort levels.
func probeCodexModels(ctx context.Context, binPath string) (probedModelsResult, bool) {
	tctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()

	cmd, cleanup := startProbeCmd(tctx, binPath, "app-server", "--stdio")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return probedModelsResult{}, false
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return probedModelsResult{}, false
	}
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		return probedModelsResult{}, false
	}
	defer cleanup()

	writeMsg := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = stdin.Write(append(b, '\n'))
		return err
	}

	lineCh := make(chan []byte, 32)
	go func() {
		defer close(lineCh)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
		for scanner.Scan() {
			cp := append([]byte(nil), scanner.Bytes()...)
			select {
			case lineCh <- cp:
			case <-tctx.Done():
				return
			}
		}
	}()

	waitResponse := func(wantID int64) (json.RawMessage, bool) {
		for {
			select {
			case <-tctx.Done():
				return nil, false
			case line, ok := <-lineCh:
				if !ok {
					return nil, false
				}
				var env struct {
					ID     json.RawMessage `json:"id"`
					Result json.RawMessage `json:"result"`
					Error  json.RawMessage `json:"error"`
				}
				if json.Unmarshal(bytes.TrimSpace(line), &env) != nil || len(env.ID) == 0 {
					continue
				}
				var id int64
				if json.Unmarshal(env.ID, &id) != nil || id != wantID {
					continue
				}
				if len(env.Error) > 0 && string(env.Error) != "null" {
					return nil, false
				}
				return env.Result, true
			}
		}
	}

	if err := writeMsg(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"clientInfo": map[string]any{"name": "clowder", "version": "2.0"},
		},
	}); err != nil {
		return probedModelsResult{}, false
	}
	if _, ok := waitResponse(1); !ok {
		return probedModelsResult{}, false
	}
	if err := writeMsg(map[string]any{
		"jsonrpc": "2.0",
		"method":  "initialized",
	}); err != nil {
		return probedModelsResult{}, false
	}

	var allRaw []codexModelPayload
	var cursor string
	for page := int64(0); page < 10; page++ {
		reqID := int64(2) + page
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if err := writeMsg(map[string]any{
			"jsonrpc": "2.0",
			"id":      reqID,
			"method":  "model/list",
			"params":  params,
		}); err != nil {
			break
		}
		rawResult, ok := waitResponse(reqID)
		if !ok {
			if page == 0 {
				return probedModelsResult{}, false
			}
			break
		}
		var resp struct {
			Data       []codexModelPayload `json:"data"`
			NextCursor string              `json:"nextCursor"`
		}
		if err := json.Unmarshal(rawResult, &resp); err != nil {
			if page == 0 {
				return probedModelsResult{}, false
			}
			break
		}
		allRaw = append(allRaw, resp.Data...)
		if resp.NextCursor == "" {
			break
		}
		cursor = resp.NextCursor
	}
	_ = stdin.Close()

	return parseCodexModelsPayload(allRaw)
}

type codexModelPayload struct {
	ID                        string `json:"id"`
	Model                     string `json:"model"`
	DisplayName               string `json:"displayName"`
	Description               string `json:"description"`
	Hidden                    bool   `json:"hidden"`
	IsDefault                 bool   `json:"isDefault"`
	DefaultReasoningEffort    string `json:"defaultReasoningEffort"`
	SupportedReasoningEfforts []struct {
		ReasoningEffort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}

func parseCodexModelsPayload(items []codexModelPayload) (probedModelsResult, bool) {
	if len(items) == 0 {
		return probedModelsResult{}, false
	}
	var res probedModelsResult
	seen := map[string]bool{}
	for _, m := range items {
		if m.Hidden {
			continue
		}
		id := strings.TrimSpace(m.Model)
		if id == "" {
			id = strings.TrimSpace(m.ID)
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true

		label := strings.TrimSpace(m.DisplayName)
		if label == "" {
			label = id
		}
		rawEfforts := make([]string, 0, len(m.SupportedReasoningEfforts))
		for _, e := range m.SupportedReasoningEfforts {
			rawEfforts = append(rawEfforts, e.ReasoningEffort)
		}
		efforts := normalizeEffortLevels(rawEfforts)
		defEff := strings.TrimSpace(m.DefaultReasoningEffort)

		opt := ModelOption{
			ID:            id,
			Label:         label,
			Description:   strings.TrimSpace(m.Description),
			IsDefault:     m.IsDefault,
			EffortLevels:  efforts,
			DefaultEffort: defEff,
		}
		res.Options = append(res.Options, opt)

		if m.IsDefault {
			res.DefaultModel = id
			res.DefaultModelLabel = label
			res.DefaultEffortLevels = append([]string{}, efforts...)
			res.DefaultEffort = defEff
		}
	}
	if len(res.Options) == 0 {
		return probedModelsResult{}, false
	}
	if len(res.DefaultEffortLevels) == 0 {
		for _, opt := range res.Options {
			if len(opt.EffortLevels) > 0 {
				res.DefaultEffortLevels = append([]string{}, opt.EffortLevels...)
				if res.DefaultEffort == "" {
					res.DefaultEffort = opt.DefaultEffort
				}
				break
			}
		}
	}
	return res, true
}

// probeAntigravityModels runs `agy models` and parses its stdout lines (`id\tlabel`).
func probeAntigravityModels(ctx context.Context, binPath string) (probedModelsResult, bool) {
	tctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(tctx, binPath, "models")
	cmd.Env = probeEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil && stdout.Len() == 0 {
		return probedModelsResult{}, false
	}
	return parseAntigravityModelsOutput(stdout.String())
}

func parseAntigravityModelsOutput(raw string) (probedModelsResult, bool) {
	cleaned := ansiEscapeRe.ReplaceAllString(raw, "")
	lines := strings.Split(cleaned, "\n")
	var opts []ModelOption
	seen := map[string]bool{}

	for _, line := range lines {
		// Handle carriage-return spinner fragments if any landed on stdout.
		if idx := strings.LastIndex(line, "\r"); idx >= 0 {
			line = line[idx+1:]
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(strings.ToLower(line), "fetching") {
			continue
		}
		var id, label string
		if parts := strings.SplitN(line, "\t", 2); len(parts) == 2 {
			id = strings.TrimSpace(parts[0])
			label = strings.TrimSpace(parts[1])
		} else if fields := regexp.MustCompile(`\s{2,}`).Split(line, 2); len(fields) == 2 {
			id = strings.TrimSpace(fields[0])
			label = strings.TrimSpace(fields[1])
		} else {
			continue
		}
		if id == "" || strings.ContainsAny(id, " \t") || seen[id] {
			continue
		}
		// Reject version banner lines from synthetic test binaries like "1.2.3".
		if !strings.ContainsAny(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			continue
		}
		seen[id] = true
		if label == "" {
			label = id
		}
		opts = append(opts, ModelOption{
			ID:           id,
			Label:        label,
			EffortLevels: []string{"none", "low", "medium", "high", "xhigh", "max"},
		})
	}
	if len(opts) == 0 {
		return probedModelsResult{}, false
	}
	return probedModelsResult{
		Options:             opts,
		DefaultEffortLevels: []string{"none", "low", "medium", "high", "xhigh", "max"},
	}, true
}

// probeDevinModels runs `devin models` and parses family headers and model variants.
func probeDevinModels(ctx context.Context, binPath string) (probedModelsResult, bool) {
	tctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(tctx, binPath, "models")
	cmd.Env = probeEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil && stdout.Len() == 0 {
		return probedModelsResult{}, false
	}
	return parseDevinModelsOutput(stdout.String())
}

func parseDevinModelsOutput(raw string) (probedModelsResult, bool) {
	cleaned := ansiEscapeRe.ReplaceAllString(raw, "")
	lines := strings.Split(cleaned, "\n")
	var opts []ModelOption
	seen := map[string]bool{}
	currentGroup := ""

	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "Available models") {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			if m := devinFamilyRe.FindStringSubmatch(trimmed); len(m) == 3 {
				currentGroup = strings.TrimSpace(m[1])
			} else {
				currentGroup = trimmed
			}
			continue
		}
		if strings.HasPrefix(trimmed, "aliases:") {
			continue
		}
		m := devinModelLineRe.FindStringSubmatch(line)
		if len(m) < 3 {
			continue
		}
		id := strings.TrimSpace(m[1])
		label := strings.TrimSpace(m[2])
		desc := ""
		if len(m) >= 4 {
			desc = strings.TrimSpace(m[3])
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if label == "" {
			label = id
		}
		opts = append(opts, ModelOption{
			ID:          id,
			Label:       label,
			Group:       currentGroup,
			Description: desc,
		})
	}
	if len(opts) == 0 {
		return probedModelsResult{}, false
	}
	return probedModelsResult{Options: opts}, true
}

func normalizeEffortLevels(levels []string) []string {
	out := make([]string, 0, len(levels))
	seen := map[string]bool{}
	for _, lv := range levels {
		s := strings.TrimSpace(lv)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func fallbackModelOptions(ids []string, efforts []string) []ModelOption {
	out := make([]ModelOption, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		out = append(out, ModelOption{
			ID:           id,
			Label:        id,
			EffortLevels: append([]string{}, efforts...),
		})
	}
	return out
}

func modelIDsFromOptions(opts []ModelOption) []string {
	out := make([]string, 0, len(opts))
	for _, opt := range opts {
		if opt.ID != "" {
			out = append(out, opt.ID)
		}
	}
	return out
}
