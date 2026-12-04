//go:build !windows

package diag

import (
	"os/exec"
	"syscall"
)

// hideWindow is execFile's windowsHide, which means nothing off Windows.
func hideWindow(*exec.Cmd, bool) {}

// terminate is execFile's killSignal, SIGTERM.
func terminate(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Signal(syscall.SIGTERM)
}
