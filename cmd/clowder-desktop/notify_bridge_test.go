package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeNotifier struct {
	mu              sync.Mutex
	perm            string
	requestResult   string
	canOpenSettings bool
	openedSettings  bool
	sent            []notifySendRequest
	cleared         []string
}

func (f *fakeNotifier) PermissionState() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.perm
}

func (f *fakeNotifier) RequestPermission() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.requestResult != "" {
		f.perm = f.requestResult
	}
	return f.perm
}

func (f *fakeNotifier) Send(req notifySendRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, req)
	return nil
}

func (f *fakeNotifier) Clear(tag string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared = append(f.cleared, tag)
	return nil
}

func (f *fakeNotifier) CanOpenSettings() bool {
	return f.canOpenSettings
}

func (f *fakeNotifier) OpenSettings() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.openedSettings = true
	return nil
}

func TestDesktopBridgeWindowURLAndAuth(t *testing.T) {
	fn := &fakeNotifier{perm: permDefault, requestResult: permGranted, canOpenSettings: true}
	focused := false
	b, err := startDesktopBridge("http://127.0.0.1:3030", fn, func() { focused = true })
	if err != nil {
		t.Fatalf("startDesktopBridge failed: %v", err)
	}
	defer b.Close()

	// 1. WindowURL embeds bootstrap config only in URL fragment.
	winURL := b.WindowURL("http://127.0.0.1:3030")
	parsed, err := url.Parse(winURL)
	if err != nil {
		t.Fatalf("parse window URL: %v", err)
	}
	if parsed.RawQuery != "" {
		t.Fatalf("expected empty query string, got %q", parsed.RawQuery)
	}
	if !strings.HasPrefix(parsed.Fragment, desktopBridgeHashPrefix) {
		t.Fatalf("expected fragment prefix %q, got %q", desktopBridgeHashPrefix, parsed.Fragment)
	}
	rawJSON, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(parsed.Fragment, desktopBridgeHashPrefix))
	if err != nil {
		t.Fatalf("decode bootstrap fragment: %v", err)
	}
	var boot desktopBridgeBootstrap
	if err := json.Unmarshal(rawJSON, &boot); err != nil {
		t.Fatalf("unmarshal bootstrap: %v", err)
	}
	if boot.BridgeURL != b.baseURL || boot.Token != b.token || !boot.CanOpenSettings {
		t.Fatalf("unexpected bootstrap payload: %+v", boot)
	}

	// 2. Rejects wrong origin and missing/wrong token.
	reqBadOrigin, _ := http.NewRequest(http.MethodGet, b.baseURL+"/permission", nil)
	reqBadOrigin.Header.Set("Origin", "http://evil.example")
	reqBadOrigin.Header.Set(desktopBridgeTokenHdr, b.token)
	resp, err := http.DefaultClient.Do(reqBadOrigin)
	if err != nil {
		t.Fatalf("request bad origin: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bad origin, got %d", resp.StatusCode)
	}

	reqNoToken, _ := http.NewRequest(http.MethodGet, b.baseURL+"/permission", nil)
	reqNoToken.Header.Set("Origin", "http://127.0.0.1:3030")
	resp, err = http.DefaultClient.Do(reqNoToken)
	if err != nil {
		t.Fatalf("request no token: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing token, got %d", resp.StatusCode)
	}

	// 3. Permission check -> request -> notify -> clear -> open settings.
	doJSON := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req, _ := http.NewRequest(method, b.baseURL+path, &buf)
		req.Header.Set("Origin", "http://127.0.0.1:3030")
		req.Header.Set(desktopBridgeTokenHdr, b.token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer r.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(r.Body).Decode(&out)
		return r.StatusCode, out
	}

	code, permRes := doJSON(http.MethodGet, "/permission", nil)
	if code != http.StatusOK || permRes["state"] != permDefault {
		t.Fatalf("unexpected GET /permission: code=%d body=%v", code, permRes)
	}

	code, permRes = doJSON(http.MethodPost, "/permission/request", nil)
	if code != http.StatusOK || permRes["state"] != permGranted {
		t.Fatalf("unexpected POST /permission/request: code=%d body=%v", code, permRes)
	}

	code, _ = doJSON(http.MethodPost, "/notify", notifySendRequest{
		Title:   "测试通知",
		Body:    "Claude @了你",
		Tag:     "clowder:topic:t-1",
		Silent:  true,
		Kind:    "ping",
		TopicID: "t-1",
	})
	if code != http.StatusOK || len(fn.sent) != 1 || fn.sent[0].TopicID != "t-1" || !fn.sent[0].Silent {
		t.Fatalf("unexpected POST /notify: code=%d sent=%+v", code, fn.sent)
	}

	code, _ = doJSON(http.MethodPost, "/notify/clear", notifyClearRequest{Tag: "clowder:topic:t-1"})
	if code != http.StatusOK || len(fn.cleared) != 1 || fn.cleared[0] != "clowder:topic:t-1" {
		t.Fatalf("unexpected POST /notify/clear: code=%d cleared=%v", code, fn.cleared)
	}

	code, _ = doJSON(http.MethodPost, "/settings", nil)
	if code != http.StatusOK || !fn.openedSettings {
		t.Fatalf("unexpected POST /settings: code=%d opened=%v", code, fn.openedSettings)
	}

	// 4. SSE click event delivery and window focus callback.
	sseReq, _ := http.NewRequest(http.MethodGet, b.baseURL+"/events?token="+url.QueryEscape(b.token), nil)
	sseReq.Header.Set("Origin", "http://127.0.0.1:3030")
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("connect SSE: %v", err)
	}
	defer sseResp.Body.Close()

	reader := bufio.NewReader(sseResp.Body)
	// Read initial ": connected" comment + blank line.
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatalf("read SSE connected comment: %v", err)
	}
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatalf("read SSE blank line: %v", err)
	}

	b.EmitNotificationClick(notificationClickEvent{Kind: "work", TopicID: "t-2", WorkID: "w-9", WorkVersion: 3})

	done := make(chan string, 1)
	go func() {
		var lines []string
		for i := 0; i < 3; i++ {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			lines = append(lines, strings.TrimSpace(line))
		}
		done <- strings.Join(lines, "\n")
	}()

	select {
	case raw := <-done:
		if !strings.Contains(raw, "event: notification_click") || !strings.Contains(raw, `"workId":"w-9"`) {
			t.Fatalf("unexpected SSE event: %q", raw)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE notification_click")
	}

	if !focused {
		t.Fatal("expected EmitNotificationClick to focus main window")
	}
}

func TestClickEventFromUserInfoAndSafeServiceWithoutStartup(t *testing.T) {
	ev := clickEventFromUserInfo(map[string]any{
		"kind":        "work",
		"topicId":     "t-1",
		"workId":      "w-2",
		"workVersion": "4",
	})
	if ev.Kind != "work" || ev.TopicID != "t-1" || ev.WorkID != "w-2" || ev.WorkVersion != 4 {
		t.Fatalf("unexpected click event: %+v", ev)
	}

	// Unstarted safeNotificationService must gracefully report unsupported instead of panicking.
	svc := newSafeNotificationService()
	if got := svc.PermissionState(); got != permUnsupported {
		t.Fatalf("expected unsupported before startup, got %q", got)
	}
	if got := svc.RequestPermission(); got != permUnsupported {
		t.Fatalf("expected unsupported request before startup, got %q", got)
	}
}
