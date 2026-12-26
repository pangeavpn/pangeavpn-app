package diag

import (
	"strings"
	"testing"
)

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

func TestRedactShapes(t *testing.T) {
	for _, c := range []struct{ line, want string }{
		{"ether 3c:22:fb:0a:9b:01", "ether [redacted:mac]"},
		{"gw 0:1b:2:3c:4:5 via en0", "gw [redacted:mac] via en0"},
		{"adapter AA-BB-CC-DD-EE-0F up", "adapter [redacted:mac] up"},
		{"203.0.113/24 en0, 192.168.1/24 en0, 169.254/16", "[redacted:ipv4]/24 en0, 192.168.1/24 en0, 169.254/16"},
		{"dial [::ffff:203.0.113.7]:443", "dial [[redacted:ipv4]]:443"},
		{"dial [::ffff:192.168.1.7]:443", "dial [192.168.1.7]:443"},
		{"remote:2001:db8::7 closed", "remote: [redacted:ipv6] closed"},
		{"panic in std::fmt at 10:22:31", "panic in std::fmt at 10:22:31"},
		{"uid AAECAwQFBgcICQoLDA0ODw== refused", "uid [redacted:key] refused"},
		{"bad 0123456789abcdef0123456789abcdef", "bad [redacted:token]"},
		{"ss password=hunter2hunter2 failed", "ss password=[redacted:secret] failed"},
		{"GET /x?k=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789%2BabcD%3D HTTP", "GET /x?k=[redacted:key] HTTP"},
	} {
		if got := RedactDiagnosticsWithHome(c.line, ""); got != c.want {
			t.Errorf("redact(%q) = %q, want %q", c.line, got, c.want)
		}
	}
}

func TestTailDropsTheCutLine(t *testing.T) {
	const account = "K7M2-9QXD-4RTB-8WZC-3NVF-6HJP"
	got := tailText("login "+account+"\nnext line\n", len("9QXD-4RTB-8WZC-3NVF-6HJP\nnext line\n"))
	if strings.Contains(got, "4RTB") || !strings.Contains(got, "next line") {
		t.Fatalf("got %q", got)
	}
}
