package sbrelay

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

const (
	probeTag     = "relay-probe"
	probeTimeout = 5 * time.Second
)

// refusalProbe asks the edge again, over the relay's own route, who refused the upgrade:
// the refused handshake itself keeps no headers or body.
type refusalProbe struct {
	tag        string
	at         *option.ServerOptions
	serverName string
	path       string
	roots      []string
	ech        []byte
	// websocket sends a real WebSocket key, as the VMess route does; HTTPUpgrade servers 404 one.
	websocket bool
	// userAgent is what the route itself sends; "" is Go's own, which both of sing-box's
	// upgrade clients fill in.
	userAgent string
}

// goUserAgent is what Go's HTTP client, and so sing-box's upgrade clients, send by default.
const goUserAgent = "Go-http-client/1.1"

// BrowserUserAgent and GoUserAgent are the two kinds of User-Agent the upgrade routes send.
const (
	BrowserUserAgent = browserUserAgent
	GoUserAgent      = goUserAgent
)

// DescribeAnswer names who answered an HTTP request and what they answered, the way a
// refused upgrade is described: the Server header (and Cloudflare's mitigation), the
// status, a redirect's host and path, and a page title. It reads up to 8 KiB of the body.
func DescribeAnswer(resp *http.Response) (who, answer string) {
	r := describeRefusal(resp)
	return r.who, r.answer
}

func (r *refusalProbe) annotate(ctx context.Context, engine *box.Box, err error) error {
	msg := err.Error()
	// Go and Windows say "unknown authority"; the macOS verifier says "is not trusted".
	if strings.Contains(msg, "unknown authority") || strings.Contains(msg, "is not trusted") {
		return fmt.Errorf("%w (neither this device nor its user trusts the certificate; a network filter may be inspecting TLS)", err)
	}
	if !refusedUpgrade(err) {
		return err
	}
	if who := r.whoRefused(ctx, engine); who != "" {
		return fmt.Errorf("%w (%s)", err, who)
	}
	return err
}

// refusedUpgrade reports an HTTP answer other than the upgrade: the TLS session reached a server.
func refusedUpgrade(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "unexpected status") || strings.Contains(msg, "unexpected HTTP response status")
}

func (r *refusalProbe) whoRefused(ctx context.Context, engine *box.Box) string {
	out, ok := engine.Outbound().Outbound(r.tag)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	for _, root := range r.roots {
		roots.AppendCertsFromPEM([]byte(root))
	}
	own := r.userAgent
	if own == "" {
		own = goUserAgent
	}
	first, state, ok := r.ask(ctx, out, roots, own)
	if !ok {
		return ""
	}
	if first == nil {
		return "a second attempt was let through"
	}
	refused := first.String() + "; " + r.issuedBy(state)
	// The same request under the other kind of User-Agent separates a filter that gates
	// browsers (cookie sign-in, a caution page) from one that refuses the name outright.
	other, otherKind := browserUserAgent, "with a browser's User-Agent"
	if own == browserUserAgent {
		other, otherKind = goUserAgent, "without a browser's User-Agent"
	}
	switch again, _, ok := r.ask(ctx, out, roots, other); {
	case !ok:
	case again == nil:
		refused += "; " + otherKind + " it was let through"
	case again.who == first.who:
		refused += "; " + otherKind + " the answer was " + again.answer
	default:
		refused += "; " + otherKind + " it was " + again.String()
	}
	return refused
}

// refusal is who answered an upgrade in its place, and what they answered.
type refusal struct{ who, answer string }

func (f *refusal) String() string { return "refused by " + f.who + ": " + f.answer }

// ask sends the route's upgrade once with userAgent and describes the answer: nil when the
// upgrade was accepted. ok is false when no answer came back at all.
func (r *refusalProbe) ask(ctx context.Context, out adapter.Outbound, roots *x509.CertPool, userAgent string) (*refusal, tls.ConnectionState, bool) {
	tlsConn, err := r.handshake(ctx, out, roots, r.ech, true)
	if err != nil {
		return nil, tls.ConnectionState{}, false
	}
	defer tlsConn.Close()
	state := tlsConn.ConnectionState()
	upgrade := "Connection: Upgrade\r\nUpgrade: websocket\r\n"
	if r.websocket {
		var key [16]byte
		rand.Read(key[:])
		upgrade += "Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + base64.StdEncoding.EncodeToString(key[:]) + "\r\n"
	}
	path := r.path
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	request := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: %s\r\n%s\r\n", path, r.serverName, userAgent, upgrade)
	if _, err := io.WriteString(tlsConn, request); err != nil {
		return nil, state, false
	}
	resp, err := http.ReadResponse(bufio.NewReader(tlsConn), nil)
	if err != nil {
		return nil, state, false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusSwitchingProtocols {
		return nil, state, true
	}
	return describeRefusal(resp), state, true
}

// describeRefusal names who answered and where a redirect pointed. A filter's redirect
// target (its sign-in, caution or block page) says which of its policies fired; only the
// host and path are kept, since a query can carry the user's own URL or a session token.
func describeRefusal(resp *http.Response) *refusal {
	who := "a server that sends no Server header"
	if server := resp.Header.Get("Server"); server != "" {
		who = fmt.Sprintf("server %q", server)
	}
	if mitigated := resp.Header.Get("Cf-Mitigated"); mitigated != "" {
		who += fmt.Sprintf(" (Cloudflare %q)", mitigated)
	}
	answer := resp.Status
	if target := redirectTarget(resp.Header.Get("Location")); target != "" {
		answer += ", redirecting to " + target
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if title := pageTitle(body); title != "" {
		answer += fmt.Sprintf(", page titled %q", title)
	}
	return &refusal{who: who, answer: answer}
}

// redirectTarget is a Location's host and path, cut to 120 characters.
func redirectTarget(location string) string {
	location = strings.TrimSpace(location)
	if location == "" {
		return ""
	}
	u, err := url.Parse(location)
	if err != nil {
		return "an unparseable location"
	}
	target := u.Host + u.EscapedPath()
	if target == "" {
		return ""
	}
	if len(target) > 120 {
		target = target[:120]
	}
	return target
}

func (r *refusalProbe) handshake(ctx context.Context, out adapter.Outbound, roots *x509.CertPool, ech []byte, retry bool) (*tls.Conn, error) {
	conn, err := out.DialContext(ctx, N.NetworkTCP, M.ParseSocksaddrHostPort(r.at.Server, r.at.ServerPort))
	if err != nil {
		return nil, err
	}
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	tlsConn := tls.Client(conn, &tls.Config{ServerName: r.serverName, RootCAs: roots, NextProtos: []string{"http/1.1"}, EncryptedClientHelloConfigList: ech})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		conn.Close()
		var rejected *tls.ECHRejectionError
		if retry && errors.As(err, &rejected) && len(rejected.RetryConfigList) > 0 {
			return r.handshake(ctx, out, roots, rejected.RetryConfigList, false)
		}
		return nil, err
	}
	return tlsConn, nil
}

// interceptedBy shakes hands once more over the route's own path and names the issuer when
// the chain ends at one of the user's own roots: the app hands over only roots the OS
// trusts beyond the public set, so such a chain is a filter's, not the server's. "" when
// the server's own certificate answered, no roots were handed over, or nothing answered.
func (r *refusalProbe) interceptedBy(ctx context.Context, engine *box.Box) string {
	if len(r.roots) == 0 {
		return ""
	}
	out, ok := engine.Outbound().Outbound(r.tag)
	if !ok {
		return ""
	}
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	own := x509.NewCertPool()
	for _, root := range r.roots {
		roots.AppendCertsFromPEM([]byte(root))
		own.AppendCertsFromPEM([]byte(root))
	}
	tlsConn, err := r.handshake(ctx, out, roots, r.ech, true)
	if err != nil {
		return ""
	}
	defer tlsConn.Close()
	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return ""
	}
	intermediates := x509.NewCertPool()
	for _, cert := range state.PeerCertificates[1:] {
		intermediates.AddCert(cert)
	}
	leaf := state.PeerCertificates[0]
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: r.serverName, Roots: own, Intermediates: intermediates}); err != nil {
		return ""
	}
	if name := leaf.Issuer.CommonName; name != "" {
		return name
	}
	if len(leaf.Issuer.Organization) > 0 {
		return leaf.Issuer.Organization[0]
	}
	return "an unnamed issuer"
}

// issuedBy names the certificate's issuer. A chain only the user's own roots complete
// means a TLS-inspecting filter answered in the edge's place.
func (r *refusalProbe) issuedBy(state tls.ConnectionState) string {
	if len(state.PeerCertificates) == 0 {
		return "no certificate"
	}
	leaf := state.PeerCertificates[0]
	issuer := leaf.Issuer.CommonName
	if issuer == "" && len(leaf.Issuer.Organization) > 0 {
		issuer = leaf.Issuer.Organization[0]
	}
	intermediates := x509.NewCertPool()
	for _, cert := range state.PeerCertificates[1:] {
		intermediates.AddCert(cert)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: r.serverName, Intermediates: intermediates}); err != nil && len(r.roots) > 0 {
		return fmt.Sprintf("certificate from %q, a root only this user trusts, so a TLS-inspecting network filter answered instead of the edge", issuer)
	}
	return fmt.Sprintf("certificate from %q", issuer)
}

var titlePattern = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

// pageTitle keeps only an HTML title, which names a block page without copying what it says
// about the user.
func pageTitle(body []byte) string {
	match := titlePattern.FindSubmatch(body)
	if match == nil {
		return ""
	}
	title := []rune(strings.Join(strings.Fields(string(match[1])), " "))
	if len(title) > 80 {
		title = title[:80]
	}
	return string(title)
}
