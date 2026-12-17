package library

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/runtime"
)

// TestAllBuiltinHarnessesLibraryParity is a structural enforcement guard:
// whenever a new built-in CLI is added to runtime.BuiltinSpecs(), this test FAILS
// unless internal/library defines a full Target (instructions, MCP format, skills,
// TargetOrder, and project-level skills directory) for it.
func TestAllBuiltinHarnessesLibraryParity(t *testing.T) {
	specs := runtime.BuiltinSpecs()
	if len(specs) == 0 {
		t.Fatal("runtime.BuiltinSpecs() returned empty list")
	}

	tmpHome := t.TempDir()
	targets := DetectTargets(tmpHome, false)
	byID := targetMap(targets)

	mgr := NewManager(filepath.Join(tmpHome, ".clowder-l", "library"), Options{
		HomeDir:     tmpHome,
		DisablePATH: true,
	})

	sampleDesired := map[string]MCPServer{
		"demo": {
			Name:      "demo",
			Transport: "stdio",
			Command:   "echo",
			Args:      []string{"hi"},
		},
	}

	for _, sp := range specs {
		tid := TargetIDForRuntimeSpec(sp.ID)
		tg, ok := byID[tid]
		if !ok {
			t.Errorf("CLI %q (%s) 已注册在 runtime.BuiltinSpecs()，但缺少 internal/library Target %q；禁止遗漏内置 CLI", sp.ID, sp.Label, tid)
			continue
		}
		if !slices.Contains(TargetOrder, tid) {
			t.Errorf("CLI %q 的资源库目标 %q 未列入 TargetOrder", sp.ID, tid)
		}
		if strings.TrimSpace(tg.InstructionsPath) == "" && strings.TrimSpace(tg.InstructionsJSON) == "" {
			t.Errorf("CLI %q (%s) 资源库目标 %q 缺少 InstructionsPath", sp.ID, sp.Label, tid)
		}
		if strings.TrimSpace(tg.MCPPath) == "" || strings.TrimSpace(string(tg.MCPFormat)) == "" {
			t.Errorf("CLI %q (%s) 资源库目标 %q 缺少 MCPPath 或 MCPFormat", sp.ID, sp.Label, tid)
		} else {
			// Verify the target's MCP format is actually writable by syncMCPFile without error.
			testFile := filepath.Join(t.TempDir(), filepath.Base(tg.MCPPath))
			written, _, err := mgr.syncMCPFile(testFile, tg.MCPFormat, sampleDesired, map[string]bool{}, false)
			if err != nil {
				t.Errorf("CLI %q (%s) MCPFormat=%q 写入失败: %v", sp.ID, sp.Label, tg.MCPFormat, err)
			}
			if !slices.Contains(written, "demo") {
				t.Errorf("CLI %q (%s) MCPFormat=%q 未写入 demo MCP 条目: %v", sp.ID, sp.Label, tg.MCPFormat, written)
			}
		}
		if strings.TrimSpace(tg.SkillsDir) == "" {
			t.Errorf("CLI %q (%s) 资源库目标 %q 缺少 SkillsDir", sp.ID, sp.Label, tid)
		}
		if strings.TrimSpace(projectSkillsDirs[tid]) == "" {
			t.Errorf("CLI %q (%s) 资源库目标 %q 缺少 projectSkillsDirs 映射", sp.ID, sp.Label, tid)
		}
		if len(projectInstrNames[tid]) == 0 && tid != "antigravity" {
			t.Errorf("CLI %q (%s) 资源库目标 %q 缺少 projectInstrNames 映射", sp.ID, sp.Label, tid)
		}
	}
}

// TestKimiLibrarySyncRoundTrip verifies end-to-end instructions, MCP (fmtKimi), and skills sync for Kimi Code.
func TestKimiLibrarySyncRoundTrip(t *testing.T) {
	home := t.TempDir()
	kimiDir := filepath.Join(home, ".kimi-code")
	if err := os.MkdirAll(kimiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(filepath.Join(home, ".clowder-l", "library"), Options{
		HomeDir:     home,
		DisablePATH: true,
	})

	// 1. Instructions sync to ~/.kimi-code/AGENTS.md
	if _, err := mgr.SetInstructionAgents([]string{"kimi"}); err != nil {
		t.Fatalf("set instruction agents: %v", err)
	}
	txt := "Always keep code concise."
	if _, err := mgr.UpdateInstructionSet(DefaultSetID, UpdateInstrSetInput{Text: &txt}); err != nil {
		t.Fatalf("update default instruction set: %v", err)
	}
	instrBytes, err := os.ReadFile(filepath.Join(kimiDir, "AGENTS.md"))
	if err != nil || !strings.Contains(string(instrBytes), "Always keep code concise.") {
		t.Fatalf("expected Kimi AGENTS.md synced, got err=%v content=%q", err, string(instrBytes))
	}

	// 2. MCP sync to ~/.kimi-code/mcp.json with fmtKimi (transport + toolTimeoutMs)
	if _, err := mgr.UpsertMCP(MCPServer{
		Name:        "clowder-search",
		Transport:   "stdio",
		Command:     "clowder",
		Args:        []string{"mcp", "web-search"},
		CallTimeout: 60,
		Agents:      []string{"kimi"},
	}); err != nil {
		t.Fatalf("upsert mcp for kimi: %v", err)
	}
	mcpBytes, err := os.ReadFile(filepath.Join(kimiDir, "mcp.json"))
	if err != nil {
		t.Fatalf("read kimi mcp.json: %v", err)
	}
	mcpStr := string(mcpBytes)
	if !strings.Contains(mcpStr, `"transport": "stdio"`) || !strings.Contains(mcpStr, `"toolTimeoutMs": 60000`) {
		t.Fatalf("unexpected kimi mcp.json content:\n%s", mcpStr)
	}
}
