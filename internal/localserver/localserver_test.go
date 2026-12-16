package localserver

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestStartAutoProvisionsDetectedLocalCLIs(t *testing.T) {
	binDir := t.TempDir()
	homeDir := t.TempDir()
	ext := ""
	stub := "#!/bin/sh\n"
	if goruntime.GOOS == "windows" {
		ext = ".cmd"
		stub = "@echo off\r\n"
	}
	for _, bin := range []string{"claude", "codex", "dsh"} {
		if err := os.WriteFile(filepath.Join(binDir, bin+ext), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir)
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	t.Setenv("APPDATA", filepath.Join(homeDir, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(homeDir, "AppData", "Local"))
	t.Setenv("npm_config_cache", "")

	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	inst, err := Start(context.Background(), Options{
		Addr:     "127.0.0.1:0",
		DataPath: dbPath,
		Version:  "test",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = inst.Close(context.Background()) }()

	resp, err := http.Get(inst.URL() + "/api/v1/agents")
	if err != nil {
		t.Fatalf("GET /api/v1/agents: %v", err)
	}
	defer resp.Body.Close()

	var out struct {
		Agents []store.Agent `json:"agents"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode agents: %v", err)
	}
	want := []string{"claude", "codex", "deepseek"}
	if len(out.Agents) != len(want) {
		t.Fatalf("expected %d auto-provisioned agents (%v), got %+v", len(want), want, out.Agents)
	}
	for i, w := range want {
		if out.Agents[i].Adapter != w {
			t.Fatalf("agent[%d].Adapter = %q, want %q", i, out.Agents[i].Adapter, w)
		}
	}
}

func TestStartLeavesTeamEmptyWhenNoLocalCLIsDetected(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	t.Setenv("APPDATA", filepath.Join(homeDir, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(homeDir, "AppData", "Local"))
	t.Setenv("npm_config_cache", "")

	dbPath := filepath.Join(t.TempDir(), "blank.db")
	inst, err := Start(context.Background(), Options{
		Addr:     "127.0.0.1:0",
		DataPath: dbPath,
		Version:  "test",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = inst.Close(context.Background()) }()

	resp, err := http.Get(inst.URL() + "/api/v1/agents")
	if err != nil {
		t.Fatalf("GET /api/v1/agents: %v", err)
	}
	defer resp.Body.Close()

	var out struct {
		Agents []store.Agent `json:"agents"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode agents: %v", err)
	}
	if len(out.Agents) != 0 {
		t.Fatalf("expected 0 agents on blank machine without CLIs, got %+v", out.Agents)
	}
}
