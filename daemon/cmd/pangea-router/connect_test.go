package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

	serversErr  string         // why the hub gives no list
	hubAhead    *time.Duration // of this machine's clock; nil: the hub never answered
	onProvision func()         // runs before a session is made

	onDisconnect func() // runs while the daemon takes the session down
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
	case bridge.ChAuthGetState:
		return reply(map[string]bool{"authenticated": true}, "")
	case bridge.ChDisconnect:
		f.calls = append(f.calls, "Disconnect")
		f.st = status{State: "DISCONNECTED"}
		if f.onDisconnect != nil {
			f.onDisconnect()
		}
	case bridge.ChGetServers:
		if f.onServers != nil {
			f.onServers()
		}
		if f.serversErr != "" {
			return reply(nil, f.serversErr)
		}
		return reply(json.RawMessage(`[{"id":"lon1","name":"London 1","load":50},{"id":"lon2","name":"London 2","load":10},{"id":"nyc","name":"New York","load":90}]`), "")
	case "hub.time":
		if f.hubAhead == nil {
			return reply(map[string]int64{"unixMs": 0}, "")
		}
		return reply(map[string]int64{"unixMs": time.Now().Add(*f.hubAhead).UnixMilli()}, "")
	case bridge.ChProvisionAndConnect, bridge.ChProvisionAndSwitch:
		if f.onProvision != nil {
			f.onProvision()
		}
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
			if err := s.setWanted(s.nextCommand(), wanted{Server: "lon1"}); err != nil {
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
	core.onServers = func() { _ = s.setWanted(s.nextCommand(), wanted{On: true, Server: "lon2"}) }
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
	// Without a device the daemon reports no handshake at all.
	st = broken("lon1")
	st.Reconnecting = true
	if s.due(st, later.Add(72*time.Hour)) {
		t.Error("an old suspicion takes the next rebuild from the daemon")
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

// recordNetwork has the network commands only written down, and returns how to read them.
func recordNetwork(t *testing.T) func() string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	for _, name := range []string{"ip", "iptables", "iptables-restore"} {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> " + log + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return func() string {
		raw, _ := os.ReadFile(log)
		return string(raw)
	}
}

// A slow command must not undo what was asked for after it.
func TestTheLastCommandCounts(t *testing.T) {
	recordNetwork(t)
	core := &fakeCore{st: status{State: "DISCONNECTED"}}
	s := &service{core: core, dir: t.TempDir(), want: wanted{On: true, Server: "lon1"}, chains: map[string]string{}}
	core.onServers = func() {
		core.onServers = nil
		if _, err := s.disconnect(); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.connectCommand("lon2"); !errors.Is(err, errOvertaken) {
		t.Errorf("connect: %v", err)
	}
	if s.want.On || core.st.State != "DISCONNECTED" {
		t.Errorf("on again after disconnect: %+v, %s", s.want, core.st.State)
	}

	// Two choices: the later one stays, though the earlier one gets its list last.
	core.onServers = func() {
		core.onServers = nil
		if _, err := s.connectCommand("nyc"); err != nil {
			t.Error(err)
		}
	}
	if _, err := s.connectCommand("lon2"); !errors.Is(err, errOvertaken) || core.st.ServerID != "nyc" {
		t.Errorf("on %q (%v), want nyc", core.st.ServerID, err)
	}
}

// The daemon needs seconds to disconnect. A connect meanwhile has put the guard of the LAN up again.
func TestSlowDisconnectLeavesTheNextGuardUp(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the network is only changed on Linux")
	}
	log := recordNetwork(t)
	core := &fakeCore{st: on("lon1")}
	s := &service{core: core, dir: t.TempDir(), want: wanted{On: true, Server: "lon1"}, chains: map[string]string{}}
	core.onDisconnect = func() {
		if _, err := s.connectCommand(""); err != nil {
			t.Error(err)
		}
	}
	text, err := s.disconnect()
	if err != nil {
		t.Fatal(err)
	}
	if !s.want.On || strings.Contains(log(), "rule del") {
		t.Errorf("said %q, the guard went:\n%s", text, log())
	}
	if strings.Contains(text, "not behind the VPN") {
		t.Errorf("said %q", text)
	}

	core.onDisconnect = nil
	if _, err := s.disconnect(); err != nil || !strings.Contains(log(), "rule del") {
		t.Errorf("a plain disconnect leaves the guard: %v", err)
	}
	// A tick that began before it puts nothing back.
	before := log()
	s.syncNetwork(on("lon1"), true)
	if log() != before {
		t.Error("the guard is back after disconnect")
	}
}

// The command connects by itself. The ticker stays out of its way, or the command would report an error.
func TestTickerLeavesTheMoveToTheCommand(t *testing.T) {
	core := &fakeCore{st: on("lon1")}
	s := &service{core: core, dir: t.TempDir(), want: wanted{On: true, Server: "lon1"}}
	if err := s.setWanted(s.nextCommand(), wanted{On: true, Server: "lon2"}); err != nil {
		t.Fatal(err)
	}
	if s.due(core.st, time.Now().Add(tickInterval)) {
		t.Error("the ticker goes first")
	}
	if !s.due(core.st, time.Now().Add(maxBackoff)) {
		t.Error("nobody goes")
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
