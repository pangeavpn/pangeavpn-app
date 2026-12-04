//go:build windows

package platform

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath             = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupApprovedRunPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

// registryRunKey is the current user's registry. Electron opened both keys
// for writing through base::win::RegKey, which creates a missing key, and
// so does this.
type registryRunKey struct{}

func systemRunKey() WindowsRunKey { return registryRunKey{} }

func (registryRunKey) ReadRun(name string) (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	value, valType, err := k.GetStringValue(name)
	if err != nil {
		return "", err
	}
	if valType == registry.EXPAND_SZ {
		return registry.ExpandString(value)
	}
	return value, nil
}

func (registryRunKey) WriteRun(name, command string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, command)
}

func deleteValue(path, name string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

func (registryRunKey) DeleteRun(name string) error { return deleteValue(runKeyPath, name) }

func (registryRunKey) DeleteStartupApproved(name string) error {
	return deleteValue(startupApprovedRunPath, name)
}
