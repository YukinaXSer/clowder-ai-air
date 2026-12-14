package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

const (
	MaxQueueDepth = 5
	MaxDMsPerTurn = 8
)

var (
	ErrQueueFull      = errors.New("agent queue is full")
	ErrDMQuotaReached = errors.New("peer DM limit reached for this turn")
)

type PostInput struct {
	TopicID    string `json:"topicId"`
	SenderName string `json:"senderName,omitempty"`
	Content    string `json:"content"`
}

type PostResult struct {
	Message store.Message   `json:"message"`
	Routing RoutingDecision `json:"routing"`
}

type PeerDMInput struct {
	TopicID     string `json:"topicId"`
	FromAgentID string `json:"fromAgentId"`
	ToAgentID   string `json:"toAgentId"`
	Content     string `json:"content"`
}

type PeerDMResult struct {
	Message   store.Message `json:"message"`
	Delivered string        `json:"delivered"` // steered | queued | woken
	ToAgentID string        `json:"toAgentId"`
}

type slotKey struct {
	topicID string
	agentID string
}

type queuedTask struct {
	topicID        string
	agentID        string
	trigger        store.Message
	critique       bool
	handoffGoal    string
	routingNote    string
	hopDepth       int
	replyChannel   store.MessageChannel
	replyToAgentID string
	done           chan struct{}
}

type agentSlot struct {
	queue         []queuedTask
	active        context.CancelFunc
	handle        runtime.RunHandle
	activeChannel store.MessageChannel
	dmSentTargets map[string]bool
	busy          bool
}

// Engine is the single orchestrator for ADR 003 (Layer 1 explicit actions + Layer 2 Decision API),
// per-(topic, agent) slot scheduling, mid-turn Steer & peer DM delivery, 6-hop fuse,
// 4-state topic transitions, and SSE broadcast.
type Engine struct {
	store   *store.Store
	runners *runtime.Registry
	decider Decider
	broker  *Broker

	peerMu      sync.RWMutex
	peerAPIURL  string
	peerBinPath string

	mu    sync.Mutex
	slots map[slotKey]*agentSlot
	wg    sync.WaitGroup
}

func New(st *store.Store, runners *runtime.Registry, decider Decider) *Engine {
	if decider == nil {
		decider = NewOpenAICompatDecider()
	}
	return &Engine{
		store:   st,
		runners: runners,
		decider: decider,
		broker:  NewBroker(),
		slots:   map[slotKey]*agentSlot{},
	}
}

func (e *Engine) Broker() *Broker {
	return e.broker
}

// SetPeerEnv configures the local API URL and executable path injected into agent CLIs
// so agents can call `$CLOWDER_BIN peer send <to> "<msg>"` mid-turn.
func (e *Engine) SetPeerEnv(apiURL, binPath string) {
	e.peerMu.Lock()
	e.peerAPIURL = strings.TrimRight(strings.TrimSpace(apiURL), "/")
	e.peerBinPath = strings.TrimSpace(binPath)
	e.peerMu.Unlock()
}

func (e *Engine) getPeerEnv() (apiURL, binPath string) {
	e.peerMu.RLock()
	apiURL, binPath = e.peerAPIURL, e.peerBinPath
	e.peerMu.RUnlock()
	return apiURL, binPath
}

func (e *Engine) Wait() {
	e.wg.Wait()
}

func (e *Engine) ActiveAgents(topicID string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []string{}
	for k, s := range e.slots {
		if k.topicID == topicID && s.busy {
			out = append(out, k.agentID)
		}
	}
	sort.Strings(out)
	return out
}

func (e *Engine) isAgentActive(topicID, agentID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.slots[slotKey{topicID: topicID, agentID: agentID}]
	return s != nil && s.busy
}

// trySteerActive attempts a live mid-turn Steer() on an active agent run without holding e.mu across I/O.
func (e *Engine) trySteerActive(topicID, agentID, steerText string, seenSeq int64) (bool, error) {
	key := slotKey{topicID: topicID, agentID: agentID}
	e.mu.Lock()
	s := e.slots[key]
	var h runtime.RunHandle
	if s != nil && s.busy {
		h = s.handle
	}
	e.mu.Unlock()

	if h == nil {
		return false, runtime.ErrSteerClosed
	}

	steerCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := h.Steer(steerCtx, steerText); err != nil {
		return false, err
	}
	if seenSeq > 0 {
		_ = e.store.UpsertAgentSession(context.Background(), store.AgentSession{
			TopicID:     topicID,
			AgentID:     agentID,
			LastSeenSeq: seenSeq,
		})
	}
	return true, nil
}

func (e *Engine) GetScene(ctx context.Context, topicID string) (SceneSnapshot, error) {
	tp, err := e.store.GetTopic(ctx, topicID)
	if err != nil {
		return SceneSnapshot{}, err
	}
	checklist, err := e.store.ListChecklist(ctx, topicID)
	if err != nil {
		return SceneSnapshot{}, err
	}
	diffs := InspectProjectsDiffs(ctx, tp.Projects)
	return SceneSnapshot{
		TopicID:   topicID,
		Diffs:     diffs,
		Checklist: checklist,
	}, nil
}

func (e *Engine) PreviewRouting(ctx context.Context, topicID, content string) (RoutingDecision, error) {
	tp, err := e.store.GetTopic(ctx, topicID)
	if err != nil {
		return RoutingDecision{}, err
	}
	agents, err := e.store.ListAgents(ctx)
	if err != nil {
		return RoutingDecision{}, err
	}
	history, err := e.store.ListMessages(ctx, topicID, 0)
	if err != nil {
		return RoutingDecision{}, err
	}
	cfg, _ := e.store.GetDecisionConfig(ctx)
	active := e.ActiveAgents(topicID)
	activeSet := map[string]bool{}
	for _, id := range active {
		activeSet[id] = true
	}

	dec := ResolveExplicitOrFallback(content, tp, agents, history, !cfg.Enabled)
	if !dec.Explicit && len(active) > 0 {
		dec.TargetAgentIDs = active
		dec.Mode = ModeIdeate
		dec.Layer = "layer1_steer"
		dec.Reason = "将实时插话给正在干活的成员"
	} else if !dec.Explicit && cfg.Enabled {
		dec.Layer = "layer2_decision_api"
		dec.Reason = "发送后由 Decision API 自动判定"
	}
	for _, id := range dec.TargetAgentIDs {
		if activeSet[id] {
			dec.SteeredAgentIDs = append(dec.SteeredAgentIDs, id)
		}
	}
	return dec, nil
}

func (e *Engine) PostUserMessage(ctx context.Context, in PostInput) (PostResult, error) {
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return PostResult{}, errors.New("message content cannot be empty")
	}

	tp, err := e.store.GetTopic(ctx, in.TopicID)
	if err != nil {
		return PostResult{}, err
	}
	agents, err := e.store.ListAgents(ctx)
	if err != nil {
		return PostResult{}, err
	}
	history, err := e.store.ListMessages(ctx, in.TopicID, 0)
	if err != nil {
		return PostResult{}, err
	}
	cfg, _ := e.store.GetDecisionConfig(ctx)

	userMsg, err := e.store.CreateMessage(ctx, store.Message{
		TopicID:    in.TopicID,
		SenderType: store.SenderUser,
		SenderName: strings.TrimSpace(in.SenderName),
		Content:    content,
		Status:     store.StatusComplete,
	})
	if err != nil {
		return PostResult{}, err
	}

	// Reset auto-hop & peer DM budgets on every human message; auto-title on first message.
	tp.AutoHopsUsed = 0
	tp.DMCountUsed = 0
	if len(history) == 0 && (tp.Title == "" || tp.Title == "新话题") {
		tp.Title = deriveTitle(content)
	}
	tp, _ = e.store.UpdateTopic(ctx, tp)

	e.broker.Publish(in.TopicID, SSEEvent{Type: "message_created", Data: userMsg})

	// Layer 1: explicit @mention, or implicit live steer toward currently active agent(s).
	active := e.ActiveAgents(in.TopicID)
	routing := ResolveExplicitOrFallback(content, tp, agents, history, !cfg.Enabled)
	if !routing.Explicit && len(active) > 0 {
		routing = RoutingDecision{
			TargetAgentIDs: active,
			Mode:           ModeIdeate,
			Critique:       hasTag(content, "critique"),
			Explicit:       false,
			Layer:          "layer1_steer",
			Reason:         "实时插话给正在干活的成员",
		}
	}

	// Layer 2: Decision API semantic routing when no explicit @mention, no active steer target, and enabled.
	if !routing.Explicit && routing.Layer != "layer1_steer" && cfg.Enabled {
		decOut, decErr := e.decider.Decide(ctx, cfg, DecisionInput{
			Topic:       tp,
			Agents:      agents,
			History:     append(history, userMsg),
			Trigger:     userMsg,
			TriggerKind: "user_message",
		})
		if decErr != nil {
			// Fail-Closed: surface transparent note and wait for human instead of guessing.
			e.updateTopicStatus(in.TopicID, store.TopicNeedsReply, "Decision API 暂不可用，请手动 @ 成员")
			routing = RoutingDecision{Layer: "layer2_decision_api", Reason: decErr.Error()}
			return PostResult{Message: userMsg, Routing: routing}, nil
		}
		if decOut.Action == "ask_human" && decOut.Question != "" {
			e.emitDecisionCard(in.TopicID, "", decOut.Question, decOut.Options, fmt.Sprintf("Decision API（%.2f）：%s", decOut.Confidence, decOut.Reason))
			routing = RoutingDecision{Layer: "layer2_decision_api", Confidence: decOut.Confidence, Reason: decOut.Reason}
			return PostResult{Message: userMsg, Routing: routing}, nil
		}
		if decOut.Action != "wake" || len(decOut.Targets) == 0 || decOut.Confidence < cfg.ConfidenceThreshold {
			note := fmt.Sprintf("置信度 %.2f 低于阈值 %.2f，未自动拉起成员", decOut.Confidence, cfg.ConfidenceThreshold)
			if decOut.Action == "stop" {
				note = "无需自动拉起成员"
			}
			e.updateTopicStatus(in.TopicID, store.TopicNeedsReply, note)
			routing = RoutingDecision{Layer: "layer2_decision_api", Confidence: decOut.Confidence, Reason: decOut.Reason}
			return PostResult{Message: userMsg, Routing: routing}, nil
		}
		routing = RoutingDecision{
			TargetAgentIDs: decOut.Targets,
			Mode:           decOut.Mode,
			Critique:       hasTag(content, "critique"),
			Layer:          "layer2_decision_api",
			Confidence:     decOut.Confidence,
			Reason:         decOut.Reason,
		}
	}

	if len(routing.TargetAgentIDs) == 0 {
		e.updateTopicStatus(in.TopicID, store.TopicNeedsReply, "暂无可用成员")
		return PostResult{Message: userMsg, Routing: routing}, nil
	}

	routingNote := ""
	if routing.Layer == "layer2_decision_api" {
		routingNote = fmt.Sprintf("Decision API 自动拉起（%.2f）：%s", routing.Confidence, routing.Reason)
	}

	// Attempt live mid-turn Steer for any target agent that is currently running.
	agentNames := map[string]string{}
	for _, a := range agents {
		agentNames[a.ID] = a.DisplayName
	}
	senderLabel := strings.TrimSpace(in.SenderName)
	if senderLabel == "" {
		senderLabel = "用户"
	}
	steerPayload := fmt.Sprintf("[人类中途补充 · 来自 %s]\n%s", senderLabel, content)

	var steeredIDs []string
	var queuedTargets []string
	for _, targetID := range routing.TargetAgentIDs {
		if e.isAgentActive(in.TopicID, targetID) {
			if ok, _ := e.trySteerActive(in.TopicID, targetID, steerPayload, userMsg.Seq); ok {
				steeredIDs = append(steeredIDs, targetID)
				continue
			}
		}
		queuedTargets = append(queuedTargets, targetID)
	}

	if len(steeredIDs) > 0 {
		routing.SteeredAgentIDs = steeredIDs
		names := make([]string, 0, len(steeredIDs))
		for _, id := range steeredIDs {
			if n, ok := agentNames[id]; ok && n != "" {
				names = append(names, n)
			} else {
				names = append(names, id)
			}
		}
		userMsg.RoutingNote = fmt.Sprintf("已实时插话给 %s", strings.Join(names, "、"))
		_ = e.store.UpdateMessage(context.Background(), userMsg)
		e.broker.Publish(in.TopicID, SSEEvent{Type: "message_done", Data: userMsg})
	}

	if len(queuedTargets) > 0 {
		if err := e.dispatchTargets(in.TopicID, queuedTargets, routing.Mode, userMsg, routing.Critique, "", routingNote, 0, ""); err != nil {
			return PostResult{}, err
		}
	}
	return PostResult{Message: userMsg, Routing: routing}, nil
}

// SendPeerDM delivers a private agent-to-agent message inside the topic's DM channel.
// Active recipients receive a live mid-turn Steer() (falling back to queue if unsupported);
// idle recipients are woken in a quiet DM turn that never pollutes the public timeline.
func (e *Engine) SendPeerDM(ctx context.Context, in PeerDMInput) (PeerDMResult, error) {
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return PeerDMResult{}, errors.New("DM content cannot be empty")
	}

	tp, err := e.store.GetTopic(ctx, in.TopicID)
	if err != nil {
		return PeerDMResult{}, err
	}
	agents, err := e.store.ListAgents(ctx)
	if err != nil {
		return PeerDMResult{}, err
	}

	fromID := resolveSingleAgent(in.FromAgentID, agents)
	if fromID == "" {
		return PeerDMResult{}, fmt.Errorf("unknown sender agent %q", in.FromAgentID)
	}
	toID := resolveSingleAgent(in.ToAgentID, agents)
	if toID == "" {
		return PeerDMResult{}, fmt.Errorf("unknown target agent %q", in.ToAgentID)
	}
	if fromID == toID {
		return PeerDMResult{}, errors.New("cannot send a peer DM to yourself")
	}

	if tp.DMCountUsed >= MaxDMsPerTurn {
		return PeerDMResult{}, fmt.Errorf("%w（单轮最多 %d 条，请回到主对话汇报或使用 ask_human 请人类拍板）", ErrDMQuotaReached, MaxDMsPerTurn)
	}
	tp.DMCountUsed++
	if _, err := e.store.UpdateTopic(ctx, tp); err != nil {
		return PeerDMResult{}, err
	}

	var fromAgent, toAgent store.Agent
	for _, a := range agents {
		if a.ID == fromID {
			fromAgent = a
		}
		if a.ID == toID {
			toAgent = a
		}
	}

	// Record that the sender actively sent a DM to `toID` during this turn so we don't duplicate on turn end.
	e.mu.Lock()
	if s := e.slots[slotKey{topicID: in.TopicID, agentID: fromID}]; s != nil && s.busy {
		if s.dmSentTargets == nil {
			s.dmSentTargets = map[string]bool{}
		}
		s.dmSentTargets[toID] = true
	}
	e.mu.Unlock()

	dmMsg, err := e.store.CreateMessage(ctx, store.Message{
		TopicID:          in.TopicID,
		Channel:          store.ChannelDM,
		SenderType:       store.SenderAgent,
		SenderName:       fromAgent.DisplayName,
		AgentID:          fromID,
		RecipientAgentID: toID,
		Content:          content,
		Status:           store.StatusComplete,
	})
	if err != nil {
		return PeerDMResult{}, err
	}
	e.broker.Publish(in.TopicID, SSEEvent{Type: "message_created", Data: dmMsg})

	steerText := fmt.Sprintf(
		"[同伴私聊 · 来自 %s (@%s)]\n%s\n\n（如需简短回复且不刷屏主对话，请运行：\"$CLOWDER_BIN\" peer send %s \"你的回复\"）",
		fromAgent.DisplayName, fromAgent.ID, content, fromAgent.ID,
	)

	if e.isAgentActive(in.TopicID, toID) {
		if ok, _ := e.trySteerActive(in.TopicID, toID, steerText, dmMsg.Seq); ok {
			return PeerDMResult{Message: dmMsg, Delivered: "steered", ToAgentID: toAgent.ID}, nil
		}
		// Adapter does not support Steer or turn just closed -> enqueue quiet DM follow-up.
		if err := e.enqueue(queuedTask{
			topicID:        in.TopicID,
			agentID:        toID,
			trigger:        dmMsg,
			replyChannel:   store.ChannelDM,
			replyToAgentID: fromID,
		}); err != nil {
			return PeerDMResult{}, err
		}
		return PeerDMResult{Message: dmMsg, Delivered: "queued", ToAgentID: toAgent.ID}, nil
	}

	if err := e.enqueue(queuedTask{
		topicID:        in.TopicID,
		agentID:        toID,
		trigger:        dmMsg,
		replyChannel:   store.ChannelDM,
		replyToAgentID: fromID,
	}); err != nil {
		return PeerDMResult{}, err
	}
	return PeerDMResult{Message: dmMsg, Delivered: "woken", ToAgentID: toAgent.ID}, nil
}

// ResolveDecision handles a human clicking an option on an inline DecisionCard (Layer 1).
func (e *Engine) ResolveDecision(ctx context.Context, topicID, messageID, option, resolvedBy string) (store.Message, error) {
	option = strings.TrimSpace(option)
	if option == "" {
		return store.Message{}, errors.New("option is required")
	}
	msg, err := e.store.GetMessage(ctx, messageID)
	if err != nil {
		return store.Message{}, err
	}
	if msg.TopicID != topicID || msg.Decision == nil {
		return store.Message{}, store.ErrNotFound
	}
	if msg.Decision.Resolved != "" {
		return msg, nil
	}

	msg.Decision.Resolved = option
	msg.Decision.ResolvedBy = resolvedBy
	msg.Decision.ResolvedAt = time.Now().UTC()
	if err := e.store.UpdateMessage(ctx, msg); err != nil {
		return store.Message{}, err
	}
	e.broker.Publish(topicID, SSEEvent{Type: "message_done", Data: msg})

	// Reset hop & DM budgets since human made a decision.
	if tp, err := e.store.GetTopic(ctx, topicID); err == nil {
		tp.AutoHopsUsed = 0
		tp.DMCountUsed = 0
		_, _ = e.store.UpdateTopic(ctx, tp)
	}

	// Special handling for the 6-hop fuse "stop here" option.
	if option == "先停在这里" {
		e.updateTopicStatus(topicID, store.TopicNeedsReply, "已暂停自动接力")
		return msg, nil
	}

	// Record a concise human decision message and wake the waiting agent.
	resumeTarget := msg.Decision.ResumeAgentID
	if resumeTarget == "" {
		resumeTarget = msg.AgentID
	}
	confirmMsg, err := e.store.CreateMessage(ctx, store.Message{
		TopicID:    topicID,
		SenderType: store.SenderUser,
		SenderName: resolvedBy,
		Content:    fmt.Sprintf("已拍板：%s（针对「%s」）", option, msg.Decision.Question),
		Status:     store.StatusComplete,
	})
	if err != nil {
		return msg, nil
	}
	e.broker.Publish(topicID, SSEEvent{Type: "message_created", Data: confirmMsg})

	if resumeTarget != "" {
		_ = e.dispatchTargets(topicID, []string{resumeTarget}, ModeExecute, confirmMsg, false, "用户已拍板，请按此决定继续推进", "", 0, "")
	} else {
		e.updateTopicStatus(topicID, store.TopicNeedsReply, "已拍板："+option)
	}
	return msg, nil
}

// Cancel stops running agent(s) and clears pending queues.
func (e *Engine) Cancel(topicID, agentID string) {
	e.mu.Lock()
	for k, s := range e.slots {
		if k.topicID != topicID {
			continue
		}
		if agentID != "" && k.agentID != agentID {
			continue
		}
		for _, pending := range s.queue {
			if pending.done != nil {
				close(pending.done)
			}
		}
		s.queue = nil
		if s.active != nil {
			s.active()
		}
	}
	e.mu.Unlock()
	e.updateTopicStatus(topicID, store.TopicNeedsReply, "已手动停止")
}

func (e *Engine) dispatchTargets(
	topicID string,
	targets []string,
	mode RoutingMode,
	trigger store.Message,
	critique bool,
	handoffGoal string,
	routingNote string,
	hopDepth int,
	thenNotify string,
) error {
	if len(targets) == 0 {
		return nil
	}

	e.updateTopicStatus(topicID, store.TopicWorking, fmt.Sprintf("%s 干活中", strings.Join(targets, "、")))

	if mode == ModeExecute && len(targets) > 1 {
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			for _, agentID := range targets {
				done := make(chan struct{})
				if err := e.enqueue(queuedTask{
					topicID:     topicID,
					agentID:     agentID,
					trigger:     trigger,
					critique:    critique,
					handoffGoal: handoffGoal,
					routingNote: routingNote,
					hopDepth:    hopDepth,
					done:        done,
				}); err != nil {
					e.publishSystemNotice(topicID, fmt.Sprintf("@%s 队列已满，未入队", agentID))
					continue
				}
				<-done
			}
		}()
		return nil
	}

	if len(targets) > 1 && thenNotify != "" {
		// Parallel fan-out with lightweight barrier before notifying `thenNotify`.
		barriers := make([]chan struct{}, 0, len(targets))
		for _, agentID := range targets {
			done := make(chan struct{})
			if err := e.enqueue(queuedTask{
				topicID:     topicID,
				agentID:     agentID,
				trigger:     trigger,
				critique:    critique,
				handoffGoal: handoffGoal,
				routingNote: routingNote,
				hopDepth:    hopDepth,
				done:        done,
			}); err != nil {
				return err
			}
			barriers = append(barriers, done)
		}
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			for _, ch := range barriers {
				<-ch
			}
			if thenNotify == "human" {
				e.updateTopicStatus(topicID, store.TopicNeedsReply, "并行任务已全部完成，等你查看")
				return
			}
			// Wake汇合 agent if within hop budget.
			if ok := e.consumeAutoHop(topicID, thenNotify); !ok {
				return
			}
			summaryMsg, _ := e.store.CreateMessage(context.Background(), store.Message{
				TopicID:    topicID,
				SenderType: store.SenderSystem,
				Content:    fmt.Sprintf("并行成员（%s）已全部完成，交由 @%s 汇总收口。", strings.Join(targets, "、"), thenNotify),
				Status:     store.StatusComplete,
				HopDepth:   hopDepth + 1,
			})
			e.broker.Publish(topicID, SSEEvent{Type: "message_created", Data: summaryMsg})
			_ = e.dispatchTargets(topicID, []string{thenNotify}, ModeExecute, summaryMsg, false, "汇总各方并行产出并给出结论", "", hopDepth+1, "")
		}()
		return nil
	}

	for _, agentID := range targets {
		if err := e.enqueue(queuedTask{
			topicID:     topicID,
			agentID:     agentID,
			trigger:     trigger,
			critique:    critique,
			handoffGoal: handoffGoal,
			routingNote: routingNote,
			hopDepth:    hopDepth,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) enqueue(task queuedTask) error {
	key := slotKey{topicID: task.topicID, agentID: task.agentID}

	e.mu.Lock()
	s := e.slots[key]
	if s == nil {
		s = &agentSlot{}
		e.slots[key] = s
	}
	if len(s.queue) >= MaxQueueDepth {
		e.mu.Unlock()
		return ErrQueueFull
	}
	s.queue = append(s.queue, task)
	shouldStart := !s.busy
	if shouldStart {
		s.busy = true
		e.wg.Add(1)
	}
	e.mu.Unlock()

	if shouldStart {
		go e.drainSlot(key, s)
	}
	return nil
}

func (e *Engine) drainSlot(key slotKey, s *agentSlot) {
	defer e.wg.Done()

	for {
		e.mu.Lock()
		if len(s.queue) == 0 {
			s.busy = false
			s.active = nil
			delete(e.slots, key)
			e.mu.Unlock()
			return
		}
		task := s.queue[0]
		s.queue = s.queue[1:]
		runCtx, cancel := context.WithCancel(context.Background())
		s.active = cancel
		s.handle = nil
		s.activeChannel = task.replyChannel
		s.dmSentTargets = map[string]bool{}
		e.mu.Unlock()

		e.executeTask(runCtx, s, task)
		cancel()
		e.mu.Lock()
		s.handle = nil
		s.dmSentTargets = nil
		e.mu.Unlock()
		if task.done != nil {
			close(task.done)
		}
	}
}

func (e *Engine) executeTask(ctx context.Context, slot *agentSlot, task queuedTask) {
	agent, err := e.store.GetAgent(ctx, task.agentID)
	if err != nil {
		e.updateTopicStatus(task.topicID, store.TopicError, fmt.Sprintf("未找到成员 %q", task.agentID))
		return
	}
	tp, err := e.store.GetTopic(ctx, task.topicID)
	if err != nil {
		return
	}
	runner, err := e.runners.Get(agent.Adapter)
	if err != nil {
		e.updateTopicStatus(task.topicID, store.TopicError, err.Error())
		return
	}

	allAgents, _ := e.store.ListAgents(ctx)
	agentNames := map[string]string{}
	for _, a := range allAgents {
		agentNames[a.ID] = a.DisplayName
	}

	sess, _ := e.store.GetAgentSession(ctx, task.topicID, agent.ID)
	afterSeq := sess.LastSeenSeq
	if sess.CLISessionID == "" {
		afterSeq = 0
	}
	unseen, _ := e.store.ListMessages(ctx, task.topicID, afterSeq)

	allMems, _ := e.store.ListMemories(ctx, "global", "agent:"+agent.ID, "topic:"+task.topicID)
	var topicMems []store.Memory
	for _, m := range allMems {
		if m.Scope == "topic:"+task.topicID {
			topicMems = append(topicMems, m)
		}
	}

	apiURL, binPath := e.getPeerEnv()
	sysPrompt := BuildSystemPrompt(agent, tp, allAgents, allMems, apiURL != "")
	turnPrompt := BuildTurnPrompt(agent, agentNames, unseen, task.trigger, topicMems, task.critique, task.handoffGoal)

	cwd := ""
	var additionalDirs []string
	if len(tp.Projects) > 0 {
		cwd = tp.Projects[0].Path
		for _, p := range tp.Projects[1:] {
			if p.Path != "" && p.Path != cwd {
				additionalDirs = append(additionalDirs, p.Path)
			}
		}
	}

	channel := task.replyChannel
	if channel == "" {
		channel = store.ChannelPublic
	}

	msg, err := e.store.CreateMessage(context.Background(), store.Message{
		TopicID:          task.topicID,
		Channel:          channel,
		SenderType:       store.SenderAgent,
		SenderName:       agent.DisplayName,
		AgentID:          agent.ID,
		RecipientAgentID: task.replyToAgentID,
		RoutingNote:      task.routingNote,
		Status:           store.StatusStreaming,
		TriggerMessageID: task.trigger.ID,
		HopDepth:         task.hopDepth,
	})
	if err != nil {
		return
	}

	e.broker.Publish(task.topicID, SSEEvent{
		Type: "agent_status",
		Data: map[string]any{"agentId": agent.ID, "status": "working", "messageId": msg.ID},
	})
	e.broker.Publish(task.topicID, SSEEvent{Type: "message_created", Data: msg})

	var runEnv map[string]string
	if apiURL != "" {
		if binPath == "" {
			binPath = "clowder"
		}
		runEnv = map[string]string{
			"CLOWDER_API_URL":  apiURL,
			"CLOWDER_TOPIC_ID": task.topicID,
			"CLOWDER_AGENT_ID": agent.ID,
			"CLOWDER_BIN":      binPath,
		}
	}

	handle, runErr := runner.Run(ctx, runtime.RunRequest{
		AgentID:        agent.ID,
		Model:          agent.Model,
		Cwd:            cwd,
		AdditionalDirs: additionalDirs,
		SessionID:      sess.CLISessionID,
		SystemPrompt: sysPrompt,
		Prompt:       turnPrompt,
		Env:          runEnv,
	})
	if runErr != nil {
		msg.Status = store.StatusError
		msg.ErrorText = runErr.Error()
		_ = e.store.UpdateMessage(context.Background(), msg)
		e.broker.Publish(task.topicID, SSEEvent{Type: "message_done", Data: msg})
		e.broker.Publish(task.topicID, SSEEvent{Type: "agent_status", Data: map[string]any{"agentId": agent.ID, "status": "idle"}})
		e.updateTopicStatus(task.topicID, store.TopicError, fmt.Sprintf("%s 启动失败：%s", agent.DisplayName, truncateHeadTail(runErr.Error(), 60)))
		return
	}

	e.mu.Lock()
	slot.handle = handle
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		if slot.handle == handle {
			slot.handle = nil
		}
		e.mu.Unlock()
	}()

	var (
		contentBuf  strings.Builder
		thinkingBuf strings.Builder
		toolEvents  []store.ToolEvent
		newSessID   = sess.CLISessionID
		usage       *store.Usage
		errText     string
	)

	for ev := range handle.Events() {
		switch ev.Kind {
		case runtime.EventSessionInit:
			if ev.SessionID != "" {
				newSessID = ev.SessionID
			}
		case runtime.EventTextDelta:
			contentBuf.WriteString(ev.Text)
			e.broker.Publish(task.topicID, SSEEvent{
				Type: "delta",
				Data: map[string]any{"messageId": msg.ID, "agentId": agent.ID, "kind": "text", "text": ev.Text},
			})
		case runtime.EventThinkingDelta:
			thinkingBuf.WriteString(ev.Text)
			e.broker.Publish(task.topicID, SSEEvent{
				Type: "delta",
				Data: map[string]any{"messageId": msg.ID, "agentId": agent.ID, "kind": "thinking", "text": ev.Text},
			})
		case runtime.EventToolUse:
			te := store.ToolEvent{
				ID:        ev.ToolUseID,
				Type:      "tool_use",
				ToolName:  ev.ToolName,
				Input:     ev.ToolInput,
				Status:    "pending",
				Timestamp: time.Now().UTC(),
			}
			toolEvents = append(toolEvents, te)
			e.broker.Publish(task.topicID, SSEEvent{
				Type: "tool_event",
				Data: map[string]any{"messageId": msg.ID, "agentId": agent.ID, "event": te},
			})
		case runtime.EventToolResult:
			te := store.ToolEvent{
				ID:        ev.ToolUseID,
				Type:      "tool_result",
				ToolName:  ev.ToolName,
				Output:    ev.ToolOutput,
				Status:    ev.ToolStatus,
				Timestamp: time.Now().UTC(),
			}
			toolEvents = append(toolEvents, te)
			e.broker.Publish(task.topicID, SSEEvent{
				Type: "tool_event",
				Data: map[string]any{"messageId": msg.ID, "agentId": agent.ID, "event": te},
			})
		case runtime.EventUsage:
			usage = &store.Usage{
				InputTokens:  ev.InputTokens,
				OutputTokens: ev.OutputTokens,
				CostUSD:      ev.CostUSD,
			}
		case runtime.EventError:
			errText = ev.Err
		}
	}

	rawReply := contentBuf.String()
	cleanReply, act := ExtractActionBlock(rawReply, agent.ID, allAgents)

	msg.Content = cleanReply
	msg.Thinking = thinkingBuf.String()
	msg.ToolEvents = toolEvents
	msg.Action = act
	msg.Usage = usage
	msg.ErrorText = errText

	if act != nil && act.Action == "ask_human" && strings.TrimSpace(act.Question) != "" {
		opts := act.Options
		if len(opts) == 0 {
			opts = []string{"同意继续", "暂缓调整"}
		}
		msg.Decision = &store.DecisionCard{
			Question:      strings.TrimSpace(act.Question),
			Options:       opts,
			ResumeAgentID: agent.ID,
		}
	}

	switch {
	case ctx.Err() != nil:
		msg.Status = store.StatusInterrupted
	case errText != "":
		msg.Status = store.StatusError
	default:
		msg.Status = store.StatusComplete
	}

	_ = e.store.UpdateMessage(context.Background(), msg)

	watermark := msg.Seq
	if task.trigger.Seq > watermark {
		watermark = task.trigger.Seq
	}
	if msg.Status == store.StatusComplete {
		_ = e.store.UpsertAgentSession(context.Background(), store.AgentSession{
			TopicID:      task.topicID,
			AgentID:      agent.ID,
			CLISessionID: newSessID,
			LastSeenSeq:  watermark,
		})
	}

	e.broker.Publish(task.topicID, SSEEvent{Type: "message_done", Data: msg})
	e.broker.Publish(task.topicID, SSEEvent{Type: "agent_status", Data: map[string]any{"agentId": agent.ID, "status": "idle"}})
	e.broker.Publish(task.topicID, SSEEvent{Type: "scene_updated", Data: map[string]string{"topicId": task.topicID}})

	// Failure bubbles directly to human ("出错了").
	if msg.Status == store.StatusError {
		e.updateTopicStatus(task.topicID, store.TopicError, fmt.Sprintf("%s 执行出错：%s", agent.DisplayName, truncateHeadTail(errText, 60)))
		return
	}
	if msg.Status != store.StatusComplete || ctx.Err() != nil {
		return
	}

	// Quiet DM turn: never triggers public Decision API / handoffs; if the original peer is still
	// running and we haven't already called `peer send` to them, steer our reply straight back.
	if channel == store.ChannelDM {
		if task.replyToAgentID != "" && strings.TrimSpace(msg.Content) != "" {
			e.mu.Lock()
			alreadySent := slot.dmSentTargets[task.replyToAgentID]
			e.mu.Unlock()
			if !alreadySent && e.isAgentActive(task.topicID, task.replyToAgentID) {
				replySteer := fmt.Sprintf(
					"[同伴私聊回复 · 来自 %s (@%s)]\n%s",
					agent.DisplayName, agent.ID, strings.TrimSpace(msg.Content),
				)
				_, _ = e.trySteerActive(task.topicID, task.replyToAgentID, replySteer, msg.Seq)
			}
		}
		e.setIdleIfNoOtherActive(task.topicID, agent.ID, store.TopicNeedsReply, fmt.Sprintf("%s 已回复私聊", agent.DisplayName))
		return
	}

	// Post-completion trigger chain: Layer 1 explicit action -> Layer 2 Decision API (optional) -> quiet close.
	e.handlePostCompletion(task.topicID, agent, msg, allAgents)
}

func (e *Engine) handlePostCompletion(topicID string, speaker store.Agent, reply store.Message, agents []store.Agent) {
	// Layer 1 explicit actions.
	if reply.Action != nil {
		switch reply.Action.Action {
		case "done":
			e.setIdleIfNoOtherActive(topicID, speaker.ID, store.TopicNeedsReply, fmt.Sprintf("%s 已回复，等你查看", speaker.DisplayName))
			return
		case "ask_human":
			note := "等你拍板"
			if reply.Decision != nil && reply.Decision.Question != "" {
				note = "等你拍板：" + truncateHeadTail(reply.Decision.Question, 24)
			}
			e.updateTopicStatus(topicID, store.TopicNeedsReply, note)
			return
		case "handoff":
			if len(reply.Action.Targets) == 0 {
				e.setIdleIfNoOtherActive(topicID, speaker.ID, store.TopicNeedsReply, fmt.Sprintf("%s 已回复", speaker.DisplayName))
				return
			}
			if !e.consumeAutoHop(topicID, reply.Action.Targets[0]) {
				return
			}
			_ = e.dispatchTargets(topicID, reply.Action.Targets[:1], ModeExecute, reply, false, reply.Action.Goal, "", reply.HopDepth+1, "")
			return
		case "parallel":
			if len(reply.Action.Targets) == 0 {
				e.setIdleIfNoOtherActive(topicID, speaker.ID, store.TopicNeedsReply, fmt.Sprintf("%s 已回复", speaker.DisplayName))
				return
			}
			if !e.consumeAutoHop(topicID, reply.Action.Targets[0]) {
				return
			}
			then := reply.Action.ThenNotify
			if then == "" {
				then = "human"
			}
			_ = e.dispatchTargets(topicID, reply.Action.Targets, ModeIdeate, reply, false, reply.Action.Goal, "", reply.HopDepth+1, then)
			return
		}
	}

	// Layer 2 optional post-agent Decision API routing (only when explicitly enabled in settings).
	cfg, _ := e.store.GetDecisionConfig(context.Background())
	if cfg.Enabled && cfg.RouteAfterAgent {
		tp, err := e.store.GetTopic(context.Background(), topicID)
		if err == nil {
			history, _ := e.store.ListMessages(context.Background(), topicID, 0)
			decOut, decErr := e.decider.Decide(context.Background(), cfg, DecisionInput{
				Topic:       tp,
				Agents:      agents,
				History:     history,
				Trigger:     reply,
				TriggerKind: "agent_completed",
			})
			if decErr == nil && decOut.Action == "wake" && len(decOut.Targets) > 0 && decOut.Confidence >= cfg.ConfidenceThreshold {
				if e.consumeAutoHop(topicID, decOut.Targets[0]) {
					note := fmt.Sprintf("Decision API 自动接力（%.2f）：%s", decOut.Confidence, decOut.Reason)
					_ = e.dispatchTargets(topicID, decOut.Targets, decOut.Mode, reply, false, "", note, reply.HopDepth+1, "")
					return
				}
				return
			}
		}
	}

	// Default Layer 1 rule: no action emitted -> quiet close (`done`), zero ping-pong!
	e.setIdleIfNoOtherActive(topicID, speaker.ID, store.TopicNeedsReply, fmt.Sprintf("%s 已回复，等你查看", speaker.DisplayName))
}

func (e *Engine) consumeAutoHop(topicID, nextAgentID string) bool {
	ctx := context.Background()
	cfg, _ := e.store.GetDecisionConfig(ctx)
	maxHops := cfg.MaxAutoHops
	if maxHops <= 0 {
		maxHops = 6
	}
	tp, err := e.store.GetTopic(ctx, topicID)
	if err != nil {
		return false
	}
	if tp.AutoHopsUsed >= maxHops {
		e.emitDecisionCard(
			topicID,
			nextAgentID,
			fmt.Sprintf("本轮已自动接力 %d 步，是否继续让 @%s 推进？", maxHops, nextAgentID),
			[]string{"继续下一轮", "先停在这里"},
			"自动接力步数已达保险丝上限",
		)
		return false
	}
	tp.AutoHopsUsed++
	_, _ = e.store.UpdateTopic(ctx, tp)
	return true
}

func (e *Engine) emitDecisionCard(topicID, resumeAgentID, question string, options []string, note string) {
	msg, err := e.store.CreateMessage(context.Background(), store.Message{
		TopicID:     topicID,
		SenderType:  store.SenderSystem,
		Content:     note,
		RoutingNote: note,
		Status:      store.StatusComplete,
		Decision: &store.DecisionCard{
			Question:      question,
			Options:       options,
			ResumeAgentID: resumeAgentID,
		},
	})
	if err == nil {
		e.broker.Publish(topicID, SSEEvent{Type: "message_created", Data: msg})
	}
	e.updateTopicStatus(topicID, store.TopicNeedsReply, "等你拍板："+truncateHeadTail(question, 22))
}

func (e *Engine) setIdleIfNoOtherActive(topicID, finishingAgentID string, status store.TopicStatus, note string) {
	e.mu.Lock()
	otherBusy := false
	for k, s := range e.slots {
		if k.topicID == topicID && k.agentID != finishingAgentID && s.busy {
			otherBusy = true
			break
		}
	}
	e.mu.Unlock()
	if !otherBusy {
		e.updateTopicStatus(topicID, status, note)
	}
}

func (e *Engine) updateTopicStatus(topicID string, status store.TopicStatus, note string) {
	ctx := context.Background()
	tp, err := e.store.GetTopic(ctx, topicID)
	if err != nil {
		return
	}
	tp.Status = status
	tp.StatusNote = note
	updated, err := e.store.UpdateTopic(ctx, tp)
	if err != nil {
		return
	}
	e.broker.Publish(topicID, SSEEvent{Type: "topic_updated", Data: updated})
}

func (e *Engine) publishSystemNotice(topicID, text string) {
	msg, err := e.store.CreateMessage(context.Background(), store.Message{
		TopicID:    topicID,
		SenderType: store.SenderSystem,
		Content:    text,
		Status:     store.StatusComplete,
	})
	if err != nil {
		return
	}
	e.broker.Publish(topicID, SSEEvent{Type: "message_created", Data: msg})
}

func deriveTitle(content string) string {
	line := strings.TrimSpace(strings.Split(content, "\n")[0])
	runes := []rune(line)
	if len(runes) > 28 {
		return string(runes[:28]) + "…"
	}
	if len(runes) == 0 {
		return "新话题"
	}
	return line
}
