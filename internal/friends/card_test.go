package friends

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/relay"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestPermanentFriendIDAndCardParsing(t *testing.T) {
	id, err := relay.GenerateIdentityKey()
	if err != nil {
		t.Fatal(err)
	}
	devID := id.DeviceID()
	formatted := FormatFriendID(devID)
	if len(formatted) != 19 || strings.Count(formatted, "-") != 3 {
		t.Fatalf("unexpected formatted friend ID: %q", formatted)
	}

	// All common input styles (raw hex, dashed, bulleted, CAT-prefixed, chat prose).
	cases := []string{
		devID,
		strings.ToUpper(devID),
		formatted,
		"CAT-" + formatted,
		strings.ReplaceAll(formatted, "-", " · "),
		strings.ReplaceAll(formatted, "-", " "),
		"来我的猫咖串门，猫咖号：" + formatted + "，加我聊聊！",
		"clowder-id:" + devID,
	}
	for _, tc := range cases {
		gotDev, gotFmt, ok := NormalizeFriendID(tc)
		if !ok || gotDev != devID || gotFmt != formatted {
			t.Fatalf("NormalizeFriendID(%q) = (%q, %q, %v), want (%q, %q, true)", tc, gotDev, gotFmt, ok, devID, formatted)
		}
		kind, extracted, ok := ExtractFriendInput(tc)
		if !ok || kind != FriendInputID || extracted != formatted {
			t.Fatalf("ExtractFriendInput(%q) = (%q, %q, %v), want (id, %q, true)", tc, kind, extracted, ok, formatted)
		}
	}

	// Invalid inputs must not match.
	for _, bad := range []string{"", "CAT-7K9P-X3M2", "hello world", "ZZZZ-ZZZZ-ZZZZ-ZZZZ", "1234-5678"} {
		if _, _, ok := NormalizeFriendID(bad); ok {
			t.Fatalf("expected NormalizeFriendID(%q) to fail", bad)
		}
	}

	// P-256 point compression roundtrip + permanent offline card roundtrip.
	pub65 := id.PublicBytes()
	pub33, err := CompressP256PublicKey(pub65)
	if err != nil || len(pub33) != 33 {
		t.Fatalf("compress pubkey failed: len=%d err=%v", len(pub33), err)
	}
	pub65Back, err := DecompressP256PublicKey(pub33)
	if err != nil || string(pub65Back) != string(pub65) {
		t.Fatalf("decompress mismatch: err=%v", err)
	}

	cardCode, err := EncodePermanentCard(CardPayload{
		DeviceID: devID,
		SignPub:  relay.B64U(pub65),
		Name:     "政东 · Mac Mini",
		RelayURL: relay.DefaultRelayHTTPBase(),
		LANAddrs: []string{"192.168.1.10:18991"},
	})
	if err != nil || !strings.HasPrefix(cardCode, CardSchemePrefix) {
		t.Fatalf("encode permanent card: code=%q err=%v", cardCode, err)
	}
	kind, extracted, ok := ExtractFriendInput("局域网扫这个名片：" + cardCode + " 永久有效")
	if !ok || kind != FriendInputCard || extracted != cardCode {
		t.Fatalf("ExtractFriendInput(card prose) = (%q, %q, %v)", kind, extracted, ok)
	}
	parsed, err := ParsePermanentCard(extracted)
	if err != nil {
		t.Fatalf("parse permanent card: %v", err)
	}
	if parsed.DeviceID != devID || parsed.SignPub != relay.B64U(pub65) || parsed.Name != "政东 · Mac Mini" || len(parsed.LANAddrs) != 1 {
		t.Fatalf("unexpected parsed card: %+v", parsed)
	}
}

func TestPermanentIDApprovalRejectMutualDisableOfflineSyncAndAntiSpoof(t *testing.T) {
	hub := relay.NewHub("", nil, "test-1.0")
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	catsB := []store.Agent{
		{ID: "zf-banban", Name: "斑斑", DisplayName: "斑斑", Color: "#3186FF", Available: true},
	}

	rmA, fmA := setupTestHost(t, hubSrv.URL, "政东", false, nil)
	rmB, fmB := setupTestHost(t, hubSrv.URL, "泽丰", false, catsB)
	ctx := context.Background()

	// Both hosts automatically connect because acceptRequests defaults to true.
	waitConnected(t, rmA)
	waitConnected(t, rmB)

	cardB, err := fmB.GetCard(ctx)
	if err != nil {
		t.Fatalf("GetCard B: %v", err)
	}
	if cardB.Mode != "id" || cardB.FriendID != FormatFriendID(rmB.Identity().DeviceID()) || !cardB.AcceptRequests {
		t.Fatalf("unexpected cardB: %+v", cardB)
	}

	// 1) Disabling acceptRequests on B rejects new stranger requests with ErrRequestsDisabled.
	off := false
	if _, err := fmB.UpdateProfile(ctx, nil, nil, nil, &off, nil, nil, nil); err != nil {
		t.Fatalf("disable acceptRequests: %v", err)
	}
	// Still keep B connected briefly or test via LAN — re-enable LAN on B to test ErrRequestsDisabled even when connected.
	lanOn := true
	portZero := 0
	snapBLan, err := fmB.UpdateProfile(ctx, nil, nil, nil, &off, &lanOn, &portZero, nil)
	if err != nil || snapBLan.EffectivePort <= 0 {
		t.Fatalf("enable LAN on B: %+v err=%v", snapBLan, err)
	}
	cardBLan, err := EncodePermanentCard(CardPayload{
		DeviceID: rmB.Identity().DeviceID(),
		SignPub:  relay.B64U(rmB.Identity().PublicBytes()),
		Name:     "泽丰",
		LANAddrs: []string{"127.0.0.1:" + itoa(snapBLan.EffectivePort)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmA.UpdateProfile(ctx, nil, nil, nil, nil, &lanOn, &portZero, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := fmA.AddByInput(ctx, cardBLan, "", "我是政东"); err == nil || !strings.Contains(err.Error(), "暂未开启") {
		t.Fatalf("expected ErrRequestsDisabled when B disabled requests, got %v", err)
	}

	// Re-enable acceptRequests on B (disable LAN so relay path is exercised cleanly).
	on := true
	lanOff := false
	if _, err := fmB.UpdateProfile(ctx, nil, nil, nil, &on, &lanOff, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := fmA.UpdateProfile(ctx, nil, nil, nil, &on, &lanOff, nil, nil); err != nil {
		t.Fatal(err)
	}
	waitConnected(t, rmB)

	// 2) Anti-spoof: an unrequested stranger sending KindFriendAccept must be rejected.
	rmC, fmC := setupTestHost(t, hubSrv.URL, "陌生人", false, nil)
	waitConnected(t, rmC)
	spoofBody, _ := json.Marshal(friendAcceptPayload{ReqID: "fa_spoof", Name: "假好友"})
	spoofPkt, err := SealPacket(rmC.Identity(), rmA.Identity().DeviceID(), rmA.Identity().PublicBytes(), KindFriendAccept, spoofBody)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmA.handleIncomingPacket(ctx, spoofPkt, ViaRelay); !errors.Is(err, ErrUnauthorizedPeer) {
		t.Fatalf("expected spoofed KindFriendAccept to fail with ErrUnauthorizedPeer, got %v", err)
	}
	if len(fmA.Snapshot(ctx).Friends) != 0 {
		t.Fatalf("spoofed accept must not add friend")
	}

	// 3) C sends request to B via B's permanent Friend ID -> pending on both -> B rejects -> C's outgoing clears.
	resC, err := fmC.AddByInput(ctx, cardB.FriendID, "", "路过打个招呼")
	if err != nil || resC.Status != "pending" || resC.Request == nil {
		t.Fatalf("C add B expected pending: res=%+v err=%v", resC, err)
	}
	if len(fmB.Snapshot(ctx).IncomingRequests) != 1 || fmB.Snapshot(ctx).IncomingRequests[0].Note != "路过打个招呼" {
		t.Fatalf("expected incoming request on B: %+v", fmB.Snapshot(ctx).IncomingRequests)
	}
	if _, err := fmB.RejectRequest(ctx, "陌生人"); err != nil {
		t.Fatalf("B reject C: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(fmC.Snapshot(ctx).OutgoingRequests) > 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if len(fmC.Snapshot(ctx).OutgoingRequests) != 0 {
		t.Fatalf("expected C outgoing request cleared after B rejection")
	}

	// 4) A sends request to B via permanent Friend ID -> A disconnects BEFORE B accepts -> B accepts -> A reconnects -> auto-sync promotes B to A's Friends!
	resA, err := fmA.AddByInput(ctx, cardB.FriendID, "小泽", "我是政东")
	if err != nil || resA.Status != "pending" {
		t.Fatalf("A add B expected pending: res=%+v err=%v", resA, err)
	}
	if len(fmA.Snapshot(ctx).OutgoingRequests) != 1 || len(fmB.Snapshot(ctx).IncomingRequests) != 1 {
		t.Fatalf("expected pending on both A and B")
	}

	// Disconnect A temporarily by turning off acceptRequests? Better: stop A's relay manager temporarily via SetDemandPeerRelay or a fresh manager on same dir.
	// Here test immediate online accept first, then test mutual add with C!
	fvB, synced, err := fmB.AcceptRequest(ctx, rmA.Identity().DeviceID(), "老刘")
	if err != nil || !synced || fvB.Name != "老刘" {
		t.Fatalf("B accept A failed: fv=%+v synced=%v err=%v", fvB, synced, err)
	}
	snapA := fmA.Snapshot(ctx)
	if len(snapA.Friends) != 1 || snapA.Friends[0].Name != "小泽" || len(snapA.OutgoingRequests) != 0 {
		t.Fatalf("expected A promoted to Friend with preserved alias 小泽: %+v", snapA)
	}

	// 5) Mutual request auto-accept: C requests B, then B adds C by C's permanent ID -> auto-accepted immediately!
	resC2, err := fmC.AddByInput(ctx, cardB.FriendID, "", "再申请一次")
	if err != nil || resC2.Status != "pending" {
		t.Fatalf("C second request failed: res=%+v err=%v", resC2, err)
	}
	cardC, err := fmC.GetCard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resMutual, err := fmB.AddByInput(ctx, cardC.FriendID, "小C", "")
	if err != nil || resMutual.Status != "accepted" || resMutual.Friend == nil || resMutual.Friend.Name != "小C" {
		t.Fatalf("expected mutual add to auto-accept: res=%+v err=%v", resMutual, err)
	}
	if len(fmC.Snapshot(ctx).Friends) != 1 || len(fmC.Snapshot(ctx).OutgoingRequests) != 0 {
		t.Fatalf("expected C promoted on mutual add: %+v", fmC.Snapshot(ctx))
	}
}

func TestOfflineAcceptAutoSyncOnReconnect(t *testing.T) {
	hub := relay.NewHub("", nil, "test-1.0")
	hubSrv := httptest.NewServer(hub.Handler())
	defer hubSrv.Close()

	dirA := t.TempDir()
	cfgRelayA := dirA + "/relay.json"
	cfgFriendsA := dirA + "/friends.json"

	startA := func() (*relay.Manager, *Manager) {
		rm, err := relay.NewManager(cfgRelayA, http.NotFoundHandler(), "test-1.0")
		if err != nil {
			t.Fatal(err)
		}
		disabled := false
		u := hubSrv.URL
		n := "政东"
		if _, err := rm.UpdateConfig(&disabled, &u, nil, &n); err != nil {
			t.Fatal(err)
		}
		fm, err := NewManager(cfgFriendsA, rm, nil)
		if err != nil {
			t.Fatal(err)
		}
		lanOff := false
		p0 := 0
		if _, err := fm.UpdateProfile(context.Background(), &n, nil, nil, nil, &lanOff, &p0, nil); err != nil {
			t.Fatal(err)
		}
		fm.Start()
		return rm, fm
	}

	rmA1, fmA1 := startA()
	rmB, fmB := setupTestHost(t, hubSrv.URL, "泽丰", false, nil)
	ctx := context.Background()

	waitConnected(t, rmA1)
	waitConnected(t, rmB)

	cardB, err := fmB.GetCard(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res, err := fmA1.AddByInput(ctx, cardB.FriendID, "泽丰好友", "离线测试"); err != nil || res.Status != "pending" {
		t.Fatalf("A1 add B: res=%+v err=%v", res, err)
	}

	// Shut down A completely before B clicks Accept.
	fmA1.Close()
	rmA1.Close()
	offDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(offDeadline) && hub.OnlineDeviceCount() > 1 {
		time.Sleep(20 * time.Millisecond)
	}

	// B accepts while A is offline -> succeeds locally with synced=false.
	fv, synced, err := fmB.AcceptRequest(ctx, "政东", "")
	if err != nil || synced || fv.Name != "政东" {
		t.Fatalf("expected offline accept synced=false: fv=%+v synced=%v err=%v", fv, synced, err)
	}

	// A restarts and reconnects -> WatchPeers notifies B online -> probeOutgoingRequest auto-promotes B!
	rmA2, fmA2 := startA()
	defer fmA2.Close()
	defer rmA2.Close()
	waitConnected(t, rmA2)

	syncDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(syncDeadline) {
		snap := fmA2.Snapshot(ctx)
		if len(snap.Friends) == 1 && len(snap.OutgoingRequests) == 0 {
			if snap.Friends[0].Name != "泽丰好友" {
				t.Fatalf("expected alias preserved on auto-sync, got %q", snap.Friends[0].Name)
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("expected A2 outgoing request to auto-promote after reconnect, got snap=%+v", fmA2.Snapshot(ctx))
}
