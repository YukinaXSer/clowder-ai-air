//go:build windows

package browser

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

// revealDirWindows invokes explorer.exe with an explicit raw command line so
// paths containing spaces (such as "Clowder Browser Extension") work reliably
// with Explorer's non-standard `/select,` argument parser.
func revealDirWindows(absPath string) error {
	safe := strings.ReplaceAll(absPath, `"`, "")
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: fmt.Sprintf(`explorer.exe /select,"%s"`, safe),
	}
	return cmd.Start()
}
