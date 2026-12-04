//go:build !windows

package diag

import "syscall"

// errnoName is the code Node gives an fs error with this errno.
func errnoName(errno syscall.Errno) (string, bool) {
	name, ok := map[syscall.Errno]string{
		syscall.ENOENT:       "ENOENT",
		syscall.EACCES:       "EACCES",
		syscall.EPERM:        "EPERM",
		syscall.EISDIR:       "EISDIR",
		syscall.ENOTDIR:      "ENOTDIR",
		syscall.EMFILE:       "EMFILE",
		syscall.ENFILE:       "ENFILE",
		syscall.EBUSY:        "EBUSY",
		syscall.EIO:          "EIO",
		syscall.ELOOP:        "ELOOP",
		syscall.ENAMETOOLONG: "ENAMETOOLONG",
		syscall.EAGAIN:       "EAGAIN",
		syscall.EINVAL:       "EINVAL",
		syscall.ENXIO:        "ENXIO",
		syscall.EROFS:        "EROFS",
		syscall.ENOSPC:       "ENOSPC",
		syscall.EEXIST:       "EEXIST",
		syscall.EINTR:        "EINTR",
		syscall.ENODEV:       "ENODEV",
		syscall.EOVERFLOW:    "EOVERFLOW",
	}[errno]
	return name, ok
}
