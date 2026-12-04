package hub

import (
	"slices"
	"testing"
)

func TestNormalizeFrontedEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"Relay-A.Example.WORKERS.dev": "relay-a.example.workers.dev",
		"  relay.example.com  ":       "relay.example.com",
		"relay.eKample.com":           "relay.ekample.com", // Kelvin sign: JS lowercases it to k
		"https://relay.example.com":   "",
		"relay":                       "",
		"8.8.8.8":                     "",
		"İrelay.example.com":          "", // JS lowercases İ to i + U+0307, not a bare i
		"relay..example.com":          "",
	} {
		got, ok := NormalizeFrontedEndpoint(in)
		if got != want || ok != (want != "") {
			t.Errorf("NormalizeFrontedEndpoint(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := NormalizeFrontedEndpoint(42.0); ok {
		t.Error("a number must not pass")
	}
}

func TestRestoreAndMergeFrontedEndpoints(t *testing.T) {
	got := RestoreFrontedEndpoints([]any{"b.example.com", "junk", "A.EXAMPLE.COM", "a.example.com", 7.0})
	if !slices.Equal(got, []string{"b.example.com", "a.example.com"}) {
		t.Fatalf("restore = %v", got)
	}
	if got := RestoreFrontedEndpoints("relay.example.com"); !slices.Equal(got, []string{"relay.example.com"}) {
		t.Fatalf("restore single = %v", got)
	}
	merged, ok := MergeFrontedEndpoints([]string{"b.example.com", "a.example.com"}, []any{"a.example.com", "b.example.com", "c.example.com"})
	if !ok || !slices.Equal(merged, []string{"b.example.com", "a.example.com", "c.example.com"}) {
		t.Fatalf("merge = %v, %v", merged, ok)
	}
	if _, ok := MergeFrontedEndpoints([]string{"a.example.com"}, []any{"a.example.com"}); ok {
		t.Fatal("an unchanged advertisement must report no change")
	}
	if got := SeedFrontedEndpoints(nil); !slices.Equal(got, defaultFrontedEndpoints) {
		t.Fatalf("seed = %v", got)
	}
}
