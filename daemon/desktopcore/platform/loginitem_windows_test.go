//go:build windows

package platform

import (
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// Writes a throwaway value under the real HKCU Run key, so it only runs when
// asked: PANGEA_TEST_REGISTRY=1 go test ./desktopcore/platform -run Registry
func TestTheRegistryRunKeyRoundTrips(t *testing.T) {
	if os.Getenv("PANGEA_TEST_REGISTRY") != "1" {
		t.Skip("set PANGEA_TEST_REGISTRY=1 to touch the real HKCU Run key")
	}
	const name = "com.pangea.pangeavpn.gotest"
	key := registryRunKey{}
	t.Cleanup(func() {
		_ = key.DeleteRun(name)
		_ = key.DeleteStartupApproved(name)
	})
	li := &LoginItem{Host: Host{GOOS: "windows", IsPackaged: true, ExecPath: winExe}, AppUserModelID: name}
	if li.IsEnabled() {
		t.Fatal("enabled before enabling")
	}
	if err := li.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	got, err := key.ReadRun(name)
	if err != nil || got != `"`+winExe+`" --hidden` || !li.IsEnabled() {
		t.Fatalf("Run value = %q, %v", got, err)
	}
	// A REG_EXPAND_SZ value is read expanded, as base::win::RegKey reads it.
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	_ = k.SetExpandStringValue(name, `"%SystemDrive%\x.exe" --hidden`)
	k.Close()
	expanded, _ := key.ReadRun(name)
	if want := `"` + os.Getenv("SystemDrive") + `\x.exe" --hidden`; expanded != want {
		t.Errorf("expanded = %q, want %q", expanded, want)
	}
	if err := li.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if _, err := key.ReadRun(name); err == nil || li.IsEnabled() {
		t.Fatal("value left after disabling")
	}
}
