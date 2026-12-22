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

	"github.com/meow-club/clowder-ai-air/internal/friends"
	"github.com/meow-club/clowder-ai-air/internal/relay"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func setupGroupServerNode(t *testing.T, relayURL, catID, catName string) (*Server, *store.Store, *relay.Manager, *friends.GroupManager) {
	t.Helper()
	dir := t.TempDir()
	srv, st := newTestSecurityServer(t)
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

	gm := friends.NewGroupManager(st, rm, filepath.Join(dir, "attachments"))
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
