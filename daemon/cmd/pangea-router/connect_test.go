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
	refuse    string // why the daemon turns the next connect or switch down
	calls     []string
}

func (f *fakeCore) Close()                           {}
func (f *fakeCore) NextEvent(d time.Duration) []byte { return nil }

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
	case bridge.ChGetServers:
		return reply([]server{{ID: "lon1", Name: "London 1", Load: 0.5}, {ID: "lon2", Name: "London 2", Load: 0.1}, {ID: "nyc", Name: "New York", Load: 0.9}}, "")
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
		f.st = status{State: "CONNECTED", ServerID: first, ProfileID: "auto-" + first}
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
		"broken, any server will do":      {broken("lon1"), "", false, "Connect lon2,lon1,nyc"},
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

func TestRefusedMoveIsTriedAgain(t *testing.T) {
	for _, chosen := range []string{"lon2", ""} {
		core := &fakeCore{st: on("lon1"), refuse: "kill switch re-enable failed"}
		s := &service{core: core, want: wanted{On: true, Server: chosen}}
		_, err := s.connect(chosen == "")
		if err == nil {
			t.Fatal("no error")
		}
		if text := s.notConnected(err).Error(); strings.Contains(text, "offline") || !strings.Contains(text, "lon1") {
			t.Errorf("says %q on a router that is still on lon1", text)
		}
		if !needsConnect(core.st, chosen, s.suspect) {
			t.Errorf("chosen %q: left on a server the hub may have given up", chosen)
		}
		core.refuse = ""
		if _, err := s.connect(false); err != nil {
			t.Fatal(err)
		}
		if needsConnect(core.st, chosen, s.suspect) {
			t.Errorf("chosen %q: goes on although %+v", chosen, core.st)
		}
	}
	core := &fakeCore{st: broken("lon2")}
	s := &service{core: core, want: wanted{On: true, Server: "lon2"}}
	if text := s.notConnected(errors.New("no transport")).Error(); !strings.Contains(text, "LAN stays offline") {
		t.Errorf("says %q on a router without a tunnel", text)
	}
}
