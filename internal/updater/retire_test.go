package updater

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRetireMacAppBundleKeepsInUseAndCleansUnused(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin-only bundle retirement test")
	}

	parent := t.TempDir()
	appPath := filepath.Join(parent, MacAppName)
	binDir := filepath.Join(appPath, "Contents", "MacOS")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "clowder-desktop"), []byte("old-v1"), 0o755); err != nil {
		t.Fatal(err)
	}

	origInUse := macAppBundleInUse
	inUse := true
	macAppBundleInUse = func(string) bool { return inUse }
	defer func() { macAppBundleInUse = origInUse }()

	retired, err := RetireMacAppBundle(appPath)
	if err != nil {
		t.Fatalf("RetireMacAppBundle: %v", err)
	}
	if _, err := os.Stat(appPath); !os.IsNotExist(err) {
		t.Fatalf("expected original app path to be moved aside")
	}
	if _, err := os.Stat(retired); err != nil {
		t.Fatalf("expected retired bundle at %s: %v", retired, err)
	}

	// While still in use, RemoveRetiredMacApps must keep it intact.
	RemoveRetiredMacApps(appPath)
	if _, err := os.Stat(retired); err != nil {
		t.Fatalf("expected in-use retired bundle to be kept: %v", err)
	}

	// Once the old process exits, RemoveRetiredMacApps deletes the slot and empty .clowder-old dir.
	inUse = false
	RemoveRetiredMacApps(appPath)
	if _, err := os.Stat(retired); !os.IsNotExist(err) {
		t.Fatalf("expected unused retired bundle to be deleted")
	}
	if _, err := os.Stat(retiredDirForApp(appPath)); !os.IsNotExist(err) {
		t.Fatalf("expected empty retired dir to be deleted")
	}
}

func TestRetireWindowsBinaryMultiSlotAndCleanup(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "clowder-desktop.exe")
	legacyOld := target + ".old"

	// Seed a legacy `.old` file (simulating a pre-fix updater leftover) and lock it on Windows
	// by keeping an open file handle without FILE_SHARE_DELETE (standard os.Open on Windows).
	if err := os.WriteFile(legacyOld, []byte("legacy-v0"), 0o755); err != nil {
		t.Fatal(err)
	}
	lockLegacy, err := os.Open(legacyOld)
	if err != nil {
		t.Fatal(err)
	}
	legacyLocked := true
	defer func() {
		if legacyLocked {
			_ = lockLegacy.Close()
		}
	}()

	// Initial binary v1.
	if err := os.WriteFile(target, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Update #1: v1 -> v2 while legacy .old is locked.
	src2 := filepath.Join(t.TempDir(), "v2.exe")
	if err := os.WriteFile(src2, []byte("v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceFileAtomic(target, src2); err != nil {
		t.Fatalf("update #1 failed despite multi-slot retirement: %v", err)
	}

	// Simulate v2 still running (on Windows, retire moves v2 into .clowder-old/clowder-desktop.exe.0.old).
	// Also keep an explicit handle on slot 0 if retired to verify update #2 picks slot 1 cleanly!
	var lockSlot0 *os.File
	if runtime.GOOS == "windows" {
		// Retire v2 manually into slot 0 and hold it open, then write v2 again and run update #2 + #3.
		r0, err := RetireWindowsBinary(target)
		if err != nil {
			t.Fatalf("RetireWindowsBinary slot 0: %v", err)
		}
		lockSlot0, err = os.Open(r0)
		if err != nil {
			t.Fatalf("open retired slot 0: %v", err)
		}
		if err := os.WriteFile(target, []byte("v2-active"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Update #2 -> v3 while BOTH legacy .old AND retired slot 0 are locked!
	src3 := filepath.Join(t.TempDir(), "v3.exe")
	if err := os.WriteFile(src3, []byte("v3"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceFileAtomic(target, src3); err != nil {
		t.Fatalf("update #2 failed while previous retired slots were locked: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "v3" {
		t.Fatalf("target after update #2 = %q, err=%v, want v3", string(got), err)
	}

	// Release all locks (simulating old processes exiting) and verify CleanRetiredWindowsFiles sweeps everything.
	_ = lockLegacy.Close()
	legacyLocked = false
	if lockSlot0 != nil {
		_ = lockSlot0.Close()
	}

	CleanRetiredWindowsFiles(dir, "clowder-desktop.exe")
	if _, err := os.Stat(legacyOld); !os.IsNotExist(err) {
		t.Fatalf("expected legacy .old to be cleaned after unlock, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, retiredDirName)); !os.IsNotExist(err) {
		t.Fatalf("expected empty .clowder-old dir to be removed after unlock, err=%v", err)
	}
}
