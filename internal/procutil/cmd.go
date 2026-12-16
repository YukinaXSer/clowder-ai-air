package procutil

import (
	"context"
	"os/exec"
)

// Command creates an *exec.Cmd configured via HideWindow so background
// subprocesses never flash console windows on Windows.
func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	HideWindow(cmd)
	return cmd
}

// CommandContext creates a context-bound *exec.Cmd configured via HideWindow
// so background subprocesses never flash console windows on Windows.
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	HideWindow(cmd)
	return cmd
}
