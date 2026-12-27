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
	sysClassNet  = "/sys/class/net"
	procNetRoute = "/proc/net/route"
)

// bridgesLeadingOutside lists, by name, the bridges a packet can leave this host through.
func bridgesLeadingOutside() []outerBridge {
	entries, err := os.ReadDir(sysClassNet)
	if err != nil {
		return nil
	}
	var out []outerBridge
	for _, entry := range entries {
		name := entry.Name()
		dir := filepath.Join(sysClassNet, name)
		ports, err := os.ReadDir(filepath.Join(dir, "brif"))
		if err != nil {
			continue // not a bridge
		}
		if !hasDefaultRoute(name) && !slices.ContainsFunc(ports, func(port os.DirEntry) bool { return leadsOutside(port.Name()) }) {
			continue
		}
		mac, _ := os.ReadFile(filepath.Join(dir, "address"))
		out = append(out, outerBridge{Name: name, MAC: strings.TrimSpace(string(mac))})
	}
	return out
}

// leadsOutside: the interface is a network card, or a bond or VLAN on top of one. A guest's own
// link to the bridge (veth, tap) is none of these.
func leadsOutside(name string) bool {
	dir := filepath.Join(sysClassNet, name)
	for _, sign := range []string{"device", "bonding"} {
		if _, err := os.Stat(filepath.Join(dir, sign)); err == nil {
			return true
		}
	}
	uevent, _ := os.ReadFile(filepath.Join(dir, "uevent"))
	return strings.Contains(string(uevent), "DEVTYPE=vlan")
}

func hasDefaultRoute(name string) bool {
	table, err := os.ReadFile(procNetRoute)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(table)) {
		if f := strings.Fields(line); len(f) > 7 && f[0] == name && f[1] == "00000000" && f[7] == "00000000" {
			return true
		}
	}
	return false
}
