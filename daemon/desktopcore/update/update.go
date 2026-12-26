// Package update is the port of apps/desktop/src/main/autoUpdater.ts: the
// app's update check against the hub, the "update available" banner, and on
// macOS the in-place install of a release pkg through the root daemon.
//
// Every policy and flow decision stays here, line for line with the TS. What
// Electron did for it is an explicit dependency the native shell supplies
// (see Deps): the hub request, the window that hears the pushes, opening the
// release page, and the daemon install that quits and reopens the app. The
// download and its checksum check are plain HTTPS and SHA-256, done here; a
// shell may swap the HTTP fetch (Deps.Fetch) for its platform stack.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// LatestRoute is the hub route the check asks (TS: LATEST_ROUTE). The caller
// passes it through app.LatestReleaseRoute, as main.ts did.
const LatestRoute = "/api/desktop/latest"

// FallbackReleaseURL is opened when the hub named no safe release page.
const FallbackReleaseURL = "https://github.com/pangeavpn/pangeavpn-app/releases/latest"

const (
	checkTimeoutMs           = 8000
	manualCheckMinIntervalMs = 60_000
	// A pkg is ~150 MB; anything far beyond that is not one of ours.
	maxPackageBytes   = 1024 * 1024 * 1024
	maxChecksumsBytes = 64 * 1024
	// The install quits and reopens the app; one still running after this
	// has failed somewhere, and the user may try again.
	macInstallGraceMs = 10 * 60_000
	tempDirPrefix     = "pangeavpn-update-"
	packageFileMode   = 0o600
)

// Variables so tests can shorten them.
var (
	// The automatic check waits for ordinary app traffic to find a hub path,
	// so it never starts the path cascade on its own; it looks again on this
	// cadence.
	autoCheckFirstDelay = 15_000 * time.Millisecond
	autoCheckRetry      = 60_000 * time.Millisecond
	// Slow links are fine; a download that stops moving is not.
	downloadStall = 60_000 * time.Millisecond
)

// Hub is the hub as the updater sees it: sealed, anonymous, over the
// resolved path (TS: UpdateHub).
type Hub interface {
	// Ready is whether ordinary app traffic has already found a hub path.
	Ready() bool
	// FetchLatest asks the latest-release route. body is the decoded JSON
	// reply (nil for none).
	FetchLatest(ctx context.Context, timeoutMs float64) (status int, body any, err error)
}

// MacPackageInstaller has the root daemon verify and install a downloaded
// release pkg (TS: MacPackageInstaller). The daemon quits and reopens the app.
type MacPackageInstaller func(ctx context.Context, pkgPath, sha256 string) error

// Window is the main window's renderer, as webContents.send reached it.
// *bridge.Bus satisfies it.
type Window interface {
	Send(channel string, payload any) error
}

// Fetcher is net.fetch for a download: GET url, redirects followed, no cache.
type Fetcher func(ctx context.Context, url string) (*http.Response, error)

// Deps is everything Electron supplied.
type Deps struct {
	// Window is called at send time (not captured once) so a closed and
	// reopened main window still receives the banner. Nil result: no window
	// (or a destroyed one).
	Window func() Window
	// Hub answers the latest-release question.
	Hub Hub
	// MacInstaller installs a pkg in place; only used when Platform is darwin.
	MacInstaller MacPackageInstaller
	// AppVersion is app.getVersion().
	AppVersion string
	// Platform and Arch are process.platform and process.arch, in Node's
	// spelling ("darwin", "win32", "linux"; "arm64", "x64"). Empty: this process.
	Platform string
	Arch     string
	// TempDir is app.getPath("temp"). Empty: os.TempDir().
	TempDir string
	// OpenExternal is shell.openExternal.
	OpenExternal func(url string) error
	// Fetch downloads; nil uses net/http with the system trust store.
	Fetch Fetcher
	// Now is Date.now(); nil uses the wall clock.
	Now func() time.Time
	// Warnf is console.warn; nil uses log.Printf.
	Warnf func(format string, args ...any)
}

// LatestRelease is the hub's answer, cleaned up.
type LatestRelease struct {
	Version      string `json:"version"`
	TagName      string `json:"tagName"`
	ReleaseURL   string `json:"releaseUrl"`
	ReleaseNotes string `json:"releaseNotes"`
	PublishedAt  string `json:"publishedAt"`
	Prerelease   bool   `json:"prerelease"`
}

// UpdateAvailable is the updateAvailable push.
type UpdateAvailable struct {
	Version      string `json:"version"`
	ReleaseNotes string `json:"releaseNotes"`
	MacOnly      bool   `json:"macOnly"`
}

// CheckResult is what checkForUpdates answers: the renderer shows "update"
// or "you're on the latest" from Available, so the release policy lives in
// one place.
type CheckResult struct {
	Version      string `json:"version"`
	ReleaseNotes string `json:"releaseNotes"`
	Available    bool   `json:"available"`
}

// UpdateProgress is the updateProgress push: {phase:"downloading",
// percent: number|null} or {phase:"installing"}.
type UpdateProgress struct {
	Phase string
	// Percent is nil when the size is unknown; unused while installing.
	Percent *int
}

// MarshalJSON writes the TS union's shape.
func (p UpdateProgress) MarshalJSON() ([]byte, error) {
	if p.Phase == "installing" {
		return []byte(`{"phase":"installing"}`), nil
	}
	return json.Marshal(struct {
		Phase   string `json:"phase"`
		Percent *int   `json:"percent"`
	}{p.Phase, p.Percent})
}

// DownloadResult is what downloadAppUpdate answers. "installing": the pkg is
// going in and the app is about to be quit and reopened.
type DownloadResult struct {
	Mode          string `json:"mode"`
	InstallFailed bool   `json:"installFailed,omitempty"`
}

func isSafeReleaseURL(url string) bool {
	return app.IsSafeExternalURL(url)
}

func isNonEmptyString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok && s != ""
}

// field reads a property of a decoded JSON object (map or ordered object).
func field(data any, key string) any {
	switch d := data.(type) {
	case map[string]any:
		return d[key]
	case *clientkit.OrderedJSObject:
		v, _ := d.Get(key)
		return v
	case clientkit.JSObject:
		for _, p := range d {
			if p.Key == key {
				return p.Value
			}
		}
	}
	return nil
}

// ToLatestRelease turns an untrusted hub reply into a LatestRelease,
// discarding anything that isn't shaped right rather than trusting the
// server's types. Nil is the TS null.
func ToLatestRelease(data any) *LatestRelease {
	switch data.(type) {
	case map[string]any, *clientkit.OrderedJSObject, clientkit.JSObject:
	case []any:
		// An array is an object to typeof, with no such fields.
		return nil
	default:
		return nil
	}
	version, ok := isNonEmptyString(field(data, "version"))
	if !ok {
		return nil
	}
	releaseURL := FallbackReleaseURL
	if u, ok := isNonEmptyString(field(data, "releaseUrl")); ok && app.IsReleasePageFor(u, version) {
		releaseURL = u
	}
	tagName := version
	if t, ok := isNonEmptyString(field(data, "tagName")); ok {
		tagName = t
	}
	notes, _ := field(data, "releaseNotes").(string)
	published, _ := field(data, "publishedAt").(string)
	return &LatestRelease{
		Version:      version,
		TagName:      tagName,
		ReleaseURL:   releaseURL,
		ReleaseNotes: notes,
		PublishedAt:  published,
		Prerelease:   field(data, "prerelease") == true,
	}
}

func shouldOffer(release *LatestRelease, current string) bool {
	return app.ShouldOfferUpdate(release.Version, release.Prerelease, current)
}

// Updater is setupAutoUpdater's module state. Make one with Setup.
type Updater struct {
	deps Deps

	mu                  sync.Mutex
	latestRelease       *LatestRelease
	checkDone           bool
	autoCheckTimer      *time.Timer
	manualCheckInFlight chan struct{}
	lastManualCheckAt   float64
	installMacPackage   MacPackageInstaller
	macInstallStartedAt float64
	stopped             bool
}

// NodePlatform is process.platform for this build.
func NodePlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	}
	return runtime.GOOS
}

// NodeArch is process.arch for this build.
func NodeArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	}
	return runtime.GOARCH
}

// New fills the defaults without scheduling anything; Setup is New plus the
// first automatic check.
func New(deps Deps) *Updater {
	if deps.Platform == "" {
		deps.Platform = NodePlatform()
	}
	if deps.Arch == "" {
		deps.Arch = NodeArch()
	}
	if deps.TempDir == "" {
		deps.TempDir = os.TempDir()
	}
	if deps.Fetch == nil {
		deps.Fetch = defaultFetch
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.Warnf == nil {
		deps.Warnf = log.Printf
	}
	if deps.Window == nil {
		deps.Window = func() Window { return nil }
	}
	u := &Updater{deps: deps}
	if deps.Platform == "darwin" {
		u.installMacPackage = deps.MacInstaller
	}
	return u
}

// Setup is setupAutoUpdater without the ipcMain registration (see
// Register): it schedules the first automatic check.
func Setup(deps Deps) *Updater {
	u := New(deps)
	u.scheduleAutoCheck(autoCheckFirstDelay)
	return u
}

// Register handles the three update channels on bus, as setupAutoUpdater's
// ipcMain.handle calls did.
func (u *Updater) Register(bus *bridge.Bus) {
	bus.MustHandle(bridge.ChCheckForUpdates, func(ctx context.Context, _ []json.RawMessage) (any, error) {
		if r := u.CheckForUpdates(ctx); r != nil {
			return r, nil
		}
		return nil, nil
	})
	bus.MustHandle(bridge.ChDownloadAppUpdate, func(ctx context.Context, _ []json.RawMessage) (any, error) {
		return u.DownloadAppUpdate(ctx), nil
	})
	bus.MustHandle(bridge.ChInstallUpdate, func(context.Context, []json.RawMessage) (any, error) {
		u.InstallUpdate()
		return nil, nil
	})
}

// Stop cancels the automatic check (the TS timer was unref'd and died with
// the process; a Go core may outlive its window).
func (u *Updater) Stop() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.stopped = true
	if u.autoCheckTimer != nil {
		u.autoCheckTimer.Stop()
		u.autoCheckTimer = nil
	}
}

func (u *Updater) nowMs() float64 {
	return float64(u.deps.Now().UnixMilli())
}

func (u *Updater) isMacOnlyRelease() bool {
	return u.deps.Platform == "darwin"
}

func (u *Updater) fetchLatest(ctx context.Context) *LatestRelease {
	if u.deps.Hub == nil {
		return nil
	}
	status, body, err := u.deps.Hub.FetchLatest(ctx, checkTimeoutMs)
	if err != nil || status != 200 {
		return nil
	}
	return ToLatestRelease(body)
}

func (u *Updater) send(channel string, payload any) {
	win := u.deps.Window()
	if win == nil {
		return
	}
	_ = win.Send(channel, payload)
}

func (u *Updater) performCheck(ctx context.Context) {
	data := u.fetchLatest(ctx)
	if data == nil {
		return
	}
	u.mu.Lock()
	u.checkDone = true
	u.latestRelease = data
	u.mu.Unlock()
	win := u.deps.Window()
	if win == nil {
		return
	}
	if shouldOffer(data, u.deps.AppVersion) {
		_ = win.Send(bridge.ChUpdateAvailable, UpdateAvailable{
			Version:      data.Version,
			ReleaseNotes: data.ReleaseNotes,
			MacOnly:      u.isMacOnlyRelease(),
		})
	} else {
		_ = win.Send(bridge.ChUpdateNotAvailable, nil)
	}
}

func (u *Updater) scheduleAutoCheck(delay time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped {
		return
	}
	u.autoCheckTimer = time.AfterFunc(delay, func() {
		u.mu.Lock()
		u.autoCheckTimer = nil
		done := u.checkDone
		u.mu.Unlock()
		if !done && u.deps.Hub != nil && u.deps.Hub.Ready() {
			u.performCheck(context.Background())
		}
		u.mu.Lock()
		done = u.checkDone
		u.mu.Unlock()
		if !done {
			u.scheduleAutoCheck(autoCheckRetry)
		}
	})
}

func (u *Updater) checkResult() *CheckResult {
	u.mu.Lock()
	release := u.latestRelease
	u.mu.Unlock()
	if release == nil {
		return nil
	}
	return &CheckResult{
		Version:      release.Version,
		ReleaseNotes: release.ReleaseNotes,
		Available:    shouldOffer(release, u.deps.AppVersion),
	}
}

// CheckForUpdates is the checkForUpdates handler: a manual check, rate
// limited, joined when one is already running. Nil is the TS null.
func (u *Updater) CheckForUpdates(ctx context.Context) *CheckResult {
	u.mu.Lock()
	if inFlight := u.manualCheckInFlight; inFlight != nil {
		u.mu.Unlock()
		<-inFlight
		return u.checkResult()
	}
	now := u.nowMs()
	if now-u.lastManualCheckAt < manualCheckMinIntervalMs {
		u.mu.Unlock()
		return u.checkResult()
	}
	u.lastManualCheckAt = now
	inFlight := make(chan struct{})
	u.manualCheckInFlight = inFlight
	u.mu.Unlock()

	// Like the TS promise, the check outlives a caller that stops waiting,
	// and the next caller joins it.
	u.performCheck(context.WithoutCancel(ctx))

	u.mu.Lock()
	u.manualCheckInFlight = nil
	u.mu.Unlock()
	close(inFlight)
	return u.checkResult()
}

func (u *Updater) openReleasePage() {
	u.mu.Lock()
	var url string
	if u.latestRelease != nil {
		url = u.latestRelease.ReleaseURL
	}
	u.mu.Unlock()
	if url == "" || !isSafeReleaseURL(url) {
		url = FallbackReleaseURL
	}
	if u.deps.OpenExternal != nil {
		_ = u.deps.OpenExternal(url)
	}
}

// DownloadAppUpdate is the downloadAppUpdate handler. macOS installs in
// place through the daemon; anything that goes wrong falls back to the
// release page, so an update is never a dead end.
func (u *Updater) DownloadAppUpdate(ctx context.Context) DownloadResult {
	u.mu.Lock()
	release := u.latestRelease
	installer := u.installMacPackage
	if installer != nil && release != nil && shouldOffer(release, u.deps.AppVersion) {
		if u.nowMs()-u.macInstallStartedAt < macInstallGraceMs {
			u.mu.Unlock()
			return DownloadResult{Mode: "installing"}
		}
		u.macInstallStartedAt = u.nowMs()
		u.mu.Unlock()
		if err := u.installMacUpdate(context.WithoutCancel(ctx), release, installer); err != nil {
			u.mu.Lock()
			u.macInstallStartedAt = 0
			u.mu.Unlock()
			u.deps.Warnf("in-app update failed: %s", err.Error())
			u.openReleasePage()
			return DownloadResult{Mode: "opened", InstallFailed: true}
		}
		return DownloadResult{Mode: "installing"}
	}
	u.mu.Unlock()
	u.openReleasePage()
	return DownloadResult{Mode: "opened"}
}

// InstallUpdate is the installUpdate handler. Nothing to do: macOS installs
// from DownloadAppUpdate, everything else updates from the release page.
func (u *Updater) InstallUpdate() {}

func (u *Updater) sendProgress(progress UpdateProgress) {
	u.send(bridge.ChUpdateProgress, progress)
}

// stallTimer cancels a download that stops moving; every read restarts it,
// so a slow download keeps going and a dead one gives up instead of hanging
// the update forever.
type stallTimer struct {
	timer *time.Timer
}

func (s *stallTimer) touch() { s.timer.Reset(downloadStall) }
func (s *stallTimer) done()  { s.timer.Stop() }

func (u *Updater) fetchWithStallTimeout(ctx context.Context, url string) (*http.Response, *stallTimer, context.CancelFunc, error) {
	ctx, cancel := context.WithCancel(ctx)
	st := &stallTimer{timer: time.AfterFunc(downloadStall, cancel)}
	response, err := u.deps.Fetch(ctx, url)
	if err != nil {
		st.done()
		cancel()
		return nil, nil, nil, err
	}
	return response, st, cancel, nil
}

func (u *Updater) fetchChecksums(ctx context.Context, url string) (string, error) {
	response, st, cancel, err := u.fetchWithStallTimeout(ctx, url)
	if err != nil {
		return "", err
	}
	defer cancel()
	defer st.done()
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return "", fmt.Errorf("checksums download failed (HTTP %d)", response.StatusCode)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	text := clientkit.JSDecodeUTF8(body)
	if clientkit.JSLength(text) > maxChecksumsBytes {
		return "", errors.New("checksums file is too large")
	}
	return text, nil
}

const (
	noPercentYet  = -1
	percentIsNull = -2
)

func (u *Updater) downloadPackage(ctx context.Context, url, dest string) (digest string, err error) {
	file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, packageFileMode)
	if err != nil {
		return "", err
	}
	defer func() {
		// A close that fails may not have written everything: the digest
		// would be of bytes the file does not hold.
		if closeErr := file.Close(); closeErr != nil && err == nil {
			digest, err = "", closeErr
		}
	}()
	response, st, cancel, err := u.fetchWithStallTimeout(ctx, url)
	if err != nil {
		return "", err
	}
	defer cancel()
	defer st.done()
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 || response.Body == nil {
		return "", fmt.Errorf("download failed (HTTP %d)", response.StatusCode)
	}
	// Number(content-length) || 0
	total := clientkit.JSNumber(response.Header.Get("Content-Length"))
	if math.IsNaN(total) || response.Header.Get("Content-Length") == "" {
		total = 0
	}
	if total > maxPackageBytes {
		return "", errors.New("download is too large")
	}
	hash := sha256.New()
	received := 0.0
	lastPercent := noPercentYet
	buf := make([]byte, 64*1024)
	for {
		n, readErr := response.Body.Read(buf)
		if n > 0 {
			st.touch()
			received += float64(n)
			if received > maxPackageBytes {
				return "", errors.New("download is too large")
			}
			hash.Write(buf[:n])
			if _, err := file.Write(buf[:n]); err != nil {
				return "", err
			}
			percent := percentIsNull
			if total > 0 {
				percent = int(math.Min(100, math.Floor(received*100/total)))
			}
			if percent != lastPercent {
				lastPercent = percent
				var p *int
				if percent != percentIsNull {
					v := percent
					p = &v
				}
				u.sendProgress(UpdateProgress{Phase: "downloading", Percent: p})
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// installMacUpdate: the daemon copies the pkg into a root-only directory
// before answering, so the download can go as soon as it does, whatever the
// outcome.
func (u *Updater) installMacUpdate(ctx context.Context, release *LatestRelease, installer MacPackageInstaller) error {
	asset := app.MacPackageAssetFor(release.Version, u.deps.Arch)
	if asset == nil || installer == nil {
		return errors.New("no macOS installer for this release")
	}
	checksums, err := u.fetchChecksums(ctx, asset.ChecksumsURL)
	if err != nil {
		return err
	}
	want, ok := app.ExpectedDigest(checksums, asset.Name)
	if !ok || want == "" {
		return fmt.Errorf("the release lists no checksum for %s", asset.Name)
	}
	dir, err := os.MkdirTemp(u.deps.TempDir, tempDirPrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	pkgPath := filepath.Join(dir, asset.Name)
	zero := 0
	u.sendProgress(UpdateProgress{Phase: "downloading", Percent: &zero})
	got, err := u.downloadPackage(ctx, asset.URL, pkgPath)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("the download does not match the release checksum")
	}
	u.sendProgress(UpdateProgress{Phase: "installing"})
	return installer(ctx, pkgPath, want)
}

var downloadClient = &http.Client{}

func defaultFetch(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-store")
	return downloadClient.Do(req)
}
