//go:build windows

package platform

import "golang.org/x/sys/windows"

// windowsRoamingAppData is the roaming application data known folder, which
// Chromium's DIR_APP_DATA reads (not %APPDATA%, which only mirrors it).
func windowsRoamingAppData() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_RoamingAppData, 0)
	if err != nil {
		return ""
	}
	return dir
}
