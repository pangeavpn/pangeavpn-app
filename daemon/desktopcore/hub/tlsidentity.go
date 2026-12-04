package hub

import (
	"bytes"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/crypto/cryptobyte"
	cbasn1 "golang.org/x/crypto/cryptobyte/asn1"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Certificate verification as Node's tls.connect did it for
// fetchViaConnectProxy: OpenSSL's chain check against the `ca` (or the
// default store), then tls.checkServerIdentity, each failing with Node's
// message so the app's error handling and logs read the same.

// nodeVerifyError is a verification failure worded as Node words it.
type nodeVerifyError struct{ msg string }

func (e *nodeVerifyError) Error() string { return e.msg }

func verifyPeerLikeNode(certs []*x509.Certificate, hostname string, roots *x509.CertPool, now time.Time) error {
	if len(certs) == 0 {
		return &nodeVerifyError{"unable to verify the first certificate"}
	}
	intermediates := x509.NewCertPool()
	for _, c := range certs[1:] {
		intermediates.AddCert(c)
	}
	if _, err := certs[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, CurrentTime: now}); err != nil {
		return chainError(err, certs, now)
	}
	return checkServerIdentity(hostname, certs[0])
}

func isSelfSigned(c *x509.Certificate) bool {
	return bytes.Equal(c.RawIssuer, c.RawSubject) && c.CheckSignatureFrom(c) == nil
}

// chainError maps a Go chain failure to OpenSSL's X509_verify_cert_error_string.
func chainError(err error, certs []*x509.Certificate, now time.Time) error {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &unknown):
		switch {
		case len(certs) == 1 && isSelfSigned(certs[0]):
			return &nodeVerifyError{"self-signed certificate"}
		case isSelfSigned(certs[len(certs)-1]):
			return &nodeVerifyError{"self-signed certificate in certificate chain"}
		case len(certs) == 1:
			return &nodeVerifyError{"unable to verify the first certificate"}
		}
		return &nodeVerifyError{"unable to get local issuer certificate"}
	case errors.As(err, &invalid):
		switch invalid.Reason {
		case x509.Expired:
			if invalid.Cert != nil && now.Before(invalid.Cert.NotBefore) {
				return &nodeVerifyError{"certificate is not yet valid"}
			}
			return &nodeVerifyError{"certificate has expired"}
		case x509.NotAuthorizedToSign, x509.CANotAuthorizedForThisName:
			return &nodeVerifyError{"invalid CA certificate"}
		case x509.IncompatibleUsage, x509.CANotAuthorizedForExtKeyUsage:
			return &nodeVerifyError{"unsupported certificate purpose"}
		case x509.TooManyIntermediates:
			return &nodeVerifyError{"certificate chain too long"}
		}
	}
	return &nodeVerifyError{err.Error()}
}

var (
	oidSubjectAltName = asn1.ObjectIdentifier{2, 5, 29, 17}
	oidCommonName     = asn1.ObjectIdentifier{2, 5, 4, 3}
)

// altNames is cert.subjectaltname as Node prints it ("DNS:a, IP Address:1.2.3.4",
// in certificate order), plus the DNS names and canonical IPs checkServerIdentity reads.
func altNames(cert *x509.Certificate) (printed string, dnsNames []string, ips []netip.Addr) {
	var raw []byte
	for _, ext := range cert.Extensions {
		if ext.Id.Equal(oidSubjectAltName) {
			raw = ext.Value
			break
		}
	}
	if raw == nil {
		return "", nil, nil
	}
	var seq cryptobyte.String
	input := cryptobyte.String(raw)
	if !input.ReadASN1(&seq, cbasn1.SEQUENCE) {
		return "", nil, nil
	}
	var parts []string
	for !seq.Empty() {
		var value cryptobyte.String
		var tag cbasn1.Tag
		if !seq.ReadAnyASN1(&value, &tag) {
			break
		}
		switch tag {
		case cbasn1.Tag(2).ContextSpecific(): // dNSName
			name := latin1([]byte(value))
			dnsNames = append(dnsNames, name)
			parts = append(parts, "DNS:"+printAltName([]byte(value)))
		case cbasn1.Tag(7).ContextSpecific(): // iPAddress
			addr, ok := netip.AddrFromSlice(value)
			switch {
			case ok && len(value) == 4:
				parts = append(parts, "IP Address:"+addr.String())
			case ok && len(value) == 16:
				groups := make([]string, 8)
				for i := range groups {
					groups[i] = fmt.Sprintf("%X", uint16(value[2*i])<<8|uint16(value[2*i+1]))
				}
				parts = append(parts, "IP Address:"+strings.Join(groups, ":"))
			default:
				parts = append(parts, "IP Address:<invalid>")
			}
			if ok {
				ips = append(ips, addr)
			}
		case cbasn1.Tag(6).ContextSpecific(): // uniformResourceIdentifier
			parts = append(parts, "URI:"+printAltName([]byte(value)))
		case cbasn1.Tag(1).ContextSpecific(): // rfc822Name
			parts = append(parts, "email:"+printAltName([]byte(value)))
		case cbasn1.Tag(4).ContextSpecific().Constructed(): // directoryName
			var name pkix.RDNSequence
			if _, err := asn1.Unmarshal(value, &name); err == nil {
				parts = append(parts, "DirName:"+name.String())
			} else {
				parts = append(parts, "DirName:<invalid>")
			}
		case cbasn1.Tag(8).ContextSpecific(): // registeredID
			parts = append(parts, "Registered ID:<unsupported>")
		case cbasn1.Tag(0).ContextSpecific().Constructed():
			parts = append(parts, "othername:<unsupported>")
		case cbasn1.Tag(3).ContextSpecific().Constructed():
			parts = append(parts, "X400Name:<unsupported>")
		case cbasn1.Tag(5).ContextSpecific().Constructed():
			parts = append(parts, "EdiPartyName:<unsupported>")
		}
	}
	return strings.Join(parts, ", "), dnsNames, ips
}

// printAltName is Node's PrintAltName for an IA5 value: verbatim when safe,
// otherwise JSON-quoted so a comma cannot split the list.
func printAltName(p []byte) string {
	safe := true
	for _, c := range p {
		if c == '"' || c == '\\' || c == ',' || c == '\'' || c < ' ' || c > '~' {
			safe = false
			break
		}
	}
	if safe {
		return string(p)
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range p {
		switch {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c >= ' ' && c != ',' && c <= '~':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "\\u00%02x", c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func commonNames(cert *x509.Certificate) []string {
	var cns []string
	for _, attr := range cert.Subject.Names {
		if attr.Type.Equal(oidCommonName) {
			cns = append(cns, fmt.Sprint(attr.Value))
		}
	}
	return cns
}

func unfqdn(host string) string { return strings.TrimSuffix(host, ".") }

// splitHost lower-cases A-Z only, as Node does, and splits on dots.
func splitHost(host string) []string {
	b := []byte(unfqdn(host))
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return strings.Split(string(b), ".")
}

func checkHostPattern(hostParts []string, pattern string, wildcards bool) bool {
	// Empty strings, null, undefined, etc. never match.
	if pattern == "" {
		return false
	}
	patternParts := splitHost(pattern)
	if len(hostParts) != len(patternParts) {
		return false
	}
	// Pattern has empty components, e.g. "bad..example.com".
	for _, p := range patternParts {
		if p == "" {
			return false
		}
		// RFC 6125 allows IDNA U-labels (Unicode) in names but we have no
		// good way to detect their encoding or normalize them so we simply
		// reject them. Control characters and blanks are rejected as well
		// because nothing good can come from accepting them.
		for _, r := range p {
			if r < 0x21 || r > 0x7F {
				return false
			}
		}
	}
	// Check host parts from right to left first.
	for i := len(hostParts) - 1; i > 0; i-- {
		if hostParts[i] != patternParts[i] {
			return false
		}
	}
	hostSubdomain := hostParts[0]
	patternSubdomain := patternParts[0]
	patternSubdomainParts := strings.Split(patternSubdomain, "*")
	// Short-circuit when the subdomain does not contain a wildcard.
	// RFC 6125 does not allow wildcard substitution for components
	// containing IDNA A-labels (Punycode) so match those verbatim.
	if len(patternSubdomainParts) == 1 || strings.Contains(patternSubdomain, "xn--") {
		return hostSubdomain == patternSubdomain
	}
	if !wildcards {
		return false
	}
	// More than one wildcard is always wrong.
	if len(patternSubdomainParts) > 2 {
		return false
	}
	// *.tld wildcards are not allowed.
	if len(patternParts) <= 2 {
		return false
	}
	prefix, suffix := patternSubdomainParts[0], patternSubdomainParts[1]
	if len(prefix)+len(suffix) > len(hostSubdomain) {
		return false
	}
	return strings.HasPrefix(hostSubdomain, prefix) && strings.HasSuffix(hostSubdomain, suffix)
}

// nodeIsIP is net.isIP: a dotted quad without leading zeros, or IPv6.
func nodeIsIP(host string) (netip.Addr, bool) {
	if clientkit.IsIPv4Literal(host) {
		addr, err := netip.ParseAddr(host)
		return addr, err == nil
	}
	if strings.Contains(host, ":") {
		addr, err := netip.ParseAddr(host)
		return addr, err == nil
	}
	return netip.Addr{}, false
}

// checkServerIdentity is Node's tls.checkServerIdentity. Like Node, and
// unlike Go's VerifyHostname, it still matches the subject CN when the
// certificate carries no DNS name.
func checkServerIdentity(hostname string, cert *x509.Certificate) error {
	printed, dnsNames, ips := altNames(cert)
	cns := commonNames(cert)

	valid := false
	reason := "Unknown reason"

	hostname = unfqdn(hostname) // Remove trailing dot for error messages.

	if addr, isIP := nodeIsIP(hostname); isIP {
		for _, ip := range ips {
			if ip == addr.WithZone("") {
				valid = true
			}
		}
		if !valid {
			list := make([]string, len(ips))
			for i, ip := range ips {
				list[i] = ip.String()
			}
			reason = "IP: " + hostname + " is not in the cert's list: " + strings.Join(list, ", ")
		}
	} else if len(dnsNames) > 0 || len(cns) > 1 || len(cns) == 1 && cns[0] != "" {
		hostParts := splitHost(hostname)
		if len(dnsNames) > 0 {
			for _, name := range dnsNames {
				if checkHostPattern(hostParts, name, true) {
					valid = true
				}
			}
			if !valid {
				reason = "Host: " + hostname + ". is not in the cert's altnames: " + printed
			}
		} else {
			// Match against Common Name only if no supported identifiers exist.
			for _, cn := range cns {
				if checkHostPattern(hostParts, cn, true) {
					valid = true
				}
			}
			if !valid {
				reason = "Host: " + hostname + ". is not cert's CN: " + strings.Join(cns, ",")
			}
		}
	} else {
		reason = "Cert does not contain a DNS name"
	}

	if !valid {
		return &nodeVerifyError{"Hostname/IP does not match certificate's altnames: " + reason}
	}
	return nil
}
