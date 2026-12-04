package host

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// shell answers calls the way a native shell would, from another goroutine.
func shell(t *testing.T, answers map[string]any) (*Remote, *[]Call) {
	t.Helper()
	var seen []Call
	var r *Remote
	r = NewRemote(func(c Call) {
		seen = append(seen, c)
		if c.ID == 0 {
			return
		}
		go func() {
			if a, ok := answers[c.Method]; ok {
				if err, isErr := a.(error); isErr {
					r.Answer(Reply{ID: c.ID, Error: err.Error()})
					return
				}
				raw, _ := json.Marshal(a)
				r.Answer(Reply{ID: c.ID, Result: raw})
			}
		}()
	})
	return r, &seen
}

func TestFireAndForgetCarriesNoID(t *testing.T) {
	r, seen := shell(t, nil)
	r.SetWindowBounds(Rect{1, 2, 640, 440})
	r.SetTrayMenu([]MenuItem{{ID: "quit", Label: "Quit", Enabled: true}, {Separator: true}})
	if len(*seen) != 2 || (*seen)[0].ID != 0 || (*seen)[0].Method != "setWindowBounds" {
		t.Fatalf("calls %+v", *seen)
	}
	raw, _ := json.Marshal((*seen)[1])
	if string(raw) != `{"method":"setTrayMenu","args":[[{"id":"quit","label":"Quit","enabled":true},{"enabled":false,"separator":true}]]}` {
		t.Fatalf("wire %s", raw)
	}
}

func TestAnswersDecode(t *testing.T) {
	r, _ := shell(t, map[string]any{
		"windowState":      WindowState{Exists: true, Visible: true},
		"registerShortcut": true,
		"openExternal":     errors.New("no handler for the scheme"),
		"openPath":         "",
	})
	if s := r.WindowState(); !s.Exists || !s.Visible || s.Focused {
		t.Fatalf("state %+v", s)
	}
	if !r.RegisterShortcut("CommandOrControl+Shift+X") {
		t.Fatal("register")
	}
	if err := r.OpenExternal("x:"); err == nil || err.Error() != "no handler for the scheme" {
		t.Fatalf("openExternal %v", err)
	}
	if got := r.OpenPath("C:\\"); got != "" {
		t.Fatalf("openPath %q", got)
	}
}

func TestUnansweredCallTimesOut(t *testing.T) {
	saved := CallTimeout
	CallTimeout = 50 * time.Millisecond
	defer func() { CallTimeout = saved }()
	r, _ := shell(t, nil)
	if err := r.ask(nil, "windowState"); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("err %v", err)
	}
	if len(r.pending) != 0 {
		t.Fatal("pending call left behind")
	}
	// A late answer is dropped, not delivered to the next call.
	r.Answer(Reply{ID: 1, Result: json.RawMessage(`true`)})
}

func TestEventsReachListenersInOrder(t *testing.T) {
	r, _ := shell(t, nil)
	var got []string
	r.OnEvent(func(e Event) { got = append(got, "a:"+e.Kind) })
	r.OnEvent(func(e Event) { got = append(got, "b:"+e.Kind) })
	r.Dispatch(Event{Kind: EventTrayClick})
	if len(got) != 2 || got[0] != "a:tray.click" || got[1] != "b:tray.click" {
		t.Fatalf("got %v", got)
	}
}

func TestMacLoginItemCalls(t *testing.T) {
	r, seen := shell(t, map[string]any{
		"setOpenAtLogin": errors.New("requires approval"),
		"openAtLogin":    true,
		"openedAtLogin":  true,
	})
	if err := r.SetOpenAtLogin(true); err == nil || err.Error() != "requires approval" {
		t.Fatalf("setOpenAtLogin %v", err)
	}
	if on, err := r.OpenAtLogin(); !on || err != nil {
		t.Fatalf("openAtLogin %v %v", on, err)
	}
	if !r.OpenedAtLogin() {
		t.Fatal("openedAtLogin")
	}
	raw, _ := json.Marshal((*seen)[0])
	if string(raw) != `{"id":1,"method":"setOpenAtLogin","args":[true]}` {
		t.Fatalf("wire %s", raw)
	}
}

func TestMainProcessCallsOnTheWire(t *testing.T) {
	r, seen := shell(t, map[string]any{"dockVisible": true})
	r.DestroyWindow()
	r.InstallSecurityGuards()
	r.SetApplicationMenu(nil)
	r.SetApplicationMenu([]MenuItem{{Label: "PangeaVPN", Enabled: true, Submenu: []MenuItem{
		{Role: "about", Enabled: true},
		{ID: "quit", Label: "Quit", Accelerator: "CmdOrCtrl+Q", Enabled: true},
	}}})
	if !r.DockVisible() {
		t.Fatal("dockVisible")
	}
	var wire []string
	for _, c := range *seen {
		raw, _ := json.Marshal(c)
		wire = append(wire, string(raw))
	}
	want := []string{
		`{"method":"destroyWindow"}`,
		`{"method":"installSecurityGuards"}`,
		`{"method":"setApplicationMenu","args":[null]}`,
		`{"method":"setApplicationMenu","args":[[{"label":"PangeaVPN","enabled":true,"submenu":[{"enabled":true,"role":"about"},{"id":"quit","label":"Quit","enabled":true,"accelerator":"CmdOrCtrl+Q"}]}]]}`,
		`{"id":1,"method":"dockVisible"}`,
	}
	if len(wire) != len(want) {
		t.Fatalf("wire %v", wire)
	}
	for i := range want {
		if wire[i] != want[i] {
			t.Fatalf("call %d: %s, want %s", i, wire[i], want[i])
		}
	}
}
