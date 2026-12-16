//go:build !windows

package server

import "errors"

func revealPathWindows(absPath string, isDir bool) error {
	return errors.New("windows explorer unavailable on this platform")
}
