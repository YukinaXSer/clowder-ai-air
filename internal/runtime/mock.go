package runtime

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// MockRunner is a deterministic in-process runner for tests and offline UI demos.
type MockRunner struct {
	mu      sync.Mutex
	Handler func(ctx context.Context, req RunRequest, emit func(Event))
	Calls   []RunRequest
}

func NewMockRunner() *MockRunner {
	return &MockRunner{}
}

func (m *MockRunner) Run(ctx context.Context, req RunRequest) (<-chan Event, error) {
	m.mu.Lock()
	m.Calls = append(m.Calls, req)
	handler := m.Handler
	m.mu.Unlock()

	ch := make(chan Event, 32)
	go func() {
		defer close(ch)
		emit := func(ev Event) {
			select {
			case ch <- ev:
			case <-ctx.Done():
			}
		}

		if handler != nil {
			handler(ctx, req, emit)
			emit(Event{Kind: EventDone})
			return
		}

		emit(Event{Kind: EventSessionInit, SessionID: "mock-sess-" + req.AgentID})
		emit(Event{Kind: EventThinkingDelta, Text: "正在理解上下文..."})
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			emit(Event{Kind: EventError, Err: "已取消执行"})
			emit(Event{Kind: EventDone})
			return
		}
		reply := fmt.Sprintf("[%s] 已收到你的消息。当前工作目录：`%s`。", req.AgentID, req.Cwd)
		emit(Event{Kind: EventTextDelta, Text: reply})
		emit(Event{Kind: EventUsage, InputTokens: 120, OutputTokens: 32})
		emit(Event{Kind: EventDone})
	}()
	return ch, nil
}
