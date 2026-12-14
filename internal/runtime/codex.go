package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CodexRunner invokes `codex app-server --stdio` (JSON-RPC 2.0) so active turns
// natively support mid-turn `turn/steer` injection without interrupting execution.
type CodexRunner struct {
	Binary string // defaults to "codex"
}

type rpcResponse struct {
	Result json.RawMessage
	Err    string
}

type codexAppServerHandle struct {
	events <-chan Event
	proc   *managedProcess

	writeMu sync.Mutex
	stdin   io.WriteCloser
	closed  bool

	stateMu      sync.Mutex
	threadID     string
	activeTurnID string

	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse
	nextID    atomic.Int64
}

func (h *codexAppServerHandle) Events() <-chan Event { return h.events }

func (h *codexAppServerHandle) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')

	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.closed || h.stdin == nil {
		return ErrSteerClosed
	}
	_, err = h.stdin.Write(b)
	return err
}

func (h *codexAppServerHandle) closeStdin() {
	h.writeMu.Lock()
	if !h.closed {
		h.closed = true
		if h.stdin != nil {
			_ = h.stdin.Close()
		}
	}
	h.writeMu.Unlock()

	h.pendingMu.Lock()
	for id, ch := range h.pending {
		select {
		case ch <- rpcResponse{Err: ErrSteerClosed.Error()}:
		default:
		}
		delete(h.pending, id)
	}
	h.pendingMu.Unlock()
}

func (h *codexAppServerHandle) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := h.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	h.pendingMu.Lock()
	h.pending[id] = ch
	h.pendingMu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	if err := h.writeJSON(req); err != nil {
		h.pendingMu.Lock()
		delete(h.pending, id)
		h.pendingMu.Unlock()
		return nil, err
	}

	select {
	case resp := <-ch:
		if resp.Err != "" {
			return nil, errors.New(resp.Err)
		}
		return resp.Result, nil
	case <-ctx.Done():
		h.pendingMu.Lock()
		delete(h.pending, id)
		h.pendingMu.Unlock()
		return nil, ctx.Err()
	}
}

func (h *codexAppServerHandle) notify(method string, params any) error {
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	return h.writeJSON(msg)
}

func isCodexLocalImageMIME(mimeType string) bool {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return true
	default:
		return false
	}
}

func buildCodexUserInput(text string, attachments []Attachment) []map[string]any {
	items := make([]map[string]any, 0, 1+len(attachments))
	for _, att := range attachments {
		if att.IsImage && strings.TrimSpace(att.Path) != "" && isCodexLocalImageMIME(att.MimeType) {
			items = append(items, map[string]any{
				"type": "localImage",
				"path": att.Path,
			})
		}
	}
	items = append(items, map[string]any{
		"type": "text",
		"text": text,
	})
	return items
}

func (h *codexAppServerHandle) Steer(ctx context.Context, text string, attachments ...Attachment) error {
	h.stateMu.Lock()
	threadID := h.threadID
	turnID := h.activeTurnID
	h.stateMu.Unlock()

	if threadID == "" || turnID == "" {
		return ErrSteerClosed
	}

	steerCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	_, err := h.call(steerCtx, "turn/steer", map[string]any{
		"threadId":       threadID,
		"expectedTurnId": turnID,
		"input":          buildCodexUserInput(text, attachments),
	})
	return err
}

func (r *CodexRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin := r.Binary
	if bin == "" {
		bin = "codex"
	}

	args := []string{"app-server", "--stdio"}
	env := sanitizeEnv(req.Cwd, nil, req.Env)
	proc, err := startManagedProcess(ctx, bin, args, req.Cwd, env, nil)
	if err != nil {
		return nil, err
	}

	eventsCh := make(chan Event, 64)
	handle := &codexAppServerHandle{
		events:  eventsCh,
		proc:    proc,
		stdin:   proc.stdin,
		pending: map[int64]chan rpcResponse{},
	}

	parser := &codexAppServerParser{streamedItems: map[string]bool{}}
	readerDone := make(chan struct{})

	// Background stdout reader dispatches JSON-RPC responses and server notifications.
	go func() {
		defer close(readerDone)
		defer close(eventsCh)
		defer handle.closeStdin()

		emit := func(ev Event) {
			select {
			case eventsCh <- ev:
			case <-ctx.Done():
			}
		}

		scanner := bufio.NewScanner(proc.stdout)
		scanner.Buffer(make([]byte, 64*1024), maxLineBytes)
		var sawError bool
		var sawTurnDone bool

		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}

			var env struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params json.RawMessage `json:"params"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(line, &env); err != nil {
				continue
			}

			// 1. Response to one of our JSON-RPC requests.
			if len(env.ID) > 0 && env.Method == "" {
				var id int64
				if err := json.Unmarshal(env.ID, &id); err == nil {
					handle.pendingMu.Lock()
					ch, ok := handle.pending[id]
					if ok {
						delete(handle.pending, id)
					}
					handle.pendingMu.Unlock()
					if ok {
						res := rpcResponse{Result: env.Result}
						if env.Error != nil {
							res.Err = env.Error.Message
							if res.Err == "" {
								res.Err = fmt.Sprintf("codex rpc error %d", env.Error.Code)
							}
						}
						ch <- res
					}
				}
				continue
			}

			// 2. Server-initiated request (e.g. approval fallback): auto-accept so headless run never deadlocks.
			if len(env.ID) > 0 && env.Method != "" {
				_ = handle.writeJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(env.ID),
					"result":  map[string]any{"decision": "accept"},
				})
				continue
			}

			// 3. Server notification.
			if env.Method == "" {
				continue
			}
			if env.Method == "turn/started" {
				var ts struct {
					ThreadID string `json:"threadId"`
					Turn     struct {
						ID string `json:"id"`
					} `json:"turn"`
				}
				if json.Unmarshal(env.Params, &ts) == nil && ts.Turn.ID != "" {
					handle.stateMu.Lock()
					if ts.ThreadID != "" {
						handle.threadID = ts.ThreadID
					}
					handle.activeTurnID = ts.Turn.ID
					handle.stateMu.Unlock()
				}
				continue
			}

			done := parser.HandleNotification(env.Method, env.Params, func(ev Event) {
				if ev.Kind == EventError {
					sawError = true
				}
				emit(ev)
			})
			if done {
				sawTurnDone = true
				handle.stateMu.Lock()
				handle.activeTurnID = ""
				handle.stateMu.Unlock()
				handle.closeStdin()
				break
			}
		}

		waitErr := proc.waitAndFinish()
		if ctx.Err() != nil {
			emit(Event{Kind: EventError, Err: "已取消执行"})
			emit(Event{Kind: EventDone})
			return
		}
		if waitErr != nil && !sawError && !sawTurnDone {
			msg := waitErr.Error()
			if tail := proc.stderrTail.String(); tail != "" {
				msg = fmt.Sprintf("%s: %s", msg, tail)
			}
			emit(Event{Kind: EventError, Err: msg})
		}
		emit(Event{Kind: EventDone})
	}()

	// Handshake: initialize -> initialized -> thread/resume|start -> turn/start.
	initCtx, initCancel := context.WithTimeout(ctx, 15*time.Second)
	defer initCancel()

	if _, err := handle.call(initCtx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "clowder",
			"version": "2.0",
		},
	}); err != nil {
		handle.closeStdin()
		<-readerDone
		return nil, fmt.Errorf("codex initialize: %w", err)
	}
	if err := handle.notify("initialized", nil); err != nil {
		handle.closeStdin()
		<-readerDone
		return nil, fmt.Errorf("codex initialized: %w", err)
	}

	threadParams := map[string]any{
		"approvalPolicy": "never",
		"sandbox":        "danger-full-access",
	}
	if req.Cwd != "" {
		threadParams["cwd"] = req.Cwd
	}
	if req.Model != "" {
		threadParams["model"] = req.Model
	}
	if strings.TrimSpace(req.SystemPrompt) != "" {
		threadParams["developerInstructions"] = req.SystemPrompt
	}

	var threadRaw json.RawMessage
	if req.SessionID != "" {
		resumeParams := map[string]any{
			"threadId": req.SessionID,
		}
		for k, v := range threadParams {
			resumeParams[k] = v
		}
		threadRaw, err = handle.call(initCtx, "thread/resume", resumeParams)
		if err != nil {
			handle.closeStdin()
			<-readerDone
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Never silently fall back to a blank thread while the caller only sent
			// incremental history; signal ErrSessionExpired so the engine rebuilds
			// full topic context and retries on a fresh thread.
			return nil, fmt.Errorf("%w: codex thread/resume %s: %v", ErrSessionExpired, req.SessionID, err)
		}
	} else {
		threadRaw, err = handle.call(initCtx, "thread/start", threadParams)
	}
	if err != nil {
		handle.closeStdin()
		<-readerDone
		return nil, fmt.Errorf("codex thread start: %w", err)
	}

	var threadResp struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(threadRaw, &threadResp); err != nil || threadResp.Thread.ID == "" {
		handle.closeStdin()
		<-readerDone
		return nil, fmt.Errorf("codex thread start: missing thread id")
	}
	if req.SessionID != "" && threadResp.Thread.ID != req.SessionID {
		handle.closeStdin()
		<-readerDone
		return nil, fmt.Errorf("%w: codex thread/resume returned mismatched id %s (want %s)", ErrSessionExpired, threadResp.Thread.ID, req.SessionID)
	}

	handle.stateMu.Lock()
	handle.threadID = threadResp.Thread.ID
	handle.stateMu.Unlock()

	select {
	case eventsCh <- Event{Kind: EventSessionInit, SessionID: threadResp.Thread.ID}:
	case <-ctx.Done():
	}

	turnParams := map[string]any{
		"threadId":       threadResp.Thread.ID,
		"approvalPolicy": "never",
		"input":          buildCodexUserInput(req.Prompt, req.Attachments),
	}
	if req.Cwd != "" {
		turnParams["cwd"] = req.Cwd
	}
	if effort := strings.TrimSpace(req.ReasoningEffort); effort != "" {
		turnParams["effort"] = effort
	}

	turnRaw, err := handle.call(initCtx, "turn/start", turnParams)
	if err != nil {
		handle.closeStdin()
		<-readerDone
		return nil, fmt.Errorf("codex turn start: %w", err)
	}
	var turnResp struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(turnRaw, &turnResp) == nil && turnResp.Turn.ID != "" {
		handle.stateMu.Lock()
		handle.activeTurnID = turnResp.Turn.ID
		handle.stateMu.Unlock()
	}

	return handle, nil
}

type codexAppServerParser struct {
	emittedAgentMsg bool
	streamedItems   map[string]bool
}

// HandleNotification maps one Codex app-server v2 notification into normalized Events.
// Returns true when `turn/completed` is observed.
func (p *codexAppServerParser) HandleNotification(method string, params json.RawMessage, emit func(Event)) bool {
	if p.streamedItems == nil {
		p.streamedItems = map[string]bool{}
	}

	switch method {
	case "thread/started":
		var v struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		if json.Unmarshal(params, &v) == nil && v.Thread.ID != "" {
			emit(Event{Kind: EventSessionInit, SessionID: v.Thread.ID})
		}

	case "item/agentMessage/delta":
		var v struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
		}
		if json.Unmarshal(params, &v) == nil && v.Delta != "" {
			if v.ItemID != "" {
				if !p.streamedItems[v.ItemID] && p.emittedAgentMsg {
					emit(Event{Kind: EventTextDelta, Text: "\n\n"})
				}
				p.streamedItems[v.ItemID] = true
			}
			p.emittedAgentMsg = true
			emit(Event{Kind: EventTextDelta, Text: v.Delta})
		}

	case "item/reasoning/textDelta", "item/reasoning/summaryTextDelta":
		var v struct {
			Delta string `json:"delta"`
		}
		if json.Unmarshal(params, &v) == nil && v.Delta != "" {
			emit(Event{Kind: EventThinkingDelta, Text: v.Delta})
		}

	case "item/started":
		var v struct {
			Item struct {
				ID      string `json:"id"`
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &v) == nil {
			if v.Item.Type == "commandExecution" || v.Item.Type == "command_execution" {
				emit(Event{
					Kind:      EventToolUse,
					ToolUseID: v.Item.ID,
					ToolName:  "shell",
					ToolInput: v.Item.Command,
				})
			}
		}

	case "item/completed":
		var v struct {
			Item struct {
				ID               string `json:"id"`
				Type             string `json:"type"`
				Text             string `json:"text"`
				Command          string `json:"command"`
				AggregatedOutput string `json:"aggregatedOutput"`
				ExitCode         *int   `json:"exitCode"`
				Status           string `json:"status"`
				Changes          []struct {
					Path string `json:"path"`
					Kind any    `json:"kind"`
				} `json:"changes"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &v) != nil {
			return false
		}
		switch v.Item.Type {
		case "commandExecution", "command_execution":
			status := "ok"
			if (v.Item.ExitCode != nil && *v.Item.ExitCode != 0) || v.Item.Status == "failed" || v.Item.Status == "declined" {
				status = "error"
			}
			emit(Event{
				Kind:       EventToolResult,
				ToolUseID:  v.Item.ID,
				ToolName:   "shell",
				ToolOutput: v.Item.AggregatedOutput,
				ToolStatus: status,
			})
		case "fileChange", "file_change":
			paths := make([]string, 0, len(v.Item.Changes))
			for _, ch := range v.Item.Changes {
				paths = append(paths, fmt.Sprintf("%v %s", ch.Kind, ch.Path))
			}
			emit(Event{
				Kind:      EventToolUse,
				ToolUseID: v.Item.ID,
				ToolName:  "file_change",
				ToolInput: strings.Join(paths, ", "),
			})
		case "agentMessage", "agent_message":
			if v.Item.Text != "" && !p.streamedItems[v.Item.ID] {
				txt := v.Item.Text
				if p.emittedAgentMsg {
					txt = "\n\n" + txt
				}
				p.emittedAgentMsg = true
				emit(Event{Kind: EventTextDelta, Text: txt})
			}
		}

	case "thread/tokenUsage/updated":
		type codexTokenCounts struct {
			InputTokens           int `json:"inputTokens"`
			CachedInputTokens     int `json:"cachedInputTokens"`
			CacheWriteInputTokens int `json:"cacheWriteInputTokens"`
			OutputTokens          int `json:"outputTokens"`
			ReasoningOutputTokens int `json:"reasoningOutputTokens"`
		}
		var v struct {
			TokenUsage struct {
				Last  codexTokenCounts `json:"last"`
				Total codexTokenCounts `json:"total"`
			} `json:"tokenUsage"`
		}
		if json.Unmarshal(params, &v) == nil {
			u := v.TokenUsage.Last
			if u.InputTokens == 0 && u.CachedInputTokens == 0 && u.OutputTokens == 0 {
				u = v.TokenUsage.Total
			}
			if u.InputTokens > 0 || u.CachedInputTokens > 0 || u.OutputTokens > 0 {
				// Codex inputTokens includes cachedInputTokens (OpenAI Responses semantics);
				// split into uncached input + cache_read so we never double-count cache hits.
				uncachedIn := u.InputTokens - u.CachedInputTokens
				if uncachedIn < 0 {
					uncachedIn = 0
				}
				emit(Event{
					Kind:             EventUsage,
					InputTokens:      uncachedIn,
					OutputTokens:     u.OutputTokens,
					CacheReadTokens:  u.CachedInputTokens,
					CacheWriteTokens: u.CacheWriteInputTokens,
					ReasoningTokens:  u.ReasoningOutputTokens,
				})
			}
		}

	case "error":
		var v struct {
			Message string `json:"message"`
			Error   *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(params, &v) == nil {
			msg := v.Message
			if msg == "" && v.Error != nil {
				msg = v.Error.Message
			}
			if strings.HasPrefix(msg, "Reconnecting...") {
				return false
			}
			if msg == "" {
				msg = "codex execution failed"
			}
			emit(Event{Kind: EventError, Err: msg})
		}

	case "turn/completed":
		var v struct {
			Turn struct {
				Status string `json:"status"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &v) == nil {
			if v.Turn.Status == "failed" || v.Turn.Error != nil {
				msg := "codex turn failed"
				if v.Turn.Error != nil && v.Turn.Error.Message != "" {
					msg = v.Turn.Error.Message
				}
				emit(Event{Kind: EventError, Err: msg})
			}
		}
		return true
	}

	return false
}
