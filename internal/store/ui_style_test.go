package store

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
)

// TestAllBuiltinHarnessesThemeParity enforces the AGENTS.md cross-CLI parity redline:
// whenever a new built-in CLI is added to runtime.BuiltinSpecs(), this test FAILS
// until its Cat Cafe preset (nickname, breed, avatar, accentColor) is added.
func TestAllBuiltinHarnessesThemeParity(t *testing.T) {
	specs := runtime.BuiltinSpecs()
	if len(specs) == 0 {
		t.Fatal("runtime.BuiltinSpecs() returned empty list")
	}

	presets := BuiltinCatCafePresets()
	if len(presets) != len(specs) {
		t.Fatalf("BuiltinCatCafePresets() len=%d != BuiltinSpecs() len=%d", len(presets), len(specs))
	}

	seenAdapters := map[string]bool{}
	seenNicknames := map[string]string{}
	seenAvatars := map[string]string{}

	for i, sp := range specs {
		seenAdapters[sp.ID] = true
		p := presets[i]
		if p.Adapter != sp.ID {
			t.Errorf("preset[%d].Adapter = %q, want %q (must match BuiltinSpecs order)", i, p.Adapter, sp.ID)
		}
		got, ok := CatCafePresetFor(sp.ID)
		if !ok {
			t.Errorf("CLI %q (%s) 已注册在 runtime.BuiltinSpecs()，但缺少猫咖主题预置；禁止遗漏内置 CLI", sp.ID, sp.Label)
			continue
		}
		if strings.TrimSpace(got.Nickname) == "" {
			t.Errorf("CLI %q missing Cat Cafe nickname", sp.ID)
		}
		if strings.TrimSpace(got.Breed) == "" {
			t.Errorf("CLI %q missing Cat Cafe breed", sp.ID)
		}
		if strings.TrimSpace(got.MinimalName) == "" {
			t.Errorf("CLI %q missing MinimalName", sp.ID)
		}
		if !strings.HasPrefix(got.Avatar, "/avatars/cats/") || !strings.HasSuffix(got.Avatar, ".jpg") {
			t.Errorf("CLI %q avatar %q must be under /avatars/cats/*.jpg", sp.ID, got.Avatar)
		} else {
			assetPath := filepath.Join("..", "..", "web", "public", filepath.FromSlash(strings.TrimPrefix(got.Avatar, "/")))
			if st, err := os.Stat(assetPath); err != nil || st.Size() == 0 {
				t.Errorf("CLI %q avatar asset %q missing or empty on disk (err=%v)", sp.ID, assetPath, err)
			}
		}
		if strings.TrimSpace(got.AccentColor) == "" {
			t.Errorf("CLI %q missing AccentColor", sp.ID)
		}
		if prev, dup := seenNicknames[got.Nickname]; dup {
			t.Errorf("duplicate Cat Cafe nickname %q shared by %q and %q", got.Nickname, prev, sp.ID)
		}
		seenNicknames[got.Nickname] = sp.ID
		if prev, dup := seenAvatars[got.Avatar]; dup {
			t.Errorf("duplicate Cat Cafe avatar %q shared by %q and %q", got.Avatar, prev, sp.ID)
		}
		seenAvatars[got.Avatar] = sp.ID
	}

	for id := range catCafePresetRegistry {
		if !seenAdapters[id] {
			t.Errorf("orphan Cat Cafe preset %q is not present in runtime.BuiltinSpecs()", id)
		}
	}
}

func TestUIStyleResolutionAndCustomNameMigration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "uistyle.db")

	s1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open s1: %v", err)
	}

	// Default style is catcafe.
	style, err := s1.GetUIStyle(ctx)
	if err != nil || style != UIStyleCatCafe {
		t.Fatalf("expected default ui style catcafe, got %q err=%v", style, err)
	}

	// Seed one default agent and one pre-renamed agent, then simulate migration flag unset.
	if _, err := s1.CreateAgent(ctx, Agent{
		ID: "claude", Name: "Claude", DisplayName: "Claude", Adapter: "claude", Available: true,
	}); err != nil {
		t.Fatalf("create claude: %v", err)
	}
	if _, err := s1.CreateAgent(ctx, Agent{
		ID: "codex", Name: "老K", DisplayName: "老K", Adapter: "codex", Available: true,
	}); err != nil {
		t.Fatalf("create codex: %v", err)
	}
	if _, err := s1.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, settingAgentCustomNameMigrated); err != nil {
		t.Fatalf("clear migration flag: %v", err)
	}
	_ = s1.Close()

	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen s2: %v", err)
	}
	defer s2.Close()

	rawClaude, err := s2.GetAgent(ctx, "claude")
	if err != nil || rawClaude.CustomName {
		t.Fatalf("untouched claude should keep custom_name=false, got %+v err=%v", rawClaude, err)
	}
	rawCodex, err := s2.GetAgent(ctx, "codex")
	if err != nil || !rawCodex.CustomName {
		t.Fatalf("pre-renamed codex should migrate to custom_name=true, got %+v err=%v", rawCodex, err)
	}

	// Cat Cafe resolution: untouched claude -> 宪宪, custom codex -> 老K.
	resolvedCat, err := s2.ListResolvedAgents(ctx)
	if err != nil || len(resolvedCat) != 2 {
		t.Fatalf("ListResolvedAgents(catcafe): %+v err=%v", resolvedCat, err)
	}
	if resolvedCat[0].DisplayName != "宪宪" || resolvedCat[0].Name != "宪宪" {
		t.Fatalf("expected claude resolved to 宪宪 in catcafe, got %+v", resolvedCat[0])
	}
	if resolvedCat[1].DisplayName != "老K" {
		t.Fatalf("expected custom codex to remain 老K in catcafe, got %+v", resolvedCat[1])
	}

	// Implicit mention aliases should cover both 宪宪 and Claude for non-custom agent, and empty for custom.
	impClaude := ImplicitMentionAliases(resolvedCat[0])
	if len(impClaude) < 2 || impClaude[0] != "宪宪" || impClaude[1] != "Claude" {
		t.Fatalf("unexpected implicit aliases for claude: %v", impClaude)
	}
	if impCodex := ImplicitMentionAliases(resolvedCat[1]); len(impCodex) != 0 {
		t.Fatalf("expected no implicit aliases for custom-named codex, got %v", impCodex)
	}

	// Switch to minimal: claude -> Claude, codex stays 老K.
	if err := s2.SetUIStyle(ctx, UIStyleMinimal); err != nil {
		t.Fatalf("SetUIStyle(minimal): %v", err)
	}
	resolvedMin, err := s2.ListResolvedAgents(ctx)
	if err != nil {
		t.Fatalf("ListResolvedAgents(minimal): %v", err)
	}
	if resolvedMin[0].DisplayName != "Claude" || resolvedMin[0].Name != "Claude" {
		t.Fatalf("expected claude resolved to Claude in minimal, got %+v", resolvedMin[0])
	}
	if resolvedMin[1].DisplayName != "老K" {
		t.Fatalf("expected custom codex to stay 老K in minimal, got %+v", resolvedMin[1])
	}

	// Invalid style must fail.
	if err := s2.SetUIStyle(ctx, UIStyle("invalid")); err == nil {
		t.Fatal("expected error for invalid ui style")
	}
}
