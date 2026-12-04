package main

import (
	"fmt"
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// src/renderer/autoConnect.ts -> daemon/internal/clientkit/view/auto_connect.go
//
// Auto-connect is stateful and calls back into the front end (its deps), and
// the test drives it synchronously, so it is replayed: each top-level call
// (notifyStatusTick, ...) runs a fresh view.AutoConnect from the state the
// adapter holds, with a deps whose every call is answered from the list the
// adapter has collected for this top-level call so far. At the first call
// past the end of that list the run stops and asks for it ({need}); the
// adapter makes the real call once and runs Go again with one more answer.
// AutoConnect is deterministic given its answers, so the real deps see the
// same calls, in the same order, as under the TypeScript.
//
// provisionAndSwitch is asynchronous: the run that reaches it reports
// {awaiting}, and once the adapter's promise settles it replays the same
// call with {settle}: the state at that moment (a Stop may have come in
// meanwhile) and the outcome, which Go's done callback then receives.
// An answer may carry the state after its callback ran, when the callback
// itself called back into auto-connect; the replay restores it there.
func init() {
	registerPure("renderer/autoConnect.initialState", func([]any) (any, error) {
		return view.NewAutoConnect().State(), nil
	})
	registerPure("renderer/autoConnect.run", func(a []any) (result any, err error) {
		var in struct {
			Op    string                `json:"op"`
			Arg   any                   `json:"arg"`
			State view.AutoConnectState `json:"state"`
			Deps  *struct {
				Has map[string]bool `json:"has"`
			} `json:"deps"`
		}
		if err := decodeInto(a, 0, &in); err != nil {
			return nil, err
		}
		raw, _ := arg(a, 0).(map[string]any)
		answers, _ := raw["answers"].([]any)
		settle, _ := raw["settle"].(map[string]any)

		ac := view.NewAutoConnect()
		ac.SetState(in.State)
		r := &acReplay{ac: ac, answers: answers, settle: settle}
		if in.Deps != nil {
			ac.Init(r.deps(in.Deps.Has))
		}

		reply := map[string]any{"awaiting": false}
		defer func() {
			if p := recover(); p != nil {
				if _, ok := p.(acNeed); !ok || r.stop == nil {
					panic(p)
				}
				reply["need"] = map[string]any{"name": r.stop.name, "args": r.stop.args}
				reply["state"] = r.stopState
				result, err = reply, nil
			}
		}()
		stopped := func() map[string]any {
			reply["state"] = ac.State()
			reply["awaiting"] = r.awaiting
			return reply
		}

		switch in.Op {
		case "getUserIntent":
			reply["result"] = ac.UserIntent()
		case "notifyUserConnected":
			ac.NotifyUserConnected()
		case "notifyConnectRequested":
			ac.NotifyConnectRequested()
		case "notifyUserDisconnected":
			ac.NotifyUserDisconnected()
		case "notifyToggleChanged":
			ac.NotifyToggleChanged(rvTruthy(in.Arg))
		case "notifyStatusTick":
			ac.NotifyStatusTick()
		case "attemptInitialAutoConnect":
			ac.AttemptInitialAutoConnect(func() { reply["done"] = true })
		default:
			return nil, fmt.Errorf("autoConnect: unknown op %q", in.Op)
		}
		return stopped(), nil
	})
}

type acNeed struct {
	name string
	args []any
}

type acReplay struct {
	ac       *view.AutoConnect
	answers  []any
	next     int
	settle   map[string]any
	awaiting bool
	// stop is the first unanswered call, and stopState the state when it was
	// made. The stop unwinds as a panic, which runs the port's deferred
	// cleanup (its `finally`): any deps call made there repeats the same stop
	// instead of being asked for, and the state it leaves is not reported.
	stop      *acNeed
	stopState view.AutoConnectState
}

// call answers one deps call from the adapter's list, or stops the run to
// ask for it.
func (r *acReplay) call(name string, args ...any) any {
	if r.stop != nil {
		panic(*r.stop)
	}
	if r.next >= len(r.answers) {
		if args == nil {
			args = []any{}
		}
		r.stop = &acNeed{name, args}
		r.stopState = r.ac.State()
		panic(*r.stop)
	}
	entry, _ := r.answers[r.next].([]any)
	r.next++
	if len(entry) < 2 || entry[0] != name {
		panic(fmt.Sprintf("replay diverged: %s where the last run made %v", name, entry))
	}
	if len(entry) > 2 {
		var after view.AutoConnectState
		if err := decodeInto(entry, 2, &after); err != nil {
			panic(err)
		}
		r.ac.SetState(after)
	}
	return entry[1]
}

func (r *acReplay) deps(has map[string]bool) *view.AutoConnectDeps {
	asString := func(v any) string { s, _ := v.(string); return s }
	d := &view.AutoConnectDeps{
		GetEnabled:            func() bool { return rvTruthy(r.call("getEnabled")) },
		GetAuthenticated:      func() bool { return rvTruthy(r.call("getAuthenticated")) },
		GetDaemonState:        func() string { return asString(r.call("getDaemonState")) },
		GetConnectionInFlight: func() bool { return rvTruthy(r.call("getConnectionInFlight")) },
		GetLastServerID:       func() string { return asString(r.call("getLastServerId")) },
		GetFallbackServerID:   func() string { return asString(r.call("getFallbackServerId")) },
		ProvisionAndSwitch: func(serverID string, done func(*view.ConnectResult, error)) {
			r.call("provisionAndSwitch", serverID)
			if r.settle == nil {
				r.awaiting = true
				return
			}
			var state view.AutoConnectState
			if err := decodeInto([]any{r.settle["state"]}, 0, &state); err != nil {
				panic(err)
			}
			r.ac.SetState(state)
			if r.settle["error"] == true {
				done(nil, fmt.Errorf("provisionAndSwitch rejected"))
				return
			}
			done(acConnectResult(r.settle["result"]), nil)
		},
		Now: func() float64 { return rvNumber(r.call("now")) },
	}
	if has["getDaemonReconnecting"] {
		d.GetDaemonReconnecting = func() bool { return rvTruthy(r.call("getDaemonReconnecting")) }
	}
	if has["setConnectionInFlight"] {
		d.SetConnectionInFlight = func(inFlight bool) { r.call("setConnectionInFlight", inFlight) }
	}
	if has["getVisibleServers"] {
		d.GetVisibleServers = func() ([]view.ServerInfo, bool) {
			v := r.call("getVisibleServers")
			if v == nil || v == clientkit.Undefined {
				return nil, false
			}
			return rvServers(v), true
		}
	}
	if has["onConnected"] {
		d.OnConnected = func(serverID string) {
			if serverID == "" {
				r.call("onConnected", clientkit.Undefined)
				return
			}
			r.call("onConnected", serverID)
		}
	}
	return d
}

// acConnectResult reads what provisionAndSwitch resolved with: nil when it
// is falsy, as `result && result.ok` and `result?.error` treat it.
func acConnectResult(v any) *view.ConnectResult {
	if !rvTruthy(v) {
		return nil
	}
	m, _ := v.(map[string]any)
	result := &view.ConnectResult{OK: rvTruthy(m["ok"])}
	result.Error, _ = m["error"].(string)
	result.ServerID, _ = m["serverId"].(string)
	return result
}

// rvTruthy is JavaScript's ToBoolean.
func rvTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	}
	return v != clientkit.Undefined
}
