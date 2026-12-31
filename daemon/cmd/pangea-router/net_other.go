//go:build !linux

package main

import (
	"errors"
	"time"
)

var errLinuxOnly = errors.New("pangea-router works on Linux only")

func applyGuard() error                             { return errLinuxOnly }
func tunnelInterface() string                       { return "" }
func applyFirewall(string, map[string]string) error { return errLinuxOnly }
func applyDNS([]string) error                       { return errLinuxOnly }
func forgetConnections() error                      { return errLinuxOnly }
func online() bool                                  { return false }
func become([]string) error                         { return errLinuxOnly }
func removeNetwork()                                {}

type systemClock struct{}

func (systemClock) kept() bool          { return true }
func (systemClock) set(time.Time) error { return errLinuxOnly }
