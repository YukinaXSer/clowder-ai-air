//go:build !windows

package browser

import "errors"

func revealDirWindows(_ string) error {
	return errors.New("revealDirWindows is only supported on Windows")
}
