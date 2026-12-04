//go:build !windows

package daemonproc

import (
	"os"
	"os/exec"
	"syscall"
)

// hideWindow: windowsHide means nothing off Windows.
func hideWindow(*exec.Cmd, bool) {}

// terminate is child.kill(): SIGTERM.
func terminate(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

// exitSignal names the signal that ended a process, as Node's "exit" event
// does (SIGTERM, SIGKILL, ...).
func exitSignal(st *os.ProcessState) string {
	ws, ok := st.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return ""
	}
	switch sig := ws.Signal(); sig {
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGHUP:
		return "SIGHUP"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	case syscall.SIGABRT:
		return "SIGABRT"
	case syscall.SIGSEGV:
		return "SIGSEGV"
	case syscall.SIGPIPE:
		return "SIGPIPE"
	default:
		return sig.String()
	}
}
