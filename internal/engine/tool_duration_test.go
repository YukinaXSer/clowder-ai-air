package engine

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestMergeTimeIntervalsMS(t *testing.T) {
	ms := func(v int64) time.Duration { return time.Duration(v) * time.Millisecond }
	tests := []struct {
		name      string
		intervals []timeInterval
		clampEnd  time.Duration
		want      int64
	}{
		{
			name:     "empty",
			clampEnd: ms(1000),
			want:     0,
		},
		{
			name:      "serial disjoint intervals",
			intervals: []timeInterval{{ms(100), ms(350)}, {ms(500), ms(900)}},
			clampEnd:  ms(1000),
			want:      650,
		},
		{
			name:      "partially overlapping parallel intervals",
			intervals: []timeInterval{{ms(100), ms(500)}, {ms(300), ms(700)}},
			clampEnd:  ms(1000),
			want:      600,
		},
		{
			name:      "nested parallel intervals unordered",
			intervals: []timeInterval{{ms(200), ms(400)}, {ms(100), ms(800)}, {ms(250), ms(350)}},
			clampEnd:  ms(1000),
			want:      700,
		},
		{
			name: "three-way heavy overlap never exceeds wall",
			intervals: []timeInterval{
				{ms(100), ms(600)},
				{ms(120), ms(620)},
				{ms(150), ms(650)},
			},
			clampEnd: ms(800),
			want:     550,
		},
		{
			name:      "touching intervals merge cleanly",
			intervals: []timeInterval{{ms(100), ms(300)}, {ms(300), ms(600)}},
			clampEnd:  ms(1000),
			want:      500,
		},
		{
			name:      "clamped to [0, clampEnd] and ignores invalid",
			intervals: []timeInterval{{ms(-50), ms(200)}, {ms(900), ms(1500)}, {ms(500), ms(400)}, {ms(300), ms(300)}},
			clampEnd:  ms(1000),
			want:      300,
		},
		{
			name:      "sub-millisecond intervals accumulate before truncation",
			intervals: []timeInterval{{0, 600 * time.Microsecond}, {ms(2), ms(2) + 600*time.Microsecond}},
			clampEnd:  ms(10),
			want:      1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := mergeTimeIntervalsMS(tc.intervals, tc.clampEnd); got != tc.want {
				t.Fatalf("mergeTimeIntervalsMS() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestTurnRunnerToolDurationUnionAndAPIDuration(t *testing.T) {
	t.Run("parallel and serial tools record union duration without exceeding wall", func(t *testing.T) {
		eng, st := setupTestEngine(t, func(_ context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
			emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "sess-union"})
			// Serial tool 1: ~40ms
			emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: "t1", ToolName: "bash"})
			time.Sleep(40 * time.Millisecond)
			emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: "t1", ToolName: "bash", ToolStatus: "ok"})

			// Two overlapping parallel tools: t2 starts, 20ms later t3 starts, 40ms later t2 ends, 20ms later t3 ends.
			// Sum of individual tool durations ~= 40 + 60 + 60 = 160ms; union ~= 40 + 80 = 120ms.
			emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: "t2", ToolName: "bash"})
			time.Sleep(20 * time.Millisecond)
			emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: "t3", ToolName: "bash"})
			time.Sleep(40 * time.Millisecond)
			emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: "t2", ToolName: "bash", ToolStatus: "ok"})
			time.Sleep(20 * time.Millisecond)
			emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: "t3", ToolName: "bash", ToolStatus: "ok"})

			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "all done"})
			emit(runtime.Event{Kind: runtime.EventUsage, OutputTokens: 200})
		})

		ctx := context.Background()
		tp, err := st.CreateTopic(ctx, store.Topic{Title: "union-test"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude run tools"}); err != nil {
			t.Fatal(err)
		}
		msg := waitForAgentCompleteMsg(t, st, tp.ID)
		if msg.Usage == nil {
			t.Fatal("expected usage on completed message")
		}
		var sumTools int64
		for _, ev := range msg.ToolEvents {
			if ev.Type == "tool_result" {
				sumTools += ev.DurationMS
			}
		}
		if msg.Usage.ToolDurationMS <= 0 {
			t.Fatalf("expected positive ToolDurationMS, got %+v", msg.Usage)
		}
		if msg.Usage.ToolDurationMS >= sumTools {
			t.Fatalf("expected union ToolDurationMS (%d) < naive sum (%d)", msg.Usage.ToolDurationMS, sumTools)
		}
		if msg.Usage.ToolDurationMS > msg.Usage.DurationMS {
			t.Fatalf("ToolDurationMS (%d) must not exceed DurationMS (%d)", msg.Usage.ToolDurationMS, msg.Usage.DurationMS)
		}
		if msg.Usage.APIDurationMS != 0 {
			t.Fatalf("expected APIDurationMS=0 for non-reporting adapter, got %d", msg.Usage.APIDurationMS)
		}
	})

	t.Run("preserves adapter DurationMS and accumulates APIDurationMS across attempts", func(t *testing.T) {
		var calls atomic.Int32
		eng, st := setupTestEngine(t, func(_ context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
			n := calls.Add(1)
			emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "sess-api"})
			if n == 1 {
				// Empty reply triggers one automatic retry attempt.
				emit(runtime.Event{Kind: runtime.EventUsage, OutputTokens: 10, DurationMS: 3000, APIDurationMS: 1200})
				return
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "recovered reply"})
			emit(runtime.Event{Kind: runtime.EventUsage, OutputTokens: 190, DurationMS: 5000, APIDurationMS: 2300})
		})

		ctx := context.Background()
		tp, err := st.CreateTopic(ctx, store.Topic{Title: "api-dur-test"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude say hi"}); err != nil {
			t.Fatal(err)
		}
		msg := waitForAgentCompleteMsg(t, st, tp.ID)
		if msg.Usage == nil {
			t.Fatal("expected usage on completed message")
		}
		if msg.Usage.DurationMS != 8000 || msg.Usage.APIDurationMS != 3500 {
			t.Fatalf("got DurationMS=%d APIDurationMS=%d, want 8000 and 3500", msg.Usage.DurationMS, msg.Usage.APIDurationMS)
		}
		if msg.Usage.ToolDurationMS != 0 {
			t.Fatalf("expected ToolDurationMS=0 on no-tool turn, got %d", msg.Usage.ToolDurationMS)
		}
	})
}

func waitForAgentCompleteMsg(t *testing.T, st *store.Store, topicID string) store.Message {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		msgs, err := st.ListMessages(context.Background(), topicID, 0)
		if err == nil {
			for i := len(msgs) - 1; i >= 0; i-- {
				if msgs[i].SenderType == store.SenderAgent && msgs[i].Status == store.StatusComplete {
					return msgs[i]
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for completed agent message in topic %s", topicID)
	return store.Message{}
}
