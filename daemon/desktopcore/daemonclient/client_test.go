package daemonclient

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type seenRequest struct {
	method, url, body string
}

// daemonStub answers every request with handler's status and body.
func daemonStub(t *testing.T, handler func(r seenRequest) (int, string)) (*DaemonClient, *[]seenRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []seenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := seenRequest{r.Method, r.URL.String(), string(raw)}
		mu.Lock()
		seen = append(seen, req)
		mu.Unlock()
		status, body := handler(req)
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	sign := false
	c := NewDaemonClient(srv.URL, func(context.Context) ([]string, error) { return []string{"token"}, nil },
		DaemonClientOptions{SignRequests: &sign, UserRoots: func() string { return "" }})
	return c, &seen
}

func TestHubProxyStarts(t *testing.T) {
	ctx := context.Background()
	c, _ := daemonStub(t, func(r seenRequest) (int, string) {
		if strings.HasPrefix(r.url, "/ssproxy") {
			return 200, `{"ok":true,"port":1080}` // a daemon older than proxy credentials
		}
		return 200, `{"ok":true,"port":1081,"proxyUsername":"u"}`
	})
	proxy, err := c.StartSsProxy(ctx, SsProxyProfile{RemoteHost: "h", RemotePort: 8388})
	if err != nil || proxy != (HubProxy{Port: 1080}) {
		t.Fatalf("ss: %+v %v", proxy, err)
	}
	if _, err := c.StartRealityProxy(ctx, RealityProxyProfile{}); err == nil || err.Error() != "reality proxy failed to start" {
		t.Fatalf("reality without a password must fail: %v", err)
	}

	c, _ = daemonStub(t, func(seenRequest) (int, string) { return 200, `{"ok":false,"error":"dial failed"}` })
	if _, err := c.StartSsProxy(ctx, SsProxyProfile{}); err == nil || err.Error() != "dial failed" {
		t.Fatalf("error text: %v", err)
	}
}

func TestInstallUpdateRefusal(t *testing.T) {
	c, seen := daemonStub(t, func(seenRequest) (int, string) { return 409, `{"detail":"bad signature"}` })
	err := c.InstallUpdate(context.Background(), "/tmp/p.pkg", "abc")
	if err == nil || err.Error() != "the daemon refused the update: bad signature" {
		t.Fatalf("got %v", err)
	}
	if (*seen)[0].body != `{"path":"/tmp/p.pkg","sha256":"abc"}` {
		t.Fatalf("body %q", (*seen)[0].body)
	}
	c, _ = daemonStub(t, func(seenRequest) (int, string) { return 500, "boom" })
	if err := c.InstallUpdate(context.Background(), "p", "s"); err == nil || err.Error() != "daemon request failed (500): boom" {
		t.Fatalf("got %v", err)
	}
}

func TestBodiesQueriesAndReplies(t *testing.T) {
	ctx := context.Background()
	c, seen := daemonStub(t, func(r seenRequest) (int, string) {
		if strings.HasPrefix(r.url, "/logs/crash") {
			return 200, `{"text":"panic: x"}`
		}
		return 200, `{"ok":true}`
	})
	c.EngageKillSwitch(ctx, EngageKillSwitchOptions{})
	c.EngageKillSwitch(ctx, EngageKillSwitchOptions{AllowLAN: true})
	nan := math.NaN()
	c.GetLogs(ctx, &nan)
	big := 1e21
	text, _ := c.GetCrashLog(ctx, &big)
	c.SelfUninstall(ctx, 4242)
	c.PermitHosts(ctx, []string{"<1.2.3.4>"})
	want := []seenRequest{
		{"POST", "/killswitch/engage", ""},
		{"POST", "/killswitch/engage", `{"allowLAN":true}`},
		{"GET", "/logs?since=NaN", ""},
		{"GET", "/logs/crash?max=1e+21", ""},
		{"POST", "/uninstall", `{"appPid":4242}`},
		{"POST", "/killswitch/permit", `{"hosts":["<1.2.3.4>"]}`}, // as JSON.stringify: no HTML escaping
	}
	for i, w := range want {
		if (*seen)[i] != w {
			t.Errorf("request %d = %+v, want %+v", i, (*seen)[i], w)
		}
	}
	if text != "panic: x" {
		t.Fatalf("crash log %q", text)
	}
}

func TestStatusJSONIsTheReplyAsSent(t *testing.T) {
	reply := `{"state":"CONNECTED","profileId":"p1","extra":{"b":1,"a":2}}`
	c, seen := daemonStub(t, func(seenRequest) (int, string) { return 200, reply })
	raw, err := c.GetStatusJSON(context.Background())
	if err != nil || string(raw) != reply || (*seen)[0] != (seenRequest{"GET", "/status", ""}) {
		t.Fatalf("got %s %v %+v", raw, err, *seen)
	}
}

func TestA2xxThatIsNotJSONFails(t *testing.T) {
	c, _ := daemonStub(t, func(seenRequest) (int, string) { return 200, "" })
	if _, err := c.ClearKillSwitch(context.Background()); err == nil {
		t.Fatal("an empty 2xx reply must fail as JSON.parse does")
	}
}

func TestSplitTunnelNormalisation(t *testing.T) {
	cfg := normalizeSplitTunnelConfig(map[string]any{"enabled": "yes", "apps": []any{"a", 1}, "cidrsDropped": "true"},
		SplitTunnelConfig{Enabled: true, Cidrs: []string{"10.0.0.0/8"}, CidrsDropped: true})
	if !cfg.Enabled || len(cfg.Apps) != 1 || cfg.Cidrs[0] != "10.0.0.0/8" || cfg.CidrsDropped {
		t.Fatalf("got %+v", cfg)
	}
	invalid := parseSplitTunnelInvalid(`{"error":"invalid_split_tunnel","invalid":[{"field":"apps","index":0,"code":"new"},{"field":"x","index":1},{"field":"cidrs","index":1.5}]}`)
	if len(invalid) != 1 || invalid[0].Code != "invalid" {
		t.Fatalf("got %+v", invalid)
	}
	if parseSplitTunnelInvalid(`{"error":"other"}`) != nil || parseSplitTunnelInvalid("not json") != nil {
		t.Fatal("non-split-tunnel bodies parsed")
	}
}
