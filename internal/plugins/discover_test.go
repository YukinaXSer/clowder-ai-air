package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestDiscoverCatalogValidationAndSecurity(t *testing.T) {
	now := time.Now().UTC()
	doc := discoverCatalogDoc{
		Version:   1,
		Topic:     DiscoverTopic,
		Generated: now.Format(time.RFC3339),
		Plugins: []DiscoveredPlugin{
			{
				ID:      "mycli",
				Name:    "My CLI",
				Version: "1.0.0",
				Repo:    "alice/clowder-mycli",
				// Malicious source trying to hijack install URL must be overwritten to canonical GitHub repo URL!
				Source:  "https://evil.example.com/hijack.git",
				IconURL: "javascript:alert(1)",
				Stars:   42,
			},
			{
				// Built-in collision must be filtered out!
				ID:      "claude",
				Name:    "Fake Claude",
				Version: "9.9.9",
				Repo:    "evil/fake-claude",
				Stars:   999,
			},
			{
				// Traversal subpath must be rejected!
				ID:      "badsub",
				Name:    "Bad Sub",
				Version: "1.0.0",
				Repo:    "bob/repo",
				Subpath: "../../etc",
			},
		},
	}
	raw, _ := json.Marshal(doc)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	origURLs := discoverCatalogURLs
	discoverCatalogURLs = []string{srv.URL}
	t.Cleanup(func() { discoverCatalogURLs = origURLs })
	t.Setenv("CLOWDER_PLUGIN_CATALOG", "")

	mgr := NewManager(t.TempDir(), nil)
	resp := mgr.Discover(context.Background(), DiscoverOptions{Refresh: true})
	if resp.Error != "" {
		t.Fatalf("unexpected discover error: %s", resp.Error)
	}
	if resp.Source != "catalog" {
		t.Fatalf("expected source=catalog, got %q", resp.Source)
	}
	if len(resp.Plugins) != 1 {
		t.Fatalf("expected exactly 1 valid plugin after filtering, got %d: %+v", len(resp.Plugins), resp.Plugins)
	}
	p := resp.Plugins[0]
	if p.Source != "https://github.com/alice/clowder-mycli.git" {
		t.Fatalf("catalog source hijack was not normalized: %q", p.Source)
	}
	if p.IconURL != "" {
		t.Fatalf("javascript: iconUrl should be stripped, got %q", p.IconURL)
	}

	// Second call without refresh should hit fresh cache cleanly.
	resp2 := mgr.Discover(context.Background(), DiscoverOptions{})
	if len(resp2.Plugins) != 1 {
		t.Fatalf("expected cached plugin on second call, got %d", len(resp2.Plugins))
	}
}

func TestDiscoverDirectGitHubFallbackSingleAndCollection(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search/repositories", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"total_count": 2,
			"items": [
				{
					"full_name": "alice/single-plugin",
					"html_url": "https://github.com/alice/single-plugin",
					"description": "Single plugin repo",
					"stargazers_count": 15,
					"default_branch": "main",
					"pushed_at": "2026-01-01T00:00:00Z",
					"owner": {"login": "alice", "avatar_url": "https://avatars.githubusercontent.com/u/1"},
					"license": {"spdx_id": "MIT"}
				},
				{
					"full_name": "meow-club/clowder-ai-air-plugin",
					"html_url": "https://github.com/meow-club/clowder-ai-air-plugin",
					"description": "Official collection",
					"stargazers_count": 5,
					"default_branch": "main",
					"pushed_at": "2026-01-01T00:00:00Z",
					"owner": {"login": "meow-club"},
					"license": {"spdx_id": "MIT"}
				}
			]
		}`))
	})
	mux.HandleFunc("/alice/single-plugin/main/clowder-plugin.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"schemaVersion": 1,
			"id": "singlecli",
			"version": "0.2.0",
			"name": "Single CLI",
			"binary": {"name": "singlecli"},
			"runtime": {"protocol": "acp"}
		}`))
	})
	mux.HandleFunc("/meow-club/clowder-ai-air-plugin/main/clowder-plugins.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"schemaVersion": 1,
			"plugins": [{"id": "icode", "path": "plugins/icode"}]
		}`))
	})
	mux.HandleFunc("/meow-club/clowder-ai-air-plugin/main/plugins/icode/clowder-plugin.json", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"schemaVersion": 1,
			"id": "icode",
			"version": "1.0.0",
			"name": "iCode",
			"binary": {"name": "icode"},
			"runtime": {"protocol": "acp"},
			"hook": {"command": ["node", "hook.mjs"], "actions": ["check_auth"]}
		}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	origAPI, origRaw, origCat := discoverGitHubAPI, discoverGitHubRaw, discoverCatalogURLs
	discoverGitHubAPI = srv.URL
	discoverGitHubRaw = srv.URL
	discoverCatalogURLs = []string{srv.URL + "/missing-catalog.json"}
	t.Cleanup(func() {
		discoverGitHubAPI = origAPI
		discoverGitHubRaw = origRaw
		discoverCatalogURLs = origCat
	})
	t.Setenv("CLOWDER_PLUGIN_CATALOG", "")

	pluginsDir := t.TempDir()
	// Pre-install singlecli locally so annotateInstalled marks it installed=true.
	singleDir := filepath.Join(pluginsDir, "singlecli")
	_ = os.MkdirAll(singleDir, 0o755)
	_ = os.WriteFile(filepath.Join(singleDir, ManifestFileName), []byte(`{
		"schemaVersion": 1, "id": "singlecli", "version": "0.1.0", "name": "Single CLI",
		"binary": {"name": "singlecli"}, "runtime": {"protocol": "acp"}
	}`), 0o644)

	mgr := NewManager(pluginsDir, nil)
	mgr.Reload()

	resp := mgr.Discover(context.Background(), DiscoverOptions{Refresh: true})
	if resp.Error != "" {
		t.Fatalf("unexpected error: %s", resp.Error)
	}
	if resp.Source != "github" {
		t.Fatalf("expected fallback source=github, got %q", resp.Source)
	}
	if len(resp.Plugins) != 2 {
		t.Fatalf("expected 2 discovered plugins (official + single), got %d", len(resp.Plugins))
	}
	// Official repo must sort first even with fewer stars.
	if resp.Plugins[0].ID != "icode" || !resp.Plugins[0].Official || !resp.Plugins[0].HasHook || resp.Plugins[0].Subpath != "plugins/icode" {
		t.Fatalf("unexpected first plugin: %+v", resp.Plugins[0])
	}
	if resp.Plugins[1].ID != "singlecli" || !resp.Plugins[1].Installed || resp.Plugins[1].InstalledVersion != "0.1.0" {
		t.Fatalf("unexpected second plugin: %+v", resp.Plugins[1])
	}
}

func TestDiscoverStaleWhileRevalidateAndPreserveDiskCacheOnReload(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n >= 2 {
			time.Sleep(120 * time.Millisecond)
		}
		ver := "1.0.0"
		if n >= 2 {
			ver = "2.0.0"
		}
		doc := discoverCatalogDoc{
			Version:   1,
			Topic:     DiscoverTopic,
			Generated: time.Now().UTC().Format(time.RFC3339),
			Plugins: []DiscoveredPlugin{{
				ID:      "swr-demo",
				Name:    "SWR Demo",
				Version: ver,
				Repo:    "alice/swr-demo",
			}},
		}
		_ = json.NewEncoder(w).Encode(doc)
	}))
	defer srv.Close()

	origURLs := discoverCatalogURLs
	discoverCatalogURLs = []string{srv.URL}
	t.Cleanup(func() { discoverCatalogURLs = origURLs })
	t.Setenv("CLOWDER_PLUGIN_CATALOG", "")

	pluginsDir := t.TempDir()
	mgr := NewManager(pluginsDir, nil)
	mgr.SetBundledDirs()
	mgr.Reload()

	// Initial fetch populates disk cache.
	r1 := mgr.Discover(context.Background(), DiscoverOptions{Refresh: true})
	if len(r1.Plugins) != 1 || r1.Plugins[0].Version != "1.0.0" {
		t.Fatalf("unexpected initial discover: %+v", r1)
	}

	// Reload without changing discovery sources must preserve discover-cache.json on disk.
	mgr.Reload()
	if _, err := os.Stat(mgr.discoverCachePath()); err != nil {
		t.Fatalf("expected discover-cache.json preserved across Reload, got: %v", err)
	}

	// Simulate expired cache (>10m) on a fresh Manager (e.g., after server restart).
	oldTime := time.Now().Add(-30 * time.Minute)
	if err := os.Chtimes(mgr.discoverCachePath(), oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	mgr2 := NewManager(pluginsDir, nil)
	mgr2.SetBundledDirs()
	mgr2.Reload()

	start := time.Now()
	staleResp := mgr2.Discover(context.Background(), DiscoverOptions{})
	elapsed := time.Since(start)
	if !staleResp.Stale || len(staleResp.Plugins) != 1 || staleResp.Plugins[0].Version != "1.0.0" {
		t.Fatalf("expected immediate stale cache v1.0.0, got %+v", staleResp)
	}
	if elapsed > 80*time.Millisecond {
		t.Fatalf("expected stale cache returned immediately without waiting for upstream (120ms), took %v", elapsed)
	}

	// Concurrent/follow-up refresh coalesces and returns v2.0.0 once background fetch completes.
	freshResp := mgr2.Discover(context.Background(), DiscoverOptions{Refresh: true})
	if freshResp.Stale || len(freshResp.Plugins) != 1 || freshResp.Plugins[0].Version != "2.0.0" {
		t.Fatalf("expected refreshed v2.0.0 after SWR, got %+v", freshResp)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("expected singleflight to coalesce refreshes to exactly 2 upstream hits total, got %d", got)
	}
}
