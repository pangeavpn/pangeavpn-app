//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestListBridges(t *testing.T) {
	dir := t.TempDir()
	prevSys, prevRoute, prevRoute6 := sysClassNet, procNetRoute, procNetIPv6Route
	t.Cleanup(func() { sysClassNet, procNetRoute, procNetIPv6Route = prevSys, prevRoute, prevRoute6 })
	sysClassNet, procNetRoute, procNetIPv6Route = filepath.Join(dir, "net"), filepath.Join(dir, "route"), filepath.Join(dir, "ipv6_route")
	if got := listBridges(); got != nil {
		t.Fatalf("found %v where nothing can be read", got)
	}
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
	add("macvlan0", map[string]string{"uevent": "INTERFACE=macvlan0\n", "lower_enp3s0/ifindex": "2\n"})
	add("team0", map[string]string{"uevent": "INTERFACE=team0\n", "lower_macvlan0/ifindex": "9\n"})
	add("macvlan1", map[string]string{"uevent": "INTERFACE=macvlan1\n", "lower_veth1/ifindex": "5\n"})
	add("br-card", map[string]string{"address": "02:00:00:00:00:01\n"}, "veth1", "enp3s0")
	add("br-bond", map[string]string{"address": "02:00:00:00:00:02\n"}, "bond0")
	add("br-vlan", map[string]string{"address": "02:00:00:00:00:03\n"}, "enp4s0.7")
	add("br-route", map[string]string{"address": "02:00:00:00:00:04\n"}, "veth1")
	add("br-route6", map[string]string{"address": "02:00:00:00:00:06\n"}, "veth1")
	add("br-macvlan", map[string]string{"address": "02:00:00:00:00:07\n"}, "macvlan0")
	add("br-team", map[string]string{"address": "02:00:00:00:00:08\n"}, "team0")
	add("br-empty", map[string]string{"address": "02:00:00:00:00:09\n", "brif/.keep": ""})
	add("docker0", map[string]string{"address": "02:00:00:00:00:05\n"}, "veth1", "tap0", "macvlan1")
	table := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n" +
		"br-route\t00000000\t0100A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
		"docker0\t000011AC\t00000000\t0001\t0\t0\t0\t0000FFFF\t0\t0\t0\n"
	if err := os.WriteFile(procNetRoute, []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	const zero = "00000000000000000000000000000000"
	table = zero + " 00 " + zero + " 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 br-route6\n" +
		"fd000000000000000000000000000000 40 " + zero + " 00 " + zero + " 00000100 00000001 00000000 00000001  docker0\n" +
		zero + " 00 " + zero + " 00 " + zero + " ffffffff 00000001 00000000 00200200       lo\n"
	if err := os.WriteFile(procNetIPv6Route, []byte(table), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []hostBridge{
		{"br-bond", "02:00:00:00:00:02", true}, {"br-card", "02:00:00:00:00:01", true}, {"br-empty", "02:00:00:00:00:09", false},
		{"br-macvlan", "02:00:00:00:00:07", true}, {"br-route", "02:00:00:00:00:04", true}, {"br-route6", "02:00:00:00:00:06", true},
		{"br-team", "02:00:00:00:00:08", true}, {"br-vlan", "02:00:00:00:00:03", true}, {"docker0", "02:00:00:00:00:05", false},
	}
	if got := listBridges(); !slices.Equal(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}
