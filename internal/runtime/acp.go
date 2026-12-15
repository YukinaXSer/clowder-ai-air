package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ACPRunner is an internal shared Runner for named CLIs that speak the Agent
// Client Protocol (JSON-RPC 2.0 over stdio), such as DeepSeek DSH (`dsh --profile acp`)
// and Devin (`devin acp`).
type ACPRunner struct {
	Binary        string
	Args          []string
	ResolveLaunch func() (binary string, args []string, err error)
	EnvStrip      []string
	// Mode optionally selects an ACP session mode (e.g. "bypass") when advertised.
	Mode string
}

type acpConfigOption struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	CurrentValue string `json:"currentValue"`
	Options      []struct {
		Value       string `json:"value"`
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"options"`
}

type acpSessionMeta struct {
	SessionID     string            `json:"sessionId"`
	ConfigOptions []acpConfigOption `json:"configOptions"`
	Modes         *struct {
		CurrentModeID  string `json:"currentModeId"`
		AvailableModes []struct {
			ID string `json:"id"`
		} `json:"availableModes"`
	} `json:"modes"`
	Models *struct {
		CurrentModelID  string `json:"currentModelId"`
		AvailableModels []struct {
			ModelID     string `json:"modelId"`
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"availableModels"`
	} `json:"models"`
}

type acpRunHandle struct {
	ctx           context.Context
	events        <-chan Event
	conn          *jsonrpcConn
	sessionID     string
	resolvedModel string
	emit          func(Event)

	mu       sync.Mutex
	closed   bool
	inFlight int
	firstErr error
	allDone  chan struct{}
}

func (h *acpRunHandle) Events() <-chan Event { return h.events }

func (h *acpRunHandle) Steer(ctx context.Context, text string, attachments ...Attachment) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	promptText := composePromptWithSystemAndImages(text, "", false, attachments)

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return ErrSteerClosed
	}
	ch, cleanup, err := h.conn.StartCall("session/prompt", map[string]any{
		"sessionId": h.sessionID,
		"prompt": []map[string]any{
			{"type": "text", "text": promptText},
		},
	})
	if err != nil {
		h.mu.Unlock()
		return err
	}
	h.inFlight++
	h.mu.Unlock()

	go h.awaitPrompt(ch, cleanup)
	return nil
}

func (h *acpRunHandle) startInitialPrompt(fullPrompt string) {
	h.mu.Lock()
	ch, cleanup, err := h.conn.StartCall("session/prompt", map[string]any{
		"sessionId": h.sessionID,
		"prompt": []map[string]any{
			{"type": "text", "text": fullPrompt},
		},
	})
	if err != nil {
		h.firstErr = err
		h.closed = true
		close(h.allDone)
		h.mu.Unlock()
		return
	}
	h.inFlight++
	h.mu.Unlock()
	go h.awaitPrompt(ch, cleanup)
}

func (h *acpRunHandle) awaitPrompt(ch <-chan rpcResponse, cleanup func()) {
	var res rpcResponse
	var callErr error
	select {
	case res = <-ch:
		if res.Err != "" {
			callErr = fmt.Errorf("%s", res.Err)
		}
	case <-h.ctx.Done():
		cleanup()
		callErr = h.ctx.Err()
	}

	if callErr == nil && len(res.Result) > 0 {
		emitACPPromptResultUsage(res.Result, h.resolvedModel, h.emit)
	}

	h.mu.Lock()
	if callErr != nil && h.firstErr == nil {
		h.firstErr = callErr
	}
	h.inFlight--
	if h.inFlight == 0 && !h.closed {
		h.closed = true
		close(h.allDone)
	}
	h.mu.Unlock()
}

func (r *ACPRunner) resolveCmd() (string, []string, error) {
	if r.ResolveLaunch != nil {
		return r.ResolveLaunch()
	}
	if strings.TrimSpace(r.Binary) == "" {
		return "", nil, fmt.Errorf("acp runner missing binary")
	}
	return r.Binary, append([]string{}, r.Args...), nil
}

func (r *ACPRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin, args, err := r.resolveCmd()
	if err != nil {
		return nil, err
	}

	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	strip := make([]string, 0, len(r.EnvStrip)+len(req.StripEnv))
	strip = append(strip, r.EnvStrip...)
	strip = append(strip, req.StripEnv...)
	env := sanitizeEnv(cwd, strip, req.Env)

	eventsCh := make(chan Event, 64)
	var (
		activeSessionID string
		sessionMu       sync.RWMutex
		readyForUpdates atomic.Bool
		sawError        atomic.Bool
		sawPromptDone   atomic.Bool
		connRef         atomic.Pointer[jsonrpcConn]
	)

	emit := func(ev Event) {
		if ev.Kind == EventError {
			sawError.Store(true)
		}
		select {
		case eventsCh <- ev:
		case <-ctx.Done():
		}
	}

	parser := &acpEventParser{
		emittedTools: map[string]string{},
	}

	conn, err := startJSONRPCConn(ctx, bin, args, cwd, env, nil, jsonrpcHandlers{
		OnServerRequest: func(id json.RawMessage, method string, params json.RawMessage) {
			c := connRef.Load()
			if c == nil {
				return
			}
			if method == "session/request_permission" {
				_ = c.ReplyResult(id, buildACPPermissionAutoApprove(params))
				return
			}
			_ = c.ReplyError(id, -32601, fmt.Sprintf("unsupported client method: %s", method))
		},
		OnNotification: func(method string, params json.RawMessage) bool {
			if method == "session/request_permission" {
				// Some ACP servers send permission prompts as notifications without id.
				return false
			}
			if method != "session/update" {
				return false
			}
			if !readyForUpdates.Load() {
				// Ignore historical replay notifications emitted during session/load before prompt starts.
				return false
			}
			sessionMu.RLock()
			wantSID := activeSessionID
			sessionMu.RUnlock()
			parser.HandleUpdate(params, wantSID, emit)
			return false
		},
		OnExit: func(waitErr error) {
			// Prompt goroutine drives EventDone/close(eventsCh) after handshake succeeds.
		},
	})
	if err != nil {
		return nil, err
	}
	connRef.Store(conn)

	// 1. Handshake: initialize.
	initCtx, initCancel := context.WithTimeout(ctx, 15*time.Second)
	initRaw, err := conn.Call(initCtx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{
			"name":    "clowder",
			"version": "2.0",
		},
	})
	initCancel()
	if err != nil {
		conn.Close()
		conn.WaitReader()
		return nil, fmt.Errorf("acp initialize: %w", err)
	}

	var initResp struct {
		AgentCapabilities struct {
			LoadSession         bool `json:"loadSession"`
			SessionCapabilities struct {
				Resume any `json:"resume"`
			} `json:"sessionCapabilities"`
			Meta map[string]any `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	_ = json.Unmarshal(initRaw, &initResp)
	supportsMidTurn := acpSupportsMidTurnPrompts(initResp.AgentCapabilities.Meta)

	// 2. Open or resume ACP session.
	var meta acpSessionMeta
	sessCtx, sessCancel := context.WithTimeout(ctx, 15*time.Second)
	if req.SessionID != "" {
		method := "session/load"
		if !initResp.AgentCapabilities.LoadSession && initResp.AgentCapabilities.SessionCapabilities.Resume != nil {
			method = "session/resume"
		}
		raw, loadErr := conn.Call(sessCtx, method, map[string]any{
			"sessionId":  req.SessionID,
			"cwd":        cwd,
			"mcpServers": []any{},
		})
		sessCancel()
		if loadErr != nil {
			conn.Close()
			conn.WaitReader()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("%w: %v", ErrSessionExpired, loadErr)
		}
		_ = json.Unmarshal(raw, &meta)
		if meta.SessionID == "" {
			meta.SessionID = req.SessionID
		}
	} else {
		raw, newErr := conn.Call(sessCtx, "session/new", map[string]any{
			"cwd":        cwd,
			"mcpServers": []any{},
		})
		sessCancel()
		if newErr != nil {
			conn.Close()
			conn.WaitReader()
			return nil, fmt.Errorf("acp session/new: %w", newErr)
		}
		_ = json.Unmarshal(raw, &meta)
	}
	if strings.TrimSpace(meta.SessionID) == "" {
		conn.Close()
		conn.WaitReader()
		return nil, fmt.Errorf("acp session missing sessionId")
	}

	sessionMu.Lock()
	activeSessionID = meta.SessionID
	sessionMu.Unlock()

	// 3. Apply mode, model & reasoning effort when requested, and resolve effective session model.
	cfgCtx, cfgCancel := context.WithTimeout(ctx, 10*time.Second)
	applyACPSessionOptions(cfgCtx, conn, meta, r.Mode, req.Model, req.ReasoningEffort)
	cfgCancel()

	resolvedModel := strings.TrimSpace(req.Model)
	if resolvedModel == "" && meta.Models != nil {
		resolvedModel = strings.TrimSpace(meta.Models.CurrentModelID)
	}
	if resolvedModel == "" {
		if opt := findACPConfigOption(meta.ConfigOptions, "model"); opt != nil {
			resolvedModel = strings.TrimSpace(opt.CurrentValue)
		}
	}
	parser.defaultModel = resolvedModel

	// Emit session_init before streaming prompt output.
	emit(Event{Kind: EventSessionInit, SessionID: meta.SessionID, Model: resolvedModel})
	readyForUpdates.Store(true)

	fullPrompt := composePromptWithSystemAndImages(req.Prompt, req.SystemPrompt, req.SessionID == "", req.Attachments)

	// 4. Execute session/prompt in background; cancel cleanly on ctx.Done().
	// When the server advertises mid-turn prompts (e.g. Devin ACP), expose Steer().
	handle := &acpRunHandle{
		ctx:           ctx,
		events:        eventsCh,
		conn:          conn,
		sessionID:     meta.SessionID,
		resolvedModel: resolvedModel,
		emit:          emit,
		allDone:       make(chan struct{}),
	}
	handle.startInitialPrompt(fullPrompt)

	go func() {
		defer close(eventsCh)

		cancelDone := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				_ = conn.Notify("session/cancel", map[string]any{"sessionId": meta.SessionID})
				conn.Close()
			case <-cancelDone:
			}
		}()

		<-handle.allDone
		sawPromptDone.Store(true)
		close(cancelDone)
		conn.Close()
		conn.WaitReader()

		handle.mu.Lock()
		promptErr := handle.firstErr
		handle.mu.Unlock()

		if ctx.Err() != nil {
			emit(Event{Kind: EventError, Err: "已取消执行"})
			emit(Event{Kind: EventDone})
			return
		}
		if promptErr != nil && !sawError.Load() {
			msg := promptErr.Error()
			if tail := conn.StderrTail(); tail != "" && !strings.Contains(msg, tail) {
				msg = fmt.Sprintf("%s: %s", msg, tail)
			}
			emit(Event{Kind: EventError, Err: msg})
		}
		emit(Event{Kind: EventDone})
	}()

	if supportsMidTurn {
		return handle, nil
	}
	return staticRunHandle{events: eventsCh}, nil
}

func acpSupportsMidTurnPrompts(meta map[string]any) bool {
	if len(meta) == 0 {
		return false
	}
	for _, key := range []string{"cognition.ai/midTurnPrompts", "midTurnPrompts"} {
		if v, ok := meta[key].(bool); ok && v {
			return true
		}
	}
	return false
}

func emitACPPromptResultUsage(result json.RawMessage, fallbackModel string, emit func(Event)) {
	var resp struct {
		Model string `json:"model"`
		Usage *struct {
			InputTokens       int     `json:"inputTokens"`
			OutputTokens      int     `json:"outputTokens"`
			CachedReadTokens  int     `json:"cachedReadTokens"`
			CacheReadTokens   int     `json:"cacheReadTokens"`
			CachedInputTokens int     `json:"cachedInputTokens"`
			CachedWriteTokens int     `json:"cachedWriteTokens"`
			CacheWriteTokens  int     `json:"cacheWriteTokens"`
			ReasoningTokens   int     `json:"reasoningTokens"`
			ThoughtTokens     int     `json:"thoughtTokens"`
			CostUSD           float64 `json:"costUsd"`
			Cost              float64 `json:"cost"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(result, &resp); err != nil || resp.Usage == nil {
		return
	}
	u := resp.Usage
	cacheRead := u.CacheReadTokens
	if cacheRead == 0 {
		cacheRead = u.CachedReadTokens
	}
	if cacheRead == 0 {
		cacheRead = u.CachedInputTokens
	}
	cacheWrite := u.CacheWriteTokens
	if cacheWrite == 0 {
		cacheWrite = u.CachedWriteTokens
	}
	reasoning := u.ReasoningTokens
	if reasoning == 0 {
		reasoning = u.ThoughtTokens
	}
	cost := u.CostUSD
	if cost == 0 {
		cost = u.Cost
	}
	if u.InputTokens == 0 && u.OutputTokens == 0 && cacheRead == 0 && cacheWrite == 0 && reasoning == 0 && cost == 0 {
		return
	}
	model := strings.TrimSpace(resp.Model)
	if model == "" {
		model = fallbackModel
	}
	emit(Event{
		Kind:             EventUsage,
		Model:            model,
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: cacheWrite,
		ReasoningTokens:  reasoning,
		CostUSD:          cost,
	})
}

func applyACPSessionOptions(ctx context.Context, conn *jsonrpcConn, meta acpSessionMeta, mode, model, effort string) {
	mode = strings.TrimSpace(mode)
	model = strings.TrimSpace(model)
	effort = strings.TrimSpace(effort)

	if mode != "" {
		if opt := findACPConfigOption(meta.ConfigOptions, "mode"); opt != nil {
			if opt.CurrentValue != mode {
				_, _ = conn.Call(ctx, "session/set_config_option", map[string]any{
					"sessionId": meta.SessionID,
					"configId":  opt.ID,
					"value":     mode,
				})
			}
		} else if meta.Modes != nil && meta.Modes.CurrentModeID != mode {
			_, _ = conn.Call(ctx, "session/set_mode", map[string]any{
				"sessionId": meta.SessionID,
				"modeId":    mode,
			})
		}
	}

	if model != "" {
		if opt := findACPConfigOption(meta.ConfigOptions, "model"); opt != nil {
			if opt.CurrentValue != model {
				_, _ = conn.Call(ctx, "session/set_config_option", map[string]any{
					"sessionId": meta.SessionID,
					"configId":  opt.ID,
					"value":     model,
				})
			}
		} else {
			_, _ = conn.Call(ctx, "session/set_model", map[string]any{
				"sessionId": meta.SessionID,
				"modelId":   model,
			})
		}
	}

	if effort != "" {
		if opt := findACPConfigOption(meta.ConfigOptions, "thought_level", "reasoning_effort", "effort"); opt != nil {
			if opt.CurrentValue != effort {
				_, _ = conn.Call(ctx, "session/set_config_option", map[string]any{
					"sessionId": meta.SessionID,
					"configId":  opt.ID,
					"value":     effort,
				})
			}
		}
	}
}

func findACPConfigOption(opts []acpConfigOption, keys ...string) *acpConfigOption {
	for i := range opts {
		cat := strings.ToLower(strings.TrimSpace(opts[i].Category))
		id := strings.ToLower(strings.TrimSpace(opts[i].ID))
		for _, k := range keys {
			if cat == k || id == k {
				return &opts[i]
			}
		}
	}
	return nil
}

func buildACPPermissionAutoApprove(params json.RawMessage) map[string]any {
	var req struct {
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(params, &req)

	for _, wantKind := range []string{"allow_always", "allow_once"} {
		for _, opt := range req.Options {
			if opt.Kind == wantKind && opt.OptionID != "" {
				return map[string]any{
					"outcome": map[string]any{
						"outcome":  "selected",
						"optionId": opt.OptionID,
					},
				}
			}
		}
	}
	for _, opt := range req.Options {
		if opt.OptionID != "" && !strings.HasPrefix(strings.ToLower(opt.Kind), "reject") {
			return map[string]any{
				"outcome": map[string]any{
					"outcome":  "selected",
					"optionId": opt.OptionID,
				},
			}
		}
	}
	return map[string]any{
		"outcome": map[string]any{"outcome": "cancelled"},
	}
}

type acpEventParser struct {
	emittedTools map[string]string // toolCallId -> toolName
	defaultModel string
}

func (p *acpEventParser) HandleUpdate(params json.RawMessage, wantSessionID string, emit func(Event)) {
	var outer struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(params, &outer); err != nil {
		return
	}
	if wantSessionID != "" && outer.SessionID != "" && outer.SessionID != wantSessionID {
		return
	}

	payload := outer.Update
	if len(payload) == 0 || string(payload) == "null" {
		payload = params
	}

	var u struct {
		SessionUpdate     string          `json:"sessionUpdate"`
		ToolCallID        string          `json:"toolCallId"`
		Title             string          `json:"title"`
		Tool              string          `json:"tool"`
		Kind              string          `json:"kind"`
		Status            string          `json:"status"`
		Model             string          `json:"model"`
		RawInput          json.RawMessage `json:"rawInput"`
		RawOutput         json.RawMessage `json:"rawOutput"`
		Content           json.RawMessage `json:"content"`
		Used              int             `json:"used"`
		InputTokens       int             `json:"inputTokens"`
		OutputTokens      int             `json:"outputTokens"`
		CachedInputTokens int             `json:"cachedInputTokens"`
		CacheReadTokens   int             `json:"cacheReadTokens"`
		CacheWriteTokens  int             `json:"cacheWriteTokens"`
		ReasoningTokens   int             `json:"reasoningTokens"`
		CostUSD           float64         `json:"costUsd"`
		Cost              float64         `json:"cost"`
		Meta              map[string]any  `json:"_meta"`
	}
	if err := json.Unmarshal(payload, &u); err != nil || u.SessionUpdate == "" {
		return
	}

	switch u.SessionUpdate {
	case "agent_message_chunk":
		if text := extractACPText(u.Content); text != "" {
			emit(Event{Kind: EventTextDelta, Text: text})
		}
	case "agent_thought_chunk":
		if text := extractACPText(u.Content); text != "" {
			emit(Event{Kind: EventThinkingDelta, Text: text})
		}
	case "tool_call":
		name := strings.TrimSpace(u.Title)
		if name == "" {
			name = strings.TrimSpace(u.Tool)
		}
		if name == "" {
			name = strings.TrimSpace(u.Kind)
		}
		if name == "" {
			name = "tool"
		}
		if u.ToolCallID != "" {
			p.emittedTools[u.ToolCallID] = name
		}
		emit(Event{
			Kind:      EventToolUse,
			ToolUseID: u.ToolCallID,
			ToolName:  name,
			ToolInput: compactJSONOrEmpty(u.RawInput),
		})
	case "tool_call_update":
		name := strings.TrimSpace(u.Title)
		if name == "" && u.ToolCallID != "" {
			name = p.emittedTools[u.ToolCallID]
		}
		if u.ToolCallID != "" && p.emittedTools[u.ToolCallID] == "" {
			if name == "" {
				name = "tool"
			}
			p.emittedTools[u.ToolCallID] = name
			emit(Event{
				Kind:      EventToolUse,
				ToolUseID: u.ToolCallID,
				ToolName:  name,
				ToolInput: compactJSONOrEmpty(u.RawInput),
			})
		}
		st := strings.ToLower(strings.TrimSpace(u.Status))
		if st == "completed" || st == "failed" || st == "error" {
			toolStatus := "ok"
			if st == "failed" || st == "error" {
				toolStatus = "error"
			}
			out := extractACPText(u.Content)
			if out == "" {
				out = compactJSONOrEmpty(u.RawOutput)
			}
			emit(Event{
				Kind:       EventToolResult,
				ToolUseID:  u.ToolCallID,
				ToolName:   name,
				ToolOutput: out,
				ToolStatus: toolStatus,
			})
		}
	case "usage_update":
		// Skip subagent-scoped duplicate usage frames when parent context is reported separately.
		if u.Meta != nil {
			if _, isSub := u.Meta["cognition.ai/subagent_context"]; isSub {
				return
			}
		}
		inTok := u.InputTokens
		outTok := u.OutputTokens
		cacheRead := u.CacheReadTokens
		if cacheRead == 0 {
			cacheRead = u.CachedInputTokens
		}
		cacheWrite := u.CacheWriteTokens
		reasoning := u.ReasoningTokens
		if u.Meta != nil {
			if inTok == 0 {
				inTok = acpMetaInt(u.Meta, "cognition.ai/inputTokens", "inputTokens")
			}
			if outTok == 0 {
				outTok = acpMetaInt(u.Meta, "cognition.ai/outputTokens", "outputTokens")
			}
			if cacheRead == 0 {
				cacheRead = acpMetaInt(u.Meta, "cognition.ai/cacheReadTokens", "cognition.ai/cachedReadTokens", "cacheReadTokens")
			}
			if cacheWrite == 0 {
				cacheWrite = acpMetaInt(u.Meta, "cognition.ai/cacheWriteTokens", "cognition.ai/cachedWriteTokens", "cacheWriteTokens")
			}
			if reasoning == 0 {
				reasoning = acpMetaInt(u.Meta, "cognition.ai/reasoningTokens", "reasoningTokens")
			}
		}
		if inTok == 0 && u.Used > 0 {
			inTok = u.Used
		}
		cost := u.CostUSD
		if cost == 0 {
			cost = u.Cost
		}
		if inTok > 0 || outTok > 0 || cacheRead > 0 || cacheWrite > 0 || reasoning > 0 || cost > 0 {
			model := strings.TrimSpace(u.Model)
			if model == "" {
				model = p.defaultModel
			}
			emit(Event{
				Kind:             EventUsage,
				Model:            model,
				InputTokens:      inTok,
				OutputTokens:     outTok,
				CacheReadTokens:  cacheRead,
				CacheWriteTokens: cacheWrite,
				ReasoningTokens:  reasoning,
				CostUSD:          cost,
			})
		}
	}
}

func acpMetaInt(meta map[string]any, keys ...string) int {
	for _, k := range keys {
		if v, ok := meta[k]; ok {
			if f, ok := v.(float64); ok && f > 0 {
				return int(f)
			}
		}
	}
	return 0
}

func extractACPText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Text    string          `json:"text"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Text != "" {
			return obj.Text
		}
		if len(obj.Content) > 0 {
			return extractACPText(obj.Content)
		}
	}
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) == nil {
		var parts []string
		for _, item := range arr {
			if t := extractACPText(item); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func compactJSONOrEmpty(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s == "{}" {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str
	}
	return s
}

// probeACPModels connects to a stdio ACP agent, creates a disposable session,
// and parses advertised model / effort options from session/new metadata.
func probeACPModels(ctx context.Context, binary string, args []string) (probedModelsResult, bool) {
	tctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()

	cwd, _ := os.Getwd()
	if cwd == "" {
		cwd = os.TempDir()
	}

	conn, err := startJSONRPCConn(tctx, binary, args, cwd, probeEnv(), nil, jsonrpcHandlers{})
	if err != nil {
		return probedModelsResult{}, false
	}
	defer func() {
		conn.Close()
		conn.WaitReader()
	}()

	if _, err := conn.Call(tctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "clowder-probe", "version": "2.0"},
	}); err != nil {
		return probedModelsResult{}, false
	}

	raw, err := conn.Call(tctx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	})
	if err != nil {
		return probedModelsResult{}, false
	}

	return parseACPSessionModels(raw)
}

func parseACPSessionModels(raw json.RawMessage) (probedModelsResult, bool) {
	var meta acpSessionMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return probedModelsResult{}, false
	}

	var res probedModelsResult
	var efforts []string
	var defaultEffort string
	if effOpt := findACPConfigOption(meta.ConfigOptions, "thought_level", "reasoning_effort", "effort"); effOpt != nil {
		for _, o := range effOpt.Options {
			if strings.TrimSpace(o.Value) != "" {
				efforts = append(efforts, strings.TrimSpace(o.Value))
			}
		}
		efforts = normalizeEffortLevels(efforts)
		defaultEffort = strings.TrimSpace(effOpt.CurrentValue)
		res.DefaultEffortLevels = efforts
		res.DefaultEffort = defaultEffort
	}

	seen := map[string]bool{}
	if modelOpt := findACPConfigOption(meta.ConfigOptions, "model"); modelOpt != nil {
		cur := strings.TrimSpace(modelOpt.CurrentValue)
		for _, o := range modelOpt.Options {
			id := strings.TrimSpace(o.Value)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			label := strings.TrimSpace(o.Name)
			if label == "" {
				label = id
			}
			isDef := cur != "" && id == cur
			res.Options = append(res.Options, ModelOption{
				ID:            id,
				Label:         label,
				Description:   strings.TrimSpace(o.Description),
				IsDefault:     isDef,
				EffortLevels:  append([]string{}, efforts...),
				DefaultEffort: defaultEffort,
			})
			if isDef {
				res.DefaultModel = id
				res.DefaultModelLabel = label
			}
		}
	} else if meta.Models != nil {
		cur := strings.TrimSpace(meta.Models.CurrentModelID)
		for _, m := range meta.Models.AvailableModels {
			id := strings.TrimSpace(m.ModelID)
			if id == "" {
				id = strings.TrimSpace(m.ID)
			}
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			label := strings.TrimSpace(m.Name)
			if label == "" {
				label = id
			}
			isDef := cur != "" && id == cur
			res.Options = append(res.Options, ModelOption{
				ID:            id,
				Label:         label,
				Description:   strings.TrimSpace(m.Description),
				IsDefault:     isDef,
				EffortLevels:  append([]string{}, efforts...),
				DefaultEffort: defaultEffort,
			})
			if isDef {
				res.DefaultModel = id
				res.DefaultModelLabel = label
			}
		}
	}

	if len(res.Options) == 0 {
		return probedModelsResult{}, false
	}
	return res, true
}
