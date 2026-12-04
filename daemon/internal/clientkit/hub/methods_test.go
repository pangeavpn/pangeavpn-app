package hub

import (
	"math"
	"slices"
	"testing"
)

func TestNormalizeHubMethodsRoundTripsPersistable(t *testing.T) {
	// PersistableHubMethods stamps rev as a Go int; reading it back must see
	// the current rev, not re-apply the default flips.
	chosen := HubMethods{DirectIP: true}
	if got := NormalizeHubMethods(PersistableHubMethods(chosen)); got != chosen {
		t.Fatalf("round trip = %+v", got)
	}
}

func TestNormalizeHubMethodsRevRules(t *testing.T) {
	stored := map[string]any{"directIp": true, "shadowsocks": false, "fronted": false, "normal": false, "rev": 1.0}
	want := HubMethods{DirectIP: true, Reality: true}
	if got := NormalizeHubMethods(stored); got != want {
		t.Fatalf("rev 1 = %+v", got)
	}
	// NaN >= 1 is false in JavaScript, so a NaN rev re-applies every flip.
	stored["rev"] = math.NaN()
	if got := NormalizeHubMethods(stored); got != DefaultHubMethods {
		t.Fatalf("NaN rev = %+v", got)
	}
	if got := NormalizeHubMethods("junk"); got != DefaultHubMethods {
		t.Fatalf("non-object = %+v", got)
	}
	if got := NormalizeHubMethods(map[string]any{"directIpEnabled": false, "directIpOnly": false}); got != (HubMethods{Reality: true, Shadowsocks: true, Fronted: true, Normal: true}) {
		t.Fatalf("migration = %+v", got)
	}
}

func TestApplyHubMethod(t *testing.T) {
	only := HubMethods{Normal: true}
	if _, applied := ApplyHubMethod(only, MethodNormal, false); applied {
		t.Fatal("the last method must not turn off")
	}
	got, applied := ApplyHubMethod(DefaultHubMethods, MethodNormal, true)
	if !applied || !got.Normal || !slices.Equal(EnabledHubMethods(got), hubMethodOrder) {
		t.Fatalf("enable = %+v, %v", got, applied)
	}
}
