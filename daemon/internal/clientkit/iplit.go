package clientkit

// IP literal checks, shared by everything that decides whether a host is an
// address to dial verbatim or a name to resolve. Port of src/shared/ipLiteral.ts.

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

var (
	ipv4LiteralPattern = regexp.MustCompile(`^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$`)
	ipv6GroupPattern   = regexp.MustCompile(`^[0-9a-fA-F]{1,4}$`)
)

// IsIPv4Literal accepts a dotted quad. Go's net.ParseIP rejects leading
// zeros; a literal it would reject must not be dialed verbatim here either.
func IsIPv4Literal(host string) bool {
	match := ipv4LiteralPattern.FindStringSubmatch(host)
	if match == nil {
		return false
	}
	for _, octet := range match[1:5] {
		if octet == "0" {
			continue
		}
		n, _ := strconv.Atoi(octet)
		if strings.HasPrefix(octet, "0") || n > 255 {
			return false
		}
	}
	return true
}

// IsIPv6Literal is deliberately permissive (accepts some invalid IPv6): a
// false positive just means we dial verbatim instead of substituting the
// node, which is safe.
func IsIPv6Literal(host string) bool {
	bare := host
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") && len(host) >= 2 {
		bare = host[1 : len(host)-1]
	}
	if !strings.Contains(bare, ":") {
		return false
	}
	halves := strings.Split(bare, "::")
	if len(halves) > 2 {
		return false
	}
	var groups []string
	for _, half := range halves {
		if half != "" {
			groups = append(groups, strings.Split(half, ":")...)
		}
	}
	if len(halves) == 1 && len(groups) != 8 {
		return false
	}
	if len(halves) == 2 && len(groups) >= 8 {
		return false
	}
	for _, group := range groups {
		if !ipv6GroupPattern.MatchString(group) {
			return false
		}
	}
	return true
}

// IsIPLiteral is either.
func IsIPLiteral(host string) bool {
	return IsIPv4Literal(host) || IsIPv6Literal(host)
}

var carrierGradeNAT = netip.MustParsePrefix("100.64.0.0/10")

// IsPublicIP reports an address literal a node on the internet can have:
// not a LAN, carrier NAT, loopback, link-local or multicast one.
func IsPublicIP(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsGlobalUnicast() && !addr.IsPrivate() && !carrierGradeNAT.Contains(addr)
}
