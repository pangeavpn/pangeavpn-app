package mainproc

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

var daemonOK = diffReply{Value: json.RawMessage(`{"ok":true}`)}

func (w *diffWorld) reply(fn string, r diffReply) {
	w.sc.Rules[fn] = []diffReply{r}
	w.counters[fn] = 0
}

// provisionWorld has two servers and a daemon that takes everything and holds a profile for s1 and one of the
// user's own. call runs a channel with a plan of one server.
func provisionWorld(t *testing.T) (w *diffWorld, call func(channel, server string)) {
	w, m, _ := unitWorld(t, "win32")
	w.sc.CachedServers = json.RawMessage(`[{"id":"s1","name":"One"},{"id":"s2","name":"Two"}]`)
	for _, fn := range []string{"connect", "switch", "disconnect", "setConfig", "permitHosts"} {
		w.reply("daemon."+fn, daemonOK)
	}
	w.reply("daemon.getConfig", diffReply{Value: json.RawMessage(`{"profiles":[{"id":"mine"},{"id":"auto-s1","name":"s1"}]}`)})
	return w, func(channel, server string) {
		t.Helper()
		raw, _ := json.Marshal([]string{server})
		w.events = nil
		w.invoke(m, diffStep{Invoke: channel, Args: []json.RawMessage{raw}})
		w.loop.Advance(5 * time.Second)
	}
}

// The hub knows one key per device: a register it acted on dropped the key of every other server, whether or not
// the answer came back. The server left behind is then registered again, or the daemon would stay on its old key.
func TestFailedRegisterEndsTheOtherPeers(t *testing.T) {
	for name, c := range map[string]struct {
		register   *diffErrSpec
		setConfig  *diffErrSpec
		registered bool // whether going back to s1 has to register again
	}{
		"the node was not told":   {register: &diffErrSpec{Name: "Error", Message: "Hub API error (502)"}, registered: true},
		"no answer":               {register: &diffErrSpec{Name: "HubRequestUnansweredError", Message: "socket hang up"}, registered: true},
		"stopped on the way":      {register: &diffErrSpec{Name: "ConnectCancelledError"}, registered: true},
		"the daemon took nothing": {setConfig: &diffErrSpec{Name: "DaemonHttpError", Status: 500, Body: "disk full"}, registered: true},
		"the hub was not reached": {register: &diffErrSpec{Name: "HubUnreachableError", Message: "Hub unreachable; retrying in 30s"}},
		"no way there in time":    {register: &diffErrSpec{Name: "ErrPathTimeout"}},
	} {
		t.Run(name, func(t *testing.T) {
			w, call := provisionWorld(t)
			call(bridge.ChProvisionAndConnect, "s1")
			w.has(t, `api.provision ["s1",""]`)
			call(bridge.ChProvisionAndSwitch, "s1")
			w.lacks(t, "api.provision")

			if c.register != nil {
				w.reply("api.provision", diffReply{Error: c.register})
			}
			if c.setConfig != nil {
				w.reply("daemon.setConfig", diffReply{Error: c.setConfig})
			}
			call(bridge.ChProvisionAndSwitch, "s2")
			w.has(t, `api.provision ["s2",""]`)
			w.lacks(t, "daemon.switch")

			delete(w.sc.Rules, "api.provision")
			w.reply("daemon.setConfig", daemonOK)
			call(bridge.ChProvisionAndSwitch, "s1")
			calls := strings.Join(w.calls(), "\n")
			if !strings.Contains(calls, "daemon.switch [\"auto-s1\"") {
				t.Errorf("did not go back to s1:\n%s", calls)
			}
			if got := strings.Contains(calls, "api.provision"); got != c.registered {
				t.Errorf("registered s1 again: %v, want %v", got, c.registered)
			}
		})
	}
}

// Once the hub gave the device to s2, the profile that worked last has a dead key: dialing it would take the
// daemon off the session it still has with s2.
func TestFallbackLeavesADeadKeyAlone(t *testing.T) {
	unreached := diffReply{Error: &diffErrSpec{Name: "HubUnreachableError", Message: "Hub unreachable; retrying in 30s"}}
	w, call := provisionWorld(t)
	call(bridge.ChProvisionAndConnect, "s1")

	w.reply("api.provision", unreached)
	call(bridge.ChProvisionAndConnect, "s2")
	w.has(t, `daemon.connect ["auto-s1",{"allowLAN":true}]`) // still the key the hub has

	delete(w.sc.Rules, "api.provision")
	w.reply("daemon.switch", diffReply{Error: &diffErrSpec{Name: "HostOfflineError"}})
	call(bridge.ChProvisionAndSwitch, "s2")
	w.has(t, `api.provision ["s2",""]`)

	w.reply("api.provision", unreached)
	w.reply("daemon.connect", diffReply{Error: &diffErrSpec{Name: "Error", Message: "no handshake"}})
	call(bridge.ChProvisionAndConnect, "s2")
	w.lacks(t, `daemon.connect ["auto-s1"`)
}

func TestNodeThatRefusedThePeerIsNoReasonToGoBack(t *testing.T) {
	w, call := provisionWorld(t)
	call(bridge.ChProvisionAndConnect, "s1")
	w.reply("api.provision", diffReply{Error: &diffErrSpec{Name: "Error", Message: `Hub API error (502): {"code":"NODE_PUSH_FAILED"}`}})
	call(bridge.ChProvisionAndConnect, "s2")
	w.lacks(t, `daemon.connect ["auto-s1"`)
}

// The next account must not find the peers of the one that left, whatever became of our own records of them.
func TestSignOutTakesEveryPeerAlong(t *testing.T) {
	w, call := provisionWorld(t)
	call(bridge.ChProvisionAndConnect, "s2")
	w.reply("api.provision", diffReply{Error: &diffErrSpec{Name: "HubRequestUnansweredError", Message: "socket hang up"}})
	call(bridge.ChProvisionAndSwitch, "s1")
	call(bridge.ChAuthLogout, "")
	last := ""
	for _, c := range w.calls() {
		if strings.HasPrefix(c, "daemon.setConfig") {
			last = c
		}
	}
	if !strings.Contains(last, `"mine"`) || strings.Contains(last, "auto-") {
		t.Errorf("left in the daemon: %q", last)
	}
}
