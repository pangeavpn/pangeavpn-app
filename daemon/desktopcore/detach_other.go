//go:build !windows

package desktopcore

import (
	"os/exec"
	"syscall"
)

// detach is spawn(file, args, {detached: true, stdio: "ignore"}): its own
// session, so it outlives the app.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
