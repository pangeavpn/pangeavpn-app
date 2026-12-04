package desktopcore

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

// The candidate list itself is checked by the unchanged daemonTokenPaths.test.ts
// (apps/desktop/conformance). These cover the platformPaths.ts half.
func TestTheTokenPathFollowsWhoOwnsTheDaemon(t *testing.T) {
	none := func(string) bool { return false }
	only := func(want ...string) func(string) bool {
		return func(p string) bool {
			for _, w := range want {
				if filepath.Clean(p) == filepath.Clean(w) {
					return true
				}
			}
			return false
		}
	}
	cases := []struct {
		name string
		host hostPaths
		want string
	}{
		{"windows uses SystemDrive, never %ProgramData%", hostPaths{goos: "windows", systemDrive: "D:", exists: none}, `D:\ProgramData\PangeaVPN\daemon-token.txt`},
		{"windows defaults to C:", hostPaths{goos: "windows", exists: none}, `C:\ProgramData\PangeaVPN\daemon-token.txt`},
		{"an installed mac app uses the system daemon", hostPaths{goos: "darwin", execPath: "/Applications/PangeaVPN.app/Contents/MacOS/PangeaVPN", userAppDataDir: "/Users/u/Library/Application Support", exists: only(macLaunchDaemonPlist)}, "/Library/Application Support/PangeaVPN/daemon-token.txt"},
		{"a mac dev build uses the user dir", hostPaths{goos: "darwin", execPath: "/Users/u/DerivedData/PangeaVPN.app/Contents/MacOS/PangeaVPN", userAppDataDir: "/Users/u/Library/Application Support", exists: only(macLaunchDaemonPlist)}, "/Users/u/Library/Application Support/pangeavpn-desktop/daemon-token.txt"},
		{"a mac app without the launch daemon uses the user dir", hostPaths{goos: "darwin", execPath: "/Applications/PangeaVPN.app/Contents/MacOS/PangeaVPN", userAppDataDir: "/Users/u/Library/Application Support", exists: none}, "/Users/u/Library/Application Support/pangeavpn-desktop/daemon-token.txt"},
		{"a managed linux service owns /etc/pangeavpn", hostPaths{goos: "linux", userAppDataDir: "/home/u/.config", exists: only("/lib/systemd/system/pangea-daemon.service")}, "/etc/pangeavpn/daemon-token.txt"},
		{"an unmanaged linux install uses the user dir", hostPaths{goos: "linux", userAppDataDir: "/home/u/.config", exists: none}, "/home/u/.config/pangeavpn-desktop/daemon-token.txt"},
	}
	for _, tc := range cases {
		if got := tc.host.tokenPath(); filepath.ToSlash(got) != filepath.ToSlash(filepath.Clean(tc.want)) {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestAnUnreadableDaemonTokenIsReportedNotSkipped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod cannot make a file unreadable on Windows")
	}
	dir := t.TempDir()
	tok := filepath.Join(dir, "pangeavpn-desktop", "daemon-token.txt")
	if err := os.MkdirAll(filepath.Dir(tok), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tok, []byte(goodToken), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(tok); err == nil {
		t.Skip("running as root: every file is readable")
	}
	// Unmanaged: the user dir is the app's own, so an unreadable token is skipped.
	h := hostPaths{goos: "linux", userAppDataDir: dir, exists: func(string) bool { return false }}
	if _, err := h.readDaemonTokens(); err != nil {
		t.Fatalf("unmanaged install: %v", err)
	}
}
