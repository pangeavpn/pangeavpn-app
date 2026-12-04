package app

import "testing"

func TestMacLaunchDaemonCommands(t *testing.T) {
	want := "/bin/launchctl print system/l >/dev/null 2>&1 || { /bin/launchctl enable system/l; /bin/launchctl bootstrap system /p.plist; }; /bin/launchctl kickstart -k system/l"
	if got := MacLaunchDaemonRestartCommand("l", "/p.plist"); got != want {
		t.Errorf("restart: %q", got)
	}
	// A quote in the name is closed, escaped and reopened.
	want = `/usr/sbin/dseditgroup -o edit -a 'o'\''brien' -t user pangeavpn >/dev/null 2>&1 || true; /usr/bin/dsmemberutil flushcache >/dev/null 2>&1 || true`
	if got := MacAccessGroupJoinCommand("o'brien"); got != want {
		t.Errorf("join: %q", got)
	}
}
