//go:build !linux

package main

import "errors"

var errLinuxOnly = errors.New("pangea-router works on Linux only")

func applyGuard() error                             { return errLinuxOnly }
func tunnelInterface() string                       { return "" }
func applyFirewall(string, map[string]string) error { return errLinuxOnly }
func applyDNS([]string) error                       { return errLinuxOnly }
func forgetConnections() error                      { return errLinuxOnly }
func removeNetwork()                                {}
