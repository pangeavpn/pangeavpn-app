//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestBridgesLeadingOutside(t *testing.T) {
	dir := t.TempDir()
	prevSys, prevRoute := sysClassNet, procNetRoute
	t.Cleanup(func() { sysClassNet, procNetRoute = prevSys, prevRoute })
	sysClassNet, procNetRoute = filepath.Join(dir, "net"), filepath.Join(dir, "route")
	add := func(name string, files map[string]string, ports ...string) {
		for file, text := range files {
			path := filepath.Join(sysClassNet, name, file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for _, port := range ports {
			if err := os.MkdirAll(filepath.Join(sysClassNet, name, "brif", port), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("enp3s0", map[string]string{"device/uevent": ""})
	add("bond0", map[string]string{"bonding/mode": ""})
	add("enp4s0.7", map[string]string{"uevent": "DEVTYPE=vlan\nINTERFACE=enp4s0.7\n"})
	add("veth1", map[string]string{"uevent": "INTERFACE=veth1\n"})
	add("tap0", map[string]string{"tun_flags": "0x1002"})
	add("br-card", map[string]string{"address": "02:00:00:00:00:01\n"}, "veth1", "enp3s0")
	add("br-bond", map[string]string{"address": "02:00:00:00:00:02\n"}, "bond0")
	add("br-vlan", map[string]string{"address": "02:00:00:00:00:03\n"}, "enp4s0.7")
	add("br-route", map[string]string{"address": "02:00:00:00:00:04\n"}, "veth1")
	add("docker0", map[string]string{"address": "02:00:00:00:00:05\n"}, "veth1", "tap0")
	table := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"br-route\t00000000\t0100A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
	if err := os.WriteFile(procNetRoute, []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []outerBridge{
		{"br-bond", "02:00:00:00:00:02"}, {"br-card", "02:00:00:00:00:01"},
		{"br-route", "02:00:00:00:00:04"}, {"br-vlan", "02:00:00:00:00:03"},
	}
	if got := bridgesLeadingOutside(); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
