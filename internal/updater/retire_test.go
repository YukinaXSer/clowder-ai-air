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
