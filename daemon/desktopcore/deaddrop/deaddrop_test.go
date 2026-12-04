package deaddrop

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

func TestDeadDropDue(t *testing.T) {
	const now = 1787270400000
	for _, c := range []struct {
		last float64
		want bool
	}{
		{0, true}, {-5, true}, {math.NaN(), true}, {math.Inf(1), true},
		{now - 1000, false},
		{now - DeadDropMinIntervalMs + 1, false},
		{now - DeadDropMinIntervalMs, true},
		{now + 1, true},
	} {
		if got := DeadDropDue(c.last, now); got != c.want {
			t.Errorf("DeadDropDue(%v) = %v, want %v", c.last, got, c.want)
		}
	}
	// A NaN clock makes nothing due: every comparison with it is false.
	if DeadDropDue(1000, math.NaN()) {
		t.Error("a NaN now must not be due")
	}
}

func TestDeadDropURLsAreFresh(t *testing.T) {
	urls := DeadDropURLs()
	urls[0] = "mutated"
	if DeadDropURLs()[0] == "mutated" {
		t.Fatal("DeadDropURLs must return a fresh slice")
	}
}

func signedBlob(t *testing.T, priv ed25519.PrivateKey, seq int) []byte {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"v": 1, "seq": seq, "expires": "2026-11-19T00:00:00Z", "hubIps": []string{"203.0.113.4"},
	})
	envelope, _ := json.Marshal(map[string]string{
		"payload": base64.StdEncoding.EncodeToString(body),
		"sig":     base64.StdEncoding.EncodeToString(ed25519.Sign(priv, body)),
	})
	return envelope
}

func TestFetchDeadDropPayload(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	key := base64.StdEncoding.EncodeToString(pub)
	var seen []string
	var gotTimeout time.Duration
	opts := FetchOptions{
		Keys:  hub.DeadDropKeys{Active: key, Reserve: key},
		NowMs: 1787270400000,
		URLs:  []string{"http://plain.example/b", "https://boom.example/b", "https://empty.example/b", "https://live.example/b"},
		FetchText: func(_ context.Context, url string, timeout time.Duration) ([]byte, error) {
			seen = append(seen, url)
			gotTimeout = timeout
			switch {
			case strings.Contains(url, "boom"):
				return nil, errors.New("connection reset")
			case strings.Contains(url, "empty"):
				return nil, nil
			}
			return signedBlob(t, priv, 4), nil
		},
	}
	result, ok := FetchDeadDropPayload(context.Background(), opts)
	if !ok || result.URL != "https://live.example/b" || result.Payload.Seq != 4 {
		t.Fatalf("got %+v, %v", result, ok)
	}
	if strings.Join(seen, " ") != "https://boom.example/b https://empty.example/b https://live.example/b" {
		t.Fatalf("fetched %v", seen)
	}
	if gotTimeout != 6*time.Second {
		t.Fatalf("default timeout = %v", gotTimeout)
	}

	// An explicit 0 is kept, not replaced by the default (the TS uses ??).
	zero := time.Duration(0)
	opts.Timeout = &zero
	opts.MinSeq = 4
	if _, ok := FetchDeadDropPayload(context.Background(), opts); ok {
		t.Fatal("a replayed seq must be rejected")
	}
	if gotTimeout != 0 {
		t.Fatalf("timeout = %v, want 0", gotTimeout)
	}

	// An empty, non-nil list fetches nothing; nil would mean the shipped URLs.
	opts.URLs = []string{}
	seen = nil
	if _, ok := FetchDeadDropPayload(context.Background(), opts); ok || len(seen) != 0 {
		t.Fatalf("an empty list fetched %v", seen)
	}
}

func trustServer(t *testing.T, srv *httptest.Server) {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	saved := tlsConfig
	tlsConfig = func() *tls.Config { return &tls.Config{RootCAs: pool} }
	t.Cleanup(func() { tlsConfig = saved })
}

func TestHTTPSGetText(t *testing.T) {
	var lastHeader http.Header
	var lastProto string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastHeader, lastProto = r.Header.Clone(), r.Proto
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("hello"))
		case "/empty":
		case "/exact":
			_, _ = w.Write([]byte(strings.Repeat("a", maxBodyBytes)))
		case "/big":
			_, _ = w.Write([]byte(strings.Repeat("a", maxBodyBytes+1)))
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/slow":
			w.(http.Flusher).Flush()
			time.Sleep(300 * time.Millisecond)
			_, _ = w.Write([]byte("late"))
		default:
			http.NotFound(w, r)
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	trustServer(t, srv)
	ctx := context.Background()

	body, ok, err := HTTPSGetText(ctx, srv.URL+"/ok", time.Second)
	if err != nil || !ok || string(body) != "hello" {
		t.Fatalf("ok: %q %v %v", body, ok, err)
	}
	if lastProto != "HTTP/1.1" {
		t.Errorf("proto = %s, want HTTP/1.1 as node's https.get speaks", lastProto)
	}
	if _, has := lastHeader["User-Agent"]; has {
		t.Errorf("sent a User-Agent: %q", lastHeader.Get("User-Agent"))
	}
	if _, has := lastHeader["Accept-Encoding"]; has {
		t.Errorf("sent an Accept-Encoding: %q", lastHeader.Get("Accept-Encoding"))
	}

	if body, ok, err := HTTPSGetText(ctx, srv.URL+"/empty", time.Second); err != nil || !ok || body == nil || len(body) != 0 {
		t.Errorf("an empty 200 is an empty body, not a failure: %v %v %v", body, ok, err)
	}
	if body, ok, _ := HTTPSGetText(ctx, srv.URL+"/exact", time.Second); !ok || len(body) != maxBodyBytes {
		t.Errorf("a 64 KiB body must be accepted")
	}
	for _, path := range []string{"/big", "/redirect", "/missing"} {
		if _, ok, err := HTTPSGetText(ctx, srv.URL+path, time.Second); ok || err != nil {
			t.Errorf("%s: ok = %v, err = %v; want a quiet failure", path, ok, err)
		}
	}
	// The timeout is an idle timeout: it fires while the body stalls.
	if _, ok, err := HTTPSGetText(ctx, srv.URL+"/slow", 100*time.Millisecond); ok || err != nil {
		t.Errorf("a stalled body must time out quietly: %v %v", ok, err)
	}
	if body, ok, _ := HTTPSGetText(ctx, srv.URL+"/slow", 0); !ok || string(body) != "late" {
		t.Errorf("a zero timeout must not time out: %q %v", body, ok)
	}

	// What the TS rejects for rather than resolving null.
	for _, c := range []struct {
		url     string
		timeout time.Duration
	}{
		{"http://example.com/b", time.Second},
		{"https://", time.Second},
		{srv.URL + "/ok", -time.Millisecond},
		{srv.URL + "/ok", maxTimerDuration + time.Millisecond},
	} {
		if _, _, err := HTTPSGetText(ctx, c.url, c.timeout); err == nil {
			t.Errorf("HTTPSGetText(%q, %v) must fail", c.url, c.timeout)
		}
	}
}
