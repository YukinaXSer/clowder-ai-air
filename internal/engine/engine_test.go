package engine

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

type stubDecider struct {
	fn func(ctx context.Context, cfg store.DecisionAPIConfig, in DecisionInput) (DecisionOutput, error)
}

func (s *stubDecider) Decide(ctx context.Context, cfg store.DecisionAPIConfig, in DecisionInput) (DecisionOutput, error) {
	return s.fn(ctx, cfg, in)
}

func setupTestEngine(t *testing.T, handler func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)), decider Decider) (*Engine, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	for _, a := range []store.Agent{
		{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Aliases: []string{"claude", "opus"}, Available: true},
		{ID: "codex", Name: "codex", DisplayName: "Codex", Adapter: "mock", Aliases: []string{"codex", "gpt"}, Available: true},
		{ID: "gemini", Name: "gemini", DisplayName: "Gemini", Adapter: "mock", Aliases: []string{"gemini"}, Available: true},
	} {
		if _, err := st.CreateAgent(ctx, a); err != nil {
			t.Fatalf("create agent: %v", err)
		}
	}

	mock := runtime.NewMockRunner()
	mock.Handler = handler
	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)

	return New(st, reg, decider), st
}

func TestLayer1HandoffAndPingHuman(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	var engRef *Engine
	var topicID string

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		mu.Lock()
		calls = append(calls, req.AgentID)
		callCount := len(calls)
		mu.Unlock()

		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-" + req.AgentID})
		switch {
		case req.AgentID == "claude" && callCount == 1:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "实现完毕，请审校。\n```clowder-action\n{\"action\":\"handoff\",\"targets\":[\"codex\"],\"goal\":\"审校安全边界\"}\n```"})
		case req.AgentID == "codex" && callCount == 2:
			// Simulate `$CLOWDER_BIN ping "刷新窗口选 7 天还是 30 天？"` mid-turn.
			if _, err := engRef.PingHuman(context.Background(), PingHumanInput{
				TopicID:     topicID,
				FromAgentID: "codex",
				Reason:      "刷新窗口选 7 天还是 30 天？",
			}); err != nil {
				t.Errorf("ping human failed: %v", err)
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "发现一处取舍需要拍板：刷新窗口设 7 天还是 30 天？"})
		default:
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已按拍板落地。"})
		}
	}, nil)
	engRef = eng

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "鉴权改造"}, nil)
	topicID = tp.ID
	if tp.Status != store.TopicIdle {
		t.Fatalf("new topic should start idle, got %q", tp.Status)
	}

	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 改鉴权"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	eng.Wait()

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (user + claude + codex), got %d", len(msgs))
	}
	// Action fence must be stripped from visible content.
	if strings.Contains(msgs[1].Content, "clowder-action") {
		t.Fatalf("action fence leaked into visible text: %q", msgs[1].Content)
	}
	if msgs[2].PingReason != "刷新窗口选 7 天还是 30 天？" {
		t.Fatalf("expected pingReason on codex reply, got %q", msgs[2].PingReason)
	}

	tpAfter, _ := st.GetTopic(ctx, tp.ID)
	if tpAfter.Status != store.TopicNeedsReply {
		t.Fatalf("expected topic to be needs_reply after ping, got %q", tpAfter.Status)
	}
	if !strings.Contains(tpAfter.NeedsReplyNote, "Codex @了你") {
		t.Fatalf("expected needsReplyNote to cite Codex, got %q", tpAfter.NeedsReplyNote)
	}
	if tpAfter.UnreadCount != 2 {
		t.Fatalf("expected 2 unread public agent messages (claude + codex), got %d", tpAfter.UnreadCount)
	}

	// Reading the topic clears unreadCount, but does NOT clear active needs_reply.
	tpRead, err := eng.MarkTopicRead(ctx, tp.ID, 0)
	if err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if tpRead.UnreadCount != 0 {
		t.Fatalf("expected unreadCount=0 after mark read, got %d", tpRead.UnreadCount)
	}
	if tpRead.Status != store.TopicNeedsReply {
		t.Fatalf("marking read must not dismiss needs_reply, got %q", tpRead.Status)
	}

	// Human replying clears needs_reply; subsequent normal reply without ping settles to idle!
	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@codex 选 7 天"}); err != nil {
		t.Fatalf("human follow-up: %v", err)
	}
	eng.Wait()

	tpDone, _ := st.GetTopic(ctx, tp.ID)
	if tpDone.Status != store.TopicIdle {
		t.Fatalf("normal reply without ping should settle to idle, got %q (%q)", tpDone.Status, tpDone.StatusNote)
	}
	if tpDone.NeedsReplyNote != "" {
		t.Fatalf("needsReplyNote should be cleared after human reply, got %q", tpDone.NeedsReplyNote)
	}
	if tpDone.UnreadCount != 1 {
		t.Fatalf("expected 1 unread message from codex final reply, got %d", tpDone.UnreadCount)
	}
}

func TestUnreadAndParallelPingPreservation(t *testing.T) {
	var engRef *Engine
	var topicID string

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		if req.AgentID == "claude" {
			// Claude pings human early and finishes quickly.
			_, _ = engRef.PingHuman(context.Background(), PingHumanInput{
				TopicID:     topicID,
				FromAgentID: "claude",
				Reason:      "确认数据库迁移策略",
			})
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "请确认迁移策略。"})
			return
		}
		// Codex takes longer and finishes normally without pinging.
		time.Sleep(40 * time.Millisecond)
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "前端检查无异常。"})
	}, nil)
	engRef = eng

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "并行 Ping 不丢"}, nil)
	topicID = tp.ID

	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude @codex 分别看下"}); err != nil {
		t.Fatalf("post: %v", err)
	}
	eng.Wait()

	// Even though Codex finished last without calling ping, Claude's ping must survive!
	after, _ := st.GetTopic(ctx, tp.ID)
	if after.Status != store.TopicNeedsReply {
		t.Fatalf("expected Claude's ping to be preserved as needs_reply, got %q", after.Status)
	}

	// Dismissing needs_reply returns the topic cleanly to idle.
	dismissed, err := eng.DismissNeedsReply(ctx, tp.ID)
	if err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	if dismissed.Status != store.TopicIdle || dismissed.NeedsReplyNote != "" {
		t.Fatalf("expected idle with empty needsReplyNote after dismiss, got status=%q note=%q", dismissed.Status, dismissed.NeedsReplyNote)
	}

	// Peer DM must not create unread messages or needs_reply.
	if _, err := eng.MarkTopicRead(ctx, tp.ID, 0); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if _, err := eng.SendPeerDM(ctx, PeerDMInput{
		TopicID:     tp.ID,
		FromAgentID: "claude",
		ToAgentID:   "codex",
		Content:     "内部对齐下字段",
	}); err != nil {
		t.Fatalf("peer dm: %v", err)
	}
	eng.Wait()

	afterDM, _ := st.GetTopic(ctx, tp.ID)
	if afterDM.Status != store.TopicIdle {
		t.Fatalf("quiet peer DM must stay idle, got %q", afterDM.Status)
	}
	if afterDM.UnreadCount != 0 {
		t.Fatalf("peer DM must not increment human unreadCount, got %d", afterDM.UnreadCount)
	}
}

func TestLayer1ParallelBarrier(t *testing.T) {
	var mu sync.Mutex
	var order []string

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		if req.AgentID == "codex" {
			time.Sleep(25 * time.Millisecond)
		}
		mu.Lock()
		order = append(order, req.AgentID)
		n := len(order)
		mu.Unlock()

		if req.AgentID == "claude" && n == 1 {
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "兵分两路\n```clowder-action\n{\"action\":\"parallel\",\"targets\":[\"codex\",\"gemini\"],\"goal\":\"各自检查\",\"thenNotify\":\"claude\"}\n```"})
			return
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: req.AgentID + " 完成"})
	}, nil)

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "并行屏障"}, nil)
	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 并行查一下"})
	eng.Wait()

	// Expect claude first, then codex & gemini in parallel, then claude notified last!
	if len(order) != 4 || order[0] != "claude" || order[3] != "claude" {
		t.Fatalf("unexpected barrier order: %v", order)
	}
}

func TestLayer2DecisionAPIFailClosedAndWake(t *testing.T) {
	var confidence float64 = 0.5
	dec := &stubDecider{
		fn: func(ctx context.Context, cfg store.DecisionAPIConfig, in DecisionInput) (DecisionOutput, error) {
			return DecisionOutput{
				Action:     "wake",
				Targets:    []string{"gemini"},
				Mode:       ModeExecute,
				Confidence: confidence,
				Reason:     "暗色模式样式问题",
			}, nil
		},
	}

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已调整暗色对比度"})
	}, dec)

	ctx := context.Background()
	_, _ = st.SaveDecisionConfig(ctx, store.DecisionAPIConfig{
		Enabled:             true,
		BaseURL:             "http://mock",
		ConfidenceThreshold: 0.75,
		MaxAutoHops:         6,
	})
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "样式调整"}, nil)

	// Case 1: confidence 0.50 < 0.75 -> Fail-Closed, zero agent woken.
	_, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "感觉有点怪"})
	if err != nil {
		t.Fatalf("post low conf: %v", err)
	}
	eng.Wait()
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	if len(msgs) != 1 {
		t.Fatalf("expected Fail-Closed (only user msg), got %d messages", len(msgs))
	}

	// Case 2: confidence 0.92 >= 0.75 -> wakes gemini with transparent routingNote.
	confidence = 0.92
	_, err = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "暗色模式文字太暗了"})
	if err != nil {
		t.Fatalf("post high conf: %v", err)
	}
	eng.Wait()
	msgs, _ = st.ListMessages(ctx, tp.ID, 0)
	if len(msgs) != 3 || msgs[2].AgentID != "gemini" || !strings.Contains(msgs[2].RoutingNote, "Decision API") {
		t.Fatalf("expected gemini woken with routingNote, got %+v", msgs)
	}
}

func TestSixHopAutoFuse(t *testing.T) {
	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		next := "codex"
		if req.AgentID == "codex" {
			next = "claude"
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "接力\n```clowder-action\n{\"action\":\"handoff\",\"targets\":[\"" + next + "\"]}\n```"})
	}, nil)

	ctx := context.Background()
	_, _ = st.SaveDecisionConfig(ctx, store.DecisionAPIConfig{MaxAutoHops: 2})
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "保险丝测试"}, nil)
	_, _ = eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 开始"})
	eng.Wait()

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	last := msgs[len(msgs)-1]
	if last.Decision == nil || !strings.Contains(last.Decision.Question, "2 步") {
		t.Fatalf("expected fuse decision card after 2 hops, got last msg: %+v", last)
	}
}

func TestLeadAgentContextPromptInjection(t *testing.T) {
	agents := []store.Agent{
		{ID: "claude", Name: "claude", DisplayName: "林深", Adapter: "claude", Model: "claude-opus-4-6", Available: true},
		{ID: "codex", Name: "codex", DisplayName: "老K", Adapter: "codex", Model: "gpt-5.3-codex", Available: true},
	}
	topic := store.Topic{Title: "方案设计", LeadAgentID: "claude"}

	leadPrompt := BuildSystemPrompt(agents[0], topic, agents, true)
	if !strings.Contains(leadPrompt, "主责（综合执笔人）") || !strings.Contains(leadPrompt, "唯一一份清晰方案") {
		t.Fatalf("expected lead synthesis rules in lead prompt, got:\n%s", leadPrompt)
	}
	if !strings.Contains(leadPrompt, "peer send") {
		t.Fatalf("expected peer DM hint when peerEnabled=true, got:\n%s", leadPrompt)
	}

	peerPrompt := BuildSystemPrompt(agents[1], topic, agents, false)
	if !strings.Contains(peerPrompt, "主责**是 **林深（`claude`）") || !strings.Contains(peerPrompt, "提出明确异议") {
		t.Fatalf("expected peer collaboration & objection rules in peer prompt, got:\n%s", peerPrompt)
	}
	if strings.Contains(peerPrompt, "peer send") {
		t.Fatalf("unexpected peer DM hint when peerEnabled=false")
	}
}

func setupSteerTestEngine(t *testing.T, steerHandler func(ctx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event))) (*Engine, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "steer.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	for _, a := range []store.Agent{
		{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Aliases: []string{"claude"}, Available: true},
		{ID: "codex", Name: "codex", DisplayName: "Codex", Adapter: "mock", Aliases: []string{"codex"}, Available: true},
		{ID: "gemini", Name: "gemini", DisplayName: "Gemini", Adapter: "static_mock", Aliases: []string{"gemini"}, Available: true},
	} {
		if _, err := st.CreateAgent(ctx, a); err != nil {
			t.Fatalf("create agent: %v", err)
		}
	}

	steerMock := runtime.NewMockRunner()
	steerMock.SteerHandler = steerHandler

	staticMock := runtime.NewMockRunner()
	staticMock.Handler = func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		time.Sleep(40 * time.Millisecond)
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "static-reply:" + req.AgentID})
	}

	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", steerMock)
	reg.Register("static_mock", staticMock)

	eng := New(st, reg, nil)
	eng.SetCLIEnv("http://127.0.0.1:3030", "/usr/local/bin/clowder", filepath.Join(t.TempDir(), "instance.db"))
	return eng, st
}

func TestParallelPeerLiveSteerDMAndHumanMidTurnSteer(t *testing.T) {
	claudeReady := make(chan struct{})
	codexReady := make(chan struct{})
	var engRef *Engine
	var topicID string

	eng, st := setupSteerTestEngine(t, func(ctx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-" + req.AgentID})
		if req.AgentID == "claude" {
			close(claudeReady)
			<-codexReady
			// Claude sends a live DM to Codex while both are running.
			res, err := engRef.SendPeerDM(ctx, PeerDMInput{
				TopicID:     topicID,
				FromAgentID: "claude",
				ToAgentID:   "codex",
				Content:     "接口字段用 user_id 还是 uid？",
			})
			if err != nil || res.Delivered != "steered" {
				emit(runtime.Event{Kind: runtime.EventError, Err: "dm to codex failed: " + res.Delivered})
				return
			}
			// Wait for Codex's steered reply DM + human mid-turn steer.
			var gotDM, gotHuman string
			deadline := time.After(3 * time.Second)
			for gotDM == "" || gotHuman == "" {
				select {
				case s := <-steerCh:
					if strings.Contains(s, "同伴私聊") {
						gotDM = s
					}
					if strings.Contains(s, "人类中途补充") {
						gotHuman = s
					}
				case <-deadline:
					emit(runtime.Event{Kind: runtime.EventError, Err: "claude timed out waiting for steers"})
					return
				}
			}
			if !strings.Contains(gotDM, "参考A") || strings.Contains(gotDM, "参考B") ||
				!strings.Contains(gotHuman, "参考B") || strings.Contains(gotHuman, "参考A") ||
				strings.Contains(gotDM+gotHuman, "误匹配") {
				t.Errorf("wrong live context: dm=%q human=%q", gotDM, gotHuman)
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "对齐完成：" + gotDM + " / " + gotHuman})
			return
		}

		if req.AgentID == "codex" {
			close(codexReady)
			select {
			case s := <-steerCh:
				if !strings.Contains(s, "user_id") {
					emit(runtime.Event{Kind: runtime.EventError, Err: "unexpected steer: " + s})
					return
				}
				res, err := engRef.SendPeerDM(ctx, PeerDMInput{
					TopicID:     topicID,
					FromAgentID: "codex",
					ToAgentID:   "claude",
					Content:     "统一用 user_id",
				})
				if err != nil || res.Delivered != "steered" {
					emit(runtime.Event{Kind: runtime.EventError, Err: "dm back failed"})
					return
				}
				emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "后端已按 user_id 落盘"})
			case <-time.After(3 * time.Second):
				emit(runtime.Event{Kind: runtime.EventError, Err: "codex timed out waiting for peer DM"})
			}
		}
	})
	engRef = eng

	ctx := context.Background()
	_, _, data := eng.getCLIEnv()
	writeCommons(t, data, `CREATE VIEW context(content,keywords) AS
		SELECT '参考A','统一用' UNION ALL SELECT '参考B','兼容旧字段'
		UNION ALL SELECT '误匹配','人类中途补充、同伴私聊'`)
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "前后端并行联调"}, nil)
	topicID = tp.ID

	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude @codex 并行开发用户模块"}); err != nil {
		t.Fatalf("post parallel: %v", err)
	}
	<-claudeReady
	<-codexReady

	// Human sends mid-turn steer directly to @claude without waiting for turn end.
	steerRes, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, SenderName: "政东", Content: "@claude 记得兼容旧字段"})
	if err != nil {
		t.Fatalf("human steer post: %v", err)
	}
	if len(steerRes.Routing.SteeredAgentIDs) != 1 || steerRes.Routing.SteeredAgentIDs[0] != "claude" {
		t.Fatalf("expected human message to steer claude, got routing: %+v", steerRes.Routing)
	}

	eng.Wait()

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	var dmCount, publicAgentCount int
	var claudeReply string
	for _, m := range msgs {
		if m.Channel == store.ChannelDM {
			dmCount++
		} else if m.SenderType == store.SenderAgent {
			publicAgentCount++
			if m.AgentID == "claude" {
				claudeReply = m.Content
			}
		}
	}
	if dmCount != 2 {
		t.Fatalf("expected 2 DM messages in dm channel, got %d (msgs=%+v)", dmCount, msgs)
	}
	if publicAgentCount != 2 {
		t.Fatalf("expected 2 public agent replies (zero duplicate turns), got %d", publicAgentCount)
	}
	if !strings.Contains(claudeReply, "统一用 user_id") || !strings.Contains(claudeReply, "兼容旧字段") {
		t.Fatalf("expected claude reply to reflect both peer DM and human steer, got: %q", claudeReply)
	}
}

func TestPeerDMFallbackQueueQuotaAndPrivacy(t *testing.T) {
	eng, st := setupSteerTestEngine(t, func(ctx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok:" + req.AgentID})
	})

	ctx := context.Background()
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "降级与配额"}, nil)

	// 1. Start non-steerable agent (gemini), then send DM while busy -> should degrade to "queued".
	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@gemini 先跑一个耗时任务"}); err != nil {
		t.Fatalf("start gemini: %v", err)
	}
	// Wait briefly for gemini slot to become active.
	deadline := time.Now().Add(500 * time.Millisecond)
	for len(eng.ActiveAgents(tp.ID)) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	dmRes, err := eng.SendPeerDM(ctx, PeerDMInput{
		TopicID:     tp.ID,
		FromAgentID: "claude",
		ToAgentID:   "gemini",
		Content:     "按钮圆角多少？",
	})
	if err != nil {
		t.Fatalf("dm to busy non-steerable agent failed: %v", err)
	}
	if dmRes.Delivered != "queued" && dmRes.Delivered != "woken" {
		t.Fatalf("expected queued/woken fallback for non-steerable adapter, got %q", dmRes.Delivered)
	}
	eng.Wait()

	// Verify gemini's DM reply stayed in ChannelDM, never polluting public timeline.
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	var dmMsgs []store.Message
	for _, m := range msgs {
		if m.Channel == store.ChannelDM {
			dmMsgs = append(dmMsgs, m)
		}
	}
	if len(dmMsgs) < 2 {
		t.Fatalf("expected DM request + quiet DM reply in dm channel, got %d", len(dmMsgs))
	}

	// 2. Verify privacy: codex (uninvolved third agent) must NOT see claude<->gemini DMs in its turn prompt.
	unseen, _ := st.ListMessages(ctx, tp.ID, 0)
	codexPrompt := BuildTurnPrompt(
		store.Agent{ID: "codex", DisplayName: "Codex"},
		map[string]string{"claude": "Claude", "gemini": "Gemini", "codex": "Codex"},
		unseen,
		store.Message{SenderType: store.SenderUser, Content: "查下状态"},
		false, "",
	)
	if strings.Contains(codexPrompt, "按钮圆角多少") {
		t.Fatalf("third-party agent leaked peer DM content:\n%s", codexPrompt)
	}

	// 3. Verify DM quota fuse.
	for i := 1; i < MaxDMsPerTurn; i++ {
		if _, err := eng.SendPeerDM(ctx, PeerDMInput{
			TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "ping",
		}); err != nil {
			t.Fatalf("unexpected error before quota at %d: %v", i, err)
		}
		eng.Wait()
	}
	if _, err := eng.SendPeerDM(ctx, PeerDMInput{
		TopicID: tp.ID, FromAgentID: "claude", ToAgentID: "codex", Content: "overflow",
	}); err == nil || !strings.Contains(err.Error(), "peer DM limit") {
		t.Fatalf("expected DM quota error after %d DMs, got: %v", MaxDMsPerTurn, err)
	}
}

func TestMentionRenamedAgentFollowsNewName(t *testing.T) {
	agents := []store.Agent{
		{ID: "claude", Name: "宪宪", DisplayName: "宪宪", Adapter: "claude", Available: true},
		{ID: "claude2", Name: "Claude", DisplayName: "Claude", Adapter: "claude", Available: true},
	}

	gotRenamed := ResolveExplicitOrFallback("@宪宪 帮忙看看这段代码", store.Topic{}, agents, nil, false)
	if !gotRenamed.Explicit || len(gotRenamed.TargetAgentIDs) != 1 || gotRenamed.TargetAgentIDs[0] != "claude" {
		t.Fatalf("expected @宪宪 to match renamed agent, got %+v", gotRenamed)
	}

	gotOther := ResolveExplicitOrFallback("@Claude 看下另一个问题", store.Topic{}, agents, nil, false)
	if !gotOther.Explicit || len(gotOther.TargetAgentIDs) != 1 || gotOther.TargetAgentIDs[0] != "claude2" {
		t.Fatalf("expected @Claude to match only Claude without colliding on renamed agent's old ID, got %+v", gotOther)
	}
}

func TestSharedWorkspacePromptAndEnv(t *testing.T) {
	self := store.Agent{ID: "solo", Available: true}
	prompt := BuildSystemPrompt(self, store.Topic{}, []store.Agent{self}, true)
	if !strings.Contains(prompt, `"$CLOWDER_BIN" db`) || !strings.Contains(prompt, "私聊、凭证") || strings.Contains(prompt, "peer send") {
		t.Fatalf("unexpected solo CLI instructions: %s", prompt)
	}
	data := filepath.Join(t.TempDir(), "instance.db")
	runs := make(chan runtime.RunRequest, 2)
	eng, st := setupTestEngine(t, func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		runs <- req
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "done"})
	}, nil)
	eng.SetCLIEnv("http://127.0.0.1:3030", "/bin/clowder", data)
	for _, agent := range []string{"claude", "codex"} {
		ctx := t.Context()
		project, err := st.EnsureProject(ctx, agent, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		topic, err := st.CreateTopic(ctx, store.Topic{Title: agent}, []string{project.ID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = eng.PostUserMessage(ctx, PostInput{TopicID: topic.ID, Content: "@" + agent + " hello"}); err != nil {
			t.Fatal(err)
		}
		eng.Wait()
		select {
		case req := <-runs:
			if req.Env["CLOWDER_DATA_PATH"] != data || req.Env["CLOWDER_BIN"] != "/bin/clowder" || req.Cwd != project.Path || !strings.Contains(req.SystemPrompt, "sqlite_schema") {
				t.Fatalf("missing workspace CLI in %s: %v", req.Cwd, req.Env)
			}
		default:
			t.Fatal("agent did not run")
		}
	}
}
