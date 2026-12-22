package library

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLibraryProjectsAndSkillImportRejectUNCWithoutStat(t *testing.T) {
	homeDir := t.TempDir()
	libDir := filepath.Join(homeDir, ".clowder-l", "library")
	mgr := NewManager(libDir, Options{HomeDir: homeDir, DisablePATH: true})

	origStat := libraryPathStat
	var statCalls []string
	libraryPathStat = func(name string) (os.FileInfo, error) {
		statCalls = append(statCalls, name)
		return origStat(name)
	}
	t.Cleanup(func() { libraryPathStat = origStat })

	badPaths := []string{
		`\\192.0.2.1\share`,
		`//192.0.2.1/share`,
		`/\192.0.2.1/share`,
		`\/192.0.2.1\share`,
		`\\?\C:\Windows`,
		`\\.\pipe\foo`,
		`\??\C:\Windows`,
		`file://192.0.2.1/share`,
	}

	for _, raw := range badPaths {
		statCalls = nil
		if _, _, err := mgr.AddProject(raw); err == nil {
			t.Fatalf("AddProject(%q) succeeded, want error", raw)
		}
		if len(statCalls) != 0 {
			t.Fatalf("AddProject(%q) called os.Stat(%v); must reject before filesystem access", raw, statCalls)
		}

		statCalls = nil
		if _, err := mgr.SetProjectInstructions(raw, "hi", []string{"codex"}); err == nil {
			t.Fatalf("SetProjectInstructions(%q) succeeded, want error", raw)
		}
		if len(statCalls) != 0 {
			t.Fatalf("SetProjectInstructions(%q) called os.Stat(%v)", raw, statCalls)
		}

		statCalls = nil
		if _, err := mgr.SetProjectSkill(raw, "demo", []string{"codex"}); err == nil {
			t.Fatalf("SetProjectSkill(%q) succeeded, want error", raw)
		}
		if len(statCalls) != 0 {
			t.Fatalf("SetProjectSkill(%q) called os.Stat(%v)", raw, statCalls)
		}

		statCalls = nil
		if _, err := mgr.SetProjectMCP(raw, "demo", []string{"codex"}); err == nil {
			t.Fatalf("SetProjectMCP(%q) succeeded, want error", raw)
		}
		if len(statCalls) != 0 {
			t.Fatalf("SetProjectMCP(%q) called os.Stat(%v)", raw, statCalls)
		}

		statCalls = nil
		if _, _, _, err := mgr.resolveSkillImportRoot(context.Background(), raw); err == nil {
			t.Fatalf("resolveSkillImportRoot(%q) succeeded, want error", raw)
		}
		if len(statCalls) != 0 {
			t.Fatalf("resolveSkillImportRoot(%q) called os.Stat(%v)", raw, statCalls)
		}

		statCalls = nil
		if _, err := mgr.ImportFromMagpie(raw, true, false); err == nil {
			t.Fatalf("ImportFromMagpie(%q) succeeded, want error", raw)
		}
		if len(statCalls) != 0 {
			t.Fatalf("ImportFromMagpie(%q) called os.Stat(%v)", raw, statCalls)
		}
	}

	// Defense-in-depth: legacy library entry with UNC Dir must not trigger os.Stat during view, sync, or removal.
	legacy := &Library{
		Projects: []*Project{
			{Dir: `\\192.0.2.1\legacy-share`},
		},
	}
	statCalls = nil
	views := buildProjectViews(legacy)
	if len(statCalls) != 0 {
		t.Fatalf("buildProjectViews called os.Stat(%v) on legacy UNC project", statCalls)
	}
	if len(views) != 1 || views[0].Exists || views[0].InGit {
		t.Fatalf("expected legacy UNC project view exists=false inGit=false, got %+v", views)
	}

	statCalls = nil
	res := SyncResult{}
	mgr.syncProject(legacy, legacy.Projects[0], &res)
	if len(statCalls) != 0 {
		t.Fatalf("syncProject called os.Stat(%v) on legacy UNC project", statCalls)
	}
	if len(res.Problems) != 1 {
		t.Fatalf("expected 1 problem for legacy UNC project, got %+v", res.Problems)
	}

	statCalls = nil
	if _, err := mgr.removeProject(legacy, `\\192.0.2.1\legacy-share`); err != nil {
		t.Fatalf("removeProject on legacy UNC project failed: %v", err)
	}
	if len(statCalls) != 0 {
		t.Fatalf("removeProject called os.Stat(%v) on legacy UNC project", statCalls)
	}
	if len(legacy.Projects) != 0 {
		t.Fatalf("expected legacy UNC project to be removed, remaining=%+v", legacy.Projects)
	}
}

func TestImportFromMagpieRejectsTraversalSkillNameAndUNCProject(t *testing.T) {
	homeDir := t.TempDir()
	libDir := filepath.Join(homeDir, ".clowder-l", "library")
	magpieDir := filepath.Join(homeDir, "magpie-src")
	if err := os.MkdirAll(filepath.Join(magpieDir, "library", "skills", "good-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(magpieDir, "library", "skills", "good-skill", "SKILL.md"), []byte("# good\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Create a sibling directory outside magpie/library/skills that a "../escape" skill name would try to reach.
	outsideSkill := filepath.Join(magpieDir, "library", "escape")
	if err := os.MkdirAll(outsideSkill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outsideSkill, "SKILL.md"), []byte("# secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rawJSON := `{
		"skills": [
			{"name": "good-skill", "agents": ["claude"]},
			{"name": "../escape", "agents": ["claude"]},
			{"name": "CON.txt", "agents": ["claude"]}
		],
		"projects": [
			{"dir": "\\\\192.0.2.1\\share"}
		]
	}`
	if err := os.WriteFile(filepath.Join(magpieDir, "library.json"), []byte(rawJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(libDir, Options{HomeDir: homeDir, DisablePATH: true})
	res, err := mgr.ImportFromMagpie(magpieDir, false, false)
	if err != nil {
		t.Fatalf("ImportFromMagpie: %v", err)
	}
	if res.SkillsImported != 1 {
		t.Fatalf("expected only 1 valid skill imported, got %d (skipped=%v)", res.SkillsImported, res.Skipped)
	}
	view, err := mgr.View()
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Projects) != 0 {
		t.Fatalf("expected UNC project in Magpie JSON to be skipped, got %+v", view.Projects)
	}
}
