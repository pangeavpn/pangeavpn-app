package diag

import "testing"

// src/main/diagnosticsRedact.test.ts pinned the full behaviour and is gone;
// these are spot checks with the TS module's output.
func TestRedactDiagnostics(t *testing.T) {
	for _, c := range []struct{ line, home, want string }{
		{"route 10.8.0.2/32 via 8.8.8.8", "", "route [redacted:ipv4]/32 via [redacted:ipv4]"},
		{"utun4 inet 10.10.1.37 --> 10.10.1.37, lan 192.168.1.4", "", "utun4 inet [redacted:ipv4] --> [redacted:ipv4], lan 192.168.1.4"},
		{"token login rejected for K7M2-9QXD-4RTB-8WZC-3NVF-6HJP (401)", "", "token login rejected for [redacted:accountNumber] (401)"},
		{"this does work with wifi only", "", "this does work with wifi only"},
		{"open D:\\Profiles\\dana\\AppData\\x.exe failed", "D:\\Profiles\\dana", "open [redacted:user]\\AppData\\x.exe failed"},
		{"/srv/people/dan/x and /srv/people/dana/y", "/srv/people/dan", "[redacted:user]/x and /srv/people/dana/y"},
		{"bound ::1 and fe80::1%utun6 and 2001:db8::1", "", "bound ::1 and fe80::1%utun6 and [redacted:ipv6]"},
	} {
		if got := RedactDiagnosticsWithHome(c.line, c.home); got != c.want {
			t.Errorf("redact(%q, %q) = %q, want %q", c.line, c.home, got, c.want)
		}
	}
	if !IsKeptIPv4("172.31.255.254") || IsKeptIPv4("172.32.0.1") || !IsKeptIPv6("fd12:3456::1") || IsKeptIPv6("2001:db8::1") {
		t.Error("kept-address rules")
	}
}
