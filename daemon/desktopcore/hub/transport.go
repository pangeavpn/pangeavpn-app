package hub

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of apps/desktop/src/main/hubTransport.ts.

// ParseConnectStatus is the status code from a CONNECT response head; it
// fails if it is not HTTP.
func ParseConnectStatus(head string) (int, error) {
	// head.split(/\r?\n/, 1)[0]
	statusLine := head
	if i := strings.IndexByte(head, '\n'); i >= 0 {
		statusLine = strings.TrimSuffix(head[:i], "\r")
	}
	// /^HTTP\/1\.[01]\s+(\d{3})/
	malformed := fmt.Errorf("Malformed CONNECT response: %s", clientkit.JSSliceUTF16(statusLine, 80))
	rest, ok := strings.CutPrefix(statusLine, "HTTP/1.")
	if !ok || rest == "" || (rest[0] != '0' && rest[0] != '1') {
		return 0, malformed
	}
	rest = rest[1:]
	trimmed := strings.TrimLeftFunc(rest, clientkit.IsJSWhitespace)
	if len(trimmed) == len(rest) || len(trimmed) < 3 {
		return 0, malformed
	}
	status := 0
	for _, c := range []byte(trimmed[:3]) {
		if c < '0' || c > '9' {
			return 0, malformed
		}
		status = status*10 + int(c-'0')
	}
	return status, nil
}

// The DoH direct-IP path carries a sealed /v2/secure envelope, so TLS is
// carrier only: empty SNI hides the hub, and validation buys nothing. Trust
// is anchored in the hub's pinned keys (secureChannel), not in the
// certificate. These mirror DOH_TLS_OPTIONS.
const (
	DoHTLSServerName         = ""
	DoHTLSRejectUnauthorized = false
)

// DoHTLSConfig is DOH_TLS_OPTIONS as a Go TLS config: no SNI, no
// certificate validation, on purpose.
func DoHTLSConfig() *tls.Config {
	return &tls.Config{ServerName: DoHTLSServerName, InsecureSkipVerify: !DoHTLSRejectUnauthorized} //nolint:gosec // see above
}

const (
	maxConnectHead  = 8192
	maxResponseBody = 25 * 1024 * 1024
	defaultFetchMs  = 15000
	// Node's TIMEOUT_MAX: setTimeout runs anything longer (or shorter than
	// 1ms, or NaN) after 1ms.
	nodeTimeoutMax = 2147483647
)

var (
	errRequestAborted = errors.New("Request aborted")
	errRequestTimeout = errors.New("Request timeout")
)

// host:port or bare host, no CRLF/whitespace/control characters — an injected
// value in either the CONNECT target or Host header opens a tunnel to any destination.
func isSafeHost(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == ':' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// performConnect sends CONNECT and returns the bytes that arrived after the
// head, which belong to the TLS handshake that follows.
func performConnect(conn net.Conn, target, proxyAuthHeader string) ([]byte, error) {
	if !isSafeHost(target) {
		return nil, errors.New("Invalid CONNECT target")
	}
	authLine := ""
	if proxyAuthHeader != "" {
		authLine = "Proxy-Authorization: " + proxyAuthHeader + "\r\n"
	}
	if _, err := io.WriteString(conn, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n"+authLine+"\r\n"); err != nil {
		return nil, nodeNetError(err, "write", "")
	}

	var buf []byte
	chunk := make([]byte, 64*1024)
	for {
		n, err := conn.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			idx := bytes.Index(buf, []byte("\r\n\r\n"))
			if idx == -1 {
				if len(buf) > maxConnectHead {
					return nil, errors.New("CONNECT response head too large")
				}
			} else {
				head := latin1(buf[:idx])
				rest := buf[idx+4:]
				status, err := ParseConnectStatus(head)
				if err != nil {
					return nil, err
				}
				if status < 200 || status > 299 {
					return nil, fmt.Errorf("Proxy refused CONNECT to %s (status %d)", target, status)
				}
				return rest, nil
			}
		}
		if errors.Is(err, io.EOF) {
			return nil, errors.New("Proxy closed the connection during CONNECT")
		}
		if err != nil {
			return nil, nodeNetError(err, "read", "")
		}
	}
}

func latin1(p []byte) string {
	runes := make([]rune, len(p))
	for i, c := range p {
		runes[i] = rune(c)
	}
	return string(runes)
}

func buildProxyAuthHeader(username, password string) string {
	if username == "" || password == "" {
		return ""
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+password))
}

// ConnectProxyOptions mirror the TS options; Signal is the ctx.
type ConnectProxyOptions struct {
	// Method defaults to GET.
	Method  string
	Headers []Header
	Body    string
	// TimeoutMs nil means 15000; Node's setTimeout clamping applies.
	TimeoutMs *float64
	// CA is an extra trust anchor. Tests supply their self-signed cert;
	// production passes nothing and validates against the system store.
	// As with Node's `ca`, a CA given here replaces the default store.
	CA string
	// Basic-auth credentials for the daemon's mixed-inbound CONNECT proxy.
	ProxyUsername string
	ProxyPassword string
}

// Response is what the TS built its fetch Response from: the status, the
// headers as Node exposed them (lower-case names, duplicates folded), and the
// body decoded as UTF-8.
type Response struct {
	Status  int
	Headers [][2]string
	Body    string
	// TLS is the connection the reply came over, nil where a transport can't say.
	TLS *tls.ConnectionState
}

func nodeTimerDelay(ms float64) time.Duration {
	if !(ms >= 1 && ms <= nodeTimeoutMax) {
		ms = 1
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// FetchViaConnectProxy is HTTPS to ip (hostname or IP) through a local
// CONNECT proxy. Unlike the DoH path this validates the cert normally: the
// tunnel already hides the host. Cancelling ctx is the TS AbortSignal.
func FetchViaConnectProxy(ctx context.Context, proxyPort int, ip, hostname, requestPath string, opts ConnectProxyOptions) (*Response, error) {
	deadline := float64(defaultFetchMs)
	if opts.TimeoutMs != nil {
		deadline = *opts.TimeoutMs
	}
	target := ip + ":443"
	proxyAuthHeader := buildProxyAuthHeader(opts.ProxyUsername, opts.ProxyPassword)

	if !isSafeHost(hostname) || !isSafeHost(target) {
		return nil, errors.New("Invalid host")
	}
	if ctx.Err() != nil {
		return nil, errRequestAborted
	}

	// The first of the caller's abort, the timer and a failure settles it.
	run, settle := context.WithCancelCause(ctx)
	defer settle(nil)
	timer := time.AfterFunc(nodeTimerDelay(deadline), func() { settle(errRequestTimeout) })
	defer timer.Stop()

	resp, err := fetchViaConnectProxy(run, proxyPort, target, ip, hostname, requestPath, proxyAuthHeader, opts)
	if err != nil {
		if run.Err() != nil {
			if errors.Is(context.Cause(run), errRequestTimeout) {
				return nil, errRequestTimeout
			}
			return nil, errRequestAborted
		}
		return nil, err
	}
	return resp, nil
}

func fetchViaConnectProxy(ctx context.Context, proxyPort int, target, ip, hostname, requestPath, proxyAuthHeader string, opts ConnectProxyOptions) (*Response, error) {
	if proxyPort < 0 || proxyPort > 65535 {
		return nil, fmt.Errorf("Port should be >= 0 and < 65536. Received type number (%d).", proxyPort)
	}
	proxyAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(proxyPort))
	trace := httptrace.ContextClientTrace(ctx)
	if trace != nil && trace.GetConn != nil {
		trace.GetConn(target)
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, nodeNetError(err, "connect", proxyAddr)
	}
	defer conn.Close()
	// Abort and timeout destroy the sockets, as fail() did.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	rest, err := performConnect(conn, target, proxyAuthHeader)
	if err != nil {
		return nil, err
	}
	var tunnel net.Conn = conn
	if len(rest) > 0 {
		// The bytes after the CONNECT head are unshifted back so the TLS
		// handshake that follows keeps its first record.
		tunnel = &prefixedConn{Conn: conn, prefix: rest}
	}

	var roots *x509.CertPool
	if opts.CA != "" {
		roots = x509.NewCertPool()
		roots.AppendCertsFromPEM([]byte(opts.CA))
	}
	tlsConn := tls.Client(tunnel, &tls.Config{
		ServerName: hostname,
		// Verified below, as Node verifies: the chain first, then its own
		// checkServerIdentity, with Node's error messages.
		InsecureSkipVerify: true, //nolint:gosec // VerifyConnection does the verification
		VerifyConnection: func(cs tls.ConnectionState) error {
			return verifyPeerLikeNode(cs.PeerCertificates, hostname, roots, time.Now())
		},
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return nil, nodeTLSError(err)
	}

	request, err := nodeClientRequest(opts.Method, requestPath, append(append([]Header{}, opts.Headers...), Header{Name: "Host", Value: hostname}), opts.Body)
	if err != nil {
		return nil, err
	}
	if trace != nil && trace.GotConn != nil {
		trace.GotConn(httptrace.GotConnInfo{Conn: tlsConn})
	}
	if _, err := tlsConn.Write(request.bytes); err != nil {
		return nil, nodeNetError(err, "write", "")
	}
	res, err := readNodeResponse(bufio.NewReaderSize(tlsConn, 64*1024), request.method)
	if err != nil {
		return nil, err
	}
	state := tlsConn.ConnectionState()
	res.TLS = &state
	return res, nil
}

type prefixedConn struct {
	net.Conn
	prefix []byte
}

func (c *prefixedConn) Read(p []byte) (int, error) {
	if len(c.prefix) > 0 {
		n := copy(p, c.prefix)
		c.prefix = c.prefix[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

type clientRequest struct {
	method string
	bytes  []byte
}

// Methods for which Node frames a written body as chunked by default.
var nodeNoChunkedByDefault = map[string]bool{"GET": true, "HEAD": true, "DELETE": true, "OPTIONS": true, "TRACE": true, "CONNECT": true}

// nodeClientRequest writes the request https.request wrote with no agent:
// headers in the order given ({ ...headers, Host } replaces an existing
// "Host" in place), then "Connection: close", then the body framing Node
// picks for req.write(body); req.end(): chunked for a body on POST and the
// like, Content-Length: 0 for none, and a GET body sent unframed.
func nodeClientRequest(method, path string, headers []Header, body string) (clientRequest, error) {
	if method == "" {
		method = "GET"
	}
	if !isHTTPToken(method) {
		return clientRequest{}, fmt.Errorf("Method must be a valid HTTP token [%q]", method)
	}
	method = strings.ToUpper(method)
	for _, r := range path {
		if r < 0x21 || r > 0xFF {
			return clientRequest{}, errors.New("Request path contains unescaped characters")
		}
	}

	type field struct{ name, value string }
	var fields []field
	index := map[string]int{}
	for _, h := range headers {
		if !isHTTPToken(h.Name) {
			return clientRequest{}, fmt.Errorf("Header name must be a valid HTTP token [%q]", h.Name)
		}
		for _, r := range h.Value {
			if !(r == '\t' || r >= 0x20 && r <= 0x7E || r >= 0x80 && r <= 0xFF) {
				return clientRequest{}, fmt.Errorf("Invalid character in header content [%q]", h.Name)
			}
		}
		key := strings.ToLower(h.Name)
		if i, ok := index[key]; ok {
			fields[i] = field{h.Name, h.Value}
			continue
		}
		index[key] = len(fields)
		fields = append(fields, field{h.Name, h.Value})
	}

	var b bytes.Buffer
	b.WriteString(method + " " + path + " HTTP/1.1\r\n")
	for _, f := range fields {
		b.WriteString(f.name + ": ")
		b.WriteString(toLatin1(f.value))
		b.WriteString("\r\n")
	}
	_, hasConnection := index["connection"]
	_, hasLength := index["content-length"]
	_, hasTE := index["transfer-encoding"]
	if !hasConnection {
		b.WriteString("Connection: close\r\n")
	}
	chunked := false
	if !hasLength && !hasTE {
		switch {
		case nodeNoChunkedByDefault[method]:
		case body == "":
			b.WriteString("Content-Length: 0\r\n")
		default:
			b.WriteString("Transfer-Encoding: chunked\r\n")
			chunked = true
		}
	} else if hasTE {
		chunked = strings.Contains(strings.ToLower(fields[index["transfer-encoding"]].value), "chunked")
	}
	b.WriteString("\r\n")
	if body != "" {
		if chunked {
			b.WriteString(strconv.FormatInt(int64(len(body)), 16) + "\r\n" + body + "\r\n")
		} else {
			b.WriteString(body)
		}
	}
	if chunked {
		b.WriteString("0\r\n\r\n")
	}
	return clientRequest{method: method, bytes: b.Bytes()}, nil
}

func isHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return true
}

// toLatin1 writes header text as Node does, one byte per character.
func toLatin1(s string) string {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		out = append(out, byte(r))
	}
	return string(out)
}

// Duplicates of these keep the first value in Node's IncomingMessage.headers.
var nodeSingleValueHeaders = map[string]bool{
	"age": true, "authorization": true, "content-length": true, "content-type": true, "etag": true,
	"expires": true, "from": true, "host": true, "if-modified-since": true, "if-unmodified-since": true,
	"last-modified": true, "location": true, "max-forwards": true, "proxy-authorization": true,
	"referer": true, "retry-after": true, "server": true, "user-agent": true,
}

// readNodeResponse reads one response the way the TS saw it: headers as
// res.headers held them, joined with ", " as the TS joined them, empty
// values skipped (`if (value)`), and the body capped at 25 MiB and decoded
// as UTF-8 like Buffer#toString.
func readNodeResponse(br *bufio.Reader, method string) (*Response, error) {
	for {
		head, err := readHead(br)
		if err != nil {
			return nil, err
		}
		resp, err := http.ReadResponse(bufio.NewReader(io.MultiReader(bytes.NewReader(head), br)), &http.Request{Method: method})
		if err != nil {
			return nil, err
		}
		// Node reports 1xx (other than 101) as 'information' and waits for the real response.
		if resp.StatusCode >= 100 && resp.StatusCode < 200 && resp.StatusCode != 101 {
			continue
		}
		headers := nodeHeaders(head)
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBody+1))
		if err != nil {
			return nil, nodeNetError(err, "read", "")
		}
		if len(body) > maxResponseBody {
			return nil, errors.New("Response body too large")
		}
		return &Response{Status: resp.StatusCode, Headers: headers, Body: clientkit.JSDecodeUTF8(body)}, nil
	}
}

// readHead returns the raw response head through its blank line.
func readHead(br *bufio.Reader) ([]byte, error) {
	var head []byte
	for {
		line, err := br.ReadSlice('\n')
		head = append(head, line...)
		if err == bufio.ErrBufferFull {
			if len(head) > 1<<20 {
				return nil, errors.New("Parse Error: Header overflow")
			}
			continue
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, errors.New("socket hang up")
			}
			return nil, nodeNetError(err, "read", "")
		}
		if len(line) <= 2 && strings.TrimRight(string(line), "\r\n") == "" && len(head) > len(line) {
			return head, nil
		}
	}
}

func nodeHeaders(head []byte) [][2]string {
	lines := strings.Split(latin1(head), "\n")
	var order []string
	values := map[string][]string{}
	for _, line := range lines[1:] {
		line = strings.TrimSuffix(line, "\r")
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(name))
		value = strings.Trim(value, " \t")
		if _, seen := values[key]; !seen {
			order = append(order, key)
		} else if nodeSingleValueHeaders[key] {
			continue
		}
		values[key] = append(values[key], value)
	}
	var out [][2]string
	for _, key := range order {
		sep := ", "
		if key == "cookie" {
			sep = "; "
		}
		value := strings.Join(values[key], sep)
		if value != "" {
			out = append(out, [2]string{key, value})
		}
	}
	return out
}

// nodeNetError words a socket error as Node did, where Node's wording is
// well known; anything else keeps Go's.
func nodeNetError(err error, syscallName, addr string) error {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return err
	}
	code := ""
	switch {
	case errno == syscall.ECONNREFUSED || errno == 10061:
		code = "ECONNREFUSED"
	case errno == syscall.ECONNRESET || errno == 10054:
		code = "ECONNRESET"
	case errno == syscall.ECONNABORTED || errno == 10053:
		code = "ECONNABORTED"
	case errno == syscall.ETIMEDOUT || errno == 10060:
		code = "ETIMEDOUT"
	case errno == syscall.EHOSTUNREACH || errno == 10065:
		code = "EHOSTUNREACH"
	case errno == syscall.ENETUNREACH || errno == 10051:
		code = "ENETUNREACH"
	default:
		return err
	}
	if addr != "" {
		return fmt.Errorf("%s %s %s", syscallName, code, addr)
	}
	return fmt.Errorf("%s %s", syscallName, code)
}

// nodeTLSError passes through the verification errors (already in Node's
// words) and words a connection lost mid-handshake as Node does.
func nodeTLSError(err error) error {
	var verify *nodeVerifyError
	if errors.As(err, &verify) {
		return verify
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("Client network socket disconnected before secure TLS connection was established")
	}
	return nodeNetError(err, "read", "")
}
