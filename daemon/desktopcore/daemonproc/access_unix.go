//go:build !windows

package daemonproc

import "golang.org/x/sys/unix"

// canRead is fs.accessSync(p, fs.constants.R_OK): access(2).
func canRead(p string) error { return unix.Access(p, unix.R_OK) }
