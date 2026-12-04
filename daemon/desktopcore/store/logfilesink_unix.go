//go:build !windows

package store

import "syscall"

const logNoFollow = syscall.O_NOFOLLOW
