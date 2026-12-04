package hub

// Port of src/shared/hubHosts.ts.

// Hostnames for the hub's own domain. The mirror sits behind a CDN with no SNI
// routing, so only the normal method may use it; direct-IP/DoH use HubHostname only.
const (
	HubHostname       = "api.pangeavpn.org"
	HubMirrorHostname = "api.pangeavpn.it"
)

// NormalHubHosts is tried in order by the normal method. Primary first: the
// mirror costs a round trip and puts a second name on the wire.
func NormalHubHosts() []string {
	hosts := []string{HubHostname, HubMirrorHostname}
	out := []string{}
	for i, host := range hosts {
		if indexOf(hosts, host) == i {
			out = append(out, host)
		}
	}
	return out
}

// indexOf is Array.prototype.indexOf for strings: the first index, or -1.
func indexOf(list []string, s string) int {
	for i, e := range list {
		if e == s {
			return i
		}
	}
	return -1
}
