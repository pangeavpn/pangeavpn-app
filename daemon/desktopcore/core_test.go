package desktopcore

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/auth"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

const goodToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// fakeDaemon serves /ping, /status and /connect behind the daemon's real auth
// middleware, so a client that signs wrongly fails here as it would live.
func fakeDaemon(t *testing.T, connects *atomic.Int32, gotBody *atomic.Value) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.Handle("/status", auth.RequireToken(goodToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(state.StatusResponse{State: state.StateConnected, ActiveTransport: "tectonic"})
	})))
	mux.Handle("/connect", auth.RequireToken(goodToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if gotBody != nil {
			gotBody.Store(string(body))
		}
		if connects != nil {
			connects.Add(1)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	})))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func writeTokens(t *testing.T, tokens ...string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, tok := range tokens {
		p := filepath.Join(dir, "token"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(p, []byte(tok+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func newTestCore(t *testing.T, url string, sign bool, tokens ...string) *Core {
	t.Helper()
	c := New(Options{DaemonURL: url, TokenPaths: writeTokens(t, tokens...), SignDaemonRequests: &sign, Version: "test"})
	t.Cleanup(c.Close)
	return c
}

func decodeReply(t *testing.T, raw []byte) (bool, json.RawMessage, *callError) {
	t.Helper()
	var r struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  *callError      `json:"error"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatalf("reply is not JSON: %s", raw)
	}
	return r.OK, r.Result, r.Error
}

func TestSignedRequestsPassTheDaemonsAuth(t *testing.T) {
	srv := fakeDaemon(t, nil, nil)
	c := newTestCore(t, srv.URL, true, goodToken)
	ok, result, cerr := decodeReply(t, c.Call("daemon.status", nil))
	if !ok {
		t.Fatalf("status failed: %+v", cerr)
	}
	var st state.StatusResponse
	if err := json.Unmarshal(result, &st); err != nil || st.State != state.StateConnected || st.ActiveTransport != "tectonic" {
		t.Fatalf("status = %s", result)
	}
}

func TestBearerRequestsPassTheDaemonsAuth(t *testing.T) {
	srv := fakeDaemon(t, nil, nil)
	c := newTestCore(t, srv.URL, false, goodToken)
	if ok, _, cerr := decodeReply(t, c.Call("daemon.status", nil)); !ok {
		t.Fatalf("status failed: %+v", cerr)
	}
}

func TestASignedBodyIsCoveredBySignature(t *testing.T) {
	var connects atomic.Int32
	var body atomic.Value
	srv := fakeDaemon(t, &connects, &body)
	c := newTestCore(t, srv.URL, true, goodToken)
	ok, _, cerr := decodeReply(t, c.Call("daemon.connect", []byte(`{"profileId":"auto-syd","gamingMode":true}`)))
	if !ok || connects.Load() != 1 {
		t.Fatalf("connect failed: %+v", cerr)
	}
	if got := body.Load().(string); !strings.Contains(got, `"profileId":"auto-syd"`) || !strings.Contains(got, `"gamingMode":true`) {
		t.Fatalf("daemon got body %s", got)
	}
}

func TestAStaleTokenFallsThroughToTheNextCandidate(t *testing.T) {
	srv := fakeDaemon(t, nil, nil)
	stale := strings.Repeat("b", 64)
	c := newTestCore(t, srv.URL, true, stale, goodToken)
	if ok, _, cerr := decodeReply(t, c.Call("daemon.status", nil)); !ok {
		t.Fatalf("status failed: %+v", cerr)
	}
}

func TestEveryTokenRefusedIsADaemonAuthError(t *testing.T) {
	srv := fakeDaemon(t, nil, nil)
	c := newTestCore(t, srv.URL, true, strings.Repeat("c", 64))
	ok, _, cerr := decodeReply(t, c.Call("daemon.status", nil))
	if ok || cerr.Code != CodeDaemonAuth {
		t.Fatalf("want daemon_auth, got ok=%v %+v", ok, cerr)
	}
}

func TestNoTokenOnDiskIsADaemonAuthError(t *testing.T) {
	srv := fakeDaemon(t, nil, nil)
	c := newTestCore(t, srv.URL, true)
	if ok, _, cerr := decodeReply(t, c.Call("daemon.status", nil)); ok || cerr.Code != CodeDaemonAuth {
		t.Fatalf("want daemon_auth, got ok=%v %+v", ok, cerr)
	}
}

func TestADaemonThatIsNotRunningIsUnavailable(t *testing.T) {
	srv := fakeDaemon(t, nil, nil)
	url := srv.URL
	srv.Close()
	c := newTestCore(t, url, true, goodToken)
	if ok, _, cerr := decodeReply(t, c.Call("daemon.status", nil)); ok || cerr.Code != CodeDaemonUnavailable {
		t.Fatalf("want daemon_unavailable, got ok=%v %+v", ok, cerr)
	}
	ok, result, _ := decodeReply(t, c.Call("daemon.ping", nil))
	if !ok || string(result) != `{"reachable":false}` {
		t.Fatalf("ping = %v %s", ok, result)
	}
}

func TestConnectNeedsAProfile(t *testing.T) {
	c := newTestCore(t, "http://127.0.0.1:1", true, goodToken)
	if ok, _, cerr := decodeReply(t, c.Call("daemon.connect", []byte(`{}`))); ok || cerr.Code != CodeBadArguments {
		t.Fatalf("want bad_arguments, got %+v", cerr)
	}
	if ok, _, cerr := decodeReply(t, c.Call("daemon.connect", []byte(`not json`))); ok || cerr.Code != CodeBadArguments {
		t.Fatalf("want bad_arguments, got %+v", cerr)
	}
}

func TestUnknownAndPlannedMethodsAreTold(t *testing.T) {
	c := newTestCore(t, "http://127.0.0.1:1", true, goodToken)
	if _, _, cerr := decodeReply(t, c.Call("nope", nil)); cerr == nil || cerr.Code != CodeUnknownMethod {
		t.Fatalf("want unknown_method, got %+v", cerr)
	}
	if _, _, cerr := decodeReply(t, c.Call("account.login", nil)); cerr == nil || cerr.Code != CodeNotPorted {
		t.Fatalf("want not_ported, got %+v", cerr)
	}
}

func TestPlannedMethodsDoNotShadowPortedOnes(t *testing.T) {
	c := newTestCore(t, "http://127.0.0.1:1", true, goodToken)
	for name := range plannedMethods {
		if _, ported := c.methodTable[name]; ported {
			t.Errorf("%s is ported; drop it from plannedMethods", name)
		}
	}
}

func TestWatchEmitsReachabilityThenStatusOnce(t *testing.T) {
	srv := fakeDaemon(t, nil, nil)
	c := newTestCore(t, srv.URL, true, goodToken)
	if ok, _, cerr := decodeReply(t, c.Call("status.watch", []byte(`{"intervalMs":250}`))); !ok {
		t.Fatalf("watch failed: %+v", cerr)
	}
	first := c.NextEvent(2 * time.Second)
	if !strings.Contains(string(first), `"type":"daemon"`) || !strings.Contains(string(first), `"reachable":true`) {
		t.Fatalf("first event = %s", first)
	}
	second := c.NextEvent(2 * time.Second)
	if !strings.Contains(string(second), `"type":"status"`) || !strings.Contains(string(second), `"CONNECTED"`) {
		t.Fatalf("second event = %s", second)
	}
	// An unchanged status is not re-sent.
	if ev := c.NextEvent(700 * time.Millisecond); ev != nil {
		t.Fatalf("unexpected event %s", ev)
	}
}

func TestAFullQueueDropsTheOldestEvent(t *testing.T) {
	c := newTestCore(t, "http://127.0.0.1:1", true, goodToken)
	for i := 0; i < eventQueueSize+5; i++ {
		c.emit("n", i)
	}
	if got := string(c.NextEvent(0)); got != `{"type":"n","data":5}` {
		t.Fatalf("oldest kept event = %s", got)
	}
}

func TestCallRoutesChannels(t *testing.T) {
	c := New(Options{TokenPaths: []string{}})
	defer c.Close()
	c.Bus().MustHandle(bridge.ChSetWireguardMtu, func(_ context.Context, args []json.RawMessage) (any, error) {
		var mtu int
		if err := json.Unmarshal(args[0], &mtu); err != nil {
			return nil, err
		}
		if mtu < 1280 {
			return nil, errors.New("too small")
		}
		return mtu, nil
	})
	if got := string(c.Call(bridge.ChSetWireguardMtu, []byte(`[1400]`))); got != `{"ok":true,"result":1400}` {
		t.Fatalf("ok: %s", got)
	}
	if got := string(c.Call(bridge.ChSetWireguardMtu, []byte(`[1]`))); got != `{"ok":false,"error":{"code":"remote","message":"too small"}}` {
		t.Fatalf("rejected: %s", got)
	}
	if got := string(c.Call(bridge.ChSetWireguardMtu, []byte(`{}`))); !strings.Contains(got, CodeBadArguments) {
		t.Fatalf("bad args: %s", got)
	}
	if err := c.Bus().Send(bridge.ChUpdateError, "offline"); err != nil {
		t.Fatal(err)
	}
	if got := string(c.NextEvent(time.Second)); got != `{"type":"app:updateError","data":"offline"}` {
		t.Fatalf("event: %s", got)
	}
}

func TestHostRoundTrip(t *testing.T) {
	c := New(Options{TokenPaths: []string{}})
	defer c.Close()
	done := make(chan bool)
	go func() { done <- c.Host().RegisterShortcut("CommandOrControl+Shift+X") }()
	var ev struct {
		Type string    `json:"type"`
		Data host.Call `json:"data"`
	}
	if err := json.Unmarshal(c.NextEvent(time.Second), &ev); err != nil || ev.Type != "host.call" || ev.Data.Method != "registerShortcut" || ev.Data.ID == 0 {
		t.Fatalf("call %+v %v", ev, err)
	}
	reply, _ := json.Marshal(host.Reply{ID: ev.Data.ID, Result: json.RawMessage("true")})
	if got := string(c.Call("host.reply", reply)); got != `{"ok":true}` {
		t.Fatalf("reply: %s", got)
	}
	if !<-done {
		t.Fatal("answer lost")
	}
	var clicked []string
	c.Host().OnEvent(func(e host.Event) { clicked = append(clicked, e.Kind) })
	c.Call("host.event", []byte(`{"kind":"tray.click"}`))
	if len(clicked) != 1 || clicked[0] != host.EventTrayClick {
		t.Fatalf("events %v", clicked)
	}
}
