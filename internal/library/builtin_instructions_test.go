package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFreshLibraryIncludesBuiltinInstructionSetsWithoutDiskSideEffects(t *testing.T) {
	mgr, _ := setupTestEnv(t)

	// Read-only View on fresh library must include default + user-profile + commons-db
	// without creating library.json on disk.
	view, err := mgr.View()
	if err != nil {
		t.Fatalf("View failed: %v", err)
	}
	if _, err := os.Stat(mgr.metaPath()); !os.IsNotExist(err) {
		t.Fatalf("View should not create library.json on disk")
	}
	if len(view.BuiltinInstrTemplates) != 2 {
		t.Fatalf("expected 2 builtin templates, got %d", len(view.BuiltinInstrTemplates))
	}
	byID := map[string]InstrSetView{}
	for _, s := range view.InstrSets {
		byID[s.ID] = s
	}
	for _, id := range []string{DefaultSetID, UserProfileSetID, CommonsDBSetID} {
		s, ok := byID[id]
		if !ok {
			t.Fatalf("fresh library missing instruction set %q", id)
		}
		if !s.On {
			t.Fatalf("fresh instruction set %q should be enabled by default", id)
		}
	}
	if !byID[UserProfileSetID].Builtin || !strings.Contains(byID[UserProfileSetID].Text, "# 用户画像") {
		t.Fatalf("unexpected user-profile view: %+v", byID[UserProfileSetID])
	}
	if !byID[CommonsDBSetID].Builtin || !strings.Contains(byID[CommonsDBSetID].Text, "# 数据库操作约定") || !strings.Contains(byID[CommonsDBSetID].Text, "过程留项目，结晶进公共库") {
		t.Fatalf("unexpected commons-db view: %+v", byID[CommonsDBSetID])
	}
	if byID[DefaultSetID].Builtin {
		t.Fatalf("default set should not be marked builtin template")
	}

	// Runtime fallback also works on a fresh library without touching disk.
	fb := mgr.FallbackInstructionsForRuntime("codex")
	if !strings.Contains(fb, "# 用户画像") || !strings.Contains(fb, "# 数据库操作约定") {
		t.Fatalf("fresh runtime fallback missing builtin sets:\n%s", fb)
	}
	if _, err := os.Stat(mgr.metaPath()); !os.IsNotExist(err) {
		t.Fatalf("FallbackInstructionsForRuntime should remain read-only")
	}
}

func TestExistingLibraryIsNotMutatedWithBuiltinSets(t *testing.T) {
	mgr, _ := setupTestEnv(t)
	if err := os.MkdirAll(mgr.Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	existingJSON := `{
  "version": 1,
  "instructions": {
    "agents": [],
    "sets": [
      { "id": "default", "name": "默认全局指令", "on": true },
      { "id": "custom1", "name": "我自己的画像", "on": true }
    ]
  }
}
`
	if err := os.WriteFile(mgr.metaPath(), []byte(existingJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mgr.writeSetText("custom1", "# 我的专属画像\n保持原样"); err != nil {
		t.Fatal(err)
	}

	view, err := mgr.View()
	if err != nil {
		t.Fatal(err)
	}
	if len(view.InstrSets) != 2 {
		t.Fatalf("existing library should keep exactly 2 sets, got %d", len(view.InstrSets))
	}
	fb := mgr.FallbackInstructionsForRuntime("codex")
	if !strings.Contains(fb, "我的专属画像") {
		t.Fatalf("expected custom set in fallback, got:\n%s", fb)
	}
	if strings.Contains(fb, "数据库操作约定") {
		t.Fatalf("existing library should not auto-inject builtin commons-db:\n%s", fb)
	}
}

func TestFallbackInstructionsDedupScopingAndLifecycle(t *testing.T) {
	mgr, _ := setupTestEnv(t)

	// Before syncing codex, fallback returns both built-in sets.
	fbCodex := mgr.FallbackInstructionsForRuntime("codex")
	if !strings.Contains(fbCodex, "# 用户画像") || !strings.Contains(fbCodex, "# 数据库操作约定") {
		t.Fatalf("expected built-in sets before sync, got:\n%s", fbCodex)
	}

	// Enable file sync for codex and agy only -> codex & antigravity twin stop getting runtime fallback.
	if _, err := mgr.SetInstructionAgents([]string{"codex", "agy"}); err != nil {
		t.Fatal(err)
	}
	if got := mgr.FallbackInstructionsForRuntime("codex"); got != "" {
		t.Fatalf("expected empty fallback once codex is file-synced, got:\n%s", got)
	}
	if got := mgr.FallbackInstructionsForRuntime("antigravity"); got != "" {
		t.Fatalf("expected empty fallback when twin agy is file-synced, got:\n%s", got)
	}
	// Unsynced adapters (claude, deepseek->dsh) still receive fallback instructions.
	if got := mgr.FallbackInstructionsForRuntime("claude"); !strings.Contains(got, "# 用户画像") {
		t.Fatalf("expected unsynced claude to receive fallback, got:\n%s", got)
	}
	if got := mgr.FallbackInstructionsForRuntime("deepseek"); !strings.Contains(got, "# 数据库操作约定") {
		t.Fatalf("expected unsynced deepseek (dsh) to receive fallback, got:\n%s", got)
	}

	// First mutation must have materialized the built-in markdown files on disk.
	for _, id := range []string{UserProfileSetID, CommonsDBSetID} {
		if _, err := os.Stat(filepath.Join(mgr.Dir(), "instruction-sets", id+".md")); err != nil {
			t.Fatalf("expected materialized builtin file for %s: %v", id, err)
		}
	}

	// Scoping user-profile exclusively to dsh excludes claude while keeping deepseek.
	onlyDSH := []string{"dsh"}
	picked := true
	if _, err := mgr.UpdateInstructionSet(UserProfileSetID, UpdateInstrSetInput{Agents: &onlyDSH, Picked: &picked}); err != nil {
		t.Fatal(err)
	}
	if got := mgr.FallbackInstructionsForRuntime("claude"); strings.Contains(got, "# 用户画像") || !strings.Contains(got, "# 数据库操作约定") {
		t.Fatalf("expected claude fallback to respect set scoping, got:\n%s", got)
	}
	if got := mgr.FallbackInstructionsForRuntime("deepseek"); !strings.Contains(got, "# 用户画像") {
		t.Fatalf("expected deepseek fallback to include dsh-scoped set, got:\n%s", got)
	}

	// Clearing a built-in set to empty text persists empty text and does not resurrect default text.
	empty := ""
	if _, err := mgr.UpdateInstructionSet(CommonsDBSetID, UpdateInstrSetInput{Text: &empty}); err != nil {
		t.Fatal(err)
	}
	if got := mgr.FallbackInstructionsForRuntime("claude"); strings.Contains(got, "# 数据库操作约定") {
		t.Fatalf("cleared builtin set should not resurrect:\n%s", got)
	}

	// Withdrawing file sync from codex restores runtime fallback for codex.
	if _, err := mgr.SetInstructionAgents(nil); err != nil {
		t.Fatal(err)
	}
	if got := mgr.FallbackInstructionsForRuntime("codex"); strings.Contains(got, "# 数据库操作约定") {
		t.Fatalf("cleared commons-db should remain empty for codex:\n%s", got)
	}
	customDefault := "# 自定义全局规则"
	if _, err := mgr.UpdateInstructionSet(DefaultSetID, UpdateInstrSetInput{Text: &customDefault}); err != nil {
		t.Fatal(err)
	}
	if got := mgr.FallbackInstructionsForRuntime("codex"); !strings.Contains(got, "# 自定义全局规则") {
		t.Fatalf("withdrawn codex should fall back to runtime injection:\n%s", got)
	}
}

func TestRestoreBuiltinInstructionSet(t *testing.T) {
	mgr, _ := setupTestEnv(t)

	// Delete user-profile, verify gone, then restore.
	if _, err := mgr.DeleteInstructionSet(UserProfileSetID); err != nil {
		t.Fatal(err)
	}
	if got := mgr.FallbackInstructionsForRuntime("claude"); strings.Contains(got, "# 用户画像") {
		t.Fatalf("deleted user-profile should stay removed:\n%s", got)
	}
	restored, _, err := mgr.RestoreBuiltinInstructionSet(UserProfileSetID)
	if err != nil {
		t.Fatalf("RestoreBuiltinInstructionSet failed: %v", err)
	}
	if restored.ID != UserProfileSetID || !restored.On {
		t.Fatalf("unexpected restored set: %+v", restored)
	}
	if got := mgr.FallbackInstructionsForRuntime("claude"); !strings.Contains(got, "# 用户画像") {
		t.Fatalf("restored user-profile missing from fallback:\n%s", got)
	}

	// Overwrite commons-db with custom text, then restore and ensure default text returns.
	edited := "# 改乱了"
	if _, err := mgr.UpdateInstructionSet(CommonsDBSetID, UpdateInstrSetInput{Text: &edited}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.RestoreBuiltinInstructionSet(CommonsDBSetID); err != nil {
		t.Fatal(err)
	}
	if got := mgr.FallbackInstructionsForRuntime("claude"); !strings.Contains(got, "# 数据库操作约定") || strings.Contains(got, "改乱了") {
		t.Fatalf("expected restored commons-db template, got:\n%s", got)
	}

	if _, _, err := mgr.RestoreBuiltinInstructionSet("no-such-preset"); err == nil {
		t.Fatalf("expected error for unknown preset id")
	}
}
