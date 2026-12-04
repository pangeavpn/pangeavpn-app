package uisession

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

// uiThread is the test's UI thread: posted functions run on it in order.
type uiThread struct {
	mu     sync.Mutex
	closed bool
	ch     chan func()
}

func newUIThread(t *testing.T) *uiThread {
	u := &uiThread{ch: make(chan func(), 1024)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for fn := range u.ch {
			fn()
		}
	}()
	t.Cleanup(func() {
		u.mu.Lock()
		u.closed = true
		close(u.ch)
		u.mu.Unlock()
		<-done
	})
	return u
}

// post drops functions posted after the test ended (the pump may still
// be draining an event).
func (u *uiThread) post(fn func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.closed {
		u.ch <- fn
	}
}

// sync runs fn on the UI thread and waits for it.
func (u *uiThread) sync(fn func()) {
	done := make(chan struct{})
	u.post(func() { fn(); close(done) })
	<-done
}

// until polls cond on the UI thread.
func (u *uiThread) until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var ok bool
		u.sync(func() { ok = cond() })
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func previewSession(t *testing.T, query string) (*Session, *uiThread) {
	t.Helper()
	core := desktopcore.New(desktopcore.Options{DaemonURL: "http://127.0.0.1:1", UserData: t.TempDir()})
	u := newUIThread(t)
	s := New(core, u.post)
	stop := make(chan struct{})
	go s.Run(stop)
	var err error
	u.sync(func() { err = s.Start(StartOptions{Preview: &query, OSLocale: "en-US"}) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.Close()
		close(stop)
		core.Close()
	})
	return s, u
}

func TestPreviewTreeFollowsThePresenter(t *testing.T) {
	s, u := previewSession(t, "state=CONNECTED")
	u.until(t, "connected body", func() bool {
		b := s.Document().Body()
		return b != nil && b.Attr("data-state") == "CONNECTED"
	})
	u.until(t, "headline", func() bool {
		h := s.Document().Get("heroHeadline")
		return h != nil && strings.Contains(h.TrimmedText(), "whole")
	})

	// Input goes back as ui.event and comes back as a patch.
	u.sync(func() { s.ClickID("menuBtn") })
	u.until(t, "menu open", func() bool {
		m := s.Document().Get("menuDropdown")
		return m != nil && m.Has("open")
	})

	// A "." id clicks the first element with the class (the sign-in
	// screen's theme toggle comes first in index.html).
	u.sync(func() { s.ClickID(".theme-toggle") })
	u.until(t, "light theme", func() bool {
		b := s.Document().Body()
		return b != nil && b.Attr("data-theme") == "light"
	})
}

func TestPreviewStepsTypeAndClick(t *testing.T) {
	s, u := previewSession(t, "auth=0&login=limit")
	u.until(t, "sign-in", func() bool {
		n := s.Document().Get("loginTokenInput")
		return n != nil && !n.HiddenInTree()
	})
	var scroll string
	u.sync(func() {
		s.PreviewStep("_")
		s.PreviewStep("loginTokenInput=ABCD-EFGH-JKMN-PQRS")
		scroll = s.PreviewStep("scroll:SettingsPane")
	})
	if scroll != "SettingsPane" {
		t.Errorf("scroll %q", scroll)
	}
	u.until(t, "typed", func() bool { return s.Document().Get("loginTokenInput").ValueOr("") == "ABCD-EFGH-JKMN-PQRS" })
	u.sync(func() { s.PreviewStep("loginScreenBtn") })
	u.until(t, "device limit", func() bool {
		n := s.Document().Get("deviceLimitScreen")
		return n != nil && !n.Hidden
	})
}

func TestOnChangeSeesEverySnapshotAndPatch(t *testing.T) {
	core := desktopcore.New(desktopcore.Options{DaemonURL: "http://127.0.0.1:1", UserData: t.TempDir()})
	defer core.Close()
	u := newUIThread(t)
	s := New(core, u.post)
	var mu sync.Mutex
	var replaced, patches int
	s.OnChange(func(c uitree.Change) {
		mu.Lock()
		defer mu.Unlock()
		if c.Replaced {
			replaced++
		} else {
			patches++
		}
	})
	stop := make(chan struct{})
	defer close(stop)
	go s.Run(stop)
	q := "state=DISCONNECTED"
	u.sync(func() {
		if err := s.Start(StartOptions{Preview: &q}); err != nil {
			t.Error(err)
		}
	})
	u.until(t, "a patch", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return replaced == 1 && patches > 0
	})
	_ = s.Close()
}

// fakeCore scripts events and records calls.
type fakeCore struct {
	mu     sync.Mutex
	events [][]byte
	calls  []string
	snap   string
}

func (f *fakeCore) Call(method string, args []byte) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method+" "+string(args))
	switch method {
	case "ui.snapshot", "ui.start":
		return []byte(`{"ok":true,"result":` + f.snap + `}`)
	}
	return []byte(`{"ok":true}`)
}

func (f *fakeCore) NextEvent(time.Duration) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.events) == 0 {
		time.Sleep(time.Millisecond)
		return nil
	}
	ev := f.events[0]
	f.events = f.events[1:]
	return ev
}

func (f *fakeCore) push(raw string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, []byte(raw))
}

func (f *fakeCore) called() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func node(nid int, id, text string) string {
	return `{"nid":` + itoa(nid) + `,"key":"#` + id + `","tag":"p","id":"` + id + `","children":[` + itoa(nid+100) + `]},` +
		`{"nid":` + itoa(nid+100) + `,"key":"#` + id + `/#text:0","tag":"#text","text":"` + text + `"}`
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestStalePatchesAreDroppedAndGapsResnapshot(t *testing.T) {
	f := &fakeCore{snap: `{"rev":5,"root":1,"nodes":[{"nid":1,"key":"","tag":"html","children":[2]},` + node(2, "msg", "five") + `]}`}
	u := newUIThread(t)
	s := New(f, u.post)
	u.sync(func() {
		if err := s.Start(StartOptions{}); err != nil {
			t.Error(err)
		}
	})
	stop := make(chan struct{})
	defer close(stop)
	go s.Run(stop)

	// Queued before the snapshot: dropped.
	f.push(`{"type":"ui.patch","data":{"rev":4,"root":1,"nodes":[` + node(2, "msg", "four") + `]}}`)
	// Next in line: applied.
	f.push(`{"type":"ui.patch","data":{"rev":6,"root":1,"nodes":[` + node(2, "msg", "six") + `]}}`)
	u.until(t, "rev 6", func() bool { return s.Document().Get("msg").TextContent() == "six" })

	// Rev 7 was lost: rev 8 triggers a snapshot (rev 7), then applies.
	f.mu.Lock()
	f.snap = `{"rev":7,"root":1,"nodes":[{"nid":1,"key":"","tag":"html","children":[2]},` + node(2, "msg", "seven") + `]}`
	f.mu.Unlock()
	f.push(`{"type":"ui.patch","data":{"rev":8,"root":1,"nodes":[` + node(2, "msg", "eight") + `]}}`)
	u.until(t, "rev 8 after the resync", func() bool {
		return s.Document().Rev() == 8 && s.Document().Get("msg").TextContent() == "eight"
	})
	if !slices.ContainsFunc(f.called(), func(c string) bool { return strings.HasPrefix(c, "ui.snapshot") }) {
		t.Fatal("no ui.snapshot after the gap")
	}
}

func TestInputKeepsItsOrderAndShape(t *testing.T) {
	f := &fakeCore{snap: `{"rev":1,"root":1,"nodes":[{"nid":1,"key":"","tag":"html","children":[2]},{"nid":2,"key":"#tok","tag":"input","id":"tok","value":""}]}`}
	u := newUIThread(t)
	s := New(f, u.post)
	var tok *uitree.Node
	u.sync(func() {
		if err := s.Start(StartOptions{}); err != nil {
			t.Error(err)
		}
		tok = s.Document().Get("tok")
	})
	s.Input(tok, "ABCD", 4)
	s.KeyDown(nil, "Enter")
	s.Focus(tok)
	s.HostEvent("window.blur", nil)
	s.Reply(7, true, nil)
	s.Flush()
	// Input and host traffic go through separate queues: each keeps its order.
	var input, hostTraffic []string
	for _, c := range f.called() {
		switch {
		case strings.HasPrefix(c, "ui.event"):
			input = append(input, c)
		case strings.HasPrefix(c, "host."):
			hostTraffic = append(hostTraffic, c)
		}
	}
	wantInput := []string{
		`ui.event {"type":"input","nid":2,"value":"ABCD","selectionStart":4}`,
		`ui.event {"type":"keydown","key":"Enter"}`,
		`ui.event {"type":"focus","nid":2}`,
	}
	wantHost := []string{
		`host.event {"kind":"window.blur"}`,
		`host.reply {"id":7,"result":true}`,
	}
	if !slices.Equal(input, wantInput) || !slices.Equal(hostTraffic, wantHost) {
		t.Fatalf("calls: got %q %q, want %q %q", input, hostTraffic, wantInput, wantHost)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if c := f.called(); c[len(c)-1] != "ui.stop " {
		t.Fatalf("last call %q", c[len(c)-1])
	}
}

func TestHostCallsAndOtherEventsAreRouted(t *testing.T) {
	f := &fakeCore{snap: `{"rev":0,"root":0}`}
	s := New(f, func(fn func()) { fn() })
	calls := make(chan string, 4)
	s.OnHostCall(func(raw json.RawMessage) { calls <- "host " + string(raw) })
	s.OnEvent(func(kind string, data json.RawMessage) { calls <- kind + " " + string(data) })
	stop := make(chan struct{})
	defer close(stop)
	go s.Run(stop)
	f.push(`{"type":"host.call","data":{"id":3,"method":"windowState"}}`)
	f.push(`{"type":"status","data":{"state":"CONNECTED"}}`)
	f.push(`{"type":"ui.storage","data":{"key":"k","value":"v"}}`)
	for _, want := range []string{`host {"id":3,"method":"windowState"}`, `status {"state":"CONNECTED"}`} {
		select {
		case got := <-calls:
			if got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %q", want)
		}
	}
}

func TestPreviewArgs(t *testing.T) {
	q, st := PreviewArgs("state=CONNECTED&accent=ocean&theme=light")
	if q != "state=CONNECTED&theme=light" || st["pangea-vpn-accent"] != "ocean" {
		t.Fatalf("%q %v", q, st)
	}
	if q, st := PreviewArgs("auth=0"); q != "auth=0" || st != nil {
		t.Fatalf("%q %v", q, st)
	}
}

func TestPreviewClicks(t *testing.T) {
	q, ids := PreviewClicks("state=CONNECTED&click=menuBtn,menuSettingsBtn&theme=light")
	if q != "state=CONNECTED&theme=light" || len(ids) != 2 || ids[0] != "menuBtn" || ids[1] != "menuSettingsBtn" {
		t.Fatalf("%q %v", q, ids)
	}
	if q, ids := PreviewClicks("auth=0"); q != "auth=0" || ids != nil {
		t.Fatalf("%q %v", q, ids)
	}
	if _, ids := PreviewClicks("click=a%2Cb"); len(ids) != 2 || ids[1] != "b" {
		t.Fatalf("escaped list: %v", ids)
	}
}
