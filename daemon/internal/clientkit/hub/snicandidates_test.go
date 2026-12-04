package hub

import "testing"

func TestSNIProbeCandidates(t *testing.T) {
	got := SNIProbeCandidates()
	if len(got) != 11 || got[0] != "swdist.apple.com" || got[len(got)-1] != "www.microsoft.com" {
		t.Fatalf("ladder = %v", got)
	}
	seen := map[string]bool{}
	for _, host := range got {
		// Each is sent as a TLS SNI, so each must be a public DNS name.
		if normalized, ok := NormalizeFrontedEndpoint(host); !ok || normalized != host {
			t.Errorf("%q is not a normalized hostname", host)
		}
		if seen[host] {
			t.Errorf("%q is listed twice", host)
		}
		seen[host] = true
	}
	got[0] = "mutated"
	if SNIProbeCandidates()[0] != "swdist.apple.com" {
		t.Fatal("callers must get a copy")
	}
}
