package profile

import (
	"slices"
	"testing"
)

// The behaviour is specified by src/shared/tectonicProfile.test.ts, run
// against this package by apps/desktop/conformance; these cover the Go API.
func TestSplitNode(t *testing.T) {
	for in, want := range map[string]NodeAddress{
		"h":              {Host: "h"},
		"h:8443":         {Host: "h", Port: 8443},
		"h:0":            {Host: "h"},
		"[2001:db8::7]":  {Host: "2001:db8::7"},
		"[::1]:443":      {Host: "::1", Port: 443},
		"2001:db8::7":    {Host: "2001:db8::7"},
		"1.2.3.4:65536":  {Host: "1.2.3.4"},
		"[::1]:abc":      {Host: "[::1]"},
		"1.2.3.4:000080": {Host: "1.2.3.4", Port: 80},
	} {
		if got := SplitNode(in); got != want {
			t.Errorf("SplitNode(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestBuildTectonicProfile(t *testing.T) {
	base := TectonicHubBlock{Node: "203.0.113.7:8443", KeyID: " k ", DeviceKey: "d"}
	if BuildTectonicProfile(TectonicHubBlock{Node: base.Node, KeyID: "k"}, "192.0.2.10") != nil {
		t.Error("no device key must leave the block out")
	}
	if BuildTectonicProfile(TectonicHubBlock{Node: "x.example", KeyID: "k", DeviceKey: "d"}, "node.example") != nil {
		t.Error("no literal anywhere must leave the block out")
	}

	hub := base
	hub.Nodes = []string{"198.51.100.5", "203.0.113.7:8443", "198.51.100.5", "x.example"}
	hub.CDN = &TectonicCDN{Host: " cdn.example ", Path: " /ws ", Edge: " "}
	hub.Shaping = map[string]any{"not": "an array"}
	block := BuildTectonicProfile(hub, "192.0.2.10")
	if block == nil || block.Node != "203.0.113.7:8443" || block.KeyID != "k" {
		t.Fatalf("block = %+v", block)
	}
	if !slices.Equal(block.Nodes, []string{"198.51.100.5:8443"}) {
		t.Errorf("nodes = %v", block.Nodes)
	}
	if *block.CDN != (TectonicCDN{Host: "cdn.example", Path: " /ws "}) {
		t.Errorf("cdn = %+v", *block.CDN)
	}
	if block.Shaping != nil {
		t.Errorf("non-array shaping must be dropped, got %v", block.Shaping)
	}
	if hosts := TectonicNodeHosts(block); !slices.Equal(hosts, []string{"203.0.113.7", "198.51.100.5"}) {
		t.Errorf("hosts = %v", hosts)
	}
	if hosts := TectonicNodeHosts(nil); hosts == nil || len(hosts) != 0 {
		t.Errorf("hosts of nil = %#v, want empty", hosts)
	}
}

// The TS treats a bracketed IPv6 nodeIp as a literal (isIpLiteral accepts
// brackets) and then brackets it again. Kept as is: the Go must match.
func TestBuildTectonicProfileDoubleBrackets(t *testing.T) {
	block := BuildTectonicProfile(TectonicHubBlock{Node: "x.example", KeyID: "k", DeviceKey: "d"}, "[2001:db8::2]")
	if block == nil || block.Node != "[[2001:db8::2]]:443" {
		t.Errorf("block = %+v", block)
	}
}
