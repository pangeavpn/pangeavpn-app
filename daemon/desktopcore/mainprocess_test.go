package desktopcore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonproc"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/mainproc"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
)

type idleDaemonProcess struct{}

func (idleDaemonProcess) EnsureRunning(context.Context, daemonproc.EnsureOptions) error { return nil }
func (idleDaemonProcess) RestartElevated(context.Context, func()) error                 { return nil }
func (idleDaemonProcess) Stop()                                                         {}
func (idleDaemonProcess) DaemonTokenUnreadable() bool                                   { return false }

type memLoginItem struct{ on bool }

func (l *memLoginItem) SetEnabled(on bool) error { l.on = on; return nil }
func (l *memLoginItem) IsEnabled() (bool, error) { return l.on, nil }

type noUpdater struct{}

func (noUpdater) Setup(func() bool, func() bool, func(context.Context, float64) (int, any, error),
	func(context.Context, string, string) error) {
}

// shellStub drains the core's events like a shell: it answers every host
// call that needs an answer with a default and remembers what it saw.
type shellStub struct {
	mu     sync.Mutex
	calls  []string
	events []string
}

func (s *shellStub) run(c *Core, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		raw := c.NextEvent(20 * time.Millisecond)
		if raw == nil {
			continue
		}
		var ev struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		_ = json.Unmarshal(raw, &ev)
		s.mu.Lock()
		s.events = append(s.events, ev.Type)
		s.mu.Unlock()
		if ev.Type != "host.call" {
			continue
		}
		var call host.Call
		_ = json.Unmarshal(ev.Data, &call)
		s.mu.Lock()
		s.calls = append(s.calls, call.Method)
		s.mu.Unlock()
		if call.ID == 0 {
			continue
		}
		answers := map[string]any{
			"windowState": host.WindowState{Exists: true}, "trayBounds": host.Rect{},
			"primaryDisplay": host.Display{}, "allDisplays": []host.Display{}, "cursorScreenPoint": host.Point{},
			"notificationsSupported": true, "locale": "en-US", "isShortcutRegistered": false, "dockVisible": false,
		}
		result, _ := json.Marshal(answers[call.Method])
		args, _ := json.Marshal(host.Reply{ID: call.ID, Result: result})
		c.Call("host.reply", args)
	}
}

func (s *shellStub) saw(method string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.calls {
		if m == method {
			return true
		}
	}
	return false
}

func TestAppReadyStartsTheMainProcessOverATemporaryProfile(t *testing.T) {
	srv := fakeDaemon(t, nil, nil)
	profile := t.TempDir()
	c := New(Options{DaemonURL: srv.URL, TokenPaths: writeTokens(t, goodToken), Version: "9.9.9", UserData: profile})
	defer c.Close()
	login := &memLoginItem{}
	c.mainHost = func(h platform.Host) platform.Host {
		h.AppData, h.Home, h.Temp = profile, profile, profile
		h.Getenv = func(string) (string, bool) { return "", false }
		return h
	}
	c.mainDeps = func(d *mainproc.Deps) {
		d.DaemonProcess = idleDaemonProcess{}
		d.LoginItem = login
		d.Updater = noUpdater{}
		d.Paths.LegacyStateFile = func(string) (string, bool) { return "", false }
		d.Log = func(mainproc.LogLevel, []any) {}
	}
	shell := &shellStub{}
	stop := make(chan struct{})
	defer close(stop)
	go shell.run(c, stop)

	reply := c.Call("app.ready", []byte(`{"argv":["pangeavpn"],"isPackaged":false}`))
	if string(reply) != `{"ok":true,"result":{"started":true}}` {
		t.Fatalf("app.ready: %s", reply)
	}
	if again := c.Call("app.ready", nil); string(again) != `{"ok":true,"result":{"started":false}}` {
		t.Fatalf("second app.ready: %s", again)
	}

	// boot() registers the IPC handlers once settings are read.
	deadline := time.Now().Add(10 * time.Second)
	for !c.Bus().Handled("settings:getLockdown") {
		if time.Now().After(deadline) {
			t.Fatalf("the IPC handlers were never registered; calls %v events %v", shell.calls, shell.events)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := string(c.Call("settings:getLockdown", []byte(`[]`))); got != `{"ok":true,"result":false}` {
		t.Fatalf("getLockdown: %s", got)
	}
	if got := string(c.Call("settings:setLocale", []byte(`["de"]`))); got != `{"ok":true,"result":null}` {
		t.Fatalf("setLocale: %s", got)
	}
	// settings.json lands in the temporary profile, never the real one.
	matches, _ := filepath.Glob(filepath.Join(profile, "*", "settings.json"))
	if len(matches) != 1 {
		t.Fatalf("settings.json files %v", matches)
	}
	settings, err := os.ReadFile(matches[0])
	if err != nil || !strings.Contains(string(settings), `"locale": "de"`) {
		t.Fatalf("settings.json %q %v", settings, err)
	}
	// No icons ship with a test binary, so there is no tray; the window is up.
	for !shell.saw("showWindow") {
		if time.Now().After(deadline) {
			t.Fatal("the window was never shown")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"setAppUserModelId", "installSecurityGuards", "setApplicationMenu", "createWindow"} {
		if !shell.saw(want) {
			t.Errorf("no %s call", want)
		}
	}
}

func TestAppReadyDoesNothingWhenTheMainProcessIsOff(t *testing.T) {
	c := New(Options{NoMainProcess: true})
	defer c.Close()
	if got := string(c.Call("app.ready", nil)); got != `{"ok":true,"result":{"started":false}}` {
		t.Fatalf("app.ready: %s", got)
	}
	if c.Bus().Handled("daemon:getStatus") {
		t.Fatal("handlers registered with the main process off")
	}
}
