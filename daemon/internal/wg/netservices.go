package wg

import "strings"

// tailscaleServicePort begins the "hardware port" of the service Tailscale's Mac app adds. A DNS
// server set on it would replace Tailscale's own resolver, and its machine names would stop resolving.
const tailscaleServicePort = "io.tailscale.ipn"

// parseDarwinServiceOrder reads networksetup -listnetworkserviceorder: "(1) Wi-Fi", or "(*) Wi-Fi" when
// disabled, then "(Hardware Port: Wi-Fi, Device: en0)". Disabled services and Tailscale's are left out.
func parseDarwinServiceOrder(out string) []string {
	var services []string
	name := ""
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if port, ok := strings.CutPrefix(line, "(Hardware Port: "); ok {
			if name != "" && !strings.HasPrefix(port, tailscaleServicePort) {
				services = append(services, name)
			}
			name = ""
			continue
		}
		if mark, rest, ok := strings.Cut(line, ") "); ok && strings.HasPrefix(mark, "(") {
			name = rest
			if mark == "(*" {
				name = ""
			}
		}
	}
	return services
}
