package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLinkOrCopyIfMissingFallsBackToCopyOnSymlinkFailure(t *testing.T) {
	srcRoot := t.TempDir()
	dstRoot := t.TempDir()

	// 1. Regular file fallback
	srcFile := filepath.Join(srcRoot, "CLAUDE.md")
	if err := os.WriteFile(srcFile, []byte("# host instructions\n"), 0o600); err != nil {
		t.Fatalf("write src file: %v", err)
	}
	dstFile := filepath.Join(dstRoot, "CLAUDE.md")
	failSymlink := func(_, _ string) error {
		return errors.New("A required privilege is not held by the client")
	}
	if err := linkOrCopyIfMissing(srcFile, dstFile, failSymlink); err != nil {
		t.Fatalf("linkOrCopyIfMissing file: %v", err)
	}
	gotFile, err := os.ReadFile(dstFile)
	if err != nil || string(gotFile) != "# host instructions\n" {
		t.Fatalf("copied file content = %q (err=%v)", string(gotFile), err)
	}

	// 2. Recursive directory fallback (e.g. skills/)
	srcSkill := filepath.Join(srcRoot, "skills", "demo", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(srcSkill), 0o755); err != nil {
		t.Fatalf("mkdir src skills: %v", err)
	}
	if err := os.WriteFile(srcSkill, []byte("skill body"), 0o600); err != nil {
		t.Fatalf("write src skill: %v", err)
	}
	dstSkillsDir := filepath.Join(dstRoot, "skills")
	if err := linkOrCopyIfMissing(filepath.Join(srcRoot, "skills"), dstSkillsDir, failSymlink); err != nil {
		t.Fatalf("linkOrCopyIfMissing dir: %v", err)
	}
	gotSkill, err := os.ReadFile(filepath.Join(dstSkillsDir, "demo", "SKILL.md"))
	if err != nil || string(gotSkill) != "skill body" {
		t.Fatalf("copied skill content = %q (err=%v)", string(gotSkill), err)
	}
}
