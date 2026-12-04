//go:build windows

package diag

import (
	"os/exec"
	"syscall"
)

// hideWindow is execFile's windowsHide.
func hideWindow(cmd *exec.Cmd, hide bool) {
	if hide {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	}
}

// terminate is the child kill execFile does on a timeout; Windows has no
// SIGTERM, and Node terminates the process there too.
func terminate(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}
