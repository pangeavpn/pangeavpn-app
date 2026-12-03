package survey

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testName = "node.survey.test"

// testFilter is a TLS-inspecting filter's answer under a CA only the user trusts: a page
// for a plain request, a client's upgrade let through, a browser sent to its caution page.
type testFilter struct {
	port     int
	caPEM    string
	requests atomic.Int32
}

func startTestFilter(t *testing.T) *testFilter {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Survey Test Inspection CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: testName}, DNSNames: []string{testName},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}},
		NextProtos:   []string{"http/1.1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := &testFilter{port: ln.Addr().(*net.TCPAddr).Port, caPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		w.Header().Set("Server", "Test Filter")
		switch {
		case r.Header.Get("Upgrade") == "" && r.URL.Path == "/":
			io.WriteString(w, "<html><title>Node home</title></html>")
		case strings.Contains(r.UserAgent(), "Mozilla/"):
			http.Redirect(w, r, "https://gateway.filter.test/caution?url=secret", http.StatusTemporaryRedirect)
		case r.URL.Path != "/ws" || r.Header.Get("Sec-WebSocket-Key") == "":
			w.WriteHeader(http.StatusNotFound)
		default:
			conn, buf, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			buf.Flush()
			conn.Close()
		}
	})}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	return f
}

func plainDial(ctx context.Context, host string, port int) (net.Conn, func(), error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	return conn, func() {}, err
}

func TestSurveyNamesTheIssuerAndWhatEachUserAgentGets(t *testing.T) {
	f := startTestFilter(t)
	var released atomic.Int32
	dial := func(ctx context.Context, host string, port int) (net.Conn, func(), error) {
		conn, _, err := plainDial(ctx, host, port)
		return conn, func() { released.Add(1) }, err
	}
	lines := Survey{Dial: dial, UserRootsPEM: f.caPEM}.Run(context.Background(), []Target{
		{Label: "wss", Dial: "127.0.0.1", Port: f.port, ServerName: testName, Path: "/ws", WebSocket: true},
	})
	if len(lines) != 1 {
		t.Fatalf("lines = %v", lines)
	}
	line := lines[0]
	t.Log(line)
	for _, want := range []string{
		"wss " + testName + " at 127.0.0.1:",
		`certificate from "Survey Test Inspection CA", trusted only through a root of the user's own`,
		`GET / 200 OK, page titled "Node home" from server "Test Filter"`,
		"upgrade with Go's User-Agent went through",
		`upgrade with a browser's User-Agent 307 Temporary Redirect, redirecting to gateway.filter.test/caution from server "Test Filter"`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q", want)
		}
	}
	for _, never := range []string{"/ws", "secret"} {
		if strings.Contains(line, never) {
			t.Errorf("line reports %q, which can carry the route's path or the user's URL", never)
		}
	}
	if got := released.Load(); got != 3 {
		t.Errorf("released %d pinned sockets, want all 3", got)
	}
}

// A certificate nobody here trusts is named, and nothing is sent to whoever holds it.
func TestSurveySendsNothingThroughAnUntrustedCertificate(t *testing.T) {
	f := startTestFilter(t)
	lines := Survey{Dial: plainDial}.Run(context.Background(), []Target{
		{Label: "cdn", Dial: "127.0.0.1", Port: f.port, ServerName: testName, Path: "/ws"},
	})
	if want := `certificate from "Survey Test Inspection CA" that neither the system nor the user trusts, so nothing was sent`; !strings.Contains(lines[0], want) {
		t.Fatalf("line = %q, want %q", lines[0], want)
	}
	if n := f.requests.Load(); n != 0 {
		t.Fatalf("the filter saw %d requests through a certificate nobody trusts", n)
	}
}

func TestSurveyReportsADialThatFails(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	lines := Survey{Dial: plainDial, StepTimeout: time.Second}.Run(context.Background(), []Target{
		{Label: "wss", Dial: "127.0.0.1", Port: port, ServerName: testName},
	})
	if !strings.Contains(lines[0], ": dial failed: ") {
		t.Fatalf("line = %q", lines[0])
	}
}

func TestTargetValidate(t *testing.T) {
	good := Target{Label: "wss-alt", Dial: "192.0.2.1", Port: 8443, ServerName: testName, Path: "/p"}
	if err := good.Validate(); err != nil {
		t.Fatalf("a good target was refused: %v", err)
	}
	for name, mutate := range map[string]func(*Target){
		"label with spaces": func(t *Target) { t.Label = "w s" },
		"uppercase label":   func(t *Target) { t.Label = "WSS" },
		"no dial":           func(t *Target) { t.Dial = " " },
		"port zero":         func(t *Target) { t.Port = 0 },
		"address as name":   func(t *Target) { t.ServerName = "192.0.2.1" },
		"name with path":    func(t *Target) { t.ServerName = "a.test/x" },
		"relative path":     func(t *Target) { t.Path = "p" },
		"path with newline": func(t *Target) { t.Path = "/p\r\nX: y" },
	} {
		target := good
		mutate(&target)
		if err := target.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
