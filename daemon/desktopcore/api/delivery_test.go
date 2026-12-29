package api

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
)

// mutePort takes connections and never says a word, as a filter that holds a handshake up does.
func mutePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
		}
	}()
	return ln.Addr().String()
}

func shutPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	return ln.Addr().String()
}

// What the real transports say of a request that got no answer: whether it can have reached anybody.
func TestDeliveryOverRealConnections(t *testing.T) {
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/answer" {
			panic(http.ErrAbortHandler) // it has the request, and hangs up
		}
	}))
	hub.EnableHTTP2 = true
	hub.StartTLS()
	t.Cleanup(hub.Close)
	at := strings.TrimPrefix(hub.URL, "https://")

	oldNet, oldDoh := netFetchClient, dohClient
	t.Cleanup(func() { netFetchClient, dohClient = oldNet, oldDoh })
	trusting := func(protocols ...string) *http.Client {
		roots := hub.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
		return &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots, NextProtos: protocols}, ForceAttemptHTTP2: len(protocols) > 1,
		}}
	}
	var d DefaultTransport
	byName := func(client *http.Client, addr string, warm bool) func(context.Context) error {
		return func(ctx context.Context) error {
			netFetchClient = client
			if warm {
				if _, err := d.NetFetch(context.Background(), "https://"+addr+"/answer", "POST", nil, "{}"); err != nil {
					t.Fatal(err)
				}
			}
			_, err := d.NetFetch(ctx, "https://"+addr+"/v2/secure", "POST", nil, "{}")
			return err
		}
	}
	byAddress := func(addr string) func(context.Context) error {
		return func(ctx context.Context) error {
			real := oldDoh.Transport.(*http.Transport)
			dohClient = &http.Client{Transport: &http.Transport{
				DialTLSContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return real.DialTLSContext(ctx, network, addr)
				},
			}}
			_, err := d.HTTPSRequest(ctx, "203.0.113.9", "/v2/secure", "POST", nil, "{}")
			return err
		}
	}
	h1, h2 := trusting("http/1.1"), trusting("h2", "http/1.1")
	for name, c := range map[string]struct {
		send func(context.Context) error
		sent bool
	}{
		"by name, HTTP/1":           {byName(h1, at, false), true},
		"by name, HTTP/1, kept":     {byName(h1, at, true), true},
		"by name, HTTP/2":           {byName(h2, at, false), true},
		"by name, HTTP/2, kept":     {byName(h2, at, true), true},
		"by name, refused":          {byName(h2, shutPort(t), false), false},
		"by name, not trusted":      {byName(oldNet, at, false), false},
		"by name, no handshake":     {byName(h2, mutePort(t), false), false},
		"by name, no such name":     {byName(h2, "hub.invalid", false), false},
		"by address":                {byAddress(at), true},
		"by address, refused":       {byAddress(shutPort(t)), false},
		"by address, no handshake":  {byAddress(mutePort(t)), false},
		"by a transport that hides": {func(context.Context) error { return errors.New("socket hang up") }, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			var got delivery
			if !got.neverSent() {
				t.Error("sent before anything had it")
			}
			if err := c.send(handOver(got.follow(ctx))); err == nil {
				t.Fatal("no error")
			}
			if got.neverSent() == c.sent {
				t.Errorf("never sent: %v", !c.sent)
			}
		})
	}
}

// deafHub is a hub without answers. Each request takes the next of plan: "refused" never gets a connection, "lost"
// is written and not answered, and at "stopped" the user presses Stop before there is a connection.
type deafHub struct {
	DefaultTransport
	t    *testing.T
	plan []string
	stop context.CancelFunc
}

func (h *deafHub) try(ctx context.Context) (*dhub.Response, error) {
	if len(h.plan) == 0 {
		h.t.Error("one request too many")
		return nil, errors.New("socket hang up")
	}
	step := h.plan[0]
	h.plan = h.plan[1:]
	if step == "lost" {
		return nil, errors.New("socket hang up")
	}
	client := &http.Client{Transport: &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		if step == "stopped" {
			h.stop()
		}
		return nil, errors.New("connect ECONNREFUSED")
	}}}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://203.0.113.9/v2/secure", nil)
	if err != nil {
		return nil, err
	}
	_, err = client.Do(req)
	return nil, err
}

func (h *deafHub) HTTPSRequest(ctx context.Context, _, _, _ string, _ []dhub.Header, _ string) (*dhub.Response, error) {
	return h.try(ctx)
}

func (h *deafHub) NetFetch(ctx context.Context, _, _ string, _ []dhub.Header, _ string) (*dhub.Response, error) {
	return h.try(ctx)
}

func (h *deafHub) FetchViaConnectProxy(ctx context.Context, _ int, _, _, _ string, _ dhub.ConnectProxyOptions) (*dhub.Response, error) {
	return h.try(ctx)
}

// Whether the caller may go on with the key it has, after a register that failed.
func TestRegisterSaysWhetherItLeft(t *testing.T) {
	for name, c := range map[string]struct {
		plan  []string
		never bool
	}{
		"refused twice":                    {[]string{"refused", "refused"}, true},
		"lost, then refused":               {[]string{"lost", "refused"}, false},
		"refused, then lost":               {[]string{"refused", "lost"}, false},
		"stopped before it left":           {[]string{"stopped"}, true},
		"refused, then stopped":            {[]string{"refused", "stopped"}, true},
		"lost, then stopped":               {[]string{"lost", "stopped"}, false},
		"stopped while looking for a way":  {[]string{}, true},
		"lost, then stopped while looking": {[]string{"lost"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			client, _ := clockClient(t, time.Now)
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			client.transport = &deafHub{t: t, plan: c.plan, stop: stop}
			client.hubReady, client.dohResolvedIP = true, "203.0.113.9"
			stopped := strings.Contains(name, "stopped")
			switch name {
			case "stopped while looking for a way":
				stop()
			case "lost, then stopped while looking":
				client.logger = func(format string, _ ...any) {
					if strings.HasPrefix(format, "[register]") {
						stop()
					}
				}
			}
			client.mu.Lock()
			_, err := client.register(ctx, map[string]any{"wgPubkey": "K"})
			client.mu.Unlock()
			var (
				cancel     *ConnectCancelledError
				unanswered *HubRequestUnansweredError
			)
			if errors.As(err, &cancel) != stopped || errors.As(err, &unanswered) == stopped {
				t.Errorf("%T %v", err, err)
			}
			if NeverSent(err) != c.never {
				t.Errorf("never sent: %v, want %v (%v)", !c.never, c.never, err)
			}
		})
	}
}

// A certificate nobody knows makes the request go to the bare address instead. What happened there counts.
func TestDeliveryCoversTheSecondWay(t *testing.T) {
	for second, never := range map[string]bool{"refused": true, "lost": false} {
		client, _ := clockClient(t, time.Now)
		client.transport = &certThen{deafHub{t: t, plan: []string{second}}}
		client.hubReady, client.hubMethods.Normal, client.dohEnabled = true, true, true
		client.mu.Lock()
		_, err := client.hubRequest("GET", "/api/client/subscription", nil, nil, nil)
		client.mu.Unlock()
		var unanswered *HubRequestUnansweredError
		if !errors.As(err, &unanswered) || NeverSent(err) != never {
			t.Errorf("%s: %T %v, never sent: %v", second, err, err, NeverSent(err))
		}
	}
}

// Through a hub proxy too: a node that is down takes nothing to the hub, one that hangs up may have.
func TestDeliveryThroughAProxy(t *testing.T) {
	for way, never := range map[string]bool{"refused": true, "lost": false} {
		client, _ := clockClient(t, time.Now)
		client.transport = &deafHub{t: t, plan: []string{way}}
		client.hubReady, client.activeProxy = true, &activeProxy{}
		client.mu.Lock()
		_, err := client.hubRequest("GET", "/api/client/subscription", nil, nil, nil)
		client.mu.Unlock()
		var unanswered *HubRequestUnansweredError
		if !errors.As(err, &unanswered) || NeverSent(err) != never {
			t.Errorf("%s: %T %v, never sent: %v", way, err, err, NeverSent(err))
		}
	}
}

type certThen struct{ deafHub }

func (h *certThen) NetFetch(ctx context.Context, _, _ string, _ []dhub.Header, _ string) (*dhub.Response, error) {
	h.plan = append([]string{"refused"}, h.plan...)
	_, _ = h.try(ctx)
	return nil, errors.New("net::ERR_CERT_AUTHORITY_INVALID")
}

func (h *certThen) Fetch(context.Context, string, []dhub.Header) (*dhub.Response, error) {
	return &dhub.Response{Status: 200, Body: `{"Answer":[{"type":1,"data":"203.0.113.9"}]}`}, nil
}
