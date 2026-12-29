package hub

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseConnectStatus(t *testing.T) {
	for head, want := range map[string]int{
		"HTTP/1.1 200 Connection established": 200,
		"HTTP/1.0 200 OK":                     200,
		"HTTP/1.1 403 Forbidden\r\nX: y":      403,
		"HTTP/1.1\t502 Bad Gateway":           502,
	} {
		if got, err := ParseConnectStatus(head); err != nil || got != want {
			t.Errorf("ParseConnectStatus(%q) = %d, %v", head, got, err)
		}
	}
	for _, head := range []string{"<html>captive portal</html>", "", "220 smtp.example.com ESMTP", "HTTP/1.2 200", "HTTP/1.1200", "HTTP/1.1 20"} {
		if _, err := ParseConnectStatus(head); err == nil || !strings.HasPrefix(err.Error(), "Malformed CONNECT response: ") {
			t.Errorf("ParseConnectStatus(%q) err = %v", head, err)
		}
	}
	_, err := ParseConnectStatus(strings.Repeat("x", 100) + "\nmore")
	if err.Error() != "Malformed CONNECT response: "+strings.Repeat("x", 80) {
		t.Errorf("long status line not cut at 80: %v", err)
	}
}

func TestDoHTLSConfigIsCarrierOnly(t *testing.T) {
	cfg := DoHTLSConfig()
	if cfg.ServerName != "" || !cfg.InsecureSkipVerify {
		t.Fatal("the DoH path must keep its empty SNI and skip certificate validation")
	}
}

// Each expectation is what Node 24's ClientRequest wrote (createConnection, no agent).
func TestNodeClientRequestBytes(t *testing.T) {
	host := Header{"Host", "localhost"}
	for _, c := range []struct {
		method  string
		headers []Header
		body    string
		want    string
	}{
		{"POST", []Header{{"Content-Type", "application/json"}, host}, `{"eph":"x"}`,
			"POST /v1/secure HTTP/1.1\r\nContent-Type: application/json\r\nHost: localhost\r\nConnection: close\r\nTransfer-Encoding: chunked\r\n\r\nb\r\n{\"eph\":\"x\"}\r\n0\r\n\r\n"},
		{"", []Header{host}, "", "GET /v1/secure HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"},
		{"POST", []Header{host}, "", "POST /v1/secure HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nContent-Length: 0\r\n\r\n"},
		{"GET", []Header{{"A", "1"}, host}, "hi", "GET /v1/secure HTTP/1.1\r\nA: 1\r\nHost: localhost\r\nConnection: close\r\n\r\nhi"},
		{"post", []Header{{"host", "lower"}, host}, "é",
			"POST /v1/secure HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\nTransfer-Encoding: chunked\r\n\r\n2\r\né\r\n0\r\n\r\n"},
		{"PUT", []Header{{"Content-Length", "2"}, host}, "ab", "PUT /v1/secure HTTP/1.1\r\nContent-Length: 2\r\nHost: localhost\r\nConnection: close\r\n\r\nab"},
	} {
		got, err := nodeClientRequest(c.method, "/v1/secure", c.headers, c.body)
		if err != nil || string(got.bytes) != c.want {
			t.Errorf("nodeClientRequest(%q, %v) =\n%q, %v\nwant\n%q", c.method, c.headers, got.bytes, err, c.want)
		}
	}
	if _, err := nodeClientRequest("GET", "/x", []Header{{"X", "a\r\nInjected: 1"}}, ""); err == nil {
		t.Fatal("CRLF in a header value must be refused")
	}
	if _, err := nodeClientRequest("GET", "/x y", nil, ""); err == nil {
		t.Fatal("a space in the path must be refused")
	}
}

func TestNodeHeaders(t *testing.T) {
	head := "HTTP/1.1 200 OK\r\nContent-Type: a\r\ncontent-type: b\r\nX-A: 1\r\nx-a: 2\r\nCookie: c=1\r\ncookie: d=2\r\nEmpty:\r\nTransfer-Encoding: chunked\r\n\r\n"
	got := nodeHeaders([]byte(head))
	want := [][2]string{{"content-type", "a"}, {"x-a", "1, 2"}, {"cookie", "c=1; d=2"}, {"transfer-encoding", "chunked"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

type testCert struct {
	cert *x509.Certificate
	pem  string
	key  *ecdsa.PrivateKey
}

func makeCert(t *testing.T, cn string, dns []string, ips []net.IP, notAfter time.Time) testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              notAfter,
		DNSNames:              dns,
		IPAddresses:           ips,
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	return testCert{cert: cert, pem: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), key: key}
}

func TestVerifyPeerLikeNode(t *testing.T) {
	now := time.Now()
	c := makeCert(t, "localhost", []string{"localhost", "*.example.com"}, []net.IP{net.ParseIP("127.0.0.1")}, now.Add(time.Hour))
	pool := x509.NewCertPool()
	pool.AddCert(c.cert)
	certs := []*x509.Certificate{c.cert}

	for _, host := range []string{"localhost", "LOCALHOST.", "a.example.com", "127.0.0.1"} {
		if err := verifyPeerLikeNode(certs, host, pool, now); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
	for host, want := range map[string]string{
		"api.pangeavpn.org": "Hostname/IP does not match certificate's altnames: Host: api.pangeavpn.org. is not in the cert's altnames: DNS:localhost, DNS:*.example.com, IP Address:127.0.0.1",
		"a.b.example.com":   "Hostname/IP does not match certificate's altnames: Host: a.b.example.com. is not in the cert's altnames: DNS:localhost, DNS:*.example.com, IP Address:127.0.0.1",
		"10.0.0.1":          "Hostname/IP does not match certificate's altnames: IP: 10.0.0.1 is not in the cert's list: 127.0.0.1",
	} {
		if err := verifyPeerLikeNode(certs, host, pool, now); err == nil || err.Error() != want {
			t.Errorf("%s: %v\nwant %s", host, err, want)
		}
	}
	if err := verifyPeerLikeNode(certs, "localhost", x509.NewCertPool(), now); err == nil || err.Error() != "self-signed certificate" {
		t.Errorf("untrusted: %v", err)
	}
	if err := verifyPeerLikeNode(certs, "localhost", pool, now.Add(2*time.Hour)); err == nil || err.Error() != "certificate has expired" {
		t.Errorf("expired: %v", err)
	}

	// No DNS name at all: Node still falls back to the subject CN.
	cnOnly := makeCert(t, "hub.example", nil, nil, now.Add(time.Hour))
	if err := checkServerIdentity("hub.example", cnOnly.cert); err != nil {
		t.Errorf("CN fallback: %v", err)
	}
	if err := checkServerIdentity("other.example", cnOnly.cert); err == nil || !strings.HasSuffix(err.Error(), "Host: other.example. is not cert's CN: hub.example") {
		t.Errorf("CN mismatch: %v", err)
	}
	nothing := makeCert(t, "", nil, nil, now.Add(time.Hour))
	if err := checkServerIdentity("x.example", nothing.cert); err == nil || !strings.HasSuffix(err.Error(), "Cert does not contain a DNS name") {
		t.Errorf("no names: %v", err)
	}
}

func TestCheckHostPattern(t *testing.T) {
	for _, c := range []struct {
		host, pattern string
		want          bool
	}{
		{"a.example.com", "*.example.com", true},
		{"example.com", "*.com", false},
		{"ab.example.com", "a*b.example.com", true},
		{"a.example.com", "*.*.com", false},
		{"xn--a.example.com", "xn--*.example.com", false},
		{"a.example.com", "a..com", false},
		{"é.example.com", "é.example.com", false},
		{"a.example.com", "", false},
	} {
		if got := checkHostPattern(splitHost(c.host), c.pattern, true); got != c.want {
			t.Errorf("check(%q, %q) = %v", c.host, c.pattern, got)
		}
	}
}

// startProxy is a CONNECT proxy that dials dialAddr whatever the target says.
func startProxy(t *testing.T, dialAddr string, heads chan<- string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer client.Close()
				br := bufio.NewReader(client)
				var head strings.Builder
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					head.WriteString(line)
					if line == "\r\n" {
						break
					}
				}
				if heads != nil {
					heads <- head.String()
				}
				upstream, err := net.Dial("tcp", dialAddr)
				if err != nil {
					return
				}
				defer upstream.Close()
				_, _ = io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n")
				go func() { _, _ = io.Copy(upstream, br) }()
				_, _ = io.Copy(client, upstream)
			}()
		}
	}()
	return ln.Addr().String()
}

func proxyPort(t *testing.T, addr string) int {
	_, port, _ := net.SplitHostPort(addr)
	n, _ := strconv.Atoi(port)
	return n
}

func TestFetchViaConnectProxy(t *testing.T) {
	c := makeCert(t, "localhost", []string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")}, time.Now().Add(time.Hour))
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Add("X-Dup", "1")
		w.Header().Add("X-Dup", "2")
		w.WriteHeader(201)
		_, _ = w.Write([]byte(r.Host + "|" + r.URL.Path + "|" + string(body) + "|\xff"))
	}))
	origin.TLS = newTLSConfig(c)
	origin.StartTLS()
	defer origin.Close()

	heads := make(chan string, 4)
	proxy := startProxy(t, origin.Listener.Addr().String(), heads)
	timeout := 5000.0
	resp, err := FetchViaConnectProxy(context.Background(), proxyPort(t, proxy), "203.0.113.9", "localhost", "/v1/secure", ConnectProxyOptions{
		Method: "POST", Headers: []Header{{"Content-Type", "application/json"}}, Body: `{"eph":"x"}`,
		TimeoutMs: &timeout, CA: c.pem, ProxyUsername: "user", ProxyPassword: "pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != 201 || resp.Body != "localhost|/v1/secure|{\"eph\":\"x\"}|�" {
		t.Fatalf("response %+v", resp)
	}
	foundDup := false
	for _, h := range resp.Headers {
		if h == [2]string{"x-dup", "1, 2"} {
			foundDup = true
		}
	}
	if !foundDup {
		t.Fatalf("headers %v", resp.Headers)
	}
	head := <-heads
	if !strings.HasPrefix(head, "CONNECT 203.0.113.9:443 HTTP/1.1\r\nHost: 203.0.113.9:443\r\nProxy-Authorization: Basic dXNlcjpwYXNz\r\n") {
		t.Fatalf("CONNECT head %q", head)
	}

	// Without the CA the self-signed origin is untrusted; with it, a wrong name still fails.
	if _, err := FetchViaConnectProxy(context.Background(), proxyPort(t, proxy), "203.0.113.9", "localhost", "/", ConnectProxyOptions{TimeoutMs: &timeout}); err == nil {
		t.Fatal("untrusted certificate accepted")
	}
	if _, err := FetchViaConnectProxy(context.Background(), proxyPort(t, proxy), "203.0.113.9", "api.pangeavpn.org", "/", ConnectProxyOptions{TimeoutMs: &timeout, CA: c.pem}); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("wrong host: %v", err)
	}
}

// A request counts as sent once there is a connection to the hub to write it to, and not before.
func TestFetchViaConnectProxyTellsHowFarItGot(t *testing.T) {
	c := makeCert(t, "localhost", []string{"localhost"}, nil, time.Now().Add(time.Hour))
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	origin.TLS = newTLSConfig(c)
	origin.StartTLS()
	defer origin.Close()
	open := proxyPort(t, startProxy(t, origin.Listener.Addr().String(), nil))
	shut := proxyPort(t, startProxy(t, "127.0.0.1:1", nil))
	for name, r := range map[string]struct {
		port     int
		hostname string
		got      int
	}{
		"hung up on":       {open, "localhost", 1},
		"not the hub":      {open, "api.pangeavpn.org", 0},
		"no way to it":     {shut, "localhost", 0},
		"no proxy running": {1, "localhost", 0},
	} {
		looked, got := 0, 0
		ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
			GetConn: func(string) { looked++ },
			GotConn: func(httptrace.GotConnInfo) { got++ },
		})
		if _, err := FetchViaConnectProxy(ctx, r.port, "203.0.113.9", r.hostname, "/", ConnectProxyOptions{CA: c.pem}); err == nil {
			t.Errorf("%s: no error", name)
		}
		if looked != 1 || got != r.got {
			t.Errorf("%s: looked for a connection %d times and got %d, want 1 and %d", name, looked, got, r.got)
		}
	}
}

func TestFetchViaConnectProxyRefusals(t *testing.T) {
	short := 300.0
	if _, err := FetchViaConnectProxy(context.Background(), 1, "203.0.113.9", "local host", "/", ConnectProxyOptions{}); err == nil || err.Error() != "Invalid host" {
		t.Fatalf("unsafe host: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := FetchViaConnectProxy(ctx, 1, "203.0.113.9", "localhost", "/", ConnectProxyOptions{}); !errors.Is(err, errRequestAborted) {
		t.Fatalf("pre-aborted: %v", err)
	}

	// Accepts and says nothing: the timer must end it.
	silent, _ := net.Listen("tcp", "127.0.0.1:0")
	defer silent.Close()
	go func() {
		for {
			conn, err := silent.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
		}
	}()
	started := time.Now()
	if _, err := FetchViaConnectProxy(context.Background(), proxyPort(t, silent.Addr().String()), "203.0.113.9", "localhost", "/", ConnectProxyOptions{TimeoutMs: &short}); err == nil || err.Error() != "Request timeout" || time.Since(started) > 3*time.Second {
		t.Fatalf("timeout: %v after %v", err, time.Since(started))
	}
	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := FetchViaConnectProxy(ctx, proxyPort(t, silent.Addr().String()), "203.0.113.9", "localhost", "/", ConnectProxyOptions{}); err == nil || err.Error() != "Request aborted" {
		t.Fatalf("abort: %v", err)
	}

	// A refusal and a captive portal.
	for reply, want := range map[string]string{
		"HTTP/1.1 403 Denied\r\n\r\n":         "Proxy refused CONNECT to 203.0.113.9:443 (status 403)",
		"<html>captive portal</html>\r\n\r\n": "Malformed CONNECT response: <html>captive portal</html>",
		"HTTP/1.1 200 OK\r\n":                 "Proxy closed the connection during CONNECT",
	} {
		ln, _ := net.Listen("tcp", "127.0.0.1:0")
		go func(reply string) {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			// Read the CONNECT first: closing over unread bytes sends a reset, not a FIN.
			br := bufio.NewReader(conn)
			for {
				line, err := br.ReadString('\n')
				if err != nil || line == "\r\n" {
					break
				}
			}
			_, _ = io.WriteString(conn, reply)
			_ = conn.(*net.TCPConn).CloseWrite()
			_, _ = io.Copy(io.Discard, br)
		}(reply)
		_, err := FetchViaConnectProxy(context.Background(), proxyPort(t, ln.Addr().String()), "203.0.113.9", "localhost", "/", ConnectProxyOptions{TimeoutMs: &short})
		ln.Close()
		if err == nil || err.Error() != want {
			t.Errorf("reply %q: %v, want %q", reply, err, want)
		}
	}

	if timerDelay := nodeTimerDelay(0); timerDelay != time.Millisecond {
		t.Errorf("setTimeout(0) waits 1ms, got %v", timerDelay)
	}
	if timerDelay := nodeTimerDelay(1 << 32); timerDelay != time.Millisecond {
		t.Errorf("setTimeout past TIMEOUT_MAX waits 1ms, got %v", timerDelay)
	}
}
