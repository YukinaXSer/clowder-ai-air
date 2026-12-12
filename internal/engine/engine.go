package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

const (
	MaxQueueDepth     = 5
	MaxA2ADepth       = 12
	PingPongWarnAt    = 2
	PingPongStopAt    = 4
	SubstantiveMinLen = 200
)

var ErrQueueFull = errors.New("agent queue is full")

type PostInput struct {
	ThreadID string `json:"threadId"`
	Content  string `json:"content"`
}

type PostResult struct {
	Message store.Message   `json:"message"`
	Routing RoutingDecision `json:"routing"`
}

type slotKey struct {
	threadID string
	agentID  string
}

type queuedTask struct {
	threadID        string
	agentID         string
	trigger         store.Message
	critique        bool
	pingPongWarning bool
	done            chan struct{} // optional barrier for serial chains
}

type agentSlot struct {
	queue  []queuedTask
	active context.CancelFunc
	busy   bool
}

type pingPongState struct {
	pairKey string
	streak  int
}

// Engine is the single orchestrator for routing, slot execution, A2A handoff, and SSE events.
type Engine struct {
	store   *store.Store
	runners *runtime.Registry
	broker  *Broker

	mu       sync.Mutex
	slots    map[slotKey]*agentSlot
	pingPong map[string]*pingPongState // keyed by threadID
	wg       sync.WaitGroup            // tracks active slot workers for graceful shutdown/tests
}

func New(st *store.Store, runners *runtime.Registry) *Engine {
	return &Engine{
		store:    st,
		runners:  runners,
		broker:   NewBroker(),
		slots:    map[slotKey]*agentSlot{},
		pingPong: map[string]*pingPongState{},
	}
}

func (e *Engine) Broker() *Broker {
	return e.broker
}

// Wait blocks until all currently queued/running agent tasks finish (useful for tests & shutdown).
func (e *Engine) Wait() {
	e.wg.Wait()
}

// ActiveAgents returns agent IDs currently busy in the given thread.
func (e *Engine) ActiveAgents(threadID string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []string
	for k, s := range e.slots {
		if k.threadID == threadID && s.busy {
			out = append(out, k.agentID)
		}
	}
	return out
}

func (e *Engine) PreviewRouting(ctx context.Context, threadID, content string) (RoutingDecision, error) {
	th, err := e.store.GetThread(ctx, threadID)
	if err != nil {
		return RoutingDecision{}, err
	}
	agents, err := e.store.ListAgents(ctx)
	if err != nil {
		return RoutingDecision{}, err
	}
	history, err := e.store.ListMessages(ctx, threadID, 0)
	if err != nil {
		return RoutingDecision{}, err
	}
	return ResolveUserRouting(content, th, agents, history), nil
}

func (e *Engine) PostUserMessage(ctx context.Context, in PostInput) (PostResult, error) {
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return PostResult{}, errors.New("message content cannot be empty")
	}

	th, err := e.store.GetThread(ctx, in.ThreadID)
	if err != nil {
		return PostResult{}, err
	}
	agents, err := e.store.ListAgents(ctx)
	if err != nil {
		return PostResult{}, err
	}
	history, err := e.store.ListMessages(ctx, in.ThreadID, 0)
	if err != nil {
		return PostResult{}, err
	}

	routing := ResolveUserRouting(content, th, agents, history)

	userMsg, err := e.store.CreateMessage(ctx, store.Message{
		ThreadID:   in.ThreadID,
		SenderType: store.SenderUser,
		Content:    content,
		Status:     store.StatusComplete,
	})
	if err != nil {
		return PostResult{}, err
	}

	// Auto-title on first user message when thread still has default title.
	if len(history) == 0 && (th.Title == "" || th.Title == "新对话") {
		th.Title = deriveTitle(content)
		_, _ = e.store.UpdateThread(ctx, th)
	}

	// Reset ping-pong streak whenever the human speaks.
	e.mu.Lock()
	delete(e.pingPong, in.ThreadID)
	e.mu.Unlock()

	e.broker.Publish(in.ThreadID, SSEEvent{
		Type: "message_created",
		Data: userMsg,
	})

	if len(routing.TargetAgentIDs) == 0 {
		return PostResult{Message: userMsg, Routing: routing}, nil
	}

	if routing.Mode == ModeExecute && len(routing.TargetAgentIDs) > 1 {
		// Serial chain: each agent waits for the previous agent to finish so it sees the reply.
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			for _, agentID := range routing.TargetAgentIDs {
				done := make(chan struct{})
				if err := e.enqueue(queuedTask{
					threadID: in.ThreadID,
					agentID:  agentID,
					trigger:  userMsg,
					critique: routing.Critique,
					done:     done,
				}); err != nil {
					e.publishSystemNotice(in.ThreadID, fmt.Sprintf("@%s 队列已满，未入队", agentID))
					continue
				}
				<-done
			}
		}()
	} else {
		// Parallel or single target.
		for _, agentID := range routing.TargetAgentIDs {
			if err := e.enqueue(queuedTask{
				threadID: in.ThreadID,
				agentID:  agentID,
				trigger:  userMsg,
				critique: routing.Critique,
			}); err != nil {
				return PostResult{}, err
			}
		}
	}

	return PostResult{Message: userMsg, Routing: routing}, nil
}

// Cancel stops running agent(s) and clears their pending queues.
// If agentID is empty, cancels all agents in the thread.
func (e *Engine) Cancel(threadID, agentID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for k, s := range e.slots {
		if k.threadID != threadID {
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
}

func (e *Engine) enqueue(task queuedTask) error {
	key := slotKey{threadID: task.threadID, agentID: task.agentID}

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
		e.mu.Unlock()

		e.executeTask(runCtx, task)
		cancel()
		if task.done != nil {
			close(task.done)
		}
	}
}

func (e *Engine) executeTask(ctx context.Context, task queuedTask) {
	agent, err := e.store.GetAgent(ctx, task.agentID)
	if err != nil {
		e.publishSystemNotice(task.threadID, fmt.Sprintf("未找到 Agent %q", task.agentID))
		return
	}
	th, err := e.store.GetThread(ctx, task.threadID)
	if err != nil {
		return
	}
	runner, err := e.runners.Get(agent.Adapter)
	if err != nil {
		e.publishSystemNotice(task.threadID, err.Error())
		return
	}

	allAgents, _ := e.store.ListAgents(ctx)
	agentNames := map[string]string{}
	for _, a := range allAgents {
		agentNames[a.ID] = a.DisplayName
	}

	sess, _ := e.store.GetAgentSession(ctx, task.threadID, agent.ID)
	afterSeq := sess.LastSeenSeq
	if sess.CLISessionID == "" {
		afterSeq = 0
	}
	unseen, _ := e.store.ListMessages(ctx, task.threadID, afterSeq)

	allMems, _ := e.store.ListMemories(ctx, "global", "agent:"+agent.ID, "thread:"+task.threadID)
	var threadMems []store.Memory
	for _, m := range allMems {
		if m.Scope == "thread:"+task.threadID {
			threadMems = append(threadMems, m)
		}
	}

	sysPrompt := BuildSystemPrompt(agent, allAgents, allMems)
	turnPrompt := BuildTurnPrompt(agent, agentNames, unseen, task.trigger, threadMems, task.critique, task.pingPongWarning)

	// Create streaming placeholder message.
	msg, err := e.store.CreateMessage(context.Background(), store.Message{
		ThreadID:         task.threadID,
		SenderType:       store.SenderAgent,
		AgentID:          agent.ID,
		Status:           store.StatusStreaming,
		TriggerMessageID: task.trigger.ID,
		A2ADepth:         task.trigger.A2ADepth,
	})
	if err != nil {
		return
	}

	e.broker.Publish(task.threadID, SSEEvent{
		Type: "agent_status",
		Data: map[string]any{"agentId": agent.ID, "status": "working", "messageId": msg.ID},
	})
	e.broker.Publish(task.threadID, SSEEvent{
		Type: "message_created",
		Data: msg,
	})

	events, runErr := runner.Run(ctx, runtime.RunRequest{
		AgentID:      agent.ID,
		Model:        agent.Model,
		Cwd:          th.ProjectPath,
		SessionID:    sess.CLISessionID,
		SystemPrompt: sysPrompt,
		Prompt:       turnPrompt,
	})
	if runErr != nil {
		msg.Status = store.StatusError
		msg.ErrorText = runErr.Error()
		_ = e.store.UpdateMessage(context.Background(), msg)
		e.broker.Publish(task.threadID, SSEEvent{Type: "message_done", Data: msg})
		e.broker.Publish(task.threadID, SSEEvent{
			Type: "agent_status",
			Data: map[string]any{"agentId": agent.ID, "status": "idle"},
		})
		return
	}

	var (
		contentBuf  strings.Builder
		thinkingBuf strings.Builder
		toolEvents  []store.ToolEvent
		usedTool    bool
		newSessID   = sess.CLISessionID
		usage       *store.Usage
		errText     string
	)

	for ev := range events {
		switch ev.Kind {
		case runtime.EventSessionInit:
			if ev.SessionID != "" {
				newSessID = ev.SessionID
			}
		case runtime.EventTextDelta:
			contentBuf.WriteString(ev.Text)
			e.broker.Publish(task.threadID, SSEEvent{
				Type: "delta",
				Data: map[string]any{"messageId": msg.ID, "agentId": agent.ID, "kind": "text", "text": ev.Text},
			})
		case runtime.EventThinkingDelta:
			thinkingBuf.WriteString(ev.Text)
			e.broker.Publish(task.threadID, SSEEvent{
				Type: "delta",
				Data: map[string]any{"messageId": msg.ID, "agentId": agent.ID, "kind": "thinking", "text": ev.Text},
			})
		case runtime.EventToolUse:
			usedTool = true
			te := store.ToolEvent{
				ID:        ev.ToolUseID,
				Type:      "tool_use",
				ToolName:  ev.ToolName,
				Input:     ev.ToolInput,
				Status:    "pending",
				Timestamp: time.Now().UTC(),
			}
			toolEvents = append(toolEvents, te)
			e.broker.Publish(task.threadID, SSEEvent{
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
			e.broker.Publish(task.threadID, SSEEvent{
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

	msg.Content = contentBuf.String()
	msg.Thinking = thinkingBuf.String()
	msg.ToolEvents = toolEvents
	msg.Usage = usage
	msg.ErrorText = errText

	switch {
	case ctx.Err() != nil:
		msg.Status = store.StatusInterrupted
	case errText != "":
		msg.Status = store.StatusError
	default:
		msg.Status = store.StatusComplete
	}

	_ = e.store.UpdateMessage(context.Background(), msg)

	// Advance session watermark so future turns only send incremental cross-cat context.
	watermark := msg.Seq
	if task.trigger.Seq > watermark {
		watermark = task.trigger.Seq
	}
	if msg.Status == store.StatusComplete {
		_ = e.store.UpsertAgentSession(context.Background(), store.AgentSession{
			ThreadID:     task.threadID,
			AgentID:      agent.ID,
			CLISessionID: newSessID,
			LastSeenSeq:  watermark,
		})
	}

	e.broker.Publish(task.threadID, SSEEvent{Type: "message_done", Data: msg})
	e.broker.Publish(task.threadID, SSEEvent{
		Type: "agent_status",
		Data: map[string]any{"agentId": agent.ID, "status": "idle"},
	})

	// Trigger A2A line-start mentions only after successful completion.
	if msg.Status == store.StatusComplete && ctx.Err() == nil {
		e.handleA2A(task.threadID, agent.ID, msg, allAgents, usedTool)
	}
}

func (e *Engine) handleA2A(threadID, speakerID string, reply store.Message, agents []store.Agent, usedTool bool) {
	targets := ParseA2ALineStartMentions(reply.Content, speakerID, agents)
	if len(targets) == 0 {
		return
	}

	nextDepth := reply.A2ADepth + 1
	if nextDepth > MaxA2ADepth {
		e.publishSystemNotice(threadID, fmt.Sprintf("A2A 接力达到最大深度（%d），已自动停止。", MaxA2ADepth))
		return
	}

	substantive := usedTool || utf8.RuneCountInString(strings.TrimSpace(reply.Content)) > SubstantiveMinLen

	for _, targetID := range targets {
		warn, stop := e.checkPingPong(threadID, speakerID, targetID, substantive)
		if stop {
			e.publishSystemNotice(threadID, fmt.Sprintf("检测到 @%s ↔ @%s 连续无实质进展往返，已自动截断 A2A 接力。", speakerID, targetID))
			continue
		}

		e.broker.Publish(threadID, SSEEvent{
			Type: "a2a_handoff",
			Data: map[string]any{
				"fromAgentId": speakerID,
				"toAgentId":   targetID,
				"messageId":   reply.ID,
				"depth":       nextDepth,
			},
		})

		a2aTrigger := reply
		a2aTrigger.A2ADepth = nextDepth
		if err := e.enqueue(queuedTask{
			threadID:        threadID,
			agentID:         targetID,
			trigger:         a2aTrigger,
			pingPongWarning: warn,
		}); err != nil {
			e.publishSystemNotice(threadID, fmt.Sprintf("A2A 交接 @%s 失败：%v", targetID, err))
		}
	}
}

func (e *Engine) checkPingPong(threadID, a, b string, substantive bool) (warn bool, stop bool) {
	pair := a + ":" + b
	if b < a {
		pair = b + ":" + a
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.pingPong[threadID]
	if st == nil || st.pairKey != pair {
		e.pingPong[threadID] = &pingPongState{pairKey: pair, streak: 1}
		return false, false
	}
	if substantive {
		st.streak = 1
		return false, false
	}
	st.streak++
	if st.streak >= PingPongStopAt {
		return false, true
	}
	return st.streak >= PingPongWarnAt, false
}

func (e *Engine) publishSystemNotice(threadID, text string) {
	msg, err := e.store.CreateMessage(context.Background(), store.Message{
		ThreadID:   threadID,
		SenderType: store.SenderSystem,
		Content:    text,
		Status:     store.StatusComplete,
	})
	if err != nil {
		return
	}
	e.broker.Publish(threadID, SSEEvent{Type: "message_created", Data: msg})
}

func deriveTitle(content string) string {
	line := strings.TrimSpace(strings.Split(content, "\n")[0])
	runes := []rune(line)
	if len(runes) > 28 {
		return string(runes[:28]) + "…"
	}
	if len(runes) == 0 {
		return "新对话"
	}
	return line
}
