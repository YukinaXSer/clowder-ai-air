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

func TestQueueDeliveryDeferredRecallReorderAndDrain(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "engine-queue.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	releaseA := make(chan struct{})
	startedA := make(chan struct{}, 1)
	var mu sync.Mutex
	var prompts []string

	mock := runtime.NewMockRunner()
	mock.Handler = func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		mu.Lock()
		prompts = append(prompts, req.Prompt)
		callNo := len(prompts)
		mu.Unlock()
		if callNo == 1 {
			select {
			case startedA <- struct{}{}:
			default:
			}
			select {
			case <-releaseA:
			case <-ctx.Done():
				emit(runtime.Event{Kind: runtime.EventDone})
				return
			}
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
		emit(runtime.Event{Kind: runtime.EventDone})
	}

	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)
	_, _ = st.CreateAgent(ctx, store.Agent{ID: "codex", Name: "Codex", DisplayName: "砚砚", Adapter: "mock", Available: true})
	_, _ = st.CreateAgent(ctx, store.Agent{ID: "claude", Name: "Claude", DisplayName: "斑斑", Adapter: "mock", Available: true})
	tp, err := st.CreateTopic(ctx, store.Topic{Title: "队列测试"}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	eng := New(st, reg)

	// 1. Start codex running.
	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@砚砚 第一条任务"}); err != nil {
		t.Fatalf("post 1: %v", err)
	}
	<-startedA

	// 2. While codex is busy, queue two messages for codex and one for idle claude.
	resQ1, err := eng.PostUserMessage(ctx, PostInput{
		TopicID:     tp.ID,
		Content:     "@砚砚 第二条（会被撤回）",
		Attachments: []store.Attachment{{ID: "att1", Name: "shot.png", Path: "/tmp/shot.png", IsImage: true}},
		Delivery:    DeliveryQueue,
	})
	if err != nil || !resQ1.Queued || resQ1.QueuedEntry == nil {
		t.Fatalf("expected q1 queued, got %+v err=%v", resQ1, err)
	}

	resQ2, err := eng.PostUserMessage(ctx, PostInput{
		TopicID:  tp.ID,
		Content:  "@砚砚 第三条（排在后面但会被拖到最前）",
		Delivery: DeliveryQueue,
	})
	if err != nil || !resQ2.Queued || resQ2.QueuedEntry == nil {
		t.Fatalf("expected q2 queued, got %+v err=%v", resQ2, err)
	}

	resQ3, err := eng.PostUserMessage(ctx, PostInput{
		TopicID:  tp.ID,
		Content:  "@砚砚 第四条（会被排在后面）",
		Delivery: DeliveryQueue,
	})
	if err != nil || !resQ3.Queued || resQ3.QueuedEntry == nil {
		t.Fatalf("expected q3 queued, got %+v err=%v", resQ3, err)
	}

	// Verify deferred user messages have NOT polluted messages table yet.
	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	for _, m := range msgs {
		if strings.Contains(m.Content, "第二条") || strings.Contains(m.Content, "第三条") || strings.Contains(m.Content, "第四条") {
			t.Fatalf("deferred queued message unexpectedly materialized early: %q", m.Content)
		}
	}

	// 3. Recall q1 -> returns draft with attachment, leaves zero ghost message.
	delRes, err := eng.DeleteTopicQueueEntry(ctx, tp.ID, resQ1.QueuedEntry.ID, true)
	if err != nil || delRes.Recalled == nil || delRes.Recalled.Content != "@砚砚 第二条（会被撤回）" || len(delRes.Recalled.Attachments) != 1 {
		t.Fatalf("recall q1 failed: %+v err=%v", delRes, err)
	}

	// 4. Reorder remaining [q2, q3] -> [q3, q2].
	snap, err := eng.ReorderTopicQueue(ctx, tp.ID, delRes.Queue.Revision, []string{resQ3.QueuedEntry.ID, resQ2.QueuedEntry.ID})
	if err != nil || len(snap.Items) != 2 || snap.Items[0].ID != resQ3.QueuedEntry.ID {
		t.Fatalf("reorder failed: %+v err=%v", snap, err)
	}

	// 5. Release codex -> q3 must execute before q2!
	close(releaseA)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(prompts)
		mu.Unlock()
		qNow, _ := eng.GetTopicQueue(ctx, tp.ID)
		if n >= 3 && len(qNow.Items) == 0 && len(eng.ActiveAgents(tp.ID)) == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(prompts) < 3 {
		t.Fatalf("expected 3 executed turns, got %d", len(prompts))
	}
	if !strings.Contains(prompts[1], "第四条") || !strings.Contains(prompts[2], "第三条") {
		t.Fatalf("expected reordered execution [第四条 -> 第三条], got:\n#2=%s\n#3=%s", prompts[1], prompts[2])
	}
	// Recalled q1 must never appear in messages.
	msgs, _ = st.ListMessages(ctx, tp.ID, 0)
	for _, m := range msgs {
		if strings.Contains(m.Content, "第二条") {
			t.Fatalf("recalled message leaked into messages table: %+v", m)
		}
	}
}

func TestQueuePerTargetDispatchAndCancelKeepQueue(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "engine-queue-dispatch.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	startedSteer := make(chan struct{}, 1)
	steeredCh := make(chan string, 2)
	releaseSteer := make(chan struct{})

	steerMock := runtime.NewMockRunner()
	steerMock.SteerHandler = func(ctx context.Context, req runtime.RunRequest, steerCh <-chan string, emit func(runtime.Event)) {
		select {
		case startedSteer <- struct{}{}:
		default:
		}
		select {
		case s := <-steerCh:
			steeredCh <- s
		case <-releaseSteer:
		case <-ctx.Done():
			emit(runtime.Event{Kind: runtime.EventDone})
			return
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "steered-ok"})
		emit(runtime.Event{Kind: runtime.EventDone})
	}

	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", steerMock)
	_, _ = st.CreateAgent(ctx, store.Agent{ID: "codex", Name: "Codex", DisplayName: "砚砚", Adapter: "mock", Available: true})
	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "dispatch-test"}, nil)
	eng := New(st, reg)

	// Start codex turn.
	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@砚砚 长任务"}); err != nil {
		t.Fatalf("post 1: %v", err)
	}
	<-startedSteer

	// Queue two messages.
	q1, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@砚砚 立刻补充约束", Delivery: DeliveryQueue})
	if err != nil || !q1.Queued {
		t.Fatalf("queue 1: %+v err=%v", q1, err)
	}
	q2, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@砚砚 留着待会儿做", Delivery: DeliveryQueue})
	if err != nil || !q2.Queued {
		t.Fatalf("queue 2: %+v err=%v", q2, err)
	}

	// Dispatch q1 with steer mode -> codex receives steer, q1 removed, q2 stays queued.
	disp, err := eng.DispatchTopicQueueEntry(ctx, tp.ID, q1.QueuedEntry.ID, DispatchQueueInput{
		Targets: []DispatchTargetAction{{AgentID: "codex", Mode: DispatchModeSteer}},
	})
	if err != nil || len(disp.SteeredIDs) != 1 || disp.SteeredIDs[0] != "codex" {
		t.Fatalf("dispatch steer failed: %+v err=%v", disp, err)
	}
	select {
	case s := <-steeredCh:
		if !strings.Contains(s, "立刻补充约束") {
			t.Fatalf("unexpected steer payload: %q", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for steered payload")
	}

	// Wait for codex to finish, or start a paused state and test CancelRunningKeepQueue.
	_, err = eng.SetTopicQueuePaused(ctx, tp.ID, true, "手动暂停")
	if err != nil {
		t.Fatalf("pause: %v", err)
	}
	// CancelRunningKeepQueue keeps q2 intact and paused.
	eng.CancelRunningKeepQueue(tp.ID, "")
	qs, err := eng.GetTopicQueue(ctx, tp.ID)
	if err != nil || !qs.Paused || len(qs.Items) != 1 || qs.Items[0].ID != q2.QueuedEntry.ID {
		t.Fatalf("expected q2 preserved and paused, got %+v err=%v", qs, err)
	}
	close(releaseSteer)
}
