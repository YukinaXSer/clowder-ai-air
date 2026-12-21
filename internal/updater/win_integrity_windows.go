//go:build windows

package updater

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
	"golang.org/x/sys/windows"
)

func isLowMandatoryIntegrity(path string) (bool, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.LABEL_SECURITY_INFORMATION)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) || sd == nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return hasLowMandatoryLabel(sd.String()), nil
}

func setMediumMandatoryIntegrity(path string, isDir bool) error {
	sddl := "S:(ML;;NW;;;ME)"
	if isDir {
		sddl = "S:(ML;OICI;NW;;;ME)"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	sacl, _, err := sd.SACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.LABEL_SECURITY_INFORMATION, nil, nil, nil, sacl)
}

func ensurePathMediumIntegrity(path string, isDir bool) error {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil
	}
	low, err := isLowMandatoryIntegrity(p)
	if err != nil || !low {
		return nil
	}
	if err := setMediumMandatoryIntegrity(p, isDir); err != nil {
		hintFlag := "M"
		if isDir {
			hintFlag = `"(OI)(CI)M"`
		}
		return fmt.Errorf("检测到 %s 带有 Low Mandatory Integrity Level 且自动恢复为 Medium 失败，请手动执行 `icacls %q /setintegritylevel %s` 后重试: %w", p, p, hintFlag, err)
	}
	return nil
}

// EnsureWindowsInstallIntegrity checks target binaries and their parent directories
// for a Windows Low/Untrusted Mandatory Integrity Level (which causes ole32/COM
// initialization in Wails desktop binaries to panic on launch) and restores them
// to Medium Mandatory Level when needed.
func EnsureWindowsInstallIntegrity(targets ...string) error {
	seenDirs := make(map[string]struct{}, len(targets))
	for _, t := range targets {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		dir := filepath.Dir(trimmed)
		if dir == "" || dir == "." {
			continue
		}
		key := procutil.PathKey(dir)
		if _, ok := seenDirs[key]; ok {
			continue
		}
		seenDirs[key] = struct{}{}
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		if err := ensurePathMediumIntegrity(dir, true); err != nil {
			return err
		}
	}

	seenFiles := make(map[string]struct{}, len(targets))
	for _, t := range targets {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		key := procutil.PathKey(trimmed)
		if _, ok := seenFiles[key]; ok {
			continue
		}
		seenFiles[key] = struct{}{}
		fi, err := os.Stat(trimmed)
		if err != nil || fi.IsDir() {
			continue
		}
		if err := ensurePathMediumIntegrity(trimmed, false); err != nil {
			return err
		}
	}
	return nil
}
