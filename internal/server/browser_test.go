package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/liu-zhengdong/clowder-ai/internal/browser"
	"github.com/liu-zhengdong/clowder-ai/internal/library"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestBrowserHTTPConfigOriginAndEnableMCP(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	home := t.TempDir()
	_ = os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o755)

	mgr := library.NewManager(filepath.Join(home, ".clowder-v2", "library"), library.Options{
		HomeDir:     home,
		DisablePATH: true,
	})
	srv := New(st, nil, runtime.NewDefaultRegistry())
	srv.SetLibraryManager(mgr)
	srv.SetBrowserEnv("http://127.0.0.1:3030", "/usr/local/bin/clowder")
	defer srv.Close()

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.RemoteAddr = "127.0.0.1:54321"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	// 1. Status returns defaults & fixed extension ID
	rec := doReq(http.MethodGet, "/api/v1/browser/status", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status: %d %s", rec.Code, rec.Body.String())
	}
	var stResp struct {
		ExtensionID string         `json:"extensionId"`
		Config      browser.Config `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stResp); err != nil {
		t.Fatal(err)
	}
	if stResp.ExtensionID != browser.ExtensionID {
		t.Fatalf("unexpected extensionId: %q", stResp.ExtensionID)
	}
	if stResp.Config.IdleTimeoutSec != 180 || stResp.Config.MaxTabsPerSession != 6 {
		t.Fatalf("unexpected default config: %+v", stResp.Config)
	}

	// 2. Update config persists to SQLite settings and survives a new Server instance
	rec = doReq(http.MethodPut, "/api/v1/browser/config", browser.Config{IdleTimeoutSec: 240, MaxTabsPerSession: 8})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT config: %d %s", rec.Code, rec.Body.String())
	}
	srv2 := New(st, nil, runtime.NewDefaultRegistry())
	defer srv2.Close()
	if got := srv2.browser.Config(); got.IdleTimeoutSec != 240 || got.MaxTabsPerSession != 8 {
		t.Fatalf("persisted config not restored: %+v", got)
	}

	// 3. Install to temp folder succeeds
	extDir := filepath.Join(t.TempDir(), "ext")
	rec = doReq(http.MethodPost, "/api/v1/browser/install", map[string]string{"dir": extDir})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST install: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(extDir, "manifest.json")); err != nil {
		t.Fatalf("manifest.json not written: %v", err)
	}

	// 4. Enable MCP adds clowder-browser into Library MCP list
	rec = doReq(http.MethodPost, "/api/v1/browser/enable-mcp", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST enable-mcp: %d %s", rec.Code, rec.Body.String())
	}
	view, err := mgr.View()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range view.MCP {
		if m.Name == "clowder-browser" && m.Command == "/usr/local/bin/clowder" && len(m.Args) == 2 && m.Args[0] == "mcp" && m.Args[1] == "browser" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("clowder-browser not found in library MCP: %+v", view.MCP)
	}

	// 5. WebSocket rejects foreign Origin
	wsReq := httptest.NewRequest(http.MethodGet, "/api/v1/browser/ws", nil)
	wsReq.RemoteAddr = "127.0.0.1:54322"
	wsReq.Header.Set("Origin", "https://evil.example.com")
	wsRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wsRec, wsReq)
	if wsRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign origin, got %d", wsRec.Code)
	}
}
