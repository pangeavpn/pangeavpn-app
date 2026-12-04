//go:build !windows

package store

import "syscall"

// errnoCode is the errno's own name, as Node reports it.
func errnoCode(errno syscall.Errno) string {
	switch errno {
	case syscall.EISDIR:
		return "EISDIR"
	case syscall.ENOTDIR:
		return "ENOTDIR"
	case syscall.EACCES:
		return "EACCES"
	case syscall.EPERM:
		return "EPERM"
	case syscall.EBUSY:
		return "EBUSY"
	case syscall.ENOTEMPTY:
		return "ENOTEMPTY"
	case syscall.ELOOP:
		return "ELOOP"
	case syscall.EINVAL:
		return "EINVAL"
	}
	return ""
}
