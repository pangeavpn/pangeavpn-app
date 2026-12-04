package store

import (
	"reflect"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

func TestProfileFingerprintMatchesTheTSHash(t *testing.T) {
	server, err := clientkit.DecodeOrderedJSON([]byte(`{"id":"a","n":1e21,"s":"< >","z":[1.5,null]}`))
	if err != nil {
		t.Fatal(err)
	}
	// createHash("sha256").update(JSON.stringify({...})).digest("hex").slice(0, 32) in Node.
	got := ProfileFingerprint(FingerprintInput{WireguardMTU: 1420, CustomDNS: []string{"1.1.1.1"}, Server: server})
	if got != "656da9b2fd6bec162ed01026d4e20ca4" {
		t.Fatalf("got %s", got)
	}
}

func TestProfileRecordsKeepJSOrderAndCap(t *testing.T) {
	var records ProfileRecords
	for i := 0; i <= MaxCachedProfiles; i++ {
		records = RecordProvision(records, "auto-r"+string(rune('0'+i)), ProfileRecord{"s", float64(i), "fp"})
	}
	if records.Len() != MaxCachedProfiles {
		t.Fatalf("len %d", records.Len())
	}
	if _, ok := records.Get("auto-r0"); ok {
		t.Fatal("oldest kept")
	}
	// Index-like keys enumerate first, as in a JS object.
	r := NewProfileRecords().With("b", ProfileRecord{}).With("7", ProfileRecord{}).With("a", ProfileRecord{})
	if got := r.Keys(); !reflect.DeepEqual(got, []string{"7", "b", "a"}) {
		t.Fatalf("keys %v", got)
	}
	if got := ForgetProfile(r, "b").Keys(); !reflect.DeepEqual(got, []string{"7", "a"}) {
		t.Fatalf("forget %v", got)
	}
}

func TestParseProfileRecordsIsDefensive(t *testing.T) {
	stored, _ := clientkit.DecodeOrderedJSON([]byte(`{
		"auto-ok": {"serverId":"x","provisionedAt":1,"fingerprint":"f","extra":1},
		"auto-bad": {"serverId":"x"},
		"manual": {"serverId":"x","provisionedAt":1,"fingerprint":"f"},
		"auto-worse": "nope"}`))
	if got := ParseProfileRecords(stored).Keys(); !reflect.DeepEqual(got, []string{"auto-ok"}) {
		t.Fatalf("keys %v", got)
	}
	arr, _ := clientkit.DecodeOrderedJSON([]byte(`[1,2]`))
	if ParseProfileRecords(arr).Len() != 0 || ParseProfileRecords(nil).Len() != 0 {
		t.Fatal("non-object parsed")
	}
}

func TestReuseAndLatest(t *testing.T) {
	rec := ProfileRecord{"s", 1_000_000, "fp"}
	if !IsReusable(&rec, "fp", 1_000_000+ProfileTTLMS-1) || IsReusable(&rec, "fp", 1_000_000+ProfileTTLMS) ||
		IsReusable(&rec, "fp", 999_999) || IsReusable(nil, "fp", 1_000_001) || IsReusable(&rec, "x", 1_000_001) {
		t.Fatal("reuse window wrong")
	}
	r := NewProfileRecords().With("auto-a", ProfileRecord{"a", 1000, "f"}).With("auto-b", ProfileRecord{"b", 2000, "f"})
	if !IsLatestProvision(r, "auto-b") || IsLatestProvision(r, "auto-a") || IsLatestProvision(r, "auto-x") {
		t.Fatal("latest wrong")
	}
}

func TestCommitProfileSetAndIDs(t *testing.T) {
	got := CommitProfileSet([]string{"manual", "auto-keep", "auto-spent", "auto-new"}, "auto-new", []string{"auto-keep"},
		func(s string) string { return s })
	if !reflect.DeepEqual(got, []string{"manual", "auto-keep", "auto-new"}) {
		t.Fatalf("got %v", got)
	}
	for _, id := range []string{ProfileIDFor("eu-west-1", ""), ProfileIDFor("eu-west-1", "us-east-1")} {
		if s, ok := ServerIDForProfile(id); !ok || s != "eu-west-1" {
			t.Fatalf("%s -> %q", id, s)
		}
	}
	if _, ok := ServerIDForProfile("manual-office"); ok {
		t.Fatal("manual profile mapped")
	}
}
