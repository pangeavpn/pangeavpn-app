//go:build linux

package main

import (
	"time"

	"golang.org/x/sys/unix"
)

type systemClock struct{}

func (systemClock) kept() bool {
	var t unix.Timex
	state, err := unix.Adjtimex(&t)
	return err == nil && state != unix.TIME_ERROR && t.Status&unix.STA_UNSYNC == 0
}

func (systemClock) set(t time.Time) error {
	tv := unix.NsecToTimeval(t.UnixNano())
	return unix.Settimeofday(&tv)
}
