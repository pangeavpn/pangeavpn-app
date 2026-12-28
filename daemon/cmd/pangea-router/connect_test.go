package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

// fakeCore answers as the core does over the daemon and the hub: a connect beside a session is refused, and by
// then the hub has moved the device.
type fakeCore struct {
	st        status
	statusErr string
	refuse    string // why the next connects or switches fail
	calls     []string
	onServers func() // runs while the hub is asked for its list
	onDial    func() // runs once a session is up
}

func (f *fakeCore) Close()                         {}
func (f *fakeCore) NextEvent(time.Duration) []byte { return nil }

func (f *fakeCore) Call(name string, args []byte) []byte {
	reply := func(result any, problem string) []byte {
		out := map[string]any{"ok": problem == "", "result": result}
		if problem != "" {
			out["error"] = map[string]string{"code": "remote", "message": problem}
		}
		raw, _ := json.Marshal(out)
		return raw
	}
	switch name {
	case bridge.ChGetStatus:
		return reply(f.st, f.statusErr)
	case bridge.ChGetAllowLan:
		return reply(true, "")
	case bridge.ChDisconnect:
		f.calls = append(f.calls, "Disconnect")
		f.st = status{State: "DISCONNECTED"}
	case bridge.ChGetServers:
		if f.onServers != nil {
			f.onServers()
		}
		return reply(json.RawMessage(`[{"id":"lon1","name":"London 1","load":50},{"id":"lon2","name":"London 2","load":10},{"id":"nyc","name":"New York","load":90}]`), "")
	case bridge.ChProvisionAndConnect, bridge.ChProvisionAndSwitch:
		var in [][]string
		if err := json.Unmarshal(args, &in); err != nil {
			return reply(nil, err.Error())
		}
		f.calls = append(f.calls, strings.TrimPrefix(name, "pangea:provisionAnd")+" "+strings.Join(in[0], ","))
		if f.refuse != "" {
			return reply(nil, f.refuse)
		}
		first := in[0][0]
		if name == bridge.ChProvisionAndConnect && f.st.State == "CONNECTED" && f.st.ServerID != first {
			return reply(nil, "profile is active; disconnect before connecting")
		}
		f.st = on(first)
		if f.onDial != nil {
			f.onDial()
		}
		return reply(map[string]any{"ok": true, "serverId": first}, "")
	}
	return reply(nil, "")
}

func on(id string) status     { return status{State: "CONNECTED", ServerID: id, ProfileID: "auto-" + id} }
func broken(id string) status { return status{State: "ERROR", ServerID: id, ProfileID: "auto-" + id} }

func TestConnectMovesALiveSession(t *testing.T) {
	for name, c := range map[string]struct {
		st     status
		chosen string
		leave  bool
		want   string
	}{
		"nothing held":                    {status{State: "DISCONNECTED"}, "lon1", false, "Connect lon1"},
		"another server":                  {on("lon1"), "lon2", false, "Switch lon2"},
		"the same server":                 {on("lon1"), "lon1", false, "Switch lon1"},
		"auto stays":                      {on("lon1"), "", false, "Switch lon1,lon2,nyc"},
		"auto stays off a server gone":    {on("old"), "", false, "Switch lon2,lon1,nyc"},
		"auto asked for goes to the best": {on("lon1"), "", true, "Switch lon2,lon1,nyc"},
		"held after an error elsewhere":   {broken("lon1"), "lon2", false, "Switch lon2"},
		"broken on the same server":       {broken("lon1"), "lon1", false, "Connect lon1"},
		"broken, any server will do":      {broken("lon1"), "", false, "Switch lon2,lon1,nyc"},
		"broken on the best server":       {broken("lon2"), "", false, "Connect lon2,lon1,nyc"},
		"being rebuilt elsewhere":         {status{State: "CONNECTING", ServerID: "lon1"}, "lon2", false, "Switch lon2"},
		"on the way down":                 {status{State: "DISCONNECTING", ServerID: "lon1"}, "lon2", false, "Connect lon2"},
	} {
		core := &fakeCore{st: c.st}
		s := &service{core: core, want: wanted{On: true, Server: c.chosen}}
		if _, err := s.connect(c.leave); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := strings.Join(core.calls, " then "); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// A registration moves the device at the hub, so none is made for a daemon that can't take it over.
func TestConnectAsksTheDaemonFirst(t *testing.T) {
	core := &fakeCore{statusErr: "connection refused"}
	s := &service{core: core, want: wanted{On: true, Server: "lon2"}}
	if _, err := s.connect(false); err == nil {
		t.Error("connected without a daemon")
	}
	if len(core.calls) > 0 {
		t.Errorf("went to the hub: %v", core.calls)
	}
}

func TestDisconnectWinsOverARunningConnect(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(f *fakeCore, off func())
		want string
	}{
		"while the hub is asked": {func(f *fakeCore, off func()) { f.onServers = off }, ""},
		"while it comes up":      {func(f *fakeCore, off func()) { f.onDial = off }, "Connect lon1 then Disconnect"},
	} {
		core := &fakeCore{st: status{State: "DISCONNECTED"}}
		s := &service{core: core, dir: t.TempDir(), want: wanted{On: true, Server: "lon1"}}
		c.set(core, func() {
			if err := s.setWanted(wanted{Server: "lon1"}); err != nil {
				t.Error(err)
			}
		})
		if _, err := s.connect(false); !errors.Is(err, errStopped) {
			t.Errorf("%s: %v", name, err)
		}
		if got := strings.Join(core.calls, " then "); got != c.want || core.st.State != "DISCONNECTED" {
			t.Errorf("%s: %q, left %s", name, got, core.st.State)
		}
	}
}

func TestConnectGoesWhereItIsWantedNow(t *testing.T) {
	core := &fakeCore{st: status{State: "DISCONNECTED"}}
	s := &service{core: core, dir: t.TempDir(), want: wanted{On: true, Server: "lon1"}}
	core.onServers = func() { _ = s.setWanted(wanted{On: true, Server: "lon2"}) }
	if _, err := s.connect(false); err != nil || core.st.ServerID != "lon2" {
		t.Errorf("on %q (%v), want the server chosen meanwhile", core.st.ServerID, err)
	}
}

// After a failed move the hub may know the router on neither server, though the daemon still says CONNECTED.
func TestFailedMoveIsTriedAgain(t *testing.T) {
	for chosen, ends := range map[string]string{"lon2": "lon2", "": "lon1"} {
		core := &fakeCore{st: on("lon1"), refuse: "Hub API error (502)"}
		s := &service{core: core, want: wanted{On: true, Server: chosen}}
		if _, err := s.connect(chosen == ""); err == nil {
			t.Fatal("no error")
		}
		if s.due(core.st, time.Now()) {
			t.Error("no pause before the next try")
		}
		later := time.Now().Add(maxBackoff)
		if !s.due(core.st, later) {
			t.Errorf("chosen %q: left on a server the hub may have given up", chosen)
		}
		core.refuse = ""
		if _, err := s.connect(false); err != nil {
			t.Fatal(err)
		}
		if core.st.ServerID != ends || s.due(core.st, later) {
			t.Errorf("chosen %q: on %s, due again: %v", chosen, core.st.ServerID, s.due(core.st, later))
		}
	}
}

// A handshake since then shows that the hub never took the key back, so a healthy tunnel is left alone.
func TestHandshakeEndsTheSuspicion(t *testing.T) {
	core := &fakeCore{st: on("lon1"), refuse: "Hub unreachable; retrying in 30s"}
	s := &service{core: core, want: wanted{On: true, Server: "lon1"}}
	if _, err := s.connect(false); err == nil {
		t.Fatal("no error")
	}
	later := time.Now().Add(maxBackoff)
	st := core.st
	st.WireGuard.LastHandshakeUnix = time.Now().Add(-time.Minute).Unix()
	if !s.due(st, later) {
		t.Error("a handshake from before says nothing")
	}
	st.WireGuard.LastHandshakeUnix = later.Unix()
	if s.due(st, later) {
		t.Error("disturbs a tunnel that works")
	}
}

// With one transport set the daemon never calls a server exhausted, and rebuilds on the same key for good.
func TestLongRebuildIsTakenOver(t *testing.T) {
	st := broken("lon1")
	st.Reconnecting = true
	s := &service{want: wanted{On: true, Server: "lon1"}}
	start := time.Now()
	for _, c := range []struct {
		after time.Duration
		st    status
		want  bool
	}{
		{0, st, false},
		{rebuildPatience - time.Second, st, false},
		{rebuildPatience, st, true},
		{rebuildPatience + 3*time.Second, on("lon1"), false},
		{rebuildPatience + 6*time.Second, st, false},
	} {
		if got := s.due(c.st, start.Add(c.after)); got != c.want {
			t.Errorf("%s after %v: %v", c.st.State, c.after, got)
		}
	}
}

func TestNotConnectedSaysWhereTheRouterIs(t *testing.T) {
	failed := errors.New("Hub API error (502)")
	for name, c := range map[string]struct {
		st     status
		chosen string
		err    error
		want   string
	}{
		"on the old server":  {on("lon1"), "lon2", failed, "still on lon1 and keeps trying; pangea-router connect lon1 ends that"},
		"on the chosen one":  {on("lon1"), "lon1", failed, "still on lon1 and keeps trying"},
		"auto":               {on("lon1"), "", failed, "stays on lon1; to try again: pangea-router connect auto"},
		"no tunnel":          {broken("lon2"), "lon2", failed, "The LAN stays offline"},
		"another runs":       {on("lon1"), "lon2", errConnecting, "already connecting; the router goes to lon2 after that"},
		"another runs, auto": {on("lon1"), "", errConnecting, "already connecting"},
		"stopped":            {status{State: "DISCONNECTED"}, "lon2", errStopped, "disconnected meanwhile"},
	} {
		s := &service{core: &fakeCore{st: c.st}, want: wanted{On: true, Server: c.chosen}}
		if got := s.notConnected(c.err).Error(); !strings.HasSuffix(got, c.want) && !(name == "no tunnel" && strings.Contains(got, c.want)) {
			t.Errorf("%s: %q", name, got)
		}
	}
}
