package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/friends"
	"github.com/meow-club/clowder-ai-air/internal/i18n"
	"github.com/meow-club/clowder-ai-air/internal/relay"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func setupGroupServerNode(t *testing.T, relayURL, catID, catName string) (*Server, *store.Store, *relay.Manager, *friends.GroupManager) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "clowder.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	eng.SetCLIEnv("", "", dbPath)
	srv := New(st, eng, reg)
	if _, err := st.CreateAgent(context.Background(), store.Agent{
		ID:        catID,
		Name:      catName,
		Adapter:   "mock",
		Available: true,
	}); err != nil {
		if _, gerr := st.GetAgent(context.Background(), catID); gerr != nil {
			t.Fatal(err)
		}
	}

	rm, err := relay.NewManager(filepath.Join(dir, "relay.json"), srv.Handler(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rm.UpdateConfig(nil, &relayURL, nil, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rm.Close()
		_ = srv.Close()
	})
	srv.SetRelayManager(rm)

	gm := friends.NewGroupManager(st, rm, dbPath+".attachments")
	srv.SetGroupsManager(gm)
	return srv, st, rm, gm
}

func TestServerCatGroupsHTTPAndEncryptedFileFlow(t *testing.T) {
	t.Parallel()

	hub := relay.NewHub("", nil, "test-hub")
	if err := hub.EnableRooms(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	srvA, stA, _, gmA := setupGroupServerNode(t, hubSrv.URL, "banban", "斑斑·丰")
	srvB, stB, rmB, gmB := setupGroupServerNode(t, hubSrv.URL, "xiaoju", "小橘")

	// 1. A creates group via HTTP API.
	rec := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"后端联调群"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created friends.GroupView
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.TopicID == "" || created.Name != "后端联调群" {
		t.Fatalf("unexpected created group: %+v", created)
	}

	// 2. Invite B directly via manager (sealed invite) and sync B via HTTP.
	if err := gmA.InviteMember(context.Background(), created.ID, friends.InviteTarget{
		DeviceID:    rmB.Identity().DeviceID(),
		SignPub:     relay.B64U(rmB.Identity().PublicBytes()),
		DisplayName: "老王",
		Cats:        []store.CatGroupCat{{ID: "xiaoju", Name: "小橘"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 3. A sends a CLI message with an encrypted file attachment.
	tmpFile := filepath.Join(t.TempDir(), "patch.diff")
	wantBytes := []byte("diff --git a/hub.go b/hub.go\n+retry()\n")
	if err := os.WriteFile(tmpFile, wantBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sendBody, _ := json.Marshal(map[string]any{
		"text":      "这份 diff 帮忙看看",
		"filePaths": []string{tmpFile},
	})
	recSend := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recSend, httptest.NewRequest(http.MethodPost, "/api/v1/groups/"+created.ID+"/messages", bytes.NewReader(sendBody)))
	if recSend.Code != http.StatusCreated {
		t.Fatalf("send group msg status=%d body=%s", recSend.Code, recSend.Body.String())
	}

	// 4. B syncs via HTTP, receives message + lazy file attachment, and downloads decrypted bytes via HTTP.
	recSync := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recSync, httptest.NewRequest(http.MethodPost, "/api/v1/groups/sync", strings.NewReader("{}")))
	if recSync.Code != http.StatusOK {
		t.Fatalf("sync B status=%d body=%s", recSync.Code, recSync.Body.String())
	}
	snapB := gmB.Snapshot(context.Background())
	if len(snapB.Groups) != 1 || snapB.Groups[0].TopicID == "" {
		t.Fatalf("expected B to join group with topic, got %+v", snapB.Groups)
	}
	msgsB, err := stB.ListMessages(context.Background(), snapB.Groups[0].TopicID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var fileURL string
	for _, m := range msgsB {
		if len(m.Attachments) > 0 {
			fileURL = m.Attachments[0].URL
		}
	}
	if fileURL == "" {
		t.Fatalf("expected lazy file attachment on B timeline, msgs=%+v", msgsB)
	}
	recFile := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recFile, httptest.NewRequest(http.MethodGet, fileURL, nil))
	if recFile.Code != http.StatusOK || !bytes.Equal(recFile.Body.Bytes(), wantBytes) {
		t.Fatalf("GET group file status=%d got=%q want=%q", recFile.Code, recFile.Body.String(), string(wantBytes))
	}

	// 5. Verify A's topic has the sent message too.
	msgsA, _ := stA.ListMessages(context.Background(), created.TopicID, 0)
	if len(msgsA) == 0 {
		t.Fatalf("expected message recorded in A topic")
	}
}

func TestServerCatGroupCatCafeAliasWakeAndPreview(t *testing.T) {
	t.Parallel()

	hub := relay.NewHub("", nil, "test-hub")
	if err := hub.EnableRooms(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	srv, st, _, _ := setupGroupServerNode(t, hubSrv.URL, "antigravity", "Antigravity")
	ctx := context.Background()
	if _, err := st.UpdateAgent(ctx, store.Agent{
		ID:          "antigravity",
		Name:        "Antigravity",
		DisplayName: "Antigravity",
		Adapter:     "antigravity",
		CustomName:  false,
		Available:   true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAgent(ctx, store.Agent{
		ID:          "codex",
		Name:        "Codex",
		DisplayName: "Codex",
		Adapter:     "codex",
		CustomName:  false,
		Available:   true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUIStyle(ctx, store.UIStyleCatCafe); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLocalePref(ctx, i18n.PrefZhCN); err != nil {
		t.Fatal(err)
	}

	// Create group bringing only antigravity (which resolves to "斑斑" in catcafe zh-CN).
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"猫猫观察局","myCatIds":["antigravity"]}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created friends.GroupView
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if len(created.Members) != 1 || len(created.Members[0].Cats) != 1 || created.Members[0].Cats[0].Name != "斑斑" {
		t.Fatalf("expected resolved catcafe nickname 斑斑 in group member, got %+v", created.Members)
	}

	// 1. Routing preview: plain chat does NOT fallback to any cat; @斑斑 matches antigravity; @砚砚 (not in group) returns empty.
	previewCheck := func(text string) []string {
		body, _ := json.Marshal(map[string]string{"content": text})
		r := httptest.NewRecorder()
		srv.Handler().ServeHTTP(r, httptest.NewRequest(http.MethodPost, "/api/v1/topics/"+created.TopicID+"/routing/preview", bytes.NewReader(body)))
		if r.Code != http.StatusOK {
			t.Fatalf("preview(%q) status=%d body=%s", text, r.Code, r.Body.String())
		}
		var dec struct {
			TargetAgentIDs []string `json:"targetAgentIds"`
		}
		if err := json.NewDecoder(r.Body).Decode(&dec); err != nil {
			t.Fatal(err)
		}
		return dec.TargetAgentIDs
	}
	if ids := previewCheck("大家好呀"); len(ids) != 0 {
		t.Fatalf("plain group chat should not wake any cat, got %+v", ids)
	}
	if ids := previewCheck("@砚砚 帮看看"); len(ids) != 0 {
		t.Fatalf("uninvited cat @砚砚 should not wake, got %+v", ids)
	}
	if ids := previewCheck("@斑斑 在嘛？"); len(ids) != 1 || ids[0] != "antigravity" {
		t.Fatalf("expected @斑斑 to route to antigravity, got %+v", ids)
	}

	// 2. Posting @斑斑 to the group topic actually routes to antigravity.
	postBody, _ := json.Marshal(map[string]any{"content": "@斑斑 在嘛？"})
	recPost := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/api/v1/topics/"+created.TopicID+"/messages", bytes.NewReader(postBody)))
	if recPost.Code != http.StatusCreated {
		t.Fatalf("post group message status=%d body=%s", recPost.Code, recPost.Body.String())
	}
	var postRes struct {
		Routing struct {
			TargetAgentIDs []string `json:"targetAgentIds"`
			Explicit       bool     `json:"explicit"`
		} `json:"routing"`
	}
	if err := json.NewDecoder(recPost.Body).Decode(&postRes); err != nil {
		t.Fatal(err)
	}
	if !postRes.Routing.Explicit || len(postRes.Routing.TargetAgentIDs) != 1 || postRes.Routing.TargetAgentIDs[0] != "antigravity" {
		t.Fatalf("expected post routing to wake antigravity, got %+v", postRes.Routing)
	}
}

func TestLeaveGroupCleansTopicDirsAndPublishesTopicDeletedContract(t *testing.T) {
	t.Parallel()

	hub := relay.NewHub("", nil, "test-hub")
	if err := hub.EnableRooms(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	srvA, _, _, gmA := setupGroupServerNode(t, hubSrv.URL, "banban", "斑斑·丰")
	srvB, stB, rmB, gmB := setupGroupServerNode(t, hubSrv.URL, "xiaoju", "小橘")

	// 1. A creates group and invites B.
	rec := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"退群清理测试群"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created friends.GroupView
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if err := gmA.InviteMember(context.Background(), created.ID, friends.InviteTarget{
		DeviceID:    rmB.Identity().DeviceID(),
		SignPub:     relay.B64U(rmB.Identity().PublicBytes()),
		DisplayName: "老王",
		Cats:        []store.CatGroupCat{{ID: "xiaoju", Name: "小橘"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. A sends a message with an encrypted file; B syncs and downloads it to disk.
	tmpFile := filepath.Join(t.TempDir(), "secret.txt")
	wantBytes := []byte("top secret group plaintext")
	if err := os.WriteFile(tmpFile, wantBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sendBody, _ := json.Marshal(map[string]any{
		"text":      "带附件消息",
		"filePaths": []string{tmpFile},
	})
	recSend := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recSend, httptest.NewRequest(http.MethodPost, "/api/v1/groups/"+created.ID+"/messages", bytes.NewReader(sendBody)))
	if recSend.Code != http.StatusCreated {
		t.Fatalf("send group msg status=%d body=%s", recSend.Code, recSend.Body.String())
	}

	recSync := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recSync, httptest.NewRequest(http.MethodPost, "/api/v1/groups/sync", strings.NewReader("{}")))
	if recSync.Code != http.StatusOK {
		t.Fatalf("sync B status=%d body=%s", recSync.Code, recSync.Body.String())
	}
	snapB := gmB.Snapshot(context.Background())
	if len(snapB.Groups) != 1 || snapB.Groups[0].TopicID == "" {
		t.Fatalf("expected B to have joined group, got %+v", snapB.Groups)
	}
	topicIDB := snapB.Groups[0].TopicID
	msgsB, err := stB.ListMessages(context.Background(), topicIDB, 0)
	if err != nil {
		t.Fatal(err)
	}
	var fileURL string
	for _, m := range msgsB {
		if len(m.Attachments) > 0 {
			fileURL = m.Attachments[0].URL
		}
	}
	if fileURL == "" {
		t.Fatalf("expected lazy file attachment on B, msgs=%+v", msgsB)
	}
	recFile := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recFile, httptest.NewRequest(http.MethodGet, fileURL, nil))
	if recFile.Code != http.StatusOK || !bytes.Equal(recFile.Body.Bytes(), wantBytes) {
		t.Fatalf("GET group file status=%d got=%q", recFile.Code, recFile.Body.String())
	}

	// Verify decrypted plaintext file and .group_files.json exist on disk before leaving.
	topicAttDir, err := srvB.engine.TopicAttachmentsDir(topicIDB)
	if err != nil {
		t.Fatalf("TopicAttachmentsDir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(topicAttDir, ".group_files.json")); err != nil {
		t.Fatalf("expected .group_files.json to exist before leave: %v", err)
	}
	entriesBefore, err := os.ReadDir(topicAttDir)
	if err != nil || len(entriesBefore) < 2 {
		t.Fatalf("expected decrypted file and key index before leave, got entries=%v err=%v", entriesBefore, err)
	}

	// 3. Subscribe to both topic channel and GlobalTopicKey SSE before leaving.
	globalCh, unsubGlobal := srvB.engine.Broker().Subscribe(engine.GlobalTopicKey)
	defer unsubGlobal()
	topicCh, unsubTopic := srvB.engine.Broker().Subscribe(topicIDB)
	defer unsubTopic()

	// 4. B leaves the group.
	recLeave := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recLeave, httptest.NewRequest(http.MethodPost, "/api/v1/groups/"+created.ID+"/leave", strings.NewReader("{}")))
	if recLeave.Code != http.StatusOK {
		t.Fatalf("leave group status=%d body=%s", recLeave.Code, recLeave.Body.String())
	}

	// Topic row is deleted.
	if _, err := stB.GetTopic(context.Background(), topicIDB); err != store.ErrNotFound {
		t.Fatalf("expected group topic deleted after leave, got %v", err)
	}

	// Attachment dir (decrypted files + .group_files.json) is completely removed.
	if _, err := os.Stat(topicAttDir); !os.IsNotExist(err) {
		t.Fatalf("expected topic attachment dir %s to be deleted after leave, stat err=%v", topicAttDir, err)
	}

	// Both GlobalTopicKey and topic channel received topic_deleted with {"topicId": topicIDB} (no legacy "id" field).
	assertTopicDeleted := func(label string, ch <-chan engine.SSEEvent) {
		t.Helper()
		for i := 0; i < 8; i++ {
			select {
			case ev := <-ch:
				if ev.Type != "topic_deleted" {
					continue
				}
				payload, ok := ev.Data.(map[string]string)
				if !ok {
					t.Fatalf("%s topic_deleted unexpected data type %T: %#v", label, ev.Data, ev.Data)
				}
				if payload["topicId"] != topicIDB {
					t.Fatalf("%s topic_deleted topicId=%q, want %q (full=%#v)", label, payload["topicId"], topicIDB, payload)
				}
				if _, hasLegacyID := payload["id"]; hasLegacyID {
					t.Fatalf("%s topic_deleted must not use legacy 'id' key: %#v", label, payload)
				}
				return
			default:
			}
		}
		t.Fatalf("%s did not receive topic_deleted event", label)
	}
	assertTopicDeleted("global", globalCh)
	assertTopicDeleted("topic", topicCh)
}

func TestDeleteActiveGroupTopicRejectedWhileLeaveSucceeds(t *testing.T) {
	t.Parallel()

	hub := relay.NewHub("", nil, "test-hub")
	if err := hub.EnableRooms(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	srv, st, _, _ := setupGroupServerNode(t, hubSrv.URL, "banban", "斑斑·丰")

	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"受保护群话题"}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created friends.GroupView
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}

	// Direct DELETE /api/v1/topics/{id} must be rejected while the group is active.
	recDel := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, "/api/v1/topics/"+created.TopicID, nil))
	if recDel.Code != http.StatusBadRequest {
		t.Fatalf("DELETE active group topic status=%d, want 400 (body=%s)", recDel.Code, recDel.Body.String())
	}
	if !strings.Contains(recDel.Body.String(), "退出猫猫群") {
		t.Fatalf("expected error hint to leave cat group, got %q", recDel.Body.String())
	}
	if _, err := st.GetTopic(context.Background(), created.TopicID); err != nil {
		t.Fatalf("active group topic must stay intact after rejected delete: %v", err)
	}

	// Leaving the group must still delete the bound topic cleanly.
	recLeave := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recLeave, httptest.NewRequest(http.MethodPost, "/api/v1/groups/"+created.ID+"/leave", strings.NewReader("{}")))
	if recLeave.Code != http.StatusOK {
		t.Fatalf("leave group status=%d body=%s", recLeave.Code, recLeave.Body.String())
	}
	if _, err := st.GetTopic(context.Background(), created.TopicID); err != store.ErrNotFound {
		t.Fatalf("expected group topic deleted after leave, got %v", err)
	}
}

func TestEnsureGroupTopicSelfHealsDanglingBindingAndRestoresCatReplyUpload(t *testing.T) {
	t.Parallel()

	hub := relay.NewHub("", nil, "test-hub")
	if err := hub.EnableRooms(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	srvA, stA, _, gmA := setupGroupServerNode(t, hubSrv.URL, "banban", "斑斑·丰")
	_, stB, rmB, gmB := setupGroupServerNode(t, hubSrv.URL, "xiaoju", "小橘")
	ctx := context.Background()

	// 1. A creates group bringing banban and invites B.
	rec := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"自愈绑定测试群","myCatIds":["banban"]}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created friends.GroupView
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	oldTopicID := created.TopicID
	if err := gmA.InviteMember(ctx, created.ID, friends.InviteTarget{
		DeviceID:    rmB.Identity().DeviceID(),
		SignPub:     relay.B64U(rmB.Identity().PublicBytes()),
		DisplayName: "老王",
		Cats:        []store.CatGroupCat{{ID: "xiaoju", Name: "小橘"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := gmB.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}

	// 2. Simulate legacy dangling cat_groups.topic_id by deleting the old topic row directly.
	if err := stA.DeleteTopic(ctx, oldTopicID); err != nil {
		t.Fatalf("simulate legacy dangling topic: %v", err)
	}

	globalChA, unsubGlobalA := srvA.engine.Broker().Subscribe(engine.GlobalTopicKey)
	defer unsubGlobalA()

	// 3. B sends a group message; A syncs -> EnsureGroupTopic recreates topic and self-heals cat_groups.topic_id.
	if _, _, err := gmB.SendHumanMessage(ctx, created.ID, "触发自愈恢复", nil); err != nil {
		t.Fatal(err)
	}
	recSyncA := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recSyncA, httptest.NewRequest(http.MethodPost, "/api/v1/groups/sync", strings.NewReader("{}")))
	if recSyncA.Code != http.StatusOK {
		t.Fatalf("sync A status=%d body=%s", recSyncA.Code, recSyncA.Body.String())
	}

	snapA := gmA.Snapshot(ctx)
	if len(snapA.Groups) != 1 {
		t.Fatalf("expected 1 group on A, got %+v", snapA.Groups)
	}
	newTopicID := snapA.Groups[0].TopicID
	if newTopicID == "" || newTopicID == oldTopicID {
		t.Fatalf("expected cat_groups.topic_id rebound to new topic, old=%q got=%q", oldTopicID, newTopicID)
	}
	if _, err := stA.GetTopic(ctx, newTopicID); err != nil {
		t.Fatalf("rebound topic %q should exist: %v", newTopicID, err)
	}
	if gByTopic, err := stA.GetCatGroupByTopicID(ctx, newTopicID); err != nil || gByTopic.ID != created.ID {
		t.Fatalf("GetCatGroupByTopicID(%q) failed: g=%+v err=%v", newTopicID, gByTopic, err)
	}

	// Verify groups_updated SSE carried the rebound topicId.
	sawGroupsUpdated := false
	for i := 0; i < 16; i++ {
		select {
		case ev := <-globalChA:
			if ev.Type != "groups_updated" {
				continue
			}
			if snap, ok := ev.Data.(friends.GroupSnapshotView); ok && len(snap.Groups) == 1 && snap.Groups[0].TopicID == newTopicID {
				sawGroupsUpdated = true
			}
		default:
		}
	}
	if !sawGroupsUpdated {
		t.Fatalf("expected groups_updated SSE event with rebound topicId=%q", newTopicID)
	}

	// 4. A posts @斑斑·丰 in the rebound topic; local mock cat replies and reply-upload hook syncs it to B.
	postBody, _ := json.Marshal(map[string]any{"content": "@斑斑·丰 恢复后打个招呼"})
	recPost := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recPost, httptest.NewRequest(http.MethodPost, "/api/v1/topics/"+newTopicID+"/messages", bytes.NewReader(postBody)))
	if recPost.Code != http.StatusCreated {
		t.Fatalf("post to rebound topic status=%d body=%s", recPost.Code, recPost.Body.String())
	}

	snapB := gmB.Snapshot(ctx)
	topicIDB := snapB.Groups[0].TopicID
	deadline := time.Now().Add(8 * time.Second)
	sawCatReplyOnB := false
	for time.Now().Before(deadline) {
		_ = gmB.SyncAll(ctx)
		msgsB, _ := stB.ListMessages(ctx, topicIDB, 0)
		for _, m := range msgsB {
			if m.EventMeta != nil && strings.Contains(m.EventMeta.Title, "kind=cat|") && strings.Contains(m.EventMeta.Title, "cat=斑斑·丰|") {
				sawCatReplyOnB = true
				break
			}
		}
		if sawCatReplyOnB {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if !sawCatReplyOnB {
		msgsB, _ := stB.ListMessages(ctx, topicIDB, 0)
		t.Fatalf("expected B to receive local cat reply after topic self-heal, B msgs=%+v", msgsB)
	}
}

func TestPatchGroupEmptyMyCatIDsClearsPeerCatsOverHTTP(t *testing.T) {
	t.Parallel()

	hub := relay.NewHub("", nil, "test-hub")
	if err := hub.EnableRooms(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	srvA, stA, rmA, gmA := setupGroupServerNode(t, hubSrv.URL, "catA", "CatA")
	srvB, _, rmB, _ := setupGroupServerNode(t, hubSrv.URL, "catB", "CatB")
	ctx := context.Background()
	if _, err := stA.CreateAgent(ctx, store.Agent{ID: "catA2", Name: "CatA2", Adapter: "mock", Available: true}); err != nil {
		t.Fatal(err)
	}

	// 1. A creates group with [catA, catA2] and invites B.
	recCreate := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recCreate, httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"HTTP清空猫测试","myCatIds":["catA","catA2"]}`)))
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var created friends.GroupView
	if err := json.NewDecoder(recCreate.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if err := gmA.InviteMember(ctx, created.ID, friends.InviteTarget{
		DeviceID:    rmB.Identity().DeviceID(),
		SignPub:     relay.B64U(rmB.Identity().PublicBytes()),
		DisplayName: "Bob",
		Cats:        []store.CatGroupCat{{ID: "catB", Name: "CatB"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. B syncs and sees [CatA, CatA2].
	recSync1 := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recSync1, httptest.NewRequest(http.MethodPost, "/api/v1/groups/sync", strings.NewReader("{}")))
	if recSync1.Code != http.StatusOK {
		t.Fatalf("sync1 B status=%d body=%s", recSync1.Code, recSync1.Body.String())
	}

	// 3. A PATCHes myCatIds to [].
	recPatch := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recPatch, httptest.NewRequest(http.MethodPatch, "/api/v1/groups/"+created.ID, strings.NewReader(`{"myCatIds":[]}`)))
	if recPatch.Code != http.StatusOK {
		t.Fatalf("PATCH myCatIds=[] status=%d body=%s", recPatch.Code, recPatch.Body.String())
	}

	// 4. B syncs and reads GET /api/v1/groups -> A's cats must be empty.
	recSync2 := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recSync2, httptest.NewRequest(http.MethodPost, "/api/v1/groups/sync", strings.NewReader("{}")))
	if recSync2.Code != http.StatusOK {
		t.Fatalf("sync2 B status=%d body=%s", recSync2.Code, recSync2.Body.String())
	}
	recGetB := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recGetB, httptest.NewRequest(http.MethodGet, "/api/v1/groups", nil))
	if recGetB.Code != http.StatusOK {
		t.Fatalf("GET groups B status=%d body=%s", recGetB.Code, recGetB.Body.String())
	}
	var snapB friends.GroupSnapshotView
	if err := json.NewDecoder(recGetB.Body).Decode(&snapB); err != nil {
		t.Fatal(err)
	}
	if len(snapB.Groups) != 1 {
		t.Fatalf("expected 1 group on B, got %+v", snapB.Groups)
	}
	foundA := false
	for _, m := range snapB.Groups[0].Members {
		if m.DeviceID == rmA.Identity().DeviceID() {
			foundA = true
			if len(m.Cats) != 0 {
				t.Fatalf("expected A's cats cleared on B after PATCH myCatIds=[], got %+v", m.Cats)
			}
		}
	}
	if !foundA {
		t.Fatalf("expected A in B's member list, got %+v", snapB.Groups[0].Members)
	}
}

func TestSendGroupMessageCLIAgentBranchMirrorsToLocalTopicWithAttachment(t *testing.T) {
	t.Parallel()

	hub := relay.NewHub("", nil, "test-hub")
	if err := hub.EnableRooms(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	srvA, stA, _, gmA := setupGroupServerNode(t, hubSrv.URL, "banban", "斑斑·丰")
	srvB, stB, rmB, gmB := setupGroupServerNode(t, hubSrv.URL, "xiaoju", "小橘")
	ctx := context.Background()

	// 1. A creates group and invites B.
	recCreate := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recCreate, httptest.NewRequest(http.MethodPost, "/api/v1/groups", strings.NewReader(`{"name":"CLI猫发消息测试群","myCatIds":["banban"]}`)))
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create group status=%d body=%s", recCreate.Code, recCreate.Body.String())
	}
	var created friends.GroupView
	if err := json.NewDecoder(recCreate.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if err := gmA.InviteMember(ctx, created.ID, friends.InviteTarget{
		DeviceID:    rmB.Identity().DeviceID(),
		SignPub:     relay.B64U(rmB.Identity().PublicBytes()),
		DisplayName: "老王",
		Cats:        []store.CatGroupCat{{ID: "xiaoju", Name: "小橘"}},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. A sends a CLI cat message (agentId branch) with an attachment and a self-mention.
	tmpFile := filepath.Join(t.TempDir(), "report.md")
	wantBytes := []byte("# report\ncat cli mirror ok\n")
	if err := os.WriteFile(tmpFile, wantBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	msgText := "cat-cli-message @斑斑·丰"
	sendBody, _ := json.Marshal(map[string]any{
		"text":      msgText,
		"agentId":   "banban",
		"filePaths": []string{tmpFile},
	})
	recSend := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recSend, httptest.NewRequest(http.MethodPost, "/api/v1/groups/"+created.ID+"/messages", bytes.NewReader(sendBody)))
	if recSend.Code != http.StatusCreated {
		t.Fatalf("send CLI cat msg status=%d body=%s", recSend.Code, recSend.Body.String())
	}
	var sendRes struct {
		OK    bool  `json:"ok"`
		Seq   int64 `json:"seq"`
		Files int   `json:"files"`
	}
	if err := json.NewDecoder(recSend.Body).Decode(&sendRes); err != nil {
		t.Fatal(err)
	}
	if !sendRes.OK || sendRes.Seq <= 0 || sendRes.Files != 1 {
		t.Fatalf("unexpected CLI cat send response: %+v", sendRes)
	}

	// 3. A's local group topic immediately mirrors the cat message and its viewable attachment.
	msgsA, err := stA.ListMessages(ctx, created.TopicID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var mirrored *store.Message
	for i := range msgsA {
		if msgsA[i].Content == msgText {
			mirrored = &msgsA[i]
			break
		}
	}
	if mirrored == nil {
		t.Fatalf("expected CLI cat message mirrored in A local topic, msgs=%+v", msgsA)
	}
	if mirrored.EventMeta == nil || !strings.Contains(mirrored.EventMeta.Title, "kind=cat|") || !strings.Contains(mirrored.EventMeta.Title, "cat=斑斑·丰|") {
		t.Fatalf("unexpected EventMeta on mirrored CLI cat message: %+v", mirrored.EventMeta)
	}
	if len(mirrored.Attachments) != 1 || mirrored.Attachments[0].URL == "" {
		t.Fatalf("expected 1 viewable attachment on mirrored CLI cat message, got %+v", mirrored.Attachments)
	}

	// Attachment is downloadable on A.
	recFileA := httptest.NewRecorder()
	srvA.Handler().ServeHTTP(recFileA, httptest.NewRequest(http.MethodGet, mirrored.Attachments[0].URL, nil))
	if recFileA.Code != http.StatusOK || !bytes.Equal(recFileA.Body.Bytes(), wantBytes) {
		t.Fatalf("GET attachment on A status=%d got=%q want=%q", recFileA.Code, recFileA.Body.String(), string(wantBytes))
	}

	// 4. Re-syncing A and giving time for any stray hook must not duplicate the message or trigger a loop.
	if err := gmA.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	msgsAAfter, err := stA.ListMessages(ctx, created.TopicID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgsAAfter) != len(msgsA) {
		t.Fatalf("expected no duplicate or loop messages on A after sync, before=%d after=%d msgs=%+v", len(msgsA), len(msgsAAfter), msgsAAfter)
	}

	// 5. B syncs and sees exactly one copy of the cat message (no duplicate relay upload) and can download the file.
	if err := gmB.SyncAll(ctx); err != nil {
		t.Fatal(err)
	}
	snapB := gmB.Snapshot(ctx)
	msgsB, err := stB.ListMessages(ctx, snapB.Groups[0].TopicID, 0)
	if err != nil {
		t.Fatal(err)
	}
	catMsgCountB := 0
	var fileURLB string
	for _, m := range msgsB {
		if m.Content == msgText {
			catMsgCountB++
			if len(m.Attachments) == 1 {
				fileURLB = m.Attachments[0].URL
			}
		}
	}
	if catMsgCountB != 1 || fileURLB == "" {
		t.Fatalf("expected exactly 1 cat CLI message with attachment on B, count=%d fileURL=%q msgs=%+v", catMsgCountB, fileURLB, msgsB)
	}
	recFileB := httptest.NewRecorder()
	srvB.Handler().ServeHTTP(recFileB, httptest.NewRequest(http.MethodGet, fileURLB, nil))
	if recFileB.Code != http.StatusOK || !bytes.Equal(recFileB.Body.Bytes(), wantBytes) {
		t.Fatalf("GET attachment on B status=%d got=%q want=%q", recFileB.Code, recFileB.Body.String(), string(wantBytes))
	}
}
