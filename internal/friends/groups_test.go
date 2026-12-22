package friends

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/relay"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func setupTestGroupPeer(t *testing.T, relayURL, displayName string, cats []store.CatGroupCat) (*GroupManager, *store.Store, *relay.Manager, *[]IncomingMessageEvent, *sync.Mutex) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "clowder.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rm, err := relay.NewManager(filepath.Join(dir, "relay.json"), nil, "test-1.0")
	if err != nil {
		t.Fatalf("new relay mgr: %v", err)
	}
	if _, err := rm.UpdateConfig(nil, &relayURL, nil, nil); err != nil {
		t.Fatalf("set relay url: %v", err)
	}
	t.Cleanup(func() { rm.Close() })

	attDir := filepath.Join(dir, "attachments")
	gm := NewGroupManager(st, rm, attDir)
	var mu sync.Mutex
	var received []IncomingMessageEvent
	gm.SetProviders(
		func(ctx context.Context) (string, []store.CatGroupCat, error) { return displayName, cats, nil },
		func(deviceID string) bool { return true },
		func(ctx context.Context, groupID, name string) (store.Topic, error) {
			return st.CreateTopic(ctx, store.Topic{
				Title:       name,
				ExternalKey: store.GroupTopicExternalKey(groupID),
				Status:      store.TopicIdle,
			}, nil)
		},
		func(ctx context.Context, topicID, name string) error {
			tp, err := st.GetTopic(ctx, topicID)
			if err != nil {
				return err
			}
			tp.Title = name
			_, err = st.UpdateTopic(ctx, tp)
			return err
		},
		func(ctx context.Context, topicID string) error {
			return st.DeleteTopic(ctx, topicID)
		},
		func(ctx context.Context, ev IncomingMessageEvent) error {
			mu.Lock()
			received = append(received, ev)
			mu.Unlock()
			return nil
		},
	)
	return gm, st, rm, &received, &mu
}

func TestGroupsEndToEndOwnerlessSyncAndEncryptedFile(t *testing.T) {
	t.Parallel()

	hub := relay.NewHub("", nil, "test-groups")
	if err := hub.EnableRooms(t.TempDir()); err != nil {
		t.Fatalf("enable rooms: %v", err)
	}
	defer hub.Close()
	srv := httptest.NewServer(hub.Handler())
	defer srv.Close()

	ctx := context.Background()
	gmA, _, rmA, _, _ := setupTestGroupPeer(t, srv.URL, "政东", []store.CatGroupCat{{ID: "banban", Name: "斑斑·丰"}})
	gmB, _, rmB, recvB, muB := setupTestGroupPeer(t, srv.URL, "老王", []store.CatGroupCat{{ID: "xiaoju", Name: "小橘"}})
	gmC, _, rmC, recvC, muC := setupTestGroupPeer(t, srv.URL, "林溪", []store.CatGroupCat{{ID: "tuanzi", Name: "团子"}})

	// 1. A creates group and invites offline B.
	viewA, err := gmA.CreateGroup(ctx, "联调小群", []string{"banban"}, []InviteTarget{{
		DeviceID:    rmB.Identity().DeviceID(),
		SignPub:     relay.B64U(rmB.Identity().PublicBytes()),
		DisplayName: "老王",
		Cats:        []store.CatGroupCat{{ID: "xiaoju", Name: "小橘"}},
	}}, srv.URL)
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	// 2. A uploads an encrypted file and sends a message mentioning @老王/小橘.
	sampleFile := filepath.Join(t.TempDir(), "reconnect.log")
	sampleBytes := []byte("23:01:02 reconnect ok\n23:01:05 peer_ack 18ms\n")
	if err := os.WriteFile(sampleFile, sampleBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	fref, err := gmA.UploadGroupFile(ctx, viewA.ID, sampleFile, "reconnect.log", "text/plain")
	if err != nil {
		t.Fatalf("upload group file: %v", err)
	}
	if _, wire, err := gmA.SendHumanMessage(ctx, viewA.ID, "@老王/小橘 帮看下这份重连日志", []GroupFileRef{fref}); err != nil {
		t.Fatalf("send human message: %v", err)
	} else if len(wire.Mentions) != 1 || wire.Mentions[0].CatName != "小橘" {
		t.Fatalf("expected mention of 小橘, got %+v", wire.Mentions)
	}

	// 3. Offline B comes online and syncs -> auto-discovers sealed invite, decrypts messages, downloads file.
	if err := gmB.SyncAll(ctx); err != nil {
		t.Fatalf("B sync all: %v", err)
	}
	snapB := gmB.Snapshot(ctx)
	if len(snapB.Groups) != 1 || snapB.Groups[0].Name != "联调小群" {
		t.Fatalf("B expected 1 group named 联调小群, got %+v", snapB.Groups)
	}
	muB.Lock()
	var gotFileID string
	for _, ev := range *recvB {
		if len(ev.Wire.Files) == 1 {
			gotFileID = ev.Wire.Files[0].FileID
		}
	}
	muB.Unlock()
	if gotFileID == "" {
		t.Fatalf("B did not receive encrypted file reference")
	}

	att, err := gmB.DownloadGroupFile(ctx, viewA.ID, gotFileID)
	if err != nil {
		t.Fatalf("B download group file: %v", err)
	}
	decrypted, err := os.ReadFile(att.Path)
	if err != nil || !bytes.Equal(decrypted, sampleBytes) {
		t.Fatalf("decrypted file mismatch: err=%v got=%q", err, string(decrypted))
	}

	// 4. Ownerless: B invites C and C renames the group.
	if err := gmB.InviteMember(ctx, viewA.ID, InviteTarget{
		DeviceID:    rmC.Identity().DeviceID(),
		SignPub:     relay.B64U(rmC.Identity().PublicBytes()),
		DisplayName: "林溪",
		Cats:        []store.CatGroupCat{{ID: "tuanzi", Name: "团子"}},
	}); err != nil {
		t.Fatalf("B invite C: %v", err)
	}
	if err := gmC.SyncAll(ctx); err != nil {
		t.Fatalf("C sync all: %v", err)
	}
	newName := "联调已收工群"
	if _, err := gmC.UpdateGroupSettings(ctx, viewA.ID, &newName, nil, nil); err != nil {
		t.Fatalf("C rename group: %v", err)
	}
	if err := gmA.SyncAll(ctx); err != nil {
		t.Fatalf("A sync after C rename: %v", err)
	}
	if gmA.Snapshot(ctx).Groups[0].Name != newName {
		t.Fatalf("A group name = %q, want %q", gmA.Snapshot(ctx).Groups[0].Name, newName)
	}
	_ = rmA
	muC.Lock()
	cCount := len(*recvC)
	muC.Unlock()
	if cCount == 0 {
		t.Fatalf("expected C to sync prior messages")
	}

	// 5. All members leave -> last leave dissolves room on hub.
	dA, err := gmA.LeaveGroup(ctx, viewA.ID)
	if err != nil || dA {
		t.Fatalf("A leave: dissolved=%v err=%v", dA, err)
	}
	dB, err := gmB.LeaveGroup(ctx, viewA.ID)
	if err != nil || dB {
		t.Fatalf("B leave: dissolved=%v err=%v", dB, err)
	}
	dC, err := gmC.LeaveGroup(ctx, viewA.ID)
	if err != nil || !dC {
		t.Fatalf("C leave (last): dissolved=%v err=%v", dC, err)
	}
}
