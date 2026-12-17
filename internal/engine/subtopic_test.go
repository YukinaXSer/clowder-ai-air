package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestSpawnSubtopicInheritanceAutoTagAndGuardrails(t *testing.T) {
	ctx := context.Background()
	eng, st := setupTestEngine(t, func(ctx context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
	})

	proj, err := st.EnsureProject(ctx, "clowder-ai", t.TempDir())
	if err != nil {
		t.Fatalf("ensure project: %v", err)
	}

	// Start with an UNTAGGED source topic carrying project & lead.
	src, err := st.CreateTopic(ctx, store.Topic{
		Title:       "账号系统重构",
		LeadAgentID: "claude",
	}, []string{proj.ID})
	if err != nil {
		t.Fatalf("create source topic: %v", err)
	}
	srcMsg, err := st.CreateMessage(ctx, store.Message{
		TopicID:    src.ID,
		SenderType: store.SenderAgent,
		SenderName: "Claude",
		AgentID:    "claude",
		Content:    "我们把后端同步拆出去并行做",
		Status:     store.StatusComplete,
	})
	if err != nil {
		t.Fatalf("create src msg: %v", err)
	}

	// 1. Spawn from agent without explicit tags: auto-tags source & child, inherits project/lead.
	res, err := eng.SpawnSubtopic(ctx, SpawnSubtopicRequest{
		SourceTopicID:   src.ID,
		SourceMessageID: srcMsg.ID,
		Title:           "后端保险库",
		FromAgent:       true,
		FromAgentID:     "claude",
	})
	if err != nil {
		t.Fatalf("spawn subtopic 1: %v", err)
	}
	if res.SourceTopic == nil || len(res.SourceTopic.Tags) != 1 || res.SourceTopic.Tags[0] != "账号系统重构" {
		t.Fatalf("expected source topic auto-tagged with 账号系统重构, got %#v", res.SourceTopic)
	}
	if len(res.Topic.Tags) != 1 || res.Topic.Tags[0] != "账号系统重构/后端保险库" {
		t.Fatalf("expected child tag 账号系统重构/后端保险库, got %#v", res.Topic.Tags)
	}
	if len(res.Topic.Projects) != 1 || res.Topic.Projects[0].ID != proj.ID {
		t.Fatalf("expected child to inherit project, got %#v", res.Topic.Projects)
	}
	if res.Topic.LeadAgentID != "claude" || res.Topic.SourceTopicID != src.ID || res.Topic.SourceMessageID != srcMsg.ID || res.Topic.SpawnDepth != 1 {
		t.Fatalf("unexpected inherited metadata: %#v", res.Topic)
	}

	// 2. Verify L0 lineage injection includes parent, source excerpt, and tag family.
	lineage := eng.buildTopicLineage(ctx, res.Topic)
	self := store.Agent{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Available: true}
	sys := BuildSystemPromptWithLineage(self, res.Topic, []store.Agent{self}, true, nil, "", lineage)
	for _, want := range []string{
		"# 话题血缘与关联",
		"`#账号系统重构/后端保险库`",
		"我们把后端同步拆出去并行做",
		src.ID,
		"topic spawn",
	} {
		if !strings.Contains(sys, want) {
			t.Fatalf("expected system prompt to contain %q\n---\n%s", want, sys)
		}
	}

	// 3. Breadth guardrail: up to MaxAgentSpawnPerRound (5) per round on same source.
	for i := 2; i <= MaxAgentSpawnPerRound; i++ {
		if _, err := eng.SpawnSubtopic(ctx, SpawnSubtopicRequest{
			SourceTopicID: src.ID,
			Title:         "支线",
			FromAgent:     true,
		}); err != nil {
			t.Fatalf("spawn #%d failed unexpectedly: %v", i, err)
		}
	}
	if _, err := eng.SpawnSubtopic(ctx, SpawnSubtopicRequest{
		SourceTopicID: src.ID,
		Title:         "超限支线",
		FromAgent:     true,
	}); err == nil {
		t.Fatalf("expected 6th agent spawn in same round to be rejected")
	}

	// 4. Depth guardrail: agent cannot recursively spawn past MaxAgentSpawnDepth (3).
	parent := res.Topic // depth 1
	for d := 2; d <= MaxAgentSpawnDepth; d++ {
		next, err := eng.SpawnSubtopic(ctx, SpawnSubtopicRequest{
			SourceTopicID: parent.ID,
			Title:         "深层支线",
			FromAgent:     true,
		})
		if err != nil {
			t.Fatalf("spawn depth %d failed: %v", d, err)
		}
		parent = next.Topic
	}
	if _, err := eng.SpawnSubtopic(ctx, SpawnSubtopicRequest{
		SourceTopicID: parent.ID,
		Title:         "过深支线",
		FromAgent:     true,
	}); err == nil {
		t.Fatalf("expected agent spawn beyond depth %d to be rejected", MaxAgentSpawnDepth)
	}

	// 5. Subtree archive + cross-line skip + batch unarchive.
	dual, err := st.CreateTopic(ctx, store.Topic{
		Title: "双挂任务",
		Tags:  []string{"账号系统重构/后端保险库/win", "Windows治理/路径"},
	}, nil)
	if err != nil {
		t.Fatalf("create dual: %v", err)
	}
	archRes, err := eng.ArchiveTopicSubtree(ctx, src.ID, "")
	if err != nil {
		t.Fatalf("archive subtree: %v", err)
	}
	if len(archRes.ArchivedIDs) < 2 {
		t.Fatalf("expected root and exclusive children archived, got %#v", archRes)
	}
	if len(archRes.SkippedIDs) != 1 || archRes.SkippedIDs[0] != dual.ID {
		t.Fatalf("expected dual topic skipped during subtree archive, got %#v", archRes.SkippedIDs)
	}
	dualAfter, _ := st.GetTopic(ctx, dual.ID)
	if dualAfter.Archived {
		t.Fatalf("dual topic should remain active")
	}

	// Undo batch archive
	restored, err := eng.UnarchiveTopics(ctx, archRes.ArchivedIDs)
	if err != nil {
		t.Fatalf("unarchive batch: %v", err)
	}
	if len(restored) != len(archRes.ArchivedIDs) {
		t.Fatalf("expected %d restored, got %d", len(archRes.ArchivedIDs), len(restored))
	}
	srcAfter, _ := st.GetTopic(ctx, src.ID)
	if srcAfter.Archived {
		t.Fatalf("source topic should be restored")
	}
}
