package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestStoreTopicProjectsAndSettings(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "clowder.db"))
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
	// Verify avatar round-trip persistence.
	updatedAg, err := s.UpdateAgent(ctx, Agent{
		ID:          agents[0].ID,
		Name:        "lin",
		DisplayName: "林深",
		Avatar:      "emoji:🧭",
		Color:       "#c96442",
		Adapter:     "claude",
		Model:       "claude-opus-4-6",
		Available:   true,
	})
	if err != nil || updatedAg.Avatar != "emoji:🧭" || updatedAg.Model != "claude-opus-4-6" {
		t.Fatalf("avatar round-trip failed: %+v, err=%v", updatedAg, err)
	}

	p1, err := s.EnsureProject(ctx, "clowder-ai", "/tmp/clowder-ai")
	if err != nil {
		t.Fatalf("ensure p1: %v", err)
	}
	p2, err := s.EnsureProject(ctx, "heinote", "/tmp/heinote")
	if err != nil {
		t.Fatalf("ensure p2: %v", err)
	}
	// Idempotent by path.
	p1Again, err := s.EnsureProject(ctx, "", "/tmp/clowder-ai")
	if err != nil || p1Again.ID != p1.ID {
		t.Fatalf("expected idempotent project, got %+v vs %+v", p1Again, p1)
	}

	tp, err := s.CreateTopic(ctx, Topic{
		Title:  "跨端离线同步",
		Status: TopicWorking,
	}, []string{p1.ID, p2.ID})
	if err != nil || len(tp.Projects) != 2 {
		t.Fatalf("expected 2 attached projects, got %+v, err=%v", tp.Projects, err)
	}

	m1, err := s.CreateMessage(ctx, Message{
		TopicID:    tp.ID,
		SenderType: SenderUser,
		SenderName: "政东",
		Content:    "@claude 改鉴权",
		Status:     StatusComplete,
	})
	if err != nil || m1.Seq != 1 {
		t.Fatalf("m1 seq expected 1, got %d, err=%v", m1.Seq, err)
	}

	m2, err := s.CreateMessage(ctx, Message{
		TopicID:    tp.ID,
		SenderType: SenderAgent,
		AgentID:    "claude",
		Content:    "思考中...",
		Status:     StatusStreaming,
		Decision: &DecisionCard{
			Question: "刷新窗口设几天？",
			Options:  []string{"7 天", "30 天"},
		},
	})
	if err != nil || m2.Seq != 2 {
		t.Fatalf("m2 seq expected 2, got %d, err=%v", m2.Seq, err)
	}

	// Simulate crash recovery: streaming message -> interrupted, working topic -> error.
	n, err := s.MarkInterruptedStreamingMessages(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 interrupted message, got %d, err=%v", n, err)
	}
	tpAfter, _ := s.GetTopic(ctx, tp.ID)
	if tpAfter.Status != TopicError {
		t.Fatalf("expected topic status error after crash recovery, got %s", tpAfter.Status)
	}

	// Checklist CRUD.
	ci, err := s.CreateChecklistItem(ctx, ChecklistItem{TopicID: tp.ID, Text: "补测试", OwnerID: "codex"})
	if err != nil {
		t.Fatalf("create checklist: %v", err)
	}
	done := true
	ci, err = s.UpdateChecklistItem(ctx, tp.ID, ci.ID, nil, &done, nil)
	if err != nil || !ci.Done {
		t.Fatalf("update checklist failed: %+v, err=%v", ci, err)
	}

	// Decision API config roundtrip.
	saved, err := s.SaveDecisionConfig(ctx, DecisionAPIConfig{
		Enabled:             true,
		BaseURL:             "https://api.example.com/v1",
		APIKey:              "sk-secret",
		Model:               "gpt-4o-mini",
		ConfidenceThreshold: 0.8,
		MaxAutoHops:         6,
		RouteAfterAgent:     true,
	})
	if err != nil || !saved.Enabled || !saved.HasAPIKey || saved.ConfidenceThreshold != 0.8 {
		t.Fatalf("unexpected decision config: %+v, err=%v", saved, err)
	}
}
