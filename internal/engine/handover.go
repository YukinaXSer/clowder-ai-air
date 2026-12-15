package engine

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/handoff"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
)

type remoteSlot struct {
	messageID string
	done      chan struct{}
}

// ActiveSlots returns a snapshot of all locally executing (topicID, agentID, messageID) slots.
func (e *Engine) ActiveSlots() []handoff.ActiveSlot {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]handoff.ActiveSlot, 0, len(e.slots))
	for k, s := range e.slots {
		if s != nil && s.busy {
			out = append(out, handoff.ActiveSlot{
				TopicID:   k.topicID,
				AgentID:   k.agentID,
				MessageID: s.activeMsgID,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TopicID != out[j].TopicID {
			return out[i].TopicID < out[j].TopicID
		}
		return out[i].AgentID < out[j].AgentID
	})
	return out
}

// ActiveTopicIDs returns sorted unique topic IDs currently executing (locally or draining remotely).
func (e *Engine) ActiveTopicIDs() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	seen := map[string]struct{}{}
	for k, s := range e.slots {
		if s != nil && s.busy {
			seen[k.topicID] = struct{}{}
		}
	}
	for k := range e.remoteSlots {
		seen[k.topicID] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// EnterDrainMode puts the engine into handover drain mode: in-flight turns keep
// running to completion, SSE events are mirrored via bridge, completed slots
// emit slot_drained, and follow-up handoff/parallel hops are delegated to the successor.
func (e *Engine) EnterDrainMode(bridge *handoff.BridgeServer) {
	e.mu.Lock()
	e.draining = true
	e.onSlotDrained = func(topicID, agentID, msgID string) {
		if bridge != nil {
			bridge.Emit(handoff.BridgeEvent{
				Kind:      "slot_drained",
				TopicID:   topicID,
				AgentID:   agentID,
				MessageID: msgID,
			})
		}
	}
	e.onDelegate = func(topicID, speakerID, replyMsgID string) {
		if bridge != nil {
			bridge.Emit(handoff.BridgeEvent{
				Kind:       "delegate",
				TopicID:    topicID,
				SpeakerID:  speakerID,
				ReplyMsgID: replyMsgID,
			})
		}
	}
	e.mu.Unlock()

	if bridge != nil {
		e.broker.SetTap(func(topicID string, ev SSEEvent) {
			raw, err := json.Marshal(ev.Data)
			if err != nil {
				return
			}
			bridge.Emit(handoff.BridgeEvent{
				Kind:      "sse",
				TopicID:   topicID,
				EventType: ev.Type,
				EventData: raw,
			})
		})
	}
}

// ExitDrainMode reverts EnterDrainMode if a handover fails before the successor takes over.
func (e *Engine) ExitDrainMode() {
	e.broker.SetTap(nil)
	e.mu.Lock()
	e.draining = false
	e.onSlotDrained = nil
	e.onDelegate = nil
	e.mu.Unlock()
}

// NewDrainBridgeHandler returns a handoff.BridgeHandler backed by this engine
// so the successor can forward Steer and Cancel requests to draining turns.
func (e *Engine) NewDrainBridgeHandler() handoff.BridgeHandler {
	return engineBridgeHandler{eng: e}
}

type engineBridgeHandler struct {
	eng *Engine
}

func (h engineBridgeHandler) Steer(_ context.Context, req handoff.SteerRequest) handoff.SteerResponse {
	atts := make([]runtime.Attachment, 0, len(req.Attachments))
	for _, a := range req.Attachments {
		atts = append(atts, runtime.Attachment{
			Name:     a.Name,
			MimeType: a.MimeType,
			Size:     a.Size,
			Path:     a.Path,
			IsImage:  a.IsImage,
			IsText:   a.IsText,
			Lines:    a.Lines,
		})
	}
	ok, err := h.eng.trySteerLocal(req.TopicID, req.AgentID, req.Text, req.SeenMsgID, atts...)
	if ok {
		return handoff.SteerResponse{OK: true}
	}
	resp := handoff.SteerResponse{OK: false}
	if err != nil {
		resp.Error = err.Error()
		if errors.Is(err, runtime.ErrSteerUnsupported) {
			resp.Unsupported = true
		}
		if errors.Is(err, runtime.ErrSteerClosed) {
			resp.Closed = true
		}
	}
	return resp
}

func (h engineBridgeHandler) Cancel(_ context.Context, req handoff.CancelRequest) {
	h.eng.cancelSlots(req.TopicID, req.AgentID)
}

// AttachPredecessor tracks active slots still draining in the predecessor instance
// and streams live SSE / slot_drained / delegate events from the bridge until EOF.
func (e *Engine) AttachPredecessor(ctx context.Context, slots []handoff.ActiveSlot, client *handoff.BridgeClient) {
	if len(slots) == 0 && client == nil {
		return
	}
	e.mu.Lock()
	if e.remoteSlots == nil {
		e.remoteSlots = map[slotKey]*remoteSlot{}
	}
	for _, sl := range slots {
		key := slotKey{topicID: sl.TopicID, agentID: sl.AgentID}
		if _, exists := e.remoteSlots[key]; !exists {
			e.remoteSlots[key] = &remoteSlot{
				messageID: sl.MessageID,
				done:      make(chan struct{}),
			}
		}
	}
	e.bridge = client
	e.mu.Unlock()

	if client == nil {
		return
	}

	go func() {
		defer client.Close()
		_ = client.StreamEvents(ctx, e.handleBridgeEvent)
		e.finishPredecessorDrain()
	}()
}

func (e *Engine) handleBridgeEvent(ev handoff.BridgeEvent) {
	switch ev.Kind {
	case "sse":
		if ev.TopicID == "" || ev.EventType == "" {
			return
		}
		e.broker.Publish(ev.TopicID, SSEEvent{
			Type: ev.EventType,
			Data: ev.EventData,
		})
	case "slot_drained":
		key := slotKey{topicID: ev.TopicID, agentID: ev.AgentID}
		e.mu.Lock()
		rs := e.remoteSlots[key]
		delete(e.remoteSlots, key)
		e.mu.Unlock()
		if rs != nil {
			close(rs.done)
		}
	case "delegate":
		go e.handleDelegatedPostCompletion(ev.TopicID, ev.SpeakerID, ev.ReplyMsgID)
	}
}

func (e *Engine) handleDelegatedPostCompletion(topicID, speakerID, replyMsgID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	speaker, err := e.store.GetResolvedAgent(ctx, speakerID)
	if err != nil {
		return
	}
	reply, err := e.store.GetMessage(ctx, replyMsgID)
	if err != nil {
		return
	}
	allAgents, err := e.store.ListResolvedAgents(ctx)
	if err != nil {
		return
	}
	e.handlePostCompletion(topicID, speaker, reply, allAgents)
}

func (e *Engine) finishPredecessorDrain() {
	e.mu.Lock()
	var abandonedTopics []string
	var abandonedMsgs []string
	topicSeen := map[string]struct{}{}
	for k, rs := range e.remoteSlots {
		if rs != nil {
			if rs.messageID != "" {
				abandonedMsgs = append(abandonedMsgs, rs.messageID)
			}
			close(rs.done)
		}
		if _, ok := topicSeen[k.topicID]; !ok {
			topicSeen[k.topicID] = struct{}{}
			abandonedTopics = append(abandonedTopics, k.topicID)
		}
		delete(e.remoteSlots, k)
	}
	e.bridge = nil
	e.mu.Unlock()

	if len(abandonedTopics) == 0 && len(abandonedMsgs) == 0 {
		return
	}
	// If any remote slots were never acknowledged as drained before bridge EOF,
	// the predecessor exited abnormally; mark only still-streaming leftovers interrupted.
	e.store.MarkSpecificStreamingMessagesInterrupted(context.Background(), abandonedTopics, abandonedMsgs)
	for _, topicID := range abandonedTopics {
		if tp, err := e.store.GetTopic(context.Background(), topicID); err == nil {
			e.publishTopicUpdated(tp)
		}
	}
}

func (e *Engine) remoteSlotDone(key slotKey) <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if rs := e.remoteSlots[key]; rs != nil {
		return rs.done
	}
	return nil
}

func (e *Engine) hasRemoteSlot(topicID, agentID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if agentID != "" {
		return e.remoteSlots[slotKey{topicID: topicID, agentID: agentID}] != nil
	}
	for k := range e.remoteSlots {
		if k.topicID == topicID {
			return true
		}
	}
	return false
}

func (e *Engine) trySteerRemote(topicID, agentID, steerText, seenMsgID string, attachments ...runtime.Attachment) (bool, error) {
	e.mu.Lock()
	rs := e.remoteSlots[slotKey{topicID: topicID, agentID: agentID}]
	bc := e.bridge
	e.mu.Unlock()
	if rs == nil || bc == nil {
		return false, runtime.ErrSteerClosed
	}

	reqAtts := make([]handoff.SteerAttachment, 0, len(attachments))
	for _, a := range attachments {
		reqAtts = append(reqAtts, handoff.SteerAttachment{
			Name:     a.Name,
			MimeType: a.MimeType,
			Size:     a.Size,
			Path:     a.Path,
			IsImage:  a.IsImage,
			IsText:   a.IsText,
			Lines:    a.Lines,
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	resp, err := bc.Steer(ctx, handoff.SteerRequest{
		TopicID:     topicID,
		AgentID:     agentID,
		Text:        steerText,
		SeenMsgID:   seenMsgID,
		Attachments: reqAtts,
	})
	if err != nil {
		return false, runtime.ErrSteerClosed
	}
	if resp.OK {
		return true, nil
	}
	if resp.Unsupported {
		return false, runtime.ErrSteerUnsupported
	}
	if resp.Closed {
		return false, runtime.ErrSteerClosed
	}
	if resp.Error != "" {
		return false, errors.New(resp.Error)
	}
	return false, runtime.ErrSteerClosed
}

func (e *Engine) cancelRemote(topicID, agentID string) {
	e.mu.Lock()
	bc := e.bridge
	hasMatch := false
	for k := range e.remoteSlots {
		if k.topicID == topicID && (agentID == "" || k.agentID == agentID) {
			hasMatch = true
			break
		}
	}
	e.mu.Unlock()
	if !hasMatch || bc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = bc.Cancel(ctx, handoff.CancelRequest{TopicID: topicID, AgentID: agentID})
}

func (e *Engine) isDraining() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.draining
}

func (e *Engine) getOnDelegate() func(topicID, speakerID, replyMsgID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.onDelegate
}
