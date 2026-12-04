package view

// Port of src/renderer/autoConnect.ts.
//
// "Always connected": while the toggle is on and the user wants to be
// connected, reconnects whenever the daemon sits disconnected, backing off
// between failed attempts.

import (
	"math"
	"slices"
	"time"
)

// ConnectResult mirrors ConnectResult in src/shared/ipc.ts. "" stands for an
// absent Error or ServerID.
type ConnectResult struct {
	OK       bool
	Error    string
	ServerID string
}

// AutoConnectDeps is what auto-connect reads from and drives in the front
// end. The fields marked optional may be nil.
type AutoConnectDeps struct {
	GetEnabled       func() bool
	GetAuthenticated func() bool
	// GetDaemonState is the daemon's state: "DISCONNECTED", "CONNECTED", "ERROR", ...
	GetDaemonState func() string
	// GetDaemonReconnecting (optional): the daemon is rebuilding a dropped
	// session itself; a Connect fired on top of that queues behind its cascade
	// or restarts it from scratch.
	GetDaemonReconnecting func() bool
	GetConnectionInFlight func() bool
	// SetConnectionInFlight (optional) reports the attempt's own busy state, so a
	// manual Disconnect can reach the cancel and a manual Connect can see an
	// attempt in progress.
	SetConnectionInFlight func(inFlight bool)
	// GetLastServerID is the last connected server, "" when none.
	GetLastServerID func() string
	// GetFallbackServerID is the server to use when nothing has been connected
	// to yet, "" when none. Re-rolled per attempt.
	GetFallbackServerID func() string
	// GetVisibleServers (optional) is the servers eligible under the current
	// transport choice; it validates a stored last server that may have been
	// decommissioned or filtered out. ok false means no list (TS: undefined).
	GetVisibleServers func() (servers []ServerInfo, ok bool)
	// ProvisionAndSwitch starts a connect to serverID and calls done once with
	// its outcome: a result (nil for none) or an error. done must be called on
	// the goroutine the AutoConnect is used from.
	ProvisionAndSwitch func(serverID string, done func(result *ConnectResult, err error))
	// OnConnected (optional) lets the UI catch up with a server auto-connect
	// chose on the user's behalf; serverID is "" when the result named none.
	OnConnected func(serverID string)
	// Now is the clock in Unix milliseconds (TS: Date.now); nil uses the system clock.
	Now func() float64
}

// User intents.
const (
	IntentConnected    = "connected"
	IntentDisconnected = "disconnected"
)

// Backoff between retries. Caps at 60s and never gives up — the user asked for "always connected".
var autoConnectBackoffMs = []float64{2000, 5000, 15000, 30000, 60000}

// AutoConnectState is auto-connect's own state, what the TypeScript kept in
// module variables.
type AutoConnectState struct {
	UserIntent          string  `json:"userIntent"`
	ConsecutiveFailures int     `json:"consecutiveFailures"`
	NextAttemptAtMs     float64 `json:"nextAttemptAtMs"`
	InFlight            bool    `json:"inFlight"`
}

// AutoConnect is the renderer's auto-connect module as a value. Like the
// single-threaded module it ports, it is not safe for concurrent use: every
// call, and every done callback, must come from one goroutine (the UI thread).
type AutoConnect struct {
	deps  *AutoConnectDeps
	state AutoConnectState
}

// NewAutoConnect starts with the intent "connected", as the module did.
func NewAutoConnect() *AutoConnect {
	return &AutoConnect{state: AutoConnectState{UserIntent: IntentConnected}}
}

// Init hands auto-connect its dependencies (TS: initAutoConnect).
func (a *AutoConnect) Init(deps *AutoConnectDeps) {
	a.deps = deps
}

// State is a snapshot of auto-connect's state.
func (a *AutoConnect) State() AutoConnectState {
	return a.state
}

// SetState restores a snapshot taken with State.
func (a *AutoConnect) SetState(state AutoConnectState) {
	a.state = state
}

// UserIntent is whether the user last asked to be connected or disconnected.
func (a *AutoConnect) UserIntent() string {
	return a.state.UserIntent
}

// NotifyUserConnected records that the tunnel came up at the user's request.
func (a *AutoConnect) NotifyUserConnected() {
	a.state.UserIntent = IntentConnected
	a.state.ConsecutiveFailures = 0
	a.state.NextAttemptAtMs = 0
}

// NotifyConnectRequested records a deliberate Connect: the intent is
// "connected" from the click, so a Stop during the attempt is the only thing
// that can leave it "disconnected".
func (a *AutoConnect) NotifyConnectRequested() {
	a.state.UserIntent = IntentConnected
	a.state.ConsecutiveFailures = 0
	a.state.NextAttemptAtMs = 0
}

// NotifyUserDisconnected records a deliberate Disconnect.
func (a *AutoConnect) NotifyUserDisconnected() {
	a.state.UserIntent = IntentDisconnected
	a.state.ConsecutiveFailures = 0
	a.state.NextAttemptAtMs = 0
}

// NotifyToggleChanged records the auto-connect toggle being flipped.
func (a *AutoConnect) NotifyToggleChanged(enabled bool) {
	a.state.ConsecutiveFailures = 0
	a.state.NextAttemptAtMs = 0
	if enabled {
		a.state.UserIntent = IntentConnected
	}
}

func (a *AutoConnect) now() float64 {
	if a.deps.Now != nil {
		return a.deps.Now()
	}
	return float64(time.Now().UnixMilli())
}

// resolveServerID is the last connected server, else a fresh random one,
// re-rolled per attempt so a dead or decommissioned target doesn't saturate
// backoff forever. "" when there is none.
func (a *AutoConnect) resolveServerID() string {
	if a.deps == nil {
		return ""
	}
	lastID := a.deps.GetLastServerID()
	if lastID != "" {
		var visible []ServerInfo
		listed := false
		if a.deps.GetVisibleServers != nil {
			visible, listed = a.deps.GetVisibleServers()
		}
		if !listed || slices.ContainsFunc(visible, func(server ServerInfo) bool { return server.ID == lastID }) {
			return lastID
		}
	}
	return a.deps.GetFallbackServerID()
}

func (a *AutoConnect) shouldAttempt() bool {
	if a.deps == nil {
		return false
	}
	if !a.deps.GetEnabled() {
		return false
	}
	if !a.deps.GetAuthenticated() {
		return false
	}
	if a.state.UserIntent != IntentConnected {
		return false
	}
	if a.deps.GetConnectionInFlight() {
		return false
	}
	if a.state.InFlight {
		return false
	}
	state := a.deps.GetDaemonState()
	if state != "DISCONNECTED" && state != "ERROR" {
		return false
	}
	if a.deps.GetDaemonReconnecting != nil && a.deps.GetDaemonReconnecting() {
		return false
	}
	if a.resolveServerID() == "" {
		return false
	}
	if a.now() < a.state.NextAttemptAtMs {
		return false
	}
	return true
}

// runAttempt connects to the resolved server and calls done (if any) once
// the attempt has settled, or at once when there is nothing to try.
func (a *AutoConnect) runAttempt(done func()) {
	finish := func() {
		if done != nil {
			done()
		}
	}
	if a.deps == nil {
		finish()
		return
	}
	serverID := a.resolveServerID()
	if serverID == "" {
		finish()
		return
	}
	a.state.InFlight = true
	if a.deps.SetConnectionInFlight != nil {
		a.deps.SetConnectionInFlight(true)
	}
	a.deps.ProvisionAndSwitch(serverID, func(result *ConnectResult, err error) {
		a.settleAttempt(result, err)
		finish()
	})
}

// settleAttempt is everything after the TypeScript's await of
// provisionAndSwitch: err is its rejection.
func (a *AutoConnect) settleAttempt(result *ConnectResult, err error) {
	defer func() {
		a.state.InFlight = false
		if a.deps.SetConnectionInFlight != nil {
			a.deps.SetConnectionInFlight(false)
		}
	}()
	if err != nil {
		if a.state.UserIntent == IntentConnected {
			a.bumpBackoff()
		}
		return
	}
	// The user may have hit Disconnect while this was in flight; don't
	// override their intent by committing a connected state now.
	if a.state.UserIntent != IntentConnected {
		return
	}
	if result != nil && result.OK {
		a.state.ConsecutiveFailures = 0
		// A short cooldown even on success, so a tunnel that drops right back
		// to DISCONNECTED/ERROR doesn't refire on every poll tick.
		a.state.NextAttemptAtMs = a.now() + autoConnectBackoffMs[0]
		if a.deps.OnConnected != nil {
			a.deps.OnConnected(result.ServerID)
		}
	} else if result == nil || result.Error != "cancelled" {
		a.bumpBackoff()
	}
}

func (a *AutoConnect) bumpBackoff() {
	idx := int(math.Min(float64(a.state.ConsecutiveFailures), float64(len(autoConnectBackoffMs)-1)))
	a.state.NextAttemptAtMs = a.now() + autoConnectBackoffMs[idx]
	a.state.ConsecutiveFailures++
}

// NotifyStatusTick is called on every status poll: it starts an attempt when
// one is due, and returns without waiting for it.
func (a *AutoConnect) NotifyStatusTick() {
	if !a.shouldAttempt() {
		return
	}
	a.runAttempt(nil)
}

// AttemptInitialAutoConnect resets the intent to "connected" and attempts at
// once if allowed; done (if any) is called when that attempt has settled, or
// at once when none was due.
func (a *AutoConnect) AttemptInitialAutoConnect(done func()) {
	a.state.UserIntent = IntentConnected
	a.state.ConsecutiveFailures = 0
	a.state.NextAttemptAtMs = 0
	if !a.shouldAttempt() {
		if done != nil {
			done()
		}
		return
	}
	a.runAttempt(done)
}
