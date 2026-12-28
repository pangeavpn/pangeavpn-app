package mainproc

// What the differential replay cannot reach, because main.ts's recorder had
// no way to make it happen (a key press inside the page, the page asking for
// a new window, the panic wipe's own actions, the updater's callbacks) or
// because the replay drives the loop by hand (IPC arriving over the bus).
// Each test checks the port against main.ts as written.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
)

// unitWorld is a booted win32 main process on the replay's fakes, settled.
func unitWorld(t *testing.T, platform string) (*diffWorld, *Main, Deps) {
	t.Helper()
	sc := &diffScenario{
		Name:       t.Name(),
		Platform:   platform,
		Argv:       []string{"/app/PangeaVPN.exe"},
		Env:        map[string]string{},
		IsPackaged: true,
		OSLocale:   "en-US",
		Random:     []float64{0.5},
		Paths: map[string]string{
			"userState": "/state", "appSupport": "/support", "appData": "/appData", "userData": "/appData/PangeaVPN",
			"logs": "/appData/PangeaVPN/logs", "crashDumps": "/appData/PangeaVPN/Crashpad", "home": "/home",
		},
		Resources: map[string]string{"windowsAppIcon": "/res/icon.ico", "trayIcon": "/res/tray.png", "connectedTrayIcon": "/res/tray-connected.png"},
		Rules: map[string][]diffReply{
			"daemon.getStatus": {{Value: json.RawMessage(`{"state":"DISCONNECTED","detail":"idle","killSwitchActive":false}`)}},
		},
	}
	w := newDiffWorld(sc)
	d := w.deps()
	m := New(d)
	m.Start()
	w.loop.Advance(time.Second)
	w.events = nil
	return w, m, d
}

func (w *diffWorld) calls() []string {
	var out []string
	for _, e := range w.events {
		ev := e.(map[string]any)
		raw, _ := json.Marshal(ev["args"])
		name, _ := ev["fn"].(string)
		if ev["e"] == "host" {
			name = "host." + ev["call"].(string)
		}
		if ev["e"] == "log" {
			name, raw = "log."+ev["level"].(string), []byte(ev["text"].(string))
		}
		out = append(out, name+" "+string(raw))
	}
	return out
}

func (w *diffWorld) has(t *testing.T, want ...string) {
	t.Helper()
	got := w.calls()
	i := 0
	for _, c := range got {
		if i < len(want) && c == want[i] {
			i++
		}
	}
	if i < len(want) {
		t.Fatalf("missing %q in order; calls:\n  %s", want[i], strings.Join(got, "\n  "))
	}
}

func (w *diffWorld) lacks(t *testing.T, prefix string) {
	t.Helper()
	for _, c := range w.calls() {
		if strings.HasPrefix(c, prefix) {
			t.Fatalf("unexpected %q", c)
		}
	}
}

func (w *diffWorld) send(kind string, data map[string]any) {
	w.dispatch(kind, data)
	w.loop.RunPending()
}

// before-input-event: Ctrl+H hides, Ctrl+Q quits, anything else (or macOS,
// where the menu's accelerators do it) is the page's.
func TestWindowKeysHideAndQuit(t *testing.T) {
	w, _, _ := unitWorld(t, "win32")
	w.send(host.EventWindowKey, map[string]any{"key": "h", "control": true, "shift": true})
	w.send(host.EventWindowKey, map[string]any{"key": "h", "control": true, "type": "keyUp"})
	w.lacks(t, "host.hideWindow")
	w.send(host.EventWindowKey, map[string]any{"key": "H", "control": true})
	w.loop.Advance(time.Second)
	w.has(t, "host.hideWindow []")
	w.send(host.EventWindowKey, map[string]any{"key": "q", "control": true})
	w.has(t, "host.quit []")

	mac, _, _ := unitWorld(t, "darwin")
	mac.send(host.EventWindowKey, map[string]any{"key": "q", "control": true})
	mac.lacks(t, "host.quit")
}

// setWindowOpenHandler: a safe link opens in the browser, nothing else does,
// and the page never gets a window.
func TestWindowOpenOpensOnlySafeLinks(t *testing.T) {
	w, _, _ := unitWorld(t, "win32")
	w.send(host.EventWindowOpen, map[string]any{"url": "javascript:alert(1)"})
	w.send(host.EventWindowOpen, map[string]any{"url": "file:///C:/Windows/notepad.exe"})
	w.lacks(t, "host.openExternal")
	w.send(host.EventWindowOpen, map[string]any{"url": "https://pangeavpn.org/help"})
	w.has(t, `host.openExternal ["https://pangeavpn.org/help"]`)
}

// The panic wipe's actions, as triggerPanicWipe handed them to
// performPanicWipe.
func TestPanicWipeActions(t *testing.T) {
	w, m, _ := unitWorld(t, "win32")
	var actions store.PanicWipeActions
	m.d.PanicWipe = func(_ store.PanicWipeContext, a store.PanicWipeActions) error {
		actions = a
		return nil
	}
	w.loop.Post(func() { m.spawn(m.triggerPanicWipe) })
	w.loop.RunPending()
	if actions.LowerLock == nil {
		t.Fatal("performPanicWipe was not called")
	}
	w.events = nil
	w.sc.Rules["daemon.clearKillSwitch"] = []diffReply{{Error: &diffErrSpec{Name: "Error", Message: "no kill switch"}}}
	w.loop.Post(func() {
		_ = actions.LowerLock()
		_ = actions.RequestDaemonUninstall(4242)
		_ = actions.StopDaemonProcess()
		_ = actions.RemoveLoginItem()
		_ = actions.RemovePath("/appData/PangeaVPN")
		_ = actions.SpawnDetached("cmd.exe", []string{"/c", "rmdir"})
		_ = actions.Notify(store.PanicPhase("start"))
		_ = actions.Logf("panic wipe: removed /appData/PangeaVPN")
		_ = actions.Quit()
	})
	w.loop.RunPending()
	w.has(t,
		`daemon.disconnect [{"reason":"panic-wipe"}]`,
		`daemon.clearKillSwitch []`,
		`log.warn panic wipe: clear kill switch failed no kill switch`,
		`daemon.selfUninstall [4242]`,
		`daemonProcess.stop []`,
		`loginItem.setEnabled [false]`,
		`fs.rm ["/appData/PangeaVPN"]`,
		`spawnDetached ["cmd.exe",["/c","rmdir"]]`,
	)
	w.has(t, `log.warn panic wipe: removed /appData/PangeaVPN`)
	notified := false
	for _, c := range w.calls() {
		notified = notified || strings.HasPrefix(c, "host.showNotification")
	}
	if !notified {
		t.Fatal("no panic notification")
	}
	w.lacks(t, "host.quit")
	w.loop.Advance(1199 * time.Millisecond)
	w.lacks(t, "host.quit")
	w.loop.Advance(time.Millisecond)
	w.has(t, "host.quit []")
}

// Behind a lock after a restart, settings.json is all that knows an edge's address.
func TestCdnEdgesSurviveARestart(t *testing.T) {
	w, m, _ := unitWorld(t, "win32")
	w.apiHooks["onCdnEdgesChanged"](json.RawMessage(`{"a.cdn.example":{"ip":"104.16.1.1","at":1700000000000}}`))
	w.loop.Advance(time.Second)
	stored := decodeOrdered(json.RawMessage(w.vfs["/state/settings.json"]))
	w.events = nil
	w.loop.Post(func() { m.applyPersistedSettings(stored) })
	w.loop.RunPending()
	w.has(t, `api.setCachedCdnEdges [{"a.cdn.example":{"at":1700000000000,"ip":"104.16.1.1"}}]`)
}

// setupAutoUpdater's resolvers: the window, the hub path, the latest
// release over the anonymous hub request, and the daemon's installer.
func TestUpdaterCallbacks(t *testing.T) {
	sc := &diffScenario{Platform: "win32", Random: []float64{0.5}, OSLocale: "en-US",
		Paths: map[string]string{"userState": "/state", "logs": "/logs"}, Resources: map[string]string{}}
	w := newDiffWorld(sc)
	d := w.deps()
	var (
		window      func() bool
		hubReady    func() bool
		fetchLatest func(context.Context, float64) (int, any, error)
		install     func(context.Context, string, string) error
	)
	d.Updater = updaterFunc(func(a func() bool, b func() bool, c func(context.Context, float64) (int, any, error), e func(context.Context, string, string) error) {
		window, hubReady, fetchLatest, install = a, b, c, e
	})
	m := New(d)
	m.Start()
	w.loop.RunPending()
	if window == nil {
		t.Fatal("setupAutoUpdater was not called")
	}
	if !window() || hubReady() {
		t.Fatalf("window %v hubReady %v", window(), hubReady())
	}
	w.events = nil
	status, _, err := fetchLatest(context.Background(), 15000)
	if err != nil || status != 200 {
		t.Fatalf("fetchLatest %d %v", status, err)
	}
	if err := install(context.Background(), `C:\update.msi`, "abc"); err != nil {
		t.Fatal(err)
	}
	w.has(t, `api.anonymousRequest ["GET","`+latestReleaseRoute("1.2.3")+`"]`, `daemon.installUpdate ["C:\\update.msi","abc"]`)
}

type updaterFunc func(func() bool, func() bool, func(context.Context, float64) (int, any, error), func(context.Context, string, string) error)

func (f updaterFunc) Setup(a func() bool, b func() bool, c func(context.Context, float64) (int, any, error), d func(context.Context, string, string) error) {
	f(a, b, c, d)
}

// IPC arriving over the bus: the handler runs on a real loop, its awaited
// calls run off it, and the reply (or Electron's wording of the rejection)
// comes back to the caller.
func TestInvokeOverTheBus(t *testing.T) {
	sc := &diffScenario{Platform: "win32", Random: []float64{0.5}, OSLocale: "en-US",
		Paths:     map[string]string{"userState": "/state", "appData": "/appData"},
		Resources: map[string]string{},
		Files:     map[string]string{"/appData/pangeavpn-desktop/remembered-account.dat": "secret:1234567890123456"},
	}
	w := newDiffWorld(sc)
	d := w.deps()
	d.Loop = loop.New()
	d.Inline = false
	m := New(d)
	registered := make(chan struct{})
	m.loop.Post(func() {
		m.registerIpcHandlers()
		close(registered)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.loop.Run(ctx)
	<-registered

	call := func(channel string, args ...any) (string, error) {
		raw, err := d.Bus.Invoke(ctx, channel, args...)
		return string(raw), err
	}
	if v, err := call("app:getAppVersion"); err != nil || v != `"1.2.3"` {
		t.Fatalf("getAppVersion %s %v", v, err)
	}
	if v, err := call("auth:getRememberedAccountNumber"); err != nil || v != `"1234567890123456"` {
		t.Fatalf("getRememberedAccountNumber %s %v", v, err)
	}
	if _, err := call("settings:setIconAccent", "neon"); err == nil ||
		err.Error() != "Error invoking remote method 'settings:setIconAccent': Error: unknown accent" {
		t.Fatalf("setIconAccent %v", err)
	}
	if v, err := call("settings:getLocale"); err != nil || v != `"system"` {
		t.Fatalf("getLocale %s %v", v, err)
	}
}
