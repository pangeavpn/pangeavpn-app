//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Files the bridges are read from, for tests.
var (
	sysClassNet      = "/sys/class/net"
	procNetRoute     = "/proc/net/route"
	procNetIPv6Route = "/proc/net/ipv6_route"
)

// listBridges finds this host's bridges, sorted by name, and which of them a packet can leave it through.
// A bridge that isn't found gets no permit.
func listBridges() []hostBridge {
	entries, err := os.ReadDir(sysClassNet)
	if err != nil {
		return nil
	}
	var out []hostBridge
	for _, entry := range entries {
		name := entry.Name()
		dir := filepath.Join(sysClassNet, name)
		ports, err := os.ReadDir(filepath.Join(dir, "brif"))
		if err != nil {
			continue // not a bridge
		}
		mac, _ := os.ReadFile(filepath.Join(dir, "address"))
		outside := hasDefaultRoute(name) || slices.ContainsFunc(ports, func(port os.DirEntry) bool { return leadsOutside(port.Name()) })
		out = append(out, hostBridge{Name: name, MAC: strings.TrimSpace(string(mac)), Outside: outside})
	}
	return out
}

// leadsOutside: the interface is a network card, or a bond, a VLAN or anything else on top of one. A
// guest's own link to the bridge (veth, tap) is none of these.
func leadsOutside(name string) bool {
	dir := filepath.Join(sysClassNet, name)
	for _, sign := range []string{"device", "bonding"} {
		if _, err := os.Stat(filepath.Join(dir, sign)); err == nil {
			return true
		}
	}
	if uevent, _ := os.ReadFile(filepath.Join(dir, "uevent")); strings.Contains(string(uevent), "DEVTYPE=vlan") {
		return true
	}
	links, _ := os.ReadDir(dir)
	return slices.ContainsFunc(links, func(link os.DirEntry) bool {
		below, ok := strings.CutPrefix(link.Name(), "lower_")
		return ok && leadsOutside(below)
	})
}

func hasDefaultRoute(name string) bool {
	table, _ := os.ReadFile(procNetRoute)
	for line := range strings.Lines(string(table)) {
		if f := strings.Fields(line); len(f) > 7 && f[0] == name && f[1] == "00000000" && f[7] == "00000000" {
			return true
		}
	}
	table, _ = os.ReadFile(procNetIPv6Route)
	for line := range strings.Lines(string(table)) {
		if f := strings.Fields(line); len(f) > 9 && f[9] == name && strings.Trim(f[0], "0") == "" && f[1] == "00" {
			return true
		}
	}
	return false
}
