package engine

import (
	"sync"
)

type SSEEvent struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// GlobalTopicKey is the broker subscription key for workspace-wide topic updates
// (unread counts, status transitions across background topics).
const GlobalTopicKey = "*"

// Broker fans out thread-scoped realtime events to SSE subscribers.
type Broker struct {
	mu   sync.RWMutex
	subs map[string]map[chan SSEEvent]struct{}
}

func NewBroker() *Broker {
	return &Broker{subs: map[string]map[chan SSEEvent]struct{}{}}
}

func (b *Broker) Subscribe(threadID string) (<-chan SSEEvent, func()) {
	ch := make(chan SSEEvent, 64)
	b.mu.Lock()
	if b.subs[threadID] == nil {
		b.subs[threadID] = map[chan SSEEvent]struct{}{}
	}
	b.subs[threadID][ch] = struct{}{}
	b.mu.Unlock()

	cancel := func() {
		b.mu.Lock()
		if m := b.subs[threadID]; m != nil {
			delete(m, ch)
			if len(m) == 0 {
				delete(b.subs, threadID)
			}
		}
		b.mu.Unlock()
	}
	return ch, cancel
}

func (b *Broker) Publish(threadID string, ev SSEEvent) {
	b.mu.RLock()
	m := b.subs[threadID]
	for ch := range m {
		select {
		case ch <- ev:
		default:
			// Slow subscriber drops transient delta; client can resync via REST.
		}
	}
	b.mu.RUnlock()
}
