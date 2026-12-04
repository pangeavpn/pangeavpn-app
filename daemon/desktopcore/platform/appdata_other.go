//go:build !windows

package platform

func windowsRoamingAppData() string { return "" }
