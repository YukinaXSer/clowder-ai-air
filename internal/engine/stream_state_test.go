package engine

import (
	"context"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestStreamingHydrationAndPersistenceMidTurn(t *testing.T) {
	midTurnReady := make(chan struct{})
	releaseTurn := make(chan struct{})

	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "s-stream"})
		emit(runtime.Event{Kind: runtime.EventThinkingDelta, Text: "先定位问题"})
		emit(runtime.Event{Kind: runtime.EventToolUse, ToolUseID: "tool-1", ToolName: "Read", ToolInput: `{"file_path":"a.go"}`})
		exit0 := 0
		emit(runtime.Event{Kind: runtime.EventToolResult, ToolUseID: "tool-1", ToolName: "Read", ToolOutput: "ok", ToolStatus: "ok", ToolExitCode: &exit0})
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "已经定位到一半"})
		close(midTurnReady)

		select {
		case <-releaseTurn:
		case <-ctx.Done():
			return
		}
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "，修复完成。"})
	})

	ctx := context.Background()
	tp, err := st.CreateTopic(ctx, store.Topic{Title: "切换话题保留流"}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}

	if _, err := eng.PostUserMessage(ctx, PostInput{TopicID: tp.ID, Content: "@claude 开始排查"}); err != nil {
		t.Fatalf("post: %v", err)
	}

	select {
	case <-midTurnReady:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for mid-turn state")
	}

	// 1. HydrateStreamingMessages returns full in-memory progress immediately.
	rawMsgs, err := st.ListMessages(ctx, tp.ID, 0)
	if err != nil {
		t.Fatalf("list raw messages: %v", err)
	}
	eng.HydrateStreamingMessages(tp.ID, rawMsgs)
	if len(rawMsgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(rawMsgs))
	}
	live := rawMsgs[1]
	if live.Status != store.StatusStreaming {
		t.Fatalf("expected streaming status, got %q", live.Status)
	}
	if live.Content != "已经定位到一半" {
		t.Fatalf("expected hydrated partial content, got %q", live.Content)
	}
	if live.Thinking != "先定位问题" {
		t.Fatalf("expected hydrated thinking, got %q", live.Thinking)
	}
	if len(live.ToolEvents) != 3 {
		t.Fatalf("expected 3 hydrated toolEvents (thinking + tool_use + tool_result), got %d: %+v", len(live.ToolEvents), live.ToolEvents)
	}
	if live.StreamRev <= 0 {
		t.Fatalf("expected positive streamRev, got %d", live.StreamRev)
	}

	// 2. FlushActiveStreams persists partial progress into SQLite before completion.
	eng.FlushActiveStreams()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		persisted, pErr := st.ListMessages(ctx, tp.ID, 0)
		if pErr == nil && len(persisted) == 2 && len(persisted[1].ToolEvents) == 3 && persisted[1].Thinking == "先定位问题" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	persisted, err := st.ListMessages(ctx, tp.ID, 0)
	if err != nil {
		t.Fatalf("list persisted: %v", err)
	}
	if persisted[1].Thinking != "先定位问题" || len(persisted[1].ToolEvents) != 3 {
		t.Fatalf("expected flushed SQLite progress, got thinking=%q tools=%+v", persisted[1].Thinking, persisted[1].ToolEvents)
	}

	close(releaseTurn)
	eng.Wait()

	// 3. After completion, stream buffer is cleaned up and message is finalized.
	finalMsgs, err := st.ListMessages(ctx, tp.ID, 0)
	if err != nil {
		t.Fatalf("list final: %v", err)
	}
	eng.HydrateStreamingMessages(tp.ID, finalMsgs)
	if finalMsgs[1].Status != store.StatusComplete || finalMsgs[1].Content != "已经定位到一半，修复完成。" {
		t.Fatalf("unexpected finalized message: %+v", finalMsgs[1])
	}
	if finalMsgs[1].StreamRev != 0 {
		t.Fatalf("expected completed message streamRev=0, got %d", finalMsgs[1].StreamRev)
	}
}
