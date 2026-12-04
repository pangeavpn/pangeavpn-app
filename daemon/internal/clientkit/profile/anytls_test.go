package profile

import "testing"

// The behaviour is specified by src/shared/anytlsProfile.test.ts, run
// against this package by apps/desktop/conformance; these cover the Go API.
func TestBuildAnyTLSProfile(t *testing.T) {
	for _, c := range []struct {
		in   AnyTLSServerInfo
		want AnyTLSProfileBlock
	}{
		{AnyTLSServerInfo{RemoteHost: " at.example ", RemotePort: 8443, Password: "p"},
			AnyTLSProfileBlock{RemoteHost: "192.0.2.10", RemotePort: 8443, Password: "p", ServerName: "at.example"}},
		{AnyTLSServerInfo{RemoteHost: "2001:db8::7", RemoteIP: "at.example"},
			AnyTLSProfileBlock{RemoteHost: "2001:db8::7"}},
		{AnyTLSServerInfo{RemoteHost: "at.example", RemoteIP: "198.51.100.4", ServerName: " cover.example ", Insecure: true},
			AnyTLSProfileBlock{RemoteHost: "198.51.100.4", ServerName: "cover.example", Insecure: true}},
	} {
		if got := BuildAnyTLSProfile(c.in, "192.0.2.10"); got != c.want {
			t.Errorf("BuildAnyTLSProfile(%+v) = %+v, want %+v", c.in, got, c.want)
		}
	}
}
