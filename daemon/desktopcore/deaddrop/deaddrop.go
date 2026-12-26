// Package deaddrop fetches the dead-drop bootstrap file over ordinary HTTPS
// with certificate validation on: these are real hosts, unlike the direct-IP
// hub path. Port of apps/desktop/src/main/deadDrop.ts; the blob itself is
// verified by hub.VerifyDeadDropBlob.
package deaddrop

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// Must match the org that actually publishes PangeaConfig.
const (
	deadDropOrg  = "pangeavpn"
	deadDropRepo = "PangeaConfig"
	deadDropFile = "bootstrap-v1.json"
)

// DeadDropURLs returns the two addresses, identical content. jsDelivr is a
// second way to the same file rather than a second source of truth. Each call
// returns a fresh slice: the TS list is readonly.
func DeadDropURLs() []string {
	return []string{
		"https://raw.githubusercontent.com/" + deadDropOrg + "/" + deadDropRepo + "/main/" + deadDropFile,
		"https://cdn.jsdelivr.net/gh/" + deadDropOrg + "/" + deadDropRepo + "@main/" + deadDropFile,
	}
}

// DeadDropMinIntervalMs is the shortest gap between two fetch attempts.
const DeadDropMinIntervalMs = 15 * 60 * 1000

const (
	defaultTimeout = 6000 * time.Millisecond
	maxBodyBytes   = 64 * 1024
	// maxTimerDuration is node's TIMEOUT_MAX, the longest timeout it accepts.
	maxTimerDuration = (1<<31 - 1) * time.Millisecond
)

// DeadDropDue is the rate limit for the fetch. A restart loop must not turn
// into a hammering of the publishing hosts, and a backwards clock must not
// lock fetching out.
func DeadDropDue(lastAttemptMs, nowMs float64) bool {
	if math.IsNaN(lastAttemptMs) || math.IsInf(lastAttemptMs, 0) || lastAttemptMs <= 0 {
		return true
	}
	if lastAttemptMs > nowMs {
		return true
	}
	return nowMs-lastAttemptMs >= DeadDropMinIntervalMs
}

// tlsConfig is the client TLS configuration; a variable so tests can trust
// their own server. nil RootCAs means the system roots.
var tlsConfig = func() *tls.Config { return &tls.Config{MinVersion: tls.VersionTLS12} }

// HTTPSGetText GETs a small body. ok is false for any non-200, oversized, or
// failed response: an ordinary network failure is never an error. err is
// what the TS rejects with instead: a URL that is not https or has no host,
// and a timeout node's timers would refuse.
//
// It requests the way node's https.get does: HTTP/1.1, no redirects followed,
// no proxy, no Accept-Encoding and no User-Agent. timeout is an idle timeout,
// as node's socket timeout is: it runs from the dial and restarts with every
// read or write, and 0 disables it. The body is returned undecoded;
// hub.VerifyDeadDropBlob decodes it as the TS does.
func HTTPSGetText(ctx context.Context, rawURL string, timeout time.Duration) ([]byte, bool, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, false, fmt.Errorf("Invalid URL: %w", err)
	}
	if u.Scheme != "https" {
		return nil, false, fmt.Errorf("Protocol %q not supported. Expected \"https:\"", u.Scheme+":")
	}
	if u.Host == "" {
		return nil, false, errors.New("Invalid URL")
	}
	if timeout < 0 || timeout > maxTimerDuration {
		return nil, false, fmt.Errorf("The value of \"timeout\" is out of range. It must be >= 0 && <= 2147483647. Received %v", timeout)
	}
	if timeout > 0 && timeout < time.Millisecond {
		// node runs a sub-millisecond timer after 1 ms.
		timeout = time.Millisecond
	}

	var dialer net.Dialer
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if timeout == 0 {
				return dialer.DialContext(ctx, network, addr)
			}
			dialCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			conn, err := dialer.DialContext(dialCtx, network, addr)
			if err != nil {
				return nil, err
			}
			return &idleConn{Conn: conn, idle: timeout}, nil
		},
		TLSClientConfig:    tlsConfig(),
		TLSNextProto:       map[string]func(string, *tls.Conn) http.RoundTripper{},
		DisableKeepAlives:  true,
		DisableCompression: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("Invalid URL: %w", err)
	}
	// An empty User-Agent makes net/http send none, as node sends none.
	req.Header["User-Agent"] = []string{""}

	resp, err := client.Do(req)
	if err != nil {
		return nil, false, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil || len(body) > maxBodyBytes {
		return nil, false, nil
	}
	return body, true, nil
}

// idleConn restarts the deadline on every read and write, which is what
// node's socket timeout measures.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c *idleConn) Read(p []byte) (int, error) {
	if err := c.Conn.SetDeadline(time.Now().Add(c.idle)); err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}

func (c *idleConn) Write(p []byte) (int, error) {
	if err := c.Conn.SetDeadline(time.Now().Add(c.idle)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

// FetchText fetches one URL. An empty body means nothing was fetched (the TS
// `null`, and an empty string, which it skips the same way); an error is a
// failed fetch, which never ends the search.
type FetchText func(ctx context.Context, url string, timeout time.Duration) ([]byte, error)

// FetchOptions configures FetchDeadDropPayload.
type FetchOptions struct {
	Keys   hub.DeadDropKeys
	MinSeq float64
	// ReserveMinSeq is the reserve key's own floor (see hub.VerifyDeadDropOptions).
	ReserveMinSeq float64
	NowMs         float64
	// URLs to try in order; nil means DeadDropURLs.
	URLs []string
	// FetchText fetches one URL; nil means HTTPSGetText.
	FetchText FetchText
	// Timeout is handed to FetchText; nil means 6 s.
	Timeout *time.Duration
}

// Result is a verified payload and the URL it came from.
type Result struct {
	Payload hub.DeadDropPayload `json:"payload"`
	URL     string              `json:"url"`
}

func httpsFetchText(ctx context.Context, url string, timeout time.Duration) ([]byte, error) {
	body, ok, err := HTTPSGetText(ctx, url, timeout)
	if err != nil || !ok {
		return nil, err
	}
	return body, nil
}

// FetchDeadDropPayload returns the first published file that passes every
// check, with the URL it came from. A failing host never ends the search: one
// bad mirror costs nothing.
func FetchDeadDropPayload(ctx context.Context, options FetchOptions) (Result, bool) {
	urls := options.URLs
	if urls == nil {
		urls = DeadDropURLs()
	}
	fetchText := options.FetchText
	if fetchText == nil {
		fetchText = httpsFetchText
	}
	timeout := defaultTimeout
	if options.Timeout != nil {
		timeout = *options.Timeout
	}

	for _, url := range urls {
		if !strings.HasPrefix(url, "https://") {
			continue
		}
		text, err := fetchText(ctx, url, timeout)
		if err != nil || len(text) == 0 {
			continue
		}
		payload, ok := hub.VerifyDeadDropBlob(text, hub.VerifyDeadDropOptions{
			Keys:          options.Keys,
			MinSeq:        options.MinSeq,
			ReserveMinSeq: options.ReserveMinSeq,
			NowMs:         options.NowMs,
		})
		if ok {
			return Result{Payload: payload, URL: url}, true
		}
	}
	return Result{}, false
}
