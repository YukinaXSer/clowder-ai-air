//go:build !windows

package procutil

import "os"

func removeOS(path string) error {
	return os.Remove(path)
}

func removeAllOS(path string) error {
	return os.RemoveAll(path)
}
