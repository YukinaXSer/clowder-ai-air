package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		cur, lat string
		want     bool
	}{
		{"v2.0.0", "v2.0.1", true},
		{"2.0.0", "v2.1.0", true},
		{"v2.1.0", "v2.0.9", false},
		{"v2.1.0", "2.1.0", false},
		{"v2.0.0-beta.1", "v2.0.0", true},
		{"v2.0.0", "v2.0.0-beta.1", false},
		{"dev", "v2.0.0", true},
		{"136194f11", "v2.0.0", true},
		{"v2.0.0", "", false},
	}
	for _, tc := range cases {
		if got := IsNewerVersion(tc.cur, tc.lat); got != tc.want {
			t.Errorf("IsNewerVersion(%q, %q) = %v, want %v", tc.cur, tc.lat, got, tc.want)
		}
	}
}

func TestDesktopAssetNameAndBundleDetection(t *testing.T) {
	if got := DesktopAssetName("v2.1.0", "darwin", "arm64"); got != "Clowder-AI_v2.1.0_darwin_arm64.dmg" {
		t.Fatalf("unexpected darwin asset: %q", got)
	}
	if got := DesktopAssetName("v2.1.0", "windows", "amd64"); got != "Clowder-AI_v2.1.0_windows_amd64.zip" {
		t.Fatalf("unexpected windows asset: %q", got)
	}
	if got := DesktopAssetName("v2.1.0", "linux", "amd64"); got != "Clowder-AI_v2.1.0_linux_amd64.tar.gz" {
		t.Fatalf("unexpected linux asset: %q", got)
	}

	macInst, ok := desktopInstallFromExecutable("/Applications/Clowder AI.app/Contents/MacOS/clowder-desktop", "darwin")
	if !ok || macInst.Kind != DesktopKindMacApp || macInst.Path != "/Applications/Clowder AI.app" {
		t.Fatalf("unexpected mac install detection: ok=%v inst=%+v", ok, macInst)
	}
	winInst, ok := desktopInstallFromExecutable(`C:\Users\me\AppData\Local\Programs\ClowderAI\clowder-desktop.exe`, "windows")
	if !ok || winInst.Kind != DesktopKindWinDir {
		t.Fatalf("unexpected win install detection: ok=%v inst=%+v", ok, winInst)
	}
	linuxInst, ok := desktopInstallFromExecutable("/usr/local/bin/clowder-desktop", "linux")
	if !ok || linuxInst.Kind != DesktopKindLinuxBin || linuxInst.CLIBinPath != "/usr/local/bin/clowder" {
		t.Fatalf("unexpected linux install detection: ok=%v inst=%+v", ok, linuxInst)
	}
}

func TestUpdateDesktopFromGitHubReleaseZipAndChecksum(t *testing.T) {
	tmp := t.TempDir()
	desktopPath := filepath.Join(tmp, "clowder-desktop.exe")
	cliPath := filepath.Join(tmp, "clowder.exe")
	_ = os.WriteFile(desktopPath, []byte("old-desktop"), 0o755)
	_ = os.WriteFile(cliPath, []byte("old-cli"), 0o755)

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	f1, _ := zw.Create("clowder-desktop.exe")
	_, _ = f1.Write([]byte("new-desktop-v2.2.0"))
	f2, _ := zw.Create("clowder.exe")
	_, _ = f2.Write([]byte("new-cli-v2.2.0"))
	_ = zw.Close()

	zipBytes := zipBuf.Bytes()
	sumArr := sha256.Sum256(zipBytes)
	goodSum := hex.EncodeToString(sumArr[:])
	assetName := "Clowder-AI_v2.2.0_windows_amd64.zip"

	badChecksum := false
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/test/clowder/releases/latest":
			_ = json.NewEncoder(w).Encode(Release{
				TagName: "v2.2.0",
				HTMLURL: srv.URL + "/releases/v2.2.0",
				Assets: []Asset{
					{Name: assetName, BrowserDownloadURL: srv.URL + "/dl/" + assetName},
					{Name: assetName + ".sha256", BrowserDownloadURL: srv.URL + "/dl/" + assetName + ".sha256"},
				},
			})
		case "/dl/" + assetName:
			_, _ = w.Write(zipBytes)
		case "/dl/" + assetName + ".sha256":
			sum := goodSum
			if badChecksum {
				sum = "0000000000000000000000000000000000000000000000000000000000000000"
			}
			_, _ = fmt.Fprintf(w, "%s  %s\n", sum, assetName)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	inst := &DesktopInstall{
		Kind:       DesktopKindWinDir,
		Path:       desktopPath,
		CLIBinPath: cliPath,
	}

	// Bad checksum must fail closed and leave original files intact.
	badChecksum = true
	if _, err := UpdateDesktopFromGitHubRelease(DesktopReleaseOptions{
		Install:        inst,
		CurrentVersion: "v2.0.0",
		Repo:           "test/clowder",
		APIBase:        srv.URL,
		GOOS:           "windows",
		GOARCH:         "amd64",
	}); err == nil {
		t.Fatalf("expected checksum mismatch error")
	}
	if b, _ := os.ReadFile(desktopPath); string(b) != "old-desktop" {
		t.Fatalf("bad checksum modified desktop binary")
	}

	// Good checksum replaces both desktop and companion CLI binaries.
	badChecksum = false
	tag, err := UpdateDesktopFromGitHubRelease(DesktopReleaseOptions{
		Install:        inst,
		CurrentVersion: "v2.0.0",
		Repo:           "test/clowder",
		APIBase:        srv.URL,
		GOOS:           "windows",
		GOARCH:         "amd64",
	})
	if err != nil {
		t.Fatalf("UpdateDesktopFromGitHubRelease failed: %v", err)
	}
	if tag != "v2.2.0" {
		t.Fatalf("expected tag v2.2.0, got %q", tag)
	}
	if b, _ := os.ReadFile(desktopPath); string(b) != "new-desktop-v2.2.0" {
		t.Fatalf("unexpected desktop binary contents: %q", string(b))
	}
	if b, _ := os.ReadFile(cliPath); string(b) != "new-cli-v2.2.0" {
		t.Fatalf("unexpected cli binary contents: %q", string(b))
	}
}

func TestUpdateDesktopFromTarGzAndMacBundleSwap(t *testing.T) {
	// 1. Linux tar.gz extraction
	tmp := t.TempDir()
	var tarBuf bytes.Buffer
	gz := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gz)
	writeTarEntry := func(name, content string) {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))})
		_, _ = tw.Write([]byte(content))
	}
	writeTarEntry("clowder-desktop", "linux-desktop-new")
	writeTarEntry("clowder", "linux-cli-new")
	_ = tw.Close()
	_ = gz.Close()

	tarPath := filepath.Join(tmp, "pkg.tar.gz")
	_ = os.WriteFile(tarPath, tarBuf.Bytes(), 0o644)

	linuxInst := &DesktopInstall{
		Kind:       DesktopKindLinuxBin,
		Path:       filepath.Join(tmp, "clowder-desktop"),
		CLIBinPath: filepath.Join(tmp, "clowder"),
	}
	if err := installDesktopFromTarGz(tarPath, linuxInst); err != nil {
		t.Fatalf("installDesktopFromTarGz failed: %v", err)
	}
	if b, _ := os.ReadFile(linuxInst.Path); string(b) != "linux-desktop-new" {
		t.Fatalf("unexpected linux desktop bytes: %q", string(b))
	}
	if b, _ := os.ReadFile(linuxInst.CLIBinPath); string(b) != "linux-cli-new" {
		t.Fatalf("unexpected linux cli bytes: %q", string(b))
	}

	// 2. macOS .app bundle atomic swap
	targetApp := filepath.Join(tmp, "Clowder AI.app")
	_ = os.MkdirAll(filepath.Join(targetApp, "Contents", "MacOS"), 0o755)
	_ = os.WriteFile(filepath.Join(targetApp, "Contents", "MacOS", "clowder-desktop"), []byte("old-app"), 0o755)

	newApp := filepath.Join(tmp, "staged", "Clowder AI.app")
	_ = os.MkdirAll(filepath.Join(newApp, "Contents", "MacOS"), 0o755)
	_ = os.WriteFile(filepath.Join(newApp, "Contents", "MacOS", "clowder-desktop"), []byte("new-app"), 0o755)

	if err := ReplaceMacAppBundleAtomic(targetApp, newApp); err != nil {
		t.Fatalf("ReplaceMacAppBundleAtomic failed: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(targetApp, "Contents", "MacOS", "clowder-desktop")); string(b) != "new-app" {
		t.Fatalf("unexpected swapped mac app contents: %q", string(b))
	}
}
