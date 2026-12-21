package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/plugins"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestServerPluginSettingsGetSaveAndTestEndpoints(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatalf("node is required for plugin settings server test: %v", err)
	}

	home := t.TempDir()
	srcDir := filepath.Join(t.TempDir(), "relay-srv-mock")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hookJS := `
let buf = "";
process.stdin.setEncoding("utf8");
process.stdin.on("data", c => buf += c);
process.stdin.on("end", () => {
  const req = JSON.parse(buf || "{}");
  const s = (req.payload && req.payload.settings) || {};
  if (req.action === "test") {
    const ok = s.token === "valid-tok-8888";
    console.log(JSON.stringify({ ok: true, result: { ok, message: ok ? "中继连通正常" : "401 Token 无效" } }));
    return;
  }
  console.log(JSON.stringify({ ok: true }));
});
`
	if err := os.WriteFile(filepath.Join(srcDir, "hook.mjs"), []byte(hookJS), 0o644); err != nil {
		t.Fatal(err)
	}
	mf := `{
  "schemaVersion": 2,
  "id": "relay-srv-mock",
  "name": "Relay Server Mock",
  "version": "1.0.0",
  "kind": "extension",
  "settings": [
    { "key": "url", "label": "地址", "type": "text", "required": true },
    { "key": "token", "label": "令牌", "type": "secret", "required": true }
  ],
  "hook": {
    "command": ["node", "hook.mjs"],
    "timeoutSeconds": 15,
    "actions": ["configure", "test"]
  }
}`
	if err := os.WriteFile(filepath.Join(srcDir, plugins.ManifestFileName), []byte(mf), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(home, "clowder.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()

	pm := plugins.NewManager(filepath.Join(home, "plugins"), reg)
	srv.SetPluginsManager(pm)

	installBody, _ := json.Marshal(plugins.InstallRequest{Source: srcDir})
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/plugins/install", bytes.NewReader(installBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("install failed: %d %s", rec.Code, rec.Body.String())
	}

	// GET /api/v1/plugins must explicitly serialize settingsConfigured=false for unconfigured plugin.
	recList := httptest.NewRecorder()
	srv.mux.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, "/api/v1/plugins", nil))
	if recList.Code != http.StatusOK || !strings.Contains(recList.Body.String(), `"settingsConfigured":false`) {
		t.Fatalf("expected settingsConfigured=false in GET /api/v1/plugins, got %d %s", recList.Code, recList.Body.String())
	}

	// GET settings -> unconfigured
	recGet := httptest.NewRecorder()
	srv.mux.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/v1/plugins/relay-srv-mock/settings", nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET settings failed: %d %s", recGet.Code, recGet.Body.String())
	}
	var snap plugins.SettingsSnapshot
	if err := json.Unmarshal(recGet.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Configured || !snap.CanTest {
		t.Fatalf("unexpected initial GET settings snapshot: %+v", snap)
	}

	// POST test with invalid token -> ok=false
	testFailBody, _ := json.Marshal(plugins.SaveSettingsRequest{
		Values: map[string]any{"url": "https://example.com", "token": "wrong"},
	})
	recTestFail := httptest.NewRecorder()
	srv.mux.ServeHTTP(recTestFail, httptest.NewRequest(http.MethodPost, "/api/v1/plugins/relay-srv-mock/settings/test", bytes.NewReader(testFailBody)))
	if recTestFail.Code != http.StatusOK {
		t.Fatalf("POST test failed: %d %s", recTestFail.Code, recTestFail.Body.String())
	}
	var testFailRes plugins.SettingsTestResult
	if err := json.Unmarshal(recTestFail.Body.Bytes(), &testFailRes); err != nil {
		t.Fatal(err)
	}
	if testFailRes.OK || !strings.Contains(testFailRes.Message, "401") {
		t.Fatalf("expected failed probe result, got %+v", testFailRes)
	}

	// PUT settings -> saves and redacts secret in HTTP body
	saveBody, _ := json.Marshal(plugins.SaveSettingsRequest{
		Values: map[string]any{"url": "https://example.com", "token": "valid-tok-8888"},
	})
	recSave := httptest.NewRecorder()
	srv.mux.ServeHTTP(recSave, httptest.NewRequest(http.MethodPut, "/api/v1/plugins/relay-srv-mock/settings", bytes.NewReader(saveBody)))
	if recSave.Code != http.StatusOK {
		t.Fatalf("PUT settings failed: %d %s", recSave.Code, recSave.Body.String())
	}
	if strings.Contains(recSave.Body.String(), "valid-tok-8888") {
		t.Fatalf("HTTP response leaked plaintext secret: %s", recSave.Body.String())
	}
	var saveResp struct {
		Settings plugins.SettingsSnapshot `json:"settings"`
		Plugin   plugins.PluginInfo       `json:"plugin"`
	}
	if err := json.Unmarshal(recSave.Body.Bytes(), &saveResp); err != nil {
		t.Fatal(err)
	}
	if !saveResp.Settings.Configured || saveResp.Plugin.SettingsConfigured == nil || !*saveResp.Plugin.SettingsConfigured || saveResp.Settings.Secrets["token"] != "••••8888" {
		t.Fatalf("unexpected save response: %+v", saveResp)
	}

	// POST test with empty token -> uses stored secret -> ok=true
	testOKBody, _ := json.Marshal(plugins.SaveSettingsRequest{
		Values: map[string]any{"url": "https://example.com", "token": ""},
	})
	recTestOK := httptest.NewRecorder()
	srv.mux.ServeHTTP(recTestOK, httptest.NewRequest(http.MethodPost, "/api/v1/plugins/relay-srv-mock/settings/test", bytes.NewReader(testOKBody)))
	if recTestOK.Code != http.StatusOK {
		t.Fatalf("POST test OK failed: %d %s", recTestOK.Code, recTestOK.Body.String())
	}
	var testOKRes plugins.SettingsTestResult
	if err := json.Unmarshal(recTestOK.Body.Bytes(), &testOKRes); err != nil {
		t.Fatal(err)
	}
	if !testOKRes.OK || !strings.Contains(testOKRes.Message, "中继连通正常") {
		t.Fatalf("expected OK probe result using stored secret, got %+v", testOKRes)
	}
}
