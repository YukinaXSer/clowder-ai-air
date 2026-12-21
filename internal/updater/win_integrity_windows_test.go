//go:build windows

package updater

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
)

func runIcacls(t *testing.T, args ...string) {
	t.Helper()
	cmd := procutil.Command("icacls", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("icacls %v failed: %v (%s)", args, err, string(out))
	}
}

func TestEnsureWindowsInstallIntegrityRepairsLowMandatoryLabel(t *testing.T) {
	dir := t.TempDir()
	desktop := filepath.Join(dir, "clowder-desktop.exe")
	cli := filepath.Join(dir, "clowder.exe")
	for _, p := range []string{desktop, cli} {
		if err := os.WriteFile(p, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if low, err := isLowMandatoryIntegrity(dir); err != nil || low {
		t.Fatalf("fresh temp dir should not be low integrity: low=%v err=%v", low, err)
	}
	if err := EnsureWindowsInstallIntegrity(desktop, cli); err != nil {
		t.Fatalf("healthy dir should pass without error: %v", err)
	}

	runIcacls(t, dir, "/setintegritylevel", "(OI)(CI)L")
	runIcacls(t, desktop, "/setintegritylevel", "L")

	for _, p := range []string{dir, desktop, cli} {
		low, err := isLowMandatoryIntegrity(p)
		if err != nil {
			t.Fatalf("isLowMandatoryIntegrity(%s): %v", p, err)
		}
		if !low {
			t.Fatalf("expected %s to report low mandatory integrity", p)
		}
	}

	if err := EnsureWindowsInstallIntegrity(desktop, cli); err != nil {
		t.Fatalf("EnsureWindowsInstallIntegrity failed: %v", err)
	}

	for _, p := range []string{dir, desktop, cli} {
		low, err := isLowMandatoryIntegrity(p)
		if err != nil {
			t.Fatalf("isLowMandatoryIntegrity(%s) after repair: %v", p, err)
		}
		if low {
			t.Fatalf("expected %s low mandatory integrity to be cleared", p)
		}
	}
}

func TestInstallDesktopFromZipRepairsLowIntegrityDir(t *testing.T) {
	dir := t.TempDir()
	desktop := filepath.Join(dir, "clowder-desktop.exe")
	cli := filepath.Join(dir, "clowder.exe")
	for name, content := range map[string]string{"clowder-desktop.exe": "old-desktop", "clowder.exe": "old-cli"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runIcacls(t, dir, "/setintegritylevel", "(OI)(CI)L")

	zipPath := buildDesktopZip(t, "new-desktop", "new-cli")
	inst := &DesktopInstall{Kind: DesktopKindWinDir, Path: desktop, CLIBinPath: cli}
	if err := installDesktopFromZip(zipPath, inst); err != nil {
		t.Fatalf("installDesktopFromZip failed on low-integrity dir: %v", err)
	}

	assertDir(t, dir, map[string]string{"clowder-desktop.exe": "new-desktop", "clowder.exe": "new-cli"})
	for _, p := range []string{dir, desktop, cli} {
		low, err := isLowMandatoryIntegrity(p)
		if err != nil {
			t.Fatalf("isLowMandatoryIntegrity(%s): %v", p, err)
		}
		if low {
			t.Fatalf("expected %s low mandatory integrity to be cleared after upgrade", p)
		}
	}
}
