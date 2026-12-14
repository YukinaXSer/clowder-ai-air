package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestPublishAndVersionWorks(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	// Publish v1
	w1, v1, err := st.PublishWork(ctx, PublishWorkParams{
		Slug:        "perf-dashboard",
		Title:       "吞吐监控面板",
		Kind:        WorkKindHTML,
		TopicID:     "topic-1",
		TopicTitle:  "压测讨论",
		ProjectName: "clowder-ai",
		AgentID:     "codex",
		AgentName:   "Codex",
		FileName:    "perf.html",
		MimeType:    "text/html; charset=utf-8",
		Note:        "初版基准",
	}, func(workID string, version int) (string, int64, error) {
		return fmt.Sprintf("%s/v%d/perf.html", workID, version), 1234, nil
	})
	if err != nil {
		t.Fatalf("publish v1: %v", err)
	}
	if w1.LatestVersion != 1 || v1.Version != 1 || v1.SizeBytes != 1234 {
		t.Fatalf("unexpected v1 result: w=%+v v=%+v", w1, v1)
	}

	// Publish v2 with same slug -> appends version 2
	w2, v2, err := st.PublishWork(ctx, PublishWorkParams{
		Slug:        "perf-dashboard",
		Title:       "吞吐监控面板（含延迟分位）",
		Kind:        WorkKindHTML,
		TopicID:     "topic-1",
		TopicTitle:  "压测讨论",
		ProjectName: "clowder-ai",
		AgentID:     "claude",
		AgentName:   "Claude",
		FileName:    "perf-v2.html",
		MimeType:    "text/html; charset=utf-8",
		Note:        "新增 P95 曲线",
	}, func(workID string, version int) (string, int64, error) {
		if workID != w1.ID {
			t.Fatalf("expected reused workID %s, got %s", w1.ID, workID)
		}
		return fmt.Sprintf("%s/v%d/perf-v2.html", workID, version), 2345, nil
	})
	if err != nil {
		t.Fatalf("publish v2: %v", err)
	}
	if w2.ID != w1.ID || w2.LatestVersion != 2 || v2.Version != 2 {
		t.Fatalf("unexpected v2 result: w=%+v v=%+v", w2, v2)
	}

	// Snapshot failure rolls back version bump cleanly
	_, _, err = st.PublishWork(ctx, PublishWorkParams{
		Slug:     "perf-dashboard",
		FileName: "broken.html",
		Kind:     WorkKindHTML,
	}, func(workID string, version int) (string, int64, error) {
		return "", 0, errors.New("disk full")
	})
	if err == nil {
		t.Fatalf("expected error on snapshot failure")
	}

	got, err := st.GetWork(ctx, "perf-dashboard")
	if err != nil {
		t.Fatalf("get work by slug: %v", err)
	}
	if got.LatestVersion != 2 || len(got.Versions) != 2 {
		t.Fatalf("expected 2 versions after rollback, got latest=%d len=%d", got.LatestVersion, len(got.Versions))
	}
	if got.Versions[0].Version != 2 || got.Versions[1].Version != 1 {
		t.Fatalf("expected descending versions, got %+v", got.Versions)
	}

	// Publish a second doc work in another topic and verify filtering
	_, _, err = st.PublishWork(ctx, PublishWorkParams{
		Slug:        "arch-design",
		Title:       "架构设计书",
		Kind:        WorkKindDoc,
		TopicID:     "topic-2",
		TopicTitle:  "架构梳理",
		ProjectName: "heinote",
		FileName:    "design.md",
		MimeType:    "text/markdown; charset=utf-8",
		Excerpt:     "统一机制替代特判",
	}, func(workID string, version int) (string, int64, error) {
		return fmt.Sprintf("%s/v%d/design.md", workID, version), 512, nil
	})
	if err != nil {
		t.Fatalf("publish doc: %v", err)
	}

	all, err := st.ListWorks(ctx, ListWorksFilter{})
	if err != nil || len(all) != 2 {
		t.Fatalf("list all works: len=%d err=%v", len(all), err)
	}
	onlyTopic1, err := st.ListWorks(ctx, ListWorksFilter{TopicID: "topic-1"})
	if err != nil || len(onlyTopic1) != 1 || onlyTopic1[0].ID != w1.ID {
		t.Fatalf("filter by topic: %+v err=%v", onlyTopic1, err)
	}
	onlyDoc, err := st.ListWorks(ctx, ListWorksFilter{Kind: WorkKindDoc, Query: "设计"})
	if err != nil || len(onlyDoc) != 1 || onlyDoc[0].Slug != "arch-design" {
		t.Fatalf("filter by kind+query: %+v err=%v", onlyDoc, err)
	}

	// Rename & delete
	renamed, err := st.UpdateWorkTitle(ctx, w1.ID, "吞吐看板终稿")
	if err != nil || renamed.Title != "吞吐看板终稿" {
		t.Fatalf("rename failed: %+v err=%v", renamed, err)
	}
	if _, err := st.DeleteWork(ctx, w1.ID); err != nil {
		t.Fatalf("delete work: %v", err)
	}
	if _, err := st.GetWork(ctx, w1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}
