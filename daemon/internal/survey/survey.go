// Package survey asks, from outside any tunnel, how this network treats each name a
// route depends on: who answers TLS for it and with whose certificate, what a plain
// request gets back, and whether a WebSocket upgrade gets through with Go's User-Agent
// and with a browser's. A report carrying one line per name tells a filter that blocks a
// category from one that gates browsers or one that singles out the CDN.
package survey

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
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/sbrelay"
)

// MaxTargets bounds one survey: each target costs up to three TLS handshakes.
const MaxTargets = 16

// Target is one name to ask about, dialled at Dial:Port with ServerName as SNI and Host.
type Target struct {
	// Label names the route in the report, such as "wss" or "cdn".
	Label      string `json:"label"`
	Dial       string `json:"dial"`
	Port       int    `json:"port"`
	ServerName string `json:"serverName"`
	// Path is where the route sends its upgrade; "" asks at "/". It is never reported.
	Path string `json:"path,omitempty"`
	// WebSocket sends a real WebSocket key, as the VMess routes do; HTTPUpgrade servers
	// answer one with a 404.
	WebSocket bool `json:"websocket,omitempty"`
}

var labelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Validate refuses a target that can't be asked about as given. ServerName must be a
// name: an address as SNI would say nothing about how the network treats the name.
func (t Target) Validate() error {
	if !labelPattern.MatchString(t.Label) {
		return fmt.Errorf("survey label %q must be lowercase letters, digits and dashes", t.Label)
	}
	if strings.TrimSpace(t.Dial) == "" {
		return fmt.Errorf("survey %s: no address to dial", t.Label)
	}
	if t.Port < 1 || t.Port > 65535 {
		return fmt.Errorf("survey %s: port %d out of range", t.Label, t.Port)
	}
	if name := strings.TrimSpace(t.ServerName); name == "" || net.ParseIP(name) != nil || strings.ContainsAny(name, " /:\r\n") {
		return fmt.Errorf("survey %s: serverName must be a hostname", t.Label)
	}
	if t.Path != "" && (!strings.HasPrefix(t.Path, "/") || strings.ContainsAny(t.Path, " \r\n")) {
		return fmt.Errorf("survey %s: path must start with /", t.Label)
	}
	return nil
}

// Dialer opens a TCP connection to host:port outside any tunnel. release is called once
// the connection is closed.
type Dialer func(ctx context.Context, host string, port int) (conn net.Conn, release func(), err error)

// Survey runs targets through Dial, trusting the system store plus UserRootsPEM.
type Survey struct {
	Dial         Dialer
	UserRootsPEM string
	// StepTimeout bounds each dial, handshake and request; zero means 6s.
	StepTimeout time.Duration
}

const parallel = 4

// Run asks about every target, a few at a time, and returns one line each, in order.
func (s Survey) Run(ctx context.Context, targets []Target) []string {
	lines := make([]string, len(targets))
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			lines[i] = s.one(ctx, target)
		}()
	}
	wg.Wait()
	return lines
}

func (s Survey) one(ctx context.Context, t Target) string {
	head := fmt.Sprintf("%s %s at %s", t.Label, t.ServerName, net.JoinHostPort(strings.Trim(t.Dial, "[]"), strconv.Itoa(t.Port)))
	if err := t.Validate(); err != nil {
		return head + ": " + err.Error()
	}
	roots := s.roots()
	conn, state, err := s.open(ctx, t, roots)
	if err != nil {
		return head + ": " + err.Error()
	}
	parts := []string{s.certificate(t, state)}
	parts = append(parts, "GET / "+s.ask(ctx, conn, t, "/", sbrelay.GoUserAgent, false))
	conn.Close()
	path := t.Path
	if path == "" {
		path = "/"
	}
	for _, ua := range []struct{ kind, value string }{{"Go's", sbrelay.GoUserAgent}, {"a browser's", sbrelay.BrowserUserAgent}} {
		var answer string
		if conn, _, err := s.open(ctx, t, roots); err != nil {
			answer = err.Error()
		} else {
			answer = s.ask(ctx, conn, t, path, ua.value, true)
			conn.Close()
		}
		parts = append(parts, "upgrade with "+ua.kind+" User-Agent "+answer)
	}
	return head + ": " + strings.Join(parts, "; ")
}

func (s Survey) step() time.Duration {
	if s.StepTimeout > 0 {
		return s.StepTimeout
	}
	return 6 * time.Second
}

func (s Survey) roots() *x509.CertPool {
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	pool.AppendCertsFromPEM([]byte(s.UserRootsPEM))
	return pool
}

// connection closes the pinned socket's release along with it.
type connection struct {
	*tls.Conn
	release func()
	once    sync.Once
}

func (c *connection) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		if c.release != nil {
			c.release()
		}
	})
	return err
}

// open dials and completes TLS. A certificate nobody here trusts ends the survey of that
// name with its issuer: sending the route's path to whoever holds it would hand it over.
func (s Survey) open(ctx context.Context, t Target, roots *x509.CertPool) (*connection, tls.ConnectionState, error) {
	raw, release, err := s.dialStep(ctx, t)
	if err != nil {
		return nil, tls.ConnectionState{}, fmt.Errorf("dial failed: %v", err)
	}
	conn := &connection{Conn: tls.Client(raw, &tls.Config{ServerName: t.ServerName, RootCAs: roots, NextProtos: []string{"http/1.1"}}), release: release}
	hsCtx, cancel := context.WithTimeout(ctx, s.step())
	defer cancel()
	if err := conn.HandshakeContext(hsCtx); err != nil {
		conn.Close()
		if isCertificateError(err) {
			return nil, tls.ConnectionState{}, errors.New(s.untrusted(ctx, t))
		}
		return nil, tls.ConnectionState{}, fmt.Errorf("TLS failed: %v", err)
	}
	return conn, conn.ConnectionState(), nil
}

func (s Survey) dialStep(ctx context.Context, t Target) (net.Conn, func(), error) {
	dialCtx, cancel := context.WithTimeout(ctx, s.step())
	defer cancel()
	conn, release, err := s.Dial(dialCtx, strings.Trim(t.Dial, "[]"), t.Port)
	if err != nil {
		return nil, nil, err
	}
	return conn, release, nil
}

func isCertificateError(err error) bool {
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	return errors.As(err, &unknown) || errors.As(err, &hostname) || errors.As(err, &invalid) || errors.As(err, &verify)
}

// untrusted shakes hands again without verifying, only to name the issuer, and sends
// nothing over that session.
func (s Survey) untrusted(ctx context.Context, t Target) string {
	raw, release, err := s.dialStep(ctx, t)
	if err != nil {
		return "a certificate neither the system nor the user trusts"
	}
	conn := &connection{Conn: tls.Client(raw, &tls.Config{ServerName: t.ServerName, InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}}), release: release}
	defer conn.Close()
	hsCtx, cancel := context.WithTimeout(ctx, s.step())
	defer cancel()
	if err := conn.HandshakeContext(hsCtx); err != nil {
		return "a certificate neither the system nor the user trusts"
	}
	state := conn.ConnectionState()
	return fmt.Sprintf("certificate from %s that neither the system nor the user trusts, so nothing was sent", issuer(state))
}

// certificate names the issuer and which store vouched for it: a chain only the user's own
// roots complete means a TLS-inspecting filter answered in the server's place.
func (s Survey) certificate(t Target, state tls.ConnectionState) string {
	if len(state.PeerCertificates) == 0 {
		return "no certificate"
	}
	leaf := state.PeerCertificates[0]
	intermediates := x509.NewCertPool()
	for _, cert := range state.PeerCertificates[1:] {
		intermediates.AddCert(cert)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: t.ServerName, Intermediates: intermediates}); err != nil {
		return fmt.Sprintf("certificate from %s, trusted only through a root of the user's own", issuer(state))
	}
	return fmt.Sprintf("certificate from %s, trusted by the system", issuer(state))
}

func issuer(state tls.ConnectionState) string {
	if len(state.PeerCertificates) == 0 {
		return "nobody"
	}
	leaf := state.PeerCertificates[0]
	name := leaf.Issuer.CommonName
	if name == "" && len(leaf.Issuer.Organization) > 0 {
		name = leaf.Issuer.Organization[0]
	}
	return strconv.Quote(name)
}

// ask sends one request and describes the answer: an upgrade's 101 is "went through".
func (s Survey) ask(ctx context.Context, conn *connection, t Target, path, userAgent string, upgrade bool) string {
	deadline := time.Now().Add(s.step())
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetDeadline(deadline)
	request := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: %s\r\n", path, t.ServerName, userAgent)
	if upgrade {
		request += "Connection: Upgrade\r\nUpgrade: websocket\r\n"
		if t.WebSocket {
			var key [16]byte
			rand.Read(key[:])
			request += "Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + base64.StdEncoding.EncodeToString(key[:]) + "\r\n"
		}
	} else {
		request += "Accept: text/html\r\nConnection: close\r\n"
	}
	if _, err := io.WriteString(conn, request+"\r\n"); err != nil {
		return "failed: " + err.Error()
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return "got no answer: " + err.Error()
	}
	defer resp.Body.Close()
	if upgrade && resp.StatusCode == http.StatusSwitchingProtocols {
		return "went through"
	}
	who, answer := sbrelay.DescribeAnswer(resp)
	return answer + " from " + who
}
