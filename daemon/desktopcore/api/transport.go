package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Transport is the network as pangeaApiClient.ts reached it: the four calls
// it made, at the level it made them. Everything above them (timers,
// aborts, the size limit, the fallbacks) is ported line by line in this
// package; a native shell may swap in its platform's HTTP stack for
// NetFetch, which Electron served from Chromium's. One that doesn't report to
// its context's httptrace.ClientTrace, as net/http does, counts as having sent
// every request it was given.
type Transport interface {
	// Fetch is Node's global fetch, which the DoH lookups used: a GET of url
	// with headers. Validates certificates.
	Fetch(ctx context.Context, url string, headers []dhub.Header) (*dhub.Response, error)
	// HTTPSRequest is the https.request under fetchDohResolved: TLS to
	// ip:443 with no SNI and no certificate check, headers as given (Host
	// included). No SNI, no cert check and the bare IP as Host are
	// deliberate: the envelope is sealed, so TLS is only a carrier, and a
	// filter that decrypts it reads no hostname. Do not "harden" this.
	HTTPSRequest(ctx context.Context, ip, path, method string, headers []dhub.Header, body string) (*dhub.Response, error)
	// NetFetch is Electron's net.fetch: HTTPS by name, validated against the
	// system trust store, through the system proxy. A certificate failure
	// must say "CERT", "certificate" or "SSL" in its message (Chromium's
	// net::ERR_CERT_* codes did), which is what makes the normal path fall
	// back to the direct IP.
	NetFetch(ctx context.Context, url, method string, headers []dhub.Header, body string) (*dhub.Response, error)
	// FetchViaConnectProxy is hubTransport.ts's fetchViaConnectProxy.
	FetchViaConnectProxy(ctx context.Context, proxyPort int, ip, hostname, path string, opts dhub.ConnectProxyOptions) (*dhub.Response, error)
}

// DefaultTransport is the real network.
type DefaultTransport struct{}

var _ Transport = DefaultTransport{}

// maxResponseBytes bounds how much an unauthenticated-until-decrypted peer
// can stream into the app before this client gives up on it.
const maxResponseBytes = 8 * 1024 * 1024

var errResponseTooLarge = errors.New("Response too large")

func readResponse(res *http.Response, limit int64) (*dhub.Response, error) {
	defer res.Body.Close()
	var buf bytes.Buffer
	n, err := io.Copy(&buf, io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if limit > 0 && n > limit {
		return nil, errResponseTooLarge
	}
	headers := make([][2]string, 0, len(res.Header))
	for k, v := range res.Header {
		headers = append(headers, [2]string{strings.ToLower(k), strings.Join(v, ", ")})
	}
	return &dhub.Response{Status: res.StatusCode, Headers: headers, Body: clientkit.JSDecodeUTF8(buf.Bytes()), TLS: res.TLS}, nil
}

func newRequest(ctx context.Context, method, url string, headers []dhub.Header, body string) (*http.Request, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	for _, h := range headers {
		if strings.EqualFold(h.Name, "Host") {
			req.Host = h.Value
			continue
		}
		req.Header.Set(h.Name, h.Value)
	}
	return req, nil
}

var fetchClient = &http.Client{}

// Fetch implements Transport.
func (DefaultTransport) Fetch(ctx context.Context, url string, headers []dhub.Header) (*dhub.Response, error) {
	req, err := newRequest(ctx, http.MethodGet, url, headers, "")
	if err != nil {
		return nil, err
	}
	res, err := fetchClient.Do(req)
	if err != nil {
		return nil, err
	}
	return readResponse(res, 0x7fffffff)
}

// dohClient dials the address in the URL and speaks TLS with no SNI and no
// verification (DOH_TLS_OPTIONS).
var dohClient = &http.Client{
	Transport: &http.Transport{
		Proxy: nil,
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			raw, err := d.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			conn := tls.Client(raw, dhub.DoHTLSConfig())
			if err := conn.HandshakeContext(ctx); err != nil {
				raw.Close()
				return nil, err
			}
			return conn, nil
		},
		ForceAttemptHTTP2: false,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// HTTPSRequest implements Transport.
func (DefaultTransport) HTTPSRequest(ctx context.Context, ip, path, method string, headers []dhub.Header, body string) (*dhub.Response, error) {
	host := ip
	if strings.Contains(ip, ":") {
		host = "[" + ip + "]"
	}
	req, err := newRequest(ctx, method, "https://"+host+":443"+path, headers, body)
	if err != nil {
		return nil, err
	}
	res, err := dohClient.Do(req)
	if err != nil {
		return nil, err
	}
	return readResponse(res, maxResponseBytes)
}

var netFetchClient = &http.Client{
	Transport: &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		ForceAttemptHTTP2: true,
	},
}

// NetFetch implements Transport.
func (DefaultTransport) NetFetch(ctx context.Context, url, method string, headers []dhub.Header, body string) (*dhub.Response, error) {
	req, err := newRequest(ctx, method, url, headers, body)
	if err != nil {
		return nil, err
	}
	res, err := netFetchClient.Do(req)
	if err != nil {
		return nil, chromiumNetError(err)
	}
	return readResponse(res, 0x7fffffff)
}

// chromiumNetError words a certificate failure as Chromium's net stack did,
// so resolveRawResponse's "CERT"/"certificate"/"SSL" test sees it.
func chromiumNetError(err error) error {
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	switch {
	case errors.As(err, &unknown):
		return errors.New("net::ERR_CERT_AUTHORITY_INVALID")
	case errors.As(err, &hostname):
		return errors.New("net::ERR_CERT_COMMON_NAME_INVALID")
	case errors.As(err, &invalid):
		if invalid.Reason == x509.Expired {
			return errors.New("net::ERR_CERT_DATE_INVALID")
		}
		return errors.New("net::ERR_CERT_INVALID")
	case errors.As(err, &verify):
		return errors.New("net::ERR_CERT_INVALID")
	}
	var rec tls.RecordHeaderError
	if errors.As(err, &rec) {
		return errors.New("net::ERR_SSL_PROTOCOL_ERROR")
	}
	return err
}

// FetchViaConnectProxy implements Transport.
func (DefaultTransport) FetchViaConnectProxy(ctx context.Context, proxyPort int, ip, hostname, path string, opts dhub.ConnectProxyOptions) (*dhub.Response, error) {
	return dhub.FetchViaConnectProxy(ctx, proxyPort, ip, hostname, path, opts)
}

// errAborted is what an AbortController's abort rejected a fetch with.
var errAborted = errors.New("This operation was aborted")

// fetchOptions are the options fetchDohResolved, fetchFronted and the
// domain fetch took.
type fetchOptions struct {
	method  string
	headers []dhub.Header
	body    string
	// timeoutMs 0 means 15000.
	timeoutMs float64
	// ctx is the caller's AbortSignal; nil means none.
	ctx context.Context
}

func (o fetchOptions) deadline() time.Duration {
	if o.timeoutMs == 0 {
		return 15000 * time.Millisecond
	}
	return nodeTimer(o.timeoutMs)
}

func (o fetchOptions) methodOr() string {
	if o.method == "" {
		return "GET"
	}
	return o.method
}

// nodeTimer is setTimeout's clamp: under 1 ms or over 2^31-1 ms runs after 1 ms.
func nodeTimer(ms float64) time.Duration {
	if !(ms >= 1 && ms <= 2147483647) {
		ms = 1
	}
	return time.Duration(ms * float64(time.Millisecond))
}

// settle runs work, settling first on the caller's abort or the timer, as a
// Promise that rejects with the first of them does. work's ctx is cancelled
// when it loses.
func settle(parent context.Context, timeout time.Duration, timeoutErr, abortErr error, work func(ctx context.Context) (*dhub.Response, error)) (*dhub.Response, error) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(handOver(context.WithoutCancel(parent)))
	defer cancel()
	type result struct {
		res *dhub.Response
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := work(ctx)
		done <- result{res, err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.res, r.err
	case <-timer.C:
		return nil, timeoutErr
	case <-parent.Done():
		return nil, abortErr
	}
}

// fetchDohResolved posts to the hub's bare IP with no SNI and no cert check.
func (c *Client) fetchDohResolved(ip, requestPath string, options fetchOptions) (*dhub.Response, error) {
	if options.ctx != nil && options.ctx.Err() != nil {
		return nil, errors.New("Request aborted")
	}
	host := ip
	if strings.Contains(ip, ":") {
		host = "[" + ip + "]"
	}
	headers := append(withoutHeader(options.headers, "Host"), dhub.Header{Name: "Host", Value: host})
	return settle(options.ctx, options.deadline(), errors.New("Request timeout"), errors.New("Request aborted"),
		func(ctx context.Context) (*dhub.Response, error) {
			return c.transport.HTTPSRequest(ctx, ip, requestPath, options.methodOr(), headers, options.body)
		})
}

func withoutHeader(headers []dhub.Header, name string) []dhub.Header {
	out := make([]dhub.Header, 0, len(headers)+1)
	for _, h := range headers {
		if h.Name != name {
			out = append(out, h)
		}
	}
	return out
}

// fetchFronted posts the envelope to an edge relay, which forwards it to the
// hub. Unlike fetchDohResolved this validates the cert normally: the relay's
// name is real.
func (c *Client) fetchFronted(host, requestPath string, options fetchOptions) (*dhub.Response, error) {
	if options.ctx != nil && options.ctx.Err() != nil {
		return nil, errors.New("Request aborted")
	}
	return c.netFetchWithTimer("https://"+host+requestPath, options)
}

// netFetchWithTimer is net.fetch under an AbortController that its own timer
// and the caller's signal both abort.
func (c *Client) netFetchWithTimer(url string, options fetchOptions) (*dhub.Response, error) {
	return settle(options.ctx, options.deadline(), errAborted, errAborted,
		func(ctx context.Context) (*dhub.Response, error) {
			return c.transport.NetFetch(ctx, url, options.methodOr(), options.headers, options.body)
		})
}

// DoH providers — all accessed by IP to avoid SNI-based blocking.
var dohProviders = []struct{ url, accept string }{
	{"https://1.1.1.1/dns-query", "application/dns-json"},      // Cloudflare
	{"https://8.8.8.8/resolve", "application/dns-json"},        // Google
	{"https://9.9.9.9:5053/dns-query", "application/dns-json"}, // Quad9
	{"https://94.140.14.14/dns-query", "application/dns-json"}, // AdGuard
}

// A healthy network still asks only the first provider; a blocked one gives
// up in ~6s, not 12s.
const dohStagger = 1000 * time.Millisecond

const dohProviderTimeout = 3000 * time.Millisecond

// DNS record types this client trusts as a resolved address, not a further
// name to chase (A, AAAA) — a CNAME in the same array must never be used.
func isDohAddressRecordType(t any) bool {
	f, ok := t.(float64)
	return ok && (f == 1 || f == 28)
}

// tryDoHProvider tries a single DoH provider; raceDone aborts it once
// another provider has answered. "" is the TS null.
func (c *Client) tryDoHProvider(providerURL, accept, hostname string, raceDone context.Context) string {
	sep := "?"
	if strings.Contains(providerURL, "?") {
		sep = "&"
	}
	response, err := settle(raceDone, dohProviderTimeout, errAborted, errAborted, func(ctx context.Context) (*dhub.Response, error) {
		return c.transport.Fetch(ctx, providerURL+sep+"name="+url.QueryEscape(hostname)+"&type=A", []dhub.Header{{Name: "accept", Value: accept}})
	})
	if err == nil && !(response.Status >= 200 && response.Status <= 299) {
		c.logf("[DoH] %s returned %d", providerURL, response.Status)
		return ""
	}
	var data any
	if err == nil {
		data, err = parseJSON(response.Body)
	}
	var answers []any
	if err == nil {
		// data.Answer?.filter(...) ?? []
		answer := opt(data, "Answer")
		if !isNullish(answer) {
			list, isArray := answer.([]any)
			if !isArray {
				err = &TypeError{Message: "data.Answer?.filter is not a function"}
			}
			for _, a := range list {
				if isNullish(a) {
					err = &TypeError{Message: "Cannot read properties of " + nullishName(a) + " (reading 'data')"}
					break
				}
				ip, isString := get(a, "data").(string)
				if truthy(get(a, "data")) && isDohAddressRecordType(get(a, "type")) && isString && clientkit.IsIPv4Literal(ip) {
					answers = append(answers, ip)
				}
			}
		}
	}
	if err != nil {
		if raceDone.Err() == nil {
			c.logf("[DoH] %s failed: %s", providerURL, sanitizeLog(err))
		}
		return ""
	}
	if len(answers) > 0 {
		ip := answers[0].(string)
		c.logf("[DoH] %s resolved %s → %s", providerURL, hostname, sanitizeLog(ip))
		return ip
	}
	c.logf("[DoH] %s returned no usable A/AAAA answers for %s", providerURL, hostname)
	return ""
}
