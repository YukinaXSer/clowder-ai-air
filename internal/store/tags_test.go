package store

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

func TestNormalizeTagPath(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ### /// ", ""},
		{"#账号重构", "账号重构"},
		{"#账号重构 / 后端 / win路径/", "账号重构/后端/win路径"},
		{`账号重构\后端\\测试`, "账号重构/后端/测试"},
		{"a/b/c/d/e/f/g/h/i/j", "a/b/c/d/e/f/g/h"}, // capped at MaxTagDepth=8
		{"  foo   bar / #baz  ", "foo bar/baz"},
	}
	for _, tc := range cases {
		if got := NormalizeTagPath(tc.in); got != tc.want {
			t.Fatalf("NormalizeTagPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTopicTagsCRUDRelationsAndArchiveSubtree(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	root, err := st.CreateTopic(ctx, Topic{
		Title: "重构账号系统",
		Tags:  []string{"#账号重构"},
	}, nil)
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	if !reflect.DeepEqual(root.Tags, []string{"账号重构"}) {
		t.Fatalf("unexpected root tags: %#v", root.Tags)
	}

	be, err := st.CreateTopic(ctx, Topic{
		Title:           "后端保险库",
		Tags:            []string{"账号重构/后端"},
		SourceTopicID:   root.ID,
		SourceMessageID: "msg-1",
		SpawnDepth:      1,
	}, nil)
	if err != nil {
		t.Fatalf("create be: %v", err)
	}

	fe, err := st.CreateTopic(ctx, Topic{
		Title: "前端设置页",
		Tags:  []string{"账号重构/前端"},
	}, nil)
	if err != nil {
		t.Fatalf("create fe: %v", err)
	}

	winRoot, err := st.CreateTopic(ctx, Topic{
		Title: "Windows 跨端治理",
		Tags:  []string{"Windows治理"},
	}, nil)
	if err != nil {
		t.Fatalf("create winRoot: %v", err)
	}

	// Dual-mounted topic: belongs to both 账号重构/后端/win路径 and Windows治理/路径
	dual, err := st.CreateTopic(ctx, Topic{
		Title:         "Windows 路径大小写排查",
		Tags:          []string{"账号重构/后端/win路径", "Windows治理/路径"},
		SourceTopicID: be.ID,
		SpawnDepth:    2,
	}, nil)
	if err != nil {
		t.Fatalf("create dual: %v", err)
	}

	// Verify ListRelatedTopics on dual-mounted topic sees both parent chains!
	rels, err := st.ListRelatedTopics(ctx, dual)
	if err != nil {
		t.Fatalf("list related: %v", err)
	}
	roleByID := map[string]TopicRelationRole{}
	for _, r := range rels {
		roleByID[r.Topic.ID] = r.Role
	}
	if roleByID[root.ID] != TopicRelParent || roleByID[be.ID] != TopicRelParent || roleByID[winRoot.ID] != TopicRelParent {
		t.Fatalf("expected root, be, winRoot as parents for dual topic, got: %#v", roleByID)
	}

	// Verify ListRelatedTopics on be sees root(parent), dual(child), fe(sibling)
	beRels, err := st.ListRelatedTopics(ctx, be)
	if err != nil {
		t.Fatalf("list related for be: %v", err)
	}
	beRoles := map[string]TopicRelationRole{}
	for _, r := range beRels {
		beRoles[r.Topic.ID] = r.Role
	}
	if beRoles[root.ID] != TopicRelParent || beRoles[dual.ID] != TopicRelChild || beRoles[fe.ID] != TopicRelSibling {
		t.Fatalf("unexpected be relations: %#v", beRoles)
	}

	// Verify subtree archive targets for root:
	// should include root, be, fe; and SKIP dual (still mounted under Windows治理/路径).
	archiveIDs, skippedIDs, err := st.ListSubtreeArchiveTargets(ctx, root.ID, "")
	if err != nil {
		t.Fatalf("list archive targets: %v", err)
	}
	archSet := map[string]bool{}
	for _, id := range archiveIDs {
		archSet[id] = true
	}
	if !archSet[root.ID] || !archSet[be.ID] || !archSet[fe.ID] {
		t.Fatalf("expected root/be/fe in archive targets, got %v", archiveIDs)
	}
	if archSet[dual.ID] || archSet[winRoot.ID] {
		t.Fatalf("expected dual and winRoot excluded from archive targets, got %v", archiveIDs)
	}
	if !reflect.DeepEqual(skippedIDs, []string{dual.ID}) {
		t.Fatalf("expected skipped=[dual], got %v", skippedIDs)
	}

	// Verify AddTopicTag / RemoveTopicTag / SetTopicTags
	updated, err := st.AddTopicTag(ctx, fe.ID, "#v0.9发版/前端")
	if err != nil {
		t.Fatalf("add tag: %v", err)
	}
	if !reflect.DeepEqual(updated.Tags, []string{"账号重构/前端", "v0.9发版/前端"}) {
		t.Fatalf("unexpected tags after add: %#v", updated.Tags)
	}
	updated, err = st.RemoveTopicTag(ctx, fe.ID, "账号重构/前端")
	if err != nil {
		t.Fatalf("remove tag: %v", err)
	}
	if !reflect.DeepEqual(updated.Tags, []string{"v0.9发版/前端"}) {
		t.Fatalf("unexpected tags after remove: %#v", updated.Tags)
	}
}
