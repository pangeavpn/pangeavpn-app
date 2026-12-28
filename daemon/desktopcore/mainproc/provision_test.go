package mainproc

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

// The hub knows one key per device: a register it acted on dropped the key of every other server, whether or not
// the answer came back. The server left behind is then registered again, or the daemon would stay on its old key.
func TestFailedRegisterEndsTheOtherPeers(t *testing.T) {
	ok := []diffReply{{Value: json.RawMessage(`{"ok":true}`)}}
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
	} {
		t.Run(name, func(t *testing.T) {
			w, m, _ := unitWorld(t, "win32")
			w.sc.CachedServers = json.RawMessage(`[{"id":"s1","name":"One"},{"id":"s2","name":"Two"}]`)
			for _, fn := range []string{"connect", "switch", "disconnect", "setConfig", "permitHosts"} {
				w.sc.Rules["daemon."+fn] = ok
			}
			w.sc.Rules["daemon.getConfig"] = []diffReply{{Value: json.RawMessage(`{"profiles":[{"id":"auto-s1","name":"s1"}]}`)}}
			call := func(channel, server string) {
				t.Helper()
				raw, _ := json.Marshal([]string{server})
				w.events = nil
				w.invoke(m, diffStep{Invoke: channel, Args: []json.RawMessage{raw}})
				w.loop.Advance(5 * time.Second)
			}
			call(bridge.ChProvisionAndConnect, "s1")
			w.has(t, `api.provision ["s1",""]`)
			call(bridge.ChProvisionAndSwitch, "s1")
			w.lacks(t, "api.provision")

			if c.register != nil {
				w.sc.Rules["api.provision"] = []diffReply{{Error: c.register}}
				w.counters["api.provision"] = 0
			}
			if c.setConfig != nil {
				w.sc.Rules["daemon.setConfig"] = []diffReply{{Error: c.setConfig}}
				w.counters["daemon.setConfig"] = 0
			}
			call(bridge.ChProvisionAndSwitch, "s2")
			w.has(t, `api.provision ["s2",""]`)
			w.lacks(t, "daemon.switch")

			delete(w.sc.Rules, "api.provision")
			w.sc.Rules["daemon.setConfig"] = ok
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
