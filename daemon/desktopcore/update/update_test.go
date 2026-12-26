package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

func TestToLatestRelease(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want *LatestRelease
	}{
		{"null", nil, nil},
		{"string", "1.0.0", nil},
		{"array", []any{}, nil},
		{"no version", map[string]any{"tagName": "v1"}, nil},
		{"empty version", map[string]any{"version": ""}, nil},
		{"minimal", map[string]any{"version": "1.2.0"}, &LatestRelease{
			Version: "1.2.0", TagName: "1.2.0", ReleaseURL: FallbackReleaseURL,
		}},
		{"full", map[string]any{
			"version": "1.2.0", "tagName": "v1.2.0",
			"releaseUrl":   "https://github.com/pangeavpn/pangeavpn-app/releases/tag/v1.2.0",
			"releaseNotes": "notes", "publishedAt": "2026-01-01", "prerelease": true,
		}, &LatestRelease{
			Version: "1.2.0", TagName: "v1.2.0",
			ReleaseURL:   "https://github.com/pangeavpn/pangeavpn-app/releases/tag/v1.2.0",
			ReleaseNotes: "notes", PublishedAt: "2026-01-01", Prerelease: true,
		}},
		{"unsafe url and bad types", map[string]any{
			"version": "1.2.0", "releaseUrl": "https://evil.example/x",
			"releaseNotes": 5.0, "publishedAt": false, "prerelease": "true",
		}, &LatestRelease{Version: "1.2.0", TagName: "1.2.0", ReleaseURL: FallbackReleaseURL}},
	}
	// Pages on an allowed host that are not this version's own release page.
	for _, url := range []string{
		"https://github.com/someone/else/releases/download/v1.2.0/PangeaVPN-Setup.exe",
		"https://github.com/pangeavpn/pangeavpn-app/releases/tag/v1.2.0/../../../../../someone/else",
		"https://github.com/pangeavpn/pangeavpn-app/releases/tag/v1.1.0",
		"https://github.com/pangeavpn/pangeavpn-app/releases/download/v1.2.0/x.exe",
	} {
		got := ToLatestRelease(map[string]any{"version": "1.2.0", "releaseUrl": url})
		if got == nil || got.ReleaseURL != FallbackReleaseURL {
			t.Errorf("%s: got %+v", url, got)
		}
	}
	for _, c := range cases {
		if got := ToLatestRelease(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

type fakeHub struct {
	mu     sync.Mutex
	ready  bool
	status int
	body   any
	err    error
	calls  int
}

func (h *fakeHub) Ready() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.ready }
func (h *fakeHub) FetchLatest(_ context.Context, timeoutMs float64) (int, any, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls++
	if timeoutMs != 8000 {
		panic("timeout")
	}
	return h.status, h.body, h.err
}

type sent struct {
	channel string
	payload string
}

type fakeWindow struct {
	mu   sync.Mutex
	sent []sent
}

func (w *fakeWindow) Send(channel string, payload any) error {
	data, _ := json.Marshal(payload)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sent = append(w.sent, sent{channel, string(data)})
	return nil
}

func (w *fakeWindow) all() []sent {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]sent(nil), w.sent...)
}

func TestManualCheckOffersNewerAndRateLimits(t *testing.T) {
	hub := &fakeHub{status: 200, body: map[string]any{"version": "1.3.0", "releaseNotes": "n"}}
	win := &fakeWindow{}
	now := time.UnixMilli(1_000_000)
	u := New(Deps{Hub: hub, Window: func() Window { return win }, AppVersion: "1.2.0", Platform: "win32", Now: func() time.Time { return now }})

	got := u.CheckForUpdates(context.Background())
	if !reflect.DeepEqual(got, &CheckResult{Version: "1.3.0", ReleaseNotes: "n", Available: true}) {
		t.Fatalf("check = %+v", got)
	}
	if want := []sent{{bridge.ChUpdateAvailable, `{"version":"1.3.0","releaseNotes":"n","macOnly":false}`}}; !reflect.DeepEqual(win.all(), want) {
		t.Fatalf("sent %v", win.all())
	}
	// Within a minute the last answer is served without asking again.
	hub.body = map[string]any{"version": "1.4.0"}
	now = now.Add(59 * time.Second)
	if got := u.CheckForUpdates(context.Background()); got.Version != "1.3.0" || hub.calls != 1 {
		t.Fatalf("rate limit: %+v after %d calls", got, hub.calls)
	}
	now = now.Add(time.Second)
	if got := u.CheckForUpdates(context.Background()); got.Version != "1.4.0" || hub.calls != 2 {
		t.Fatalf("after the interval: %+v after %d calls", got, hub.calls)
	}
}

func TestCheckFailureKeepsNull(t *testing.T) {
	win := &fakeWindow{}
	for _, hub := range []*fakeHub{{status: 503, body: map[string]any{"version": "9.0.0"}}, {err: errors.New("down")}} {
		u := New(Deps{Hub: hub, Window: func() Window { return win }, AppVersion: "1.2.0", Platform: "linux"})
		if got := u.CheckForUpdates(context.Background()); got != nil {
			t.Fatalf("got %+v", got)
		}
	}
	if len(win.all()) != 0 {
		t.Fatalf("sent %v", win.all())
	}
	// The same version is "not available", and macOnly follows the platform.
	hub := &fakeHub{status: 200, body: map[string]any{"version": "1.2.0"}}
	u := New(Deps{Hub: hub, Window: func() Window { return win }, AppVersion: "1.2.0", Platform: "darwin"})
	if got := u.CheckForUpdates(context.Background()); got.Available {
		t.Fatalf("got %+v", got)
	}
	if want := []sent{{bridge.ChUpdateNotAvailable, "null"}}; !reflect.DeepEqual(win.all(), want) {
		t.Fatalf("sent %v", win.all())
	}
}

func TestAutoCheckWaitsForAHubPath(t *testing.T) {
	defer func(a, b time.Duration) { autoCheckFirstDelay, autoCheckRetry = a, b }(autoCheckFirstDelay, autoCheckRetry)
	autoCheckFirstDelay, autoCheckRetry = 5*time.Millisecond, 5*time.Millisecond
	hub := &fakeHub{status: 200, body: map[string]any{"version": "2.0.0"}}
	win := &fakeWindow{}
	u := Setup(Deps{Hub: hub, Window: func() Window { return win }, AppVersion: "1.0.0", Platform: "win32"})
	defer u.Stop()
	time.Sleep(50 * time.Millisecond)
	if hub.calls != 0 {
		t.Fatalf("checked before a hub path was found")
	}
	hub.mu.Lock()
	hub.ready = true
	hub.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for len(win.all()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	if len(win.all()) != 1 || win.all()[0].channel != bridge.ChUpdateAvailable {
		t.Fatalf("sent %v", win.all())
	}
	if hub.calls != 1 {
		t.Fatalf("kept checking after an answer: %d", hub.calls)
	}
}

func TestDownloadOffMacOpensTheReleasePage(t *testing.T) {
	var opened []string
	hub := &fakeHub{status: 200, body: map[string]any{"version": "2.0.0", "releaseUrl": "https://github.com/pangeavpn/pangeavpn-app/releases/tag/v2.0.0"}}
	u := New(Deps{Hub: hub, AppVersion: "1.0.0", Platform: "win32", OpenExternal: func(url string) error { opened = append(opened, url); return nil },
		MacInstaller: func(context.Context, string, string) error { t.Fatal("installer on windows"); return nil }})
	if got := u.DownloadAppUpdate(context.Background()); got != (DownloadResult{Mode: "opened"}) {
		t.Fatalf("got %+v", got)
	}
	u.CheckForUpdates(context.Background())
	u.DownloadAppUpdate(context.Background())
	want := []string{FallbackReleaseURL, "https://github.com/pangeavpn/pangeavpn-app/releases/tag/v2.0.0"}
	if !reflect.DeepEqual(opened, want) {
		t.Fatalf("opened %v", opened)
	}
}

func macServer(t *testing.T, pkg []byte, sums string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "SHA256SUMS.txt"):
			_, _ = w.Write([]byte(sums))
		case strings.HasSuffix(r.URL.Path, ".pkg"):
			w.Header().Set("Content-Length", "4")
			for _, b := range pkg {
				_, _ = w.Write([]byte{b})
				w.(http.Flusher).Flush()
				time.Sleep(2 * time.Millisecond)
			}
		default:
			http.NotFound(w, r)
		}
	}))
}

// fetchVia sends every download to srv, recording the URLs asked for.
func fetchVia(srv *httptest.Server, urls *[]string) Fetcher {
	return func(ctx context.Context, url string) (*http.Response, error) {
		*urls = append(*urls, url)
		i := strings.LastIndex(url, "/")
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+url[i:], nil)
		return http.DefaultClient.Do(req)
	}
}

func TestMacInstallDownloadsVerifiesAndInstalls(t *testing.T) {
	pkg := []byte("pkg!")
	sum := sha256.Sum256(pkg)
	digest := hex.EncodeToString(sum[:])
	srv := macServer(t, pkg, strings.ToUpper(digest)+"  PangeaVPN-2.0.0-arm64.pkg\n")
	defer srv.Close()
	var urls []string
	win := &fakeWindow{}
	var installed []string
	tmp := t.TempDir()
	hub := &fakeHub{status: 200, body: map[string]any{"version": "2.0.0"}}
	u := New(Deps{
		Hub: hub, Window: func() Window { return win }, AppVersion: "1.0.0", Platform: "darwin", Arch: "arm64", TempDir: tmp,
		Fetch: fetchVia(srv, &urls),
		MacInstaller: func(_ context.Context, path, sha string) error {
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "pkg!" {
				t.Errorf("pkg at install: %q %v", data, err)
			}
			installed = append(installed, sha)
			return nil
		},
	})
	u.CheckForUpdates(context.Background())
	if got := u.DownloadAppUpdate(context.Background()); got != (DownloadResult{Mode: "installing"}) {
		t.Fatalf("got %+v", got)
	}
	if !reflect.DeepEqual(installed, []string{digest}) {
		t.Fatalf("installed %v", installed)
	}
	wantURLs := []string{
		"https://github.com/pangeavpn/pangeavpn-app/releases/download/v2.0.0/SHA256SUMS.txt",
		"https://github.com/pangeavpn/pangeavpn-app/releases/download/v2.0.0/PangeaVPN-2.0.0-arm64.pkg",
	}
	if !reflect.DeepEqual(urls, wantURLs) {
		t.Fatalf("urls %v", urls)
	}
	var progress []string
	for _, s := range win.all() {
		if s.channel == bridge.ChUpdateProgress {
			progress = append(progress, s.payload)
		}
	}
	want := []string{`{"phase":"downloading","percent":0}`, `{"phase":"downloading","percent":25}`, `{"phase":"downloading","percent":50}`,
		`{"phase":"downloading","percent":75}`, `{"phase":"downloading","percent":100}`, `{"phase":"installing"}`}
	if !reflect.DeepEqual(progress, want) {
		t.Fatalf("progress %v", progress)
	}
	// The temporary directory is gone.
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Fatalf("left behind %v", entries)
	}
	// A second press inside the grace window reports the install in flight.
	if got := u.DownloadAppUpdate(context.Background()); got != (DownloadResult{Mode: "installing"}) || len(installed) != 1 {
		t.Fatalf("second press: %+v", got)
	}
}

func TestMacInstallFallsBackOnAChecksumMismatch(t *testing.T) {
	srv := macServer(t, []byte("evil"), strings.Repeat("a", 64)+" *PangeaVPN-2.0.0-x64.pkg\n")
	defer srv.Close()
	var urls, opened []string
	var warned []string
	hub := &fakeHub{status: 200, body: map[string]any{"version": "2.0.0"}}
	u := New(Deps{
		Hub: hub, AppVersion: "1.0.0", Platform: "darwin", Arch: "x64", TempDir: t.TempDir(),
		Fetch:        fetchVia(srv, &urls),
		MacInstaller: func(context.Context, string, string) error { t.Fatal("installed a bad pkg"); return nil },
		OpenExternal: func(url string) error { opened = append(opened, url); return nil },
		Warnf:        func(f string, a ...any) { warned = append(warned, a[0].(string)) },
	})
	u.CheckForUpdates(context.Background())
	if got := u.DownloadAppUpdate(context.Background()); got != (DownloadResult{Mode: "opened", InstallFailed: true}) {
		t.Fatalf("got %+v", got)
	}
	if !reflect.DeepEqual(warned, []string{"the download does not match the release checksum"}) || !reflect.DeepEqual(opened, []string{FallbackReleaseURL}) {
		t.Fatalf("warned %v opened %v", warned, opened)
	}
	// A failure clears the grace window, so the user may try again at once.
	u.DownloadAppUpdate(context.Background())
	if len(opened) != 2 {
		t.Fatalf("retry did not run: %v", opened)
	}
}

func TestMacInstallWithNoChecksumListed(t *testing.T) {
	srv := macServer(t, []byte("pkg!"), "")
	defer srv.Close()
	var urls, warned []string
	hub := &fakeHub{status: 200, body: map[string]any{"version": "2.0.0"}}
	u := New(Deps{
		Hub: hub, AppVersion: "1.0.0", Platform: "darwin", Arch: "x64", TempDir: t.TempDir(), Fetch: fetchVia(srv, &urls),
		MacInstaller: func(context.Context, string, string) error { return nil },
		OpenExternal: func(string) error { return nil },
		Warnf:        func(f string, a ...any) { warned = append(warned, a[0].(string)) },
	})
	u.CheckForUpdates(context.Background())
	u.DownloadAppUpdate(context.Background())
	if !reflect.DeepEqual(warned, []string{"the release lists no checksum for PangeaVPN-2.0.0-x64.pkg"}) {
		t.Fatalf("warned %v", warned)
	}
}

func TestProgressJSON(t *testing.T) {
	data, _ := json.Marshal(UpdateProgress{Phase: "downloading"})
	if string(data) != `{"phase":"downloading","percent":null}` {
		t.Fatal(string(data))
	}
}

func TestRegisterHandlesTheChannels(t *testing.T) {
	bus := bridge.NewBus()
	hub := &fakeHub{status: 200, body: map[string]any{"version": "2.0.0"}}
	u := New(Deps{Hub: hub, AppVersion: "1.0.0", Platform: "linux", OpenExternal: func(string) error { return nil }})
	u.Register(bus)
	raw, err := bus.Invoke(context.Background(), bridge.ChCheckForUpdates)
	if err != nil || string(raw) != `{"version":"2.0.0","releaseNotes":"","available":true}` {
		t.Fatalf("%s %v", raw, err)
	}
	raw, err = bus.Invoke(context.Background(), bridge.ChDownloadAppUpdate)
	if err != nil || string(raw) != `{"mode":"opened"}` {
		t.Fatalf("%s %v", raw, err)
	}
	if raw, err = bus.Invoke(context.Background(), bridge.ChInstallUpdate); err != nil || string(raw) != "null" {
		t.Fatalf("%s %v", raw, err)
	}
}
