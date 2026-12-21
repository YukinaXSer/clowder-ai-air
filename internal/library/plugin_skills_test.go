package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncPluginSkillsLifecycleAndOwnership(t *testing.T) {
	home := t.TempDir()
	// Make claude target look installed so skills actually sync to its skills dir.
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}

	libDir := filepath.Join(home, ".clowder-l", "library")
	mgr := NewManager(libDir, Options{HomeDir: home, DisablePATH: true})

	// Seed a user-owned skill named "user-own" that a plugin must never overwrite.
	userSkillSrc := filepath.Join(t.TempDir(), "user-own")
	if err := os.MkdirAll(userSkillSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userSkillSrc, "SKILL.md"), []byte("---\nname: user-own\ndescription: User original\n---\n# Original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.ImportSkills(t.Context(), userSkillSrc, nil, true); err != nil {
		t.Fatalf("import user skill: %v", err)
	}

	// Prepare bundled plugin skills: one new ("hcloud") and one colliding with "user-own".
	pluginRoot := t.TempDir()
	hcloudSrc := filepath.Join(pluginRoot, "hcloud")
	collideSrc := filepath.Join(pluginRoot, "user-own")
	for _, d := range []string{hcloudSrc, collideSrc} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hcloudSrc, "SKILL.md"), []byte("---\nname: hcloud\ndescription: KooCLI v1\n---\n# v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(collideSrc, "SKILL.md"), []byte("---\nname: user-own\ndescription: Plugin hijack\n---\n# Hijack\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Install plugin skills.
	res, err := mgr.SyncPluginSkills([]PluginBundledSkill{
		{PluginID: "hcloud", Name: "hcloud", Dir: hcloudSrc},
		{PluginID: "hcloud", Name: "user-own", Dir: collideSrc},
	})
	if err != nil {
		t.Fatalf("SyncPluginSkills install: %v", err)
	}
	if res.Changed == 0 {
		t.Fatalf("expected agent skills sync change, got %+v", res)
	}

	// Verify hcloud skill synced to ~/.claude/skills/hcloud.
	claudeHcloud := filepath.Join(claudeDir, "skills", "hcloud")
	if _, err := os.Lstat(claudeHcloud); err != nil {
		t.Fatalf("expected hcloud skill synced to claude: %v", err)
	}

	// Verify user-own was NOT overwritten by plugin.
	content, err := mgr.ReadSkillContent("user-own")
	if err != nil || !strings.Contains(content, "User original") {
		t.Fatalf("user-owned skill was unexpectedly modified: %q err=%v", content, err)
	}

	// 2. Repeated SyncPluginSkills with unchanged content is a fast no-op.
	res2, err := mgr.SyncPluginSkills([]PluginBundledSkill{
		{PluginID: "hcloud", Name: "hcloud", Dir: hcloudSrc},
		{PluginID: "hcloud", Name: "user-own", Dir: collideSrc},
	})
	if err != nil || res2.Changed != 0 {
		t.Fatalf("expected idempotent no-op, got res=%+v err=%v", res2, err)
	}

	// 3. Customize skill agent scope, then update plugin skill content -> scope preserved, content updated.
	if _, err := mgr.SetSkillAgents("hcloud", []string{"claude"}, false); err != nil {
		t.Fatalf("SetSkillAgents: %v", err)
	}
	if err := os.WriteFile(filepath.Join(hcloudSrc, "SKILL.md"), []byte("---\nname: hcloud\ndescription: KooCLI v2\n---\n# v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SyncPluginSkills([]PluginBundledSkill{
		{PluginID: "hcloud", Name: "hcloud", Dir: hcloudSrc},
	}); err != nil {
		t.Fatalf("SyncPluginSkills update: %v", err)
	}
	v, err := mgr.View()
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	foundHcloud := false
	for _, sk := range v.Skills {
		if sk.Name == "hcloud" {
			foundHcloud = true
			if sk.PluginID != "hcloud" || sk.AllAgents || len(sk.Agents) != 1 || sk.Agents[0] != "claude" || sk.Description != "KooCLI v2" {
				t.Fatalf("unexpected updated skill view: %+v", sk)
			}
		}
	}
	if !foundHcloud {
		t.Fatalf("hcloud skill missing from view: %+v", v.Skills)
	}

	// 4. Uninstall / disable plugin -> hcloud removed from library AND withdrawn from ~/.claude/skills/hcloud; user-own untouched.
	res3, err := mgr.SyncPluginSkills(nil)
	if err != nil || res3.Changed == 0 {
		t.Fatalf("expected withdrawal change, got res=%+v err=%v", res3, err)
	}
	if _, err := os.Lstat(claudeHcloud); !os.IsNotExist(err) {
		t.Fatalf("expected claude hcloud skill withdrawn, stat err=%v", err)
	}
	if _, err := os.Lstat(filepath.Join(libDir, "skills", "hcloud")); !os.IsNotExist(err) {
		t.Fatalf("expected library hcloud skill dir removed, stat err=%v", err)
	}
	if _, err := os.Lstat(filepath.Join(claudeDir, "skills", "user-own")); err != nil {
		t.Fatalf("expected user-own skill untouched in claude: %v", err)
	}
}
