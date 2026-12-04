//go:build windows

package store

import (
	"syscall"

	"golang.org/x/sys/windows"
)

// errnoCode maps a Win32 error to the code libuv reports for it.
func errnoCode(errno syscall.Errno) string {
	switch errno {
	case syscall.EISDIR, windows.ERROR_INVALID_FUNCTION: // reading a directory
		return "EISDIR"
	case syscall.ENOTDIR, windows.ERROR_DIRECTORY:
		return "ENOTDIR"
	case windows.ERROR_ACCESS_DENIED:
		return "EPERM"
	case windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION:
		return "EBUSY"
	case windows.ERROR_DIR_NOT_EMPTY:
		return "ENOTEMPTY"
	case windows.ERROR_INVALID_NAME:
		return "ENOENT"
	}
	return ""
}
