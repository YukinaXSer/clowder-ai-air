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
	var openedExtIDs []string
	var revealedDirs []string
	srv.openChromeFn = func(extID string) error {
		openedExtIDs = append(openedExtIDs, extID)
		return nil
	}
	srv.revealDirFn = func(dir string) error {
		revealedDirs = append(revealedDirs, dir)
		return nil
	}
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

	// 4. Enable MCP with openGuide=true adds clowder-browser & triggers Chrome + folder reveal
	rec = doReq(http.MethodPost, "/api/v1/browser/enable-mcp", map[string]any{"openGuide": true})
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
	if len(openedExtIDs) != 1 || openedExtIDs[0] != "" || len(revealedDirs) != 1 {
		t.Fatalf("expected Chrome + Finder launch on enable-mcp, got opened=%v revealed=%v", openedExtIDs, revealedDirs)
	}

	// 5. Uninstall removes clowder-browser from Library, deletes target extension dir, and opens extension detail page
	rec = doReq(http.MethodPost, "/api/v1/browser/uninstall", map[string]any{
		"removeFolder": true,
		"openChrome":   true,
		"dir":          extDir,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST uninstall: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(extDir); !os.IsNotExist(err) {
		t.Fatalf("expected extDir to be removed on uninstall, err=%v", err)
	}
	viewAfter, _ := mgr.View()
	for _, m := range viewAfter.MCP {
		if m.Name == "clowder-browser" {
			t.Fatalf("clowder-browser still present after uninstall")
		}
	}
	if len(openedExtIDs) != 2 || openedExtIDs[1] != browser.ExtensionID {
		t.Fatalf("expected uninstall to open Chrome extension details for %q, got %v", browser.ExtensionID, openedExtIDs)
	}

	// 6. WebSocket rejects foreign Origin
	wsReq := httptest.NewRequest(http.MethodGet, "/api/v1/browser/ws", nil)
	wsReq.RemoteAddr = "127.0.0.1:54322"
	wsReq.Header.Set("Origin", "https://evil.example.com")
	wsRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(wsRec, wsReq)
	if wsRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign origin, got %d", wsRec.Code)
	}
}
