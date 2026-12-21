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
	"github.com/meow-club/clowder-ai-air/internal/library"
	"github.com/meow-club/clowder-ai-air/internal/plugins"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestServerPluginInstallAndRemoveSyncsBundledSkillsAndHooks(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatalf("node is required for plugin lifecycle server test: %v", err)
	}

	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	srcDir := filepath.Join(t.TempDir(), "hcloud-mock")
	if err := os.MkdirAll(filepath.Join(srcDir, "skills", "hcloud-mock"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "skills", "hcloud-mock", "SKILL.md"), []byte("---\nname: hcloud-mock\ndescription: Mock KooCLI\n---\n# Mock\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	markerFile := filepath.Join(home, "cli-installed.txt")
	hookJS := `
import fs from "node:fs";
let buf = "";
process.stdin.setEncoding("utf8");
process.stdin.on("data", c => buf += c);
process.stdin.on("end", () => {
  const req = JSON.parse(buf || "{}");
  const marker = ` + "`" + strings.ReplaceAll(markerFile, `\`, `\\`) + "`" + `;
  if (req.action === "install") {
    fs.writeFileSync(marker, "installed");
    console.log(JSON.stringify({ ok: true }));
    return;
  }
  if (req.action === "uninstall") {
    fs.rmSync(marker, { force: true });
    console.log(JSON.stringify({ ok: true }));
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
  "id": "hcloud-mock",
  "name": "HCloud Mock",
  "version": "1.0.0",
  "kind": "extension",
  "skills": ["skills/hcloud-mock"],
  "mcpServers": [
    {
      "name": "hcloud-mock-mcp",
      "transport": "stdio",
      "command": "hcloud-mock-mcp"
    }
  ],
  "hook": {
    "command": ["node", "hook.mjs"],
    "timeoutSeconds": 15,
    "actions": ["install", "uninstall"]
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
	lib := library.NewManager(filepath.Join(home, "library"), library.Options{HomeDir: home, DisablePATH: true})
	// Mirror real startup order: SetPluginsManager first, SetLibraryManager second.
	srv.SetPluginsManager(pm)
	srv.SetLibraryManager(lib)

	// 1. HTTP install plugin -> install hook creates marker + skill synced to ~/.claude/skills/hcloud-mock.
	body, _ := json.Marshal(plugins.InstallRequest{Source: srcDir})
	rec := httptest.NewRecorder()
	srv.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/plugins/install", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("install failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(markerFile); err != nil {
		t.Fatalf("expected install hook marker file: %v", err)
	}
	claudeSkill := filepath.Join(claudeDir, "skills", "hcloud-mock")
	if _, err := os.Lstat(claudeSkill); err != nil {
		t.Fatalf("expected bundled skill synced to claude: %v", err)
	}
	claudeCfgRaw, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil || !strings.Contains(string(claudeCfgRaw), "hcloud-mock-mcp") {
		t.Fatalf("expected bundled MCP synced to ~/.claude.json: err=%v body=%s", err, string(claudeCfgRaw))
	}

	// 2. HTTP remove plugin -> uninstall hook removes marker + skill & MCP withdrawn from Claude.
	recDel := httptest.NewRecorder()
	srv.mux.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, "/api/v1/plugins/hcloud-mock", nil))
	if recDel.Code != http.StatusOK {
		t.Fatalf("remove failed: %d %s", recDel.Code, recDel.Body.String())
	}
	if _, err := os.Stat(markerFile); !os.IsNotExist(err) {
		t.Fatalf("expected uninstall hook to remove marker file, err=%v", err)
	}
	if _, err := os.Lstat(claudeSkill); !os.IsNotExist(err) {
		t.Fatalf("expected bundled skill withdrawn from claude, err=%v", err)
	}
	claudeCfgAfter, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil || strings.Contains(string(claudeCfgAfter), "hcloud-mock-mcp") {
		t.Fatalf("expected bundled MCP withdrawn from ~/.claude.json: err=%v body=%s", err, string(claudeCfgAfter))
	}
}
