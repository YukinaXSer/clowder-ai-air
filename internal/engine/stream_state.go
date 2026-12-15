package engine

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

// streamBuffer holds the live in-memory output of a single streaming agent message
// so topic switches and REST resyncs receive full intermediate steps and text immediately.
type streamBuffer struct {
	mu             sync.Mutex
	topicID        string
	messageID      string
	content        strings.Builder
	thinking       strings.Builder
	toolEvents     []store.ToolEvent
	activeThinkIdx int
	thinkStart     time.Time
	thinkSeq       int
	rev            int64
	dirty          bool
	flushCh        chan struct{}
}

func newStreamBuffer(topicID, messageID string) *streamBuffer {
	return &streamBuffer{
		topicID:        topicID,
		messageID:      messageID,
		activeThinkIdx: -1,
		flushCh:        make(chan struct{}, 1),
	}
}

func cloneToolEvents(src []store.ToolEvent) []store.ToolEvent {
	if len(src) == 0 {
		return nil
	}
	out := make([]store.ToolEvent, len(src))
	for i, ev := range src {
		if ev.ExitCode != nil {
			code := *ev.ExitCode
			ev.ExitCode = &code
		}
		out[i] = ev
	}
	return out
}

func (sb *streamBuffer) requestFlush() {
	if sb == nil || sb.flushCh == nil {
		return
	}
	select {
	case sb.flushCh <- struct{}{}:
	default:
	}
}

func (sb *streamBuffer) resetActiveThinking() {
	sb.mu.Lock()
	sb.activeThinkIdx = -1
	sb.mu.Unlock()
}

func (sb *streamBuffer) closeThinking(now time.Time) {
	sb.mu.Lock()
	defer sb.mu.Unlock()
	if sb.activeThinkIdx < 0 || sb.activeThinkIdx >= len(sb.toolEvents) {
		sb.activeThinkIdx = -1
		return
	}
	if dur := now.Sub(sb.thinkStart).Milliseconds(); dur > 0 {
		sb.toolEvents[sb.activeThinkIdx].DurationMS = dur
		sb.dirty = true
	}
	sb.activeThinkIdx = -1
}

func (sb *streamBuffer) contentLen() int {
	sb.mu.Lock()
	n := sb.content.Len()
	sb.mu.Unlock()
	return n
}

func (sb *streamBuffer) endsWithNewline() bool {
	sb.mu.Lock()
	s := sb.content.String()
	sb.mu.Unlock()
	return strings.HasSuffix(s, "\n")
}

func (sb *streamBuffer) appendContent(text string, maxTailRunes int) (rev int64, tail string) {
	sb.mu.Lock()
	sb.content.WriteString(text)
	if text != "" {
		sb.dirty = true
	}
	sb.rev++
	rev = sb.rev
	if maxTailRunes > 0 {
		tail = tailRunes(sb.content.String(), maxTailRunes)
	}
	sb.mu.Unlock()
	return rev, tail
}

func (sb *streamBuffer) appendThinking(text string, now time.Time) (stepID string, rev int64) {
	sb.mu.Lock()
	sb.thinking.WriteString(text)
	if text != "" {
		if sb.activeThinkIdx < 0 || sb.activeThinkIdx >= len(sb.toolEvents) {
			sb.thinkSeq++
			stepID = fmt.Sprintf("think-%d", sb.thinkSeq)
			sb.thinkStart = now
			sb.toolEvents = append(sb.toolEvents, store.ToolEvent{
				ID:        stepID,
				Type:      "thinking",
				ToolName:  "Thinking",
				Output:    text,
				Status:    "ok",
				Timestamp: now,
			})
			sb.activeThinkIdx = len(sb.toolEvents) - 1
		} else {
			sb.toolEvents[sb.activeThinkIdx].Output += text
			if dur := now.Sub(sb.thinkStart).Milliseconds(); dur > 0 {
				sb.toolEvents[sb.activeThinkIdx].DurationMS = dur
			}
			stepID = sb.toolEvents[sb.activeThinkIdx].ID
		}
		sb.dirty = true
	}
	sb.rev++
	rev = sb.rev
	sb.mu.Unlock()
	return stepID, rev
}

func (sb *streamBuffer) appendToolEvent(ev store.ToolEvent) int64 {
	sb.mu.Lock()
	sb.toolEvents = append(sb.toolEvents, ev)
	sb.rev++
	rev := sb.rev
	sb.dirty = true
	sb.mu.Unlock()
	return rev
}

func (sb *streamBuffer) snapshot() (content, thinking string, toolEvents []store.ToolEvent, rev int64) {
	sb.mu.Lock()
	content = sb.content.String()
	thinking = sb.thinking.String()
	toolEvents = cloneToolEvents(sb.toolEvents)
	rev = sb.rev
	sb.mu.Unlock()
	return content, thinking, toolEvents, rev
}

func (sb *streamBuffer) takeDirtySnapshot() (content, thinking string, toolEvents []store.ToolEvent, ok bool) {
	sb.mu.Lock()
	if !sb.dirty {
		sb.mu.Unlock()
		return "", "", nil, false
	}
	content = sb.content.String()
	thinking = sb.thinking.String()
	toolEvents = cloneToolEvents(sb.toolEvents)
	sb.dirty = false
	sb.mu.Unlock()
	return content, thinking, toolEvents, true
}

func (e *Engine) registerStream(topicID, messageID string) *streamBuffer {
	sb := newStreamBuffer(topicID, messageID)
	e.streamMu.Lock()
	if e.streams == nil {
		e.streams = map[string]*streamBuffer{}
	}
	e.streams[messageID] = sb
	e.streamMu.Unlock()
	return sb
}

func (e *Engine) unregisterStream(messageID string) {
	if messageID == "" {
		return
	}
	e.streamMu.Lock()
	delete(e.streams, messageID)
	e.streamMu.Unlock()
}

func (e *Engine) getStreamBuffer(messageID string) *streamBuffer {
	if messageID == "" {
		return nil
	}
	e.streamMu.RLock()
	sb := e.streams[messageID]
	e.streamMu.RUnlock()
	return sb
}

// HydrateStreamingMessages overlays active in-memory streaming progress onto any
// StatusStreaming messages returned from SQLite so clients switching topics or
// reconnecting immediately receive full intermediate steps and partial output.
func (e *Engine) HydrateStreamingMessages(topicID string, msgs []store.Message) {
	for i := range msgs {
		if msgs[i].Status != store.StatusStreaming {
			continue
		}
		if topicID != "" && msgs[i].TopicID != topicID {
			continue
		}
		sb := e.getStreamBuffer(msgs[i].ID)
		if sb == nil {
			continue
		}
		content, thinking, tools, rev := sb.snapshot()
		msgs[i].Content = content
		msgs[i].Thinking = thinking
		if tools != nil {
			msgs[i].ToolEvents = tools
		} else {
			msgs[i].ToolEvents = []store.ToolEvent{}
		}
		msgs[i].StreamRev = rev
	}
}

// FlushActiveStreams triggers an immediate SQLite progress flush on all currently
// active local stream buffers (called when entering hot-handover drain mode).
func (e *Engine) FlushActiveStreams() {
	e.streamMu.RLock()
	for _, sb := range e.streams {
		sb.requestFlush()
	}
	e.streamMu.RUnlock()
}
