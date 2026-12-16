package browser

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/liu-zhengdong/clowder-ai/internal/procutil"
)

// Remove safely removes an extracted Clowder Browser Extension directory.
// Refuses to delete arbitrary directories that do not look like the extension folder.
func Remove(dir string) error {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" || clean == "." || clean == "/" || filepath.Dir(clean) == clean {
		return errors.New("refusing to remove invalid extension directory")
	}
	home, _ := os.UserHomeDir()
	if home != "" && clean == filepath.Clean(home) {
		return errors.New("refusing to remove home directory")
	}
	if _, err := os.Stat(clean); os.IsNotExist(err) {
		return nil
	}
	// Safety check: must either be named ExtensionFolder or contain manifest.json with Clowder Browser.
	if filepath.Base(clean) != ExtensionFolder {
		raw, err := os.ReadFile(filepath.Join(clean, "manifest.json"))
		if err != nil || !strings.Contains(string(raw), `"Clowder Browser"`) {
			return fmt.Errorf("directory %q does not appear to be a Clowder Browser Extension folder", clean)
		}
	}
	return os.RemoveAll(clean)
}

// OpenChromeExtensions launches or focuses Chrome at chrome://extensions
// (or chrome://extensions/?id=<extID> when extID is provided).
func OpenChromeExtensions(extID string) error {
	targetURL := "chrome://extensions"
	if strings.TrimSpace(extID) != "" {
		targetURL = "chrome://extensions/?id=" + strings.TrimSpace(extID)
	}

	switch goruntime.GOOS {
	case "darwin":
		// AppleScript opens a tab cleanly in an already-running Chrome without spawning a second profile.
		apps := []string{"Google Chrome", "Microsoft Edge", "Brave Browser", "Arc"}
		for _, app := range apps {
			appBundle := filepath.Join("/Applications", app+".app")
			if _, err := os.Stat(appBundle); err != nil {
				continue
			}
			url := targetURL
			if app == "Microsoft Edge" {
				url = strings.Replace(targetURL, "chrome://", "edge://", 1)
			}
			script := fmt.Sprintf(`tell application %q
	activate
	if (count of windows) = 0 then
		make new window
		set URL of active tab of front window to %q
	else
		make new tab at end of tabs of front window with properties {URL:%q}
	end if
end tell`, app, url, url)
			if exec.Command("osascript", "-e", script).Run() == nil {
				return nil
			}
			// Fallback: pass URL directly to Chrome binary if Apple Events permission is denied
			bin := filepath.Join(appBundle, "Contents", "MacOS", app)
			if _, err := os.Stat(bin); err == nil {
				if exec.Command(bin, url).Start() == nil {
					return nil
				}
			}
		}
		return exec.Command("open", "-a", "Google Chrome").Start()

	case "windows":
		cmd := exec.Command("cmd", "/c", "start", "", "chrome", targetURL)
		procutil.HideWindow(cmd)
		return cmd.Start()

	default:
		for _, bin := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"} {
			if path, err := exec.LookPath(bin); err == nil {
				return exec.Command(path, targetURL).Start()
			}
		}
		return errors.New("no Chromium browser found in PATH")
	}
}

// RevealExtensionDir opens the OS file manager with the extension folder selected
// so the user can drag it directly onto chrome://extensions.
func RevealExtensionDir(dir string) error {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" {
		clean = DefaultDir()
	}
	switch goruntime.GOOS {
	case "darwin":
		return exec.Command("open", "-R", clean).Start()
	case "windows":
		return exec.Command("explorer", "/select,"+clean).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(clean)).Start()
	}
}
