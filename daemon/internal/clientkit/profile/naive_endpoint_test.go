package profile

import "testing"

// The behaviour is specified by src/shared/naiveEndpoint.test.ts, run
// against this package by apps/desktop/conformance; these cover the Go API.
func TestResolveNaiveEndpoint(t *testing.T) {
	for _, c := range []struct {
		in     NaiveEndpointInput
		nodeIP string
		want   NaiveEndpoint
	}{
		{NaiveEndpointInput{RemoteHost: "naive.example"}, " 198.51.100.20 ", NaiveEndpoint{"198.51.100.20", "naive.example"}},
		{NaiveEndpointInput{RemoteHost: "naive.example", RemoteIP: " 198.51.100.7 "}, "198.51.100.20", NaiveEndpoint{"198.51.100.7", "naive.example"}},
		{NaiveEndpointInput{RemoteHost: "[2001:db8::1]"}, "198.51.100.20", NaiveEndpoint{"[2001:db8::1]", "[2001:db8::1]"}},
		{NaiveEndpointInput{}, "", NaiveEndpoint{"", ""}},
	} {
		if got := ResolveNaiveEndpoint(c.in, c.nodeIP); got != c.want {
			t.Errorf("ResolveNaiveEndpoint(%+v, %q) = %+v, want %+v", c.in, c.nodeIP, got, c.want)
		}
	}
}
