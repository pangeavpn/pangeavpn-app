package desktopcore

import (
	"os/exec"
	"syscall"
)

// detach is spawn(file, args, {detached: true, stdio: "ignore", windowsHide: true}).
func detach(cmd *exec.Cmd) {
	const detachedProcess = 0x00000008
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: detachedProcess | syscall.CREATE_NEW_PROCESS_GROUP,
	}
}
