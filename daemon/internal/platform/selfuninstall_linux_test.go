//go:build linux

package platform

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBuildLinuxUninstallScript(t *testing.T) {
	script := linuxUninstallScript()
	for _, want := range []string{
		`kill -0 "$1"`,
		"systemctl disable pangea-daemon pangea-killswitch-boot",
		"dpkg --purge pangeavpn",
		"rm -rf /etc/pangeavpn /opt/PangeaVPN",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q", want)
		}
	}
	if !strings.HasSuffix(script, `kill "$2" >/dev/null 2>&1 || true`) {
		t.Error("stopping the daemon itself must be the last step")
	}
	if out, err := exec.Command("/bin/sh", "-n", "-c", script).CombinedOutput(); err != nil {
		t.Errorf("the script does not parse: %v: %s", err, out)
	}
}
