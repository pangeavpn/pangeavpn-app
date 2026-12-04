//go:build !windows

package appcatalog

import (
	"os/exec"
	"path/filepath"
	"syscall"
)

const oNonblock = syscall.O_NONBLOCK

// hideWindow: windowsHide does nothing off Windows.
func hideWindow(*exec.Cmd) {}

// realpath is realpath(3), which libuv's uv_fs_realpath calls: the absolute
// path with every symlink resolved; an error when any part is missing.
func realpath(name string) (string, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
