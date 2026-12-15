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
	tap  func(topicID string, ev SSEEvent)
}

func NewBroker() *Broker {
	return &Broker{subs: map[string]map[chan SSEEvent]struct{}{}}
}

// SetTap registers an optional observer called for every published event (used
// during hot handover drain to mirror SSE frames to the successor instance).
func (b *Broker) SetTap(fn func(topicID string, ev SSEEvent)) {
	b.mu.Lock()
	b.tap = fn
	b.mu.Unlock()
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
	b.publish(threadID, ev, true)
}

// PublishNoTap delivers ev to local SSE subscribers without invoking the handover
// drain tap (used for upstream-bridged events during handover to prevent duplicate forwarding).
func (b *Broker) PublishNoTap(threadID string, ev SSEEvent) {
	b.publish(threadID, ev, false)
}

func (b *Broker) publish(threadID string, ev SSEEvent, invokeTap bool) {
	b.mu.RLock()
	m := b.subs[threadID]
	tap := b.tap
	for ch := range m {
		select {
		case ch <- ev:
		default:
			// Slow subscriber drops transient delta; client can resync via REST.
		}
	}
	b.mu.RUnlock()
	if invokeTap && tap != nil {
		tap(threadID, ev)
	}
}
