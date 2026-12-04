package hub

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Port of apps/desktop/src/main/sniProbe.ts.

// SniProbeTarget is the node address and the pins its self-signed certificate must hold.
type SniProbeTarget struct {
	Host string   `json:"host"`
	Port int      `json:"port"`
	Pins []string `json:"pins"`
	// IssuerOnly: REALITY serves the cover site's own chain, so only the issuer decides.
	IssuerOnly bool `json:"issuerOnly,omitempty"`
}

// SniProbeVerdict is what answered a name.
type SniProbeVerdict string

// The verdicts.
const (
	SniVerdictNode        SniProbeVerdict = "node"
	SniVerdictTransparent SniProbeVerdict = "transparent"
	SniVerdictIntercepted SniProbeVerdict = "intercepted"
	SniVerdictFailed      SniProbeVerdict = "failed"
)

// SniProbeOutcome is one name's result. Issuer and Subject are set (maybe
// empty) only when the handshake finished; Pin only when non-empty; Error
// only on failure.
type SniProbeOutcome struct {
	SNI     string          `json:"sni"`
	Verdict SniProbeVerdict `json:"verdict"`
	Issuer  *string         `json:"issuer,omitempty"`
	Subject *string         `json:"subject,omitempty"`
	Pin     string          `json:"pin,omitempty"`
	Ms      int64           `json:"ms"`
	Error   string          `json:"error,omitempty"`
}

// ProbeTimeout is the default per-name budget.
const ProbeTimeout = 4000 * time.Millisecond

var interceptorCA = regexp.MustCompile(`(?i)zscaler|netskope|umbrella|forcepoint|bluecoat|symantec|paloalto|checkpoint|fortinet|sophos|eset|kaspersky|crowdstrike|jamf|santa|cloudflare`)

var oidOrganization = asn1.ObjectIdentifier{2, 5, 4, 10}

// The pin hashes the certificate's SubjectPublicKeyInfo, which is what
// X509Certificate exports; Certificate.pubkey is a different encoding.
func spkiPin(cert *x509.Certificate) string {
	if cert == nil || len(cert.RawSubjectPublicKeyInfo) == 0 {
		return ""
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:])
}

// probeName is the CN values, then the O values, joined with " | ".
func probeName(name pkix.Name) string {
	var parts []string
	for _, oid := range []asn1.ObjectIdentifier{oidCommonName, oidOrganization} {
		for _, attr := range name.Names {
			if attr.Type.Equal(oid) {
				if s := fmt.Sprint(attr.Value); s != "" {
					parts = append(parts, s)
				}
			}
		}
	}
	return strings.Join(parts, " | ")
}

// idleConn is Node's socket timeout: it fires after timeout without
// activity, not after timeout in total.
type idleConn struct {
	net.Conn
	timeout time.Duration
}

func (c *idleConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetDeadline(time.Now().Add(c.timeout))
	return c.Conn.Read(p)
}

func (c *idleConn) Write(p []byte) (int, error) {
	_ = c.Conn.SetDeadline(time.Now().Add(c.timeout))
	return c.Conn.Write(p)
}

// ProbeSni connects to the target naming sni. A pin match means the node
// answered and nothing decrypted the session; a mismatch means something
// else finished the handshake, and the issuer says what. Certificates are
// not validated: the probe only reads who answered.
func ProbeSni(ctx context.Context, target SniProbeTarget, sni string, timeout time.Duration) SniProbeOutcome {
	startedAt := time.Now()
	finish := func(verdict SniProbeVerdict, outcome SniProbeOutcome) SniProbeOutcome {
		outcome.SNI, outcome.Verdict = sni, verdict
		outcome.Ms = time.Since(startedAt).Milliseconds()
		return outcome
	}

	addr := net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
	dialer := net.Dialer{Timeout: timeout}
	raw, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return finish(SniVerdictFailed, SniProbeOutcome{Error: probeError(err, target)})
	}
	conn := tls.Client(&idleConn{Conn: raw, timeout: timeout}, &tls.Config{
		ServerName:         sni,
		InsecureSkipVerify: true, //nolint:gosec // the probe reads who answered; it trusts nothing
	})
	defer conn.Close()
	if err := conn.HandshakeContext(ctx); err != nil {
		return finish(SniVerdictFailed, SniProbeOutcome{Error: probeError(err, target)})
	}

	var leaf *x509.Certificate
	if certs := conn.ConnectionState().PeerCertificates; len(certs) > 0 {
		leaf = certs[0]
	}
	pin := spkiPin(leaf)
	issuer, subject := "", ""
	if leaf != nil {
		issuer, subject = probeName(leaf.Issuer), probeName(leaf.Subject)
	}
	// With no pin to compare, a self-signed certificate can only be the node.
	selfSigned := len(issuer) > 0 && issuer == subject
	var verdict SniProbeVerdict
	switch {
	case target.IssuerOnly && interceptorCA.MatchString(issuer):
		verdict = SniVerdictIntercepted
	case target.IssuerOnly:
		verdict = SniVerdictTransparent
	case slices.Contains(target.Pins, pin) || (len(target.Pins) == 0 && selfSigned):
		verdict = SniVerdictNode
	default:
		verdict = SniVerdictIntercepted
	}
	return finish(verdict, SniProbeOutcome{Issuer: &issuer, Subject: &subject, Pin: pin})
}

// probeError words a failure as Node's error event or timeout did, where
// Node's wording is well known.
func probeError(err error, target SniProbeTarget) string {
	var netErr net.Error
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, os.ErrDeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound:
		return "getaddrinfo ENOTFOUND " + target.Host
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "Client network socket disconnected before secure TLS connection was established"
	}
	var opErr *net.OpError
	addr := net.JoinHostPort(target.Host, strconv.Itoa(target.Port))
	if errors.As(err, &opErr) && opErr.Addr != nil {
		addr = opErr.Addr.String()
	}
	if mapped := nodeNetError(err, "connect", addr); mapped != err {
		return mapped.Error()
	}
	return err.Error()
}

// CollectSniProbe probes every name at once and reports one line per name:
// a blocked name reads differently from one a proxy decrypts and from one
// that reaches the node untouched.
func CollectSniProbe(ctx context.Context, target SniProbeTarget, snis []string) string {
	outcomes := make([]SniProbeOutcome, len(snis))
	var wg sync.WaitGroup
	for i, sni := range snis {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcomes[i] = ProbeSni(ctx, target, sni, ProbeTimeout)
		}()
	}
	wg.Wait()
	lines := []string{fmt.Sprintf("## tls sni probe (%s:%d)", target.Host, target.Port)}
	for _, outcome := range outcomes {
		lines = append(lines, FormatSniOutcome(outcome))
	}
	return strings.Join(lines, "\n")
}

// FormatSniOutcome is one report line.
func FormatSniOutcome(outcome SniProbeOutcome) string {
	detail := []string{string(outcome.Verdict)}
	if outcome.Issuer != nil && *outcome.Issuer != "" {
		detail = append(detail, `issuer="`+*outcome.Issuer+`"`)
	}
	if outcome.Subject != nil && *outcome.Subject != "" {
		detail = append(detail, `subject="`+*outcome.Subject+`"`)
	}
	if outcome.Verdict == SniVerdictIntercepted && outcome.Pin != "" {
		detail = append(detail, "pin-mismatch")
	}
	if outcome.Error != "" {
		detail = append(detail, outcome.Error)
	}
	detail = append(detail, fmt.Sprintf("%dms", outcome.Ms))
	return outcome.SNI + " | " + strings.Join(detail, " | ")
}
