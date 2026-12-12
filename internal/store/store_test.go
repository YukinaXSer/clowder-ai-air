package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestStoreCoreLifecycle(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	if err := s.SeedDefaultAgents(ctx); err != nil {
		t.Fatalf("seed agents: %v", err)
	}
	agents, err := s.ListAgents(ctx)
	if err != nil || len(agents) != 3 {
		t.Fatalf("expected 3 seeded agents, got %d, err=%v", len(agents), err)
	}

	// Seeding again is idempotent.
	if err := s.SeedDefaultAgents(ctx); err != nil {
		t.Fatalf("seed agents idempotent: %v", err)
	}

	th, err := s.CreateThread(ctx, Thread{
		Title:             "API 重构",
		ProjectPath:       "/tmp/demo",
		PreferredAgentIDs: []string{"claude"},
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	m1, err := s.CreateMessage(ctx, Message{
		ThreadID:   th.ID,
		SenderType: SenderUser,
		Content:    "@claude 帮我梳理模块边界",
		Status:     StatusComplete,
	})
	if err != nil || m1.Seq != 1 {
		t.Fatalf("m1 seq expected 1, got %d, err=%v", m1.Seq, err)
	}

	m2, err := s.CreateMessage(ctx, Message{
		ThreadID:   th.ID,
		SenderType: SenderAgent,
		AgentID:    "claude",
		Content:    "思考中...",
		Status:     StatusStreaming,
	})
	if err != nil || m2.Seq != 2 {
		t.Fatalf("m2 seq expected 2, got %d, err=%v", m2.Seq, err)
	}

	// Simulate crash recovery.
	n, err := s.MarkInterruptedStreamingMessages(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 interrupted message, got %d, err=%v", n, err)
	}
	msgs, err := s.ListMessages(ctx, th.ID, 1)
	if err != nil || len(msgs) != 1 || msgs[0].Status != StatusInterrupted {
		t.Fatalf("unexpected incremental messages: %+v, err=%v", msgs, err)
	}

	// Agent session watermark should only advance monotonically.
	if err := s.UpsertAgentSession(ctx, AgentSession{ThreadID: th.ID, AgentID: "claude", CLISessionID: "sess-1", LastSeenSeq: 2}); err != nil {
		t.Fatalf("upsert session: %v", err)
	}
	if err := s.UpsertAgentSession(ctx, AgentSession{ThreadID: th.ID, AgentID: "claude", CLISessionID: "", LastSeenSeq: 1}); err != nil {
		t.Fatalf("upsert session lower seq: %v", err)
	}
	sess, err := s.GetAgentSession(ctx, th.ID, "claude")
	if err != nil || sess.CLISessionID != "sess-1" || sess.LastSeenSeq != 2 {
		t.Fatalf("unexpected session: %+v, err=%v", sess, err)
	}

	// Memories.
	if _, err := s.PutMemory(ctx, Memory{Scope: "global", Key: "style", Content: "极简优先"}); err != nil {
		t.Fatalf("put memory: %v", err)
	}
	mems, err := s.ListMemories(ctx, "global", "thread:"+th.ID)
	if err != nil || len(mems) != 1 || mems[0].Content != "极简优先" {
		t.Fatalf("unexpected memories: %+v, err=%v", mems, err)
	}
}
