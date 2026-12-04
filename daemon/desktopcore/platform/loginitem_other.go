//go:build !windows

package platform

import "errors"

var errNoRegistry = errors.New("loginItem: no Windows registry on this OS")

// noRunKey stands in for the registry where there is none; only a Host
// claiming to be Windows on another OS (a test without a RunKey) reaches it.
type noRunKey struct{}

func systemRunKey() WindowsRunKey { return noRunKey{} }

func (noRunKey) ReadRun(string) (string, error)     { return "", errNoRegistry }
func (noRunKey) WriteRun(string, string) error      { return errNoRegistry }
func (noRunKey) DeleteRun(string) error             { return errNoRegistry }
func (noRunKey) DeleteStartupApproved(string) error { return errNoRegistry }
