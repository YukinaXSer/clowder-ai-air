package procutil

import (
	"path/filepath"
	"runtime"
	"strings"
)

// PathKey returns a normalized comparison key for an OS file path.
// On Windows it lowercases the cleaned path so drive-letter and case variants
// (e.g. C:\Users\... vs c:\users\...) compare equal.
func PathKey(p string) string {
	return pathKeyForOS(p, runtime.GOOS)
}

func pathKeyForOS(p, goos string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	clean := filepath.Clean(trimmed)
	if goos == "windows" {
		clean = strings.ReplaceAll(clean, "/", `\`)
		return strings.ToLower(clean)
	}
	return clean
}

// SamePath reports whether two OS file paths refer to the same cleaned path
// (case-insensitively on Windows).
func SamePath(a, b string) bool {
	return samePathForOS(a, b, runtime.GOOS)
}

func samePathForOS(a, b, goos string) bool {
	ka := pathKeyForOS(a, goos)
	kb := pathKeyForOS(b, goos)
	return ka != "" && ka == kb
}

// HasPathPrefix reports whether target equals root or resides strictly beneath root,
// comparing case-insensitively on Windows.
func HasPathPrefix(target, root string) bool {
	return hasPathPrefixForOS(target, root, runtime.GOOS)
}

func hasPathPrefixForOS(target, root, goos string) bool {
	kt := pathKeyForOS(target, goos)
	kr := pathKeyForOS(root, goos)
	if kt == "" || kr == "" {
		return false
	}
	if kt == kr {
		return true
	}
	sep := string(filepath.Separator)
	if goos == "windows" {
		sep = `\`
	}
	if strings.HasSuffix(kr, sep) {
		return strings.HasPrefix(kt, kr)
	}
	return strings.HasPrefix(kt, kr+sep)
}
