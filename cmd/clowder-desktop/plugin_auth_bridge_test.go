package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/plugins"
)

func TestDesktopBridgePluginAuthCaptureRoute(t *testing.T) {
	br, err := startDesktopBridge("http://127.0.0.1:18280", nil, nil)
	if err != nil {
		t.Fatalf("startDesktopBridge: %v", err)
	}
	defer br.Close()

	pluginsDir := t.TempDir()
	src := plugins.ActivePluginSource{
		PluginID:   "corp-ext",
		PluginsDir: pluginsDir,
		Spec: plugins.HostPluginSourceSpec{
			ID:   "corp-forge",
			Name: "内网插件源",
			Auth: &plugins.HostAppUpdateAuthSpec{
				LoginURL:        "https://forge.example.com/org/plugins",
				ReadyCookieName: "sso_sid",
				Label:           "登录内网插件源",
			},
		},
	}

	ctrl := newDesktopPluginAuthController("")
	ctrl.resolveSourceFn = func(pluginID, sourceID string) (plugins.ActivePluginSource, bool) {
		if sourceID == "corp-forge" && (pluginID == "" || pluginID == "corp-ext") {
			return src, true
		}
		return plugins.ActivePluginSource{}, false
	}
	var nextErr error
	ctrl.captureAuthFn = func(_ context.Context, _ plugins.ActivePluginSource) (*plugins.AppUpdateAuthSession, error) {
		if nextErr != nil {
			return nil, nextErr
		}
		return &plugins.AppUpdateAuthSession{
			Cookies: []plugins.AppUpdateCookie{{Name: "sso_sid", Value: "captured-1"}},
		}, nil
	}
	br.SetPluginAuthHandler(ctrl)

	post := func(token string, body map[string]any) *http.Response {
		b, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, br.baseURL+"/plugin-auth/capture", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set(desktopBridgeTokenHdr, token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Missing bridge token -> 401.
	resp := post("", map[string]any{"pluginId": "corp-ext", "sourceId": "corp-forge"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// 2. Valid capture -> saves 0600 session on disk and returns ok=true.
	resp = post(br.token, map[string]any{"pluginId": "corp-ext", "sourceId": "corp-forge"})
	var okBody desktopPluginAuthResult
	_ = json.NewDecoder(resp.Body).Decode(&okBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !okBody.OK || okBody.Cancelled || okBody.CapturedAt == "" {
		t.Fatalf("unexpected capture response: status=%d body=%+v", resp.StatusCode, okBody)
	}
	saved, err := src.LoadAuthSession()
	if err != nil || saved == nil || len(saved.Cookies) != 1 || saved.Cookies[0].Value != "captured-1" {
		t.Fatalf("expected saved auth session on disk, got %+v err=%v", saved, err)
	}

	// 3. User cancels browser window -> 200 with cancelled=true.
	nextErr = errAuthBrowserCancelled
	resp = post(br.token, map[string]any{"pluginId": "corp-ext", "sourceId": "corp-forge"})
	var cancelBody desktopPluginAuthResult
	_ = json.NewDecoder(resp.Body).Decode(&cancelBody)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || cancelBody.OK || !cancelBody.Cancelled {
		t.Fatalf("unexpected cancel response: status=%d body=%+v", resp.StatusCode, cancelBody)
	}

	// 4. Unknown sourceId -> 400.
	nextErr = nil
	resp = post(br.token, map[string]any{"pluginId": "corp-ext", "sourceId": "missing"})
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown sourceId, got %d", resp.StatusCode)
	}
}
