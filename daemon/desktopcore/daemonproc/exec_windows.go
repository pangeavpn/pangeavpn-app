//go:build windows

package daemonproc

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// hideWindow is spawn's windowsHide: SW_HIDE and no console.
func hideWindow(cmd *exec.Cmd, hide bool) {
	if !hide {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// terminate is child.kill() on Windows: TerminateProcess.
func terminate(p *os.Process) error { return p.Kill() }

// exitSignal: a Windows process always ends with a code.
func exitSignal(*os.ProcessState) string { return "" }
