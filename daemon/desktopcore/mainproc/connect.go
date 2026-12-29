package mainproc

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// connectResult is ConnectResult: the daemon's reply plus the server it
// landed on. Error is "" when absent.
type connectResult struct {
	OK            bool   `json:"ok"`
	Error         string `json:"error,omitempty"`
	ServerID      string `json:"serverId,omitempty"`
	EntryServerID string `json:"entryServerId,omitempty"`
}

// errorOrUndefined is result.error as console printed it.
func (r connectResult) errorOrUndefined() any {
	if r.Error == "" {
		return clientkit.Undefined
	}
	return r.Error
}

/** Reconnects elsewhere once no transport gets through this server: the daemon
 *  walks transports, only the app can walk servers. */
func (m *Main) rotateAwayFromBlockedServer() {
	blockedServerID := m.lastServerID
	if !app.ShouldRotateServers(app.RotationDecision{
		TransportsExhausted:      true,
		ConnectionAttemptRunning: m.connectionAttemptRunning,
		RotationInFlight:         m.serverRotationInFlight,
		LastRotationAtMs:         m.lastServerRotationAtMs,
		NowMs:                    m.nowMs(),
	}) {
		return
	}

	m.serverRotationInFlight = true
	m.lastServerRotationAtMs = m.nowMs()
	defer func() { m.serverRotationInFlight = false }()
	err := func() error {
		// The peer this server exhausted on may be one the hub dropped; forget it
		// so the plan re-provisions a fresh peer here before rotating away.
		if blockedServerID != nil && *blockedServerID != "" {
			m.forgetProvisionedProfile(store.ProfileIDFor(*blockedServerID, deref(m.lastEntryServerID)))
		}
		plan, _ := awaitCall(m, func() ([]string, error) { return m.resolveTrayServerPlan(blockedServerID), nil })
		if plan == nil {
			m.consoleWarn("rotation: no server to try")
			return nil
		}
		name := "current server"
		if blockedServerID != nil {
			name = *blockedServerID
		}
		m.consoleWarn("rotation: " + name + " carries no transport; re-provisioning it, then other servers")
		entry, ok := m.entryForMain(plan[0])
		if !ok {
			m.consoleWarn("rotation: multihop is on but no entry server is available")
			return nil
		}
		result, err := m.provisionAndConnect(plan, entry)
		if err != nil {
			return err
		}
		if !result.OK {
			m.consoleWarn("rotation: reconnecting on another server failed", result.errorOrUndefined())
		}
		return nil
	}()
	if err != nil {
		m.consoleWarn("rotation: reconnecting on another server failed", sanitizeLog(err))
	}
}

func (m *Main) recoverFromNetworkChange() error {
	profileID := m.lastConnectedProfileID
	if profileID == nil || m.evicted(*profileID) || !app.ShouldRecoverFromNetworkChange(app.NetworkRecoveryDecision{
		AutoConnectEnabled:       m.autoConnectEnabled,
		UserDisconnected:         m.userDisconnected,
		LastConnectedProfileID:   profileID,
		ConnectionAttemptRunning: m.connectionAttemptRunning,
		RecoverInProgress:        m.networkRecoverInProg,
		LastRecoverAtMs:          m.lastNetworkRecoverAtMs,
		NowMs:                    m.nowMs(),
	}) {
		return nil
	}

	m.networkRecoverInProg = true
	m.connectionAttemptRunning = true
	// Tracked as a cancellable attempt so a user Disconnect (which calls
	// cancelAttempt) can interrupt this cascade instead of racing past it.
	attempt := m.attempts.Begin()
	defer func() {
		m.attempts.End(attempt)
		m.networkRecoverInProg = false
		m.connectionAttemptRunning = false
		m.refreshTrayStatus()
	}()
	err := func() error {
		// Refresh status first so we don't fire over an already-healthy tunnel.
		m.refreshTrayStatus()
		if m.trayStatusState == "CONNECTED" || m.trayStatusState == "CONNECTING" || m.trayStatusState == "DISCONNECTING" {
			return nil
		}
		// The daemon is still rebuilding a session it owns.
		if m.trayStatusReconnecting {
			return nil
		}
		// No physical link: the daemon is holding.
		if m.trayStatusOffline {
			return nil
		}
		if m.attempts.IsCancelled(attempt) {
			return nil
		}
		// Stamped only when a reconnect actually runs.
		m.lastNetworkRecoverAtMs = m.nowMs()
		m.consoleLog("network change detected — attempting reconnect")
		// No disconnect first: that would lower the kill switch for the whole reconnect.
		result, err := m.connectWithRecovery(*profileID)
		if err != nil {
			return err
		}
		if !result.OK {
			m.consoleWarn("network recover: reconnect failed", sanitizeLog(clientkit.Undefined))
		}
		return nil
	}()
	if err != nil {
		m.consoleWarn("network recover: unexpected error", sanitizeLog(err))
	}
	return nil
}

// Connects the profile the daemon already holds, with no hub contact — the way
// to reach a node while the hub (and its /api/register) is unreachable.
func (m *Main) connectExistingProfile(attempt *app.ConnectAttempt) (bool, error) {
	profileID := m.lastConnectedProfileID
	if profileID == nil {
		profileID = m.managedProfileID
	}
	if profileID == nil || *profileID == "" || m.evicted(*profileID) {
		return false, nil
	}

	config, err := m.daemonConfig("tray config", false)
	if err != nil {
		return false, err
	}
	if !hasProfile(config, *profileID) {
		return false, nil
	}

	if m.attempts.IsCancelled(attempt) {
		return false, nil
	}
	result, err := m.connectWithRecovery(*profileID)
	if err != nil {
		return false, err
	}
	// Stop can land while the daemon is mid-connect, and this path has no hub
	// call left to abort — so the tunnel has to be taken back down here.
	if m.attempts.IsCancelled(attempt) {
		if result.OK {
			m.disconnectQuietly("cancel-reuse", "cancel: fallback teardown failed")
		}
		return false, nil
	}
	if !result.OK {
		return false, nil
	}
	m.setLastConnectedProfileID(profileID)
	m.spawn(func() { m.persistLastConnection() })
	return true, nil
}

// disconnectQuietly is `daemonClient.disconnect({keepKillSwitch: lockdown,
// reason}).catch((err) => console.warn(label, sanitizeLog(err)))`.
func (m *Main) disconnectQuietly(reason, label string) {
	lockdown := m.lockdownEnabled
	_, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
		return m.daemon.Disconnect(ctx, daemonclient.DisconnectOptions{KeepKillSwitch: lockdown, Reason: reason})
	})
	if err != nil {
		m.consoleWarn(label, sanitizeLog(err))
	}
}

func (m *Main) reconnectExistingProfile() (bool, error) {
	if m.connectionAttemptRunning {
		return false, nil
	}

	m.connectionAttemptRunning = true
	// Tracked as a cancellable attempt, or Stop has nothing to interrupt here.
	attempt := m.attempts.Begin()
	defer func() {
		m.attempts.End(attempt)
		m.connectionAttemptRunning = false
	}()
	reconnected, err := awaitCall(m, func() (bool, error) { return m.connectExistingProfile(attempt) })
	if err == nil && !reconnected && m.attempts.IsCancelled(attempt) {
		err = &api.ConnectCancelledError{}
	}
	if err != nil {
		// Stop interrupts the daemon mid-connect, which answers 500 "context canceled".
		if m.attempts.IsCancelled(attempt) {
			return false, &api.ConnectCancelledError{}
		}
		return false, err
	}
	return reconnected, nil
}

// Only a hub that was never reached is worth retrying on the existing profile: one that
// answered, or may have got the register, has replaced that peer; a daemon error is not the hub's.
func isHubReachabilityFailure(err error) bool {
	var (
		ae *api.AuthError
		se *api.SubscriptionExpiredError
		cc *api.ConnectCancelledError
		hr *api.HubRequestUnansweredError
		dh *daemonclient.DaemonHTTPError
	)
	return !(errors.As(err, &ae) || errors.As(err, &se) || errors.As(err, &cc) || errors.As(err, &hr) && !api.NeverSent(err) || errors.As(err, &dh))
}

func (m *Main) connectFromTray() {
	if m.trayActionInProgress {
		return
	}

	m.userDisconnected = false
	m.trayActionInProgress = true
	m.updateTrayMenu()
	// Tracks whether we set ERROR ourselves, so the finally below doesn't let
	// a daemon refresh silently overwrite it with a normal idle state.
	explicitFailure := false
	defer func() {
		m.trayActionInProgress = false
		if explicitFailure {
			m.updateTrayMenu()
		} else {
			m.refreshTrayStatus()
		}
	}()
	fail := func(detail string) {
		m.trayStatusState = "ERROR"
		m.trayStatusDetail = detail
		explicitFailure = true
	}
	err := func() error {
		if m.connectionAttemptRunning {
			// A cascade already owns the connect.
			return nil
		}
		var exhaustedServerID *string
		reconnected, err := awaitCall(m, m.reconnectExistingProfile)
		if err == nil && reconnected {
			return nil
		}
		if err != nil {
			// Parked until the network returns, or stopped by the user.
			if errors.Is(err, daemonclient.ErrHostOffline) || isConnectCancelled(err) {
				return nil
			}
			if !errors.Is(err, daemonclient.ErrTransportExhausted) {
				return err
			}
			exhaustedServerID = m.lastServerID
		}

		// Force a fresh peer on the server that exhausted, in case the hub dropped
		// the cached one; the plan retries it first before other servers.
		if exhaustedServerID != nil && *exhaustedServerID != "" {
			m.forgetProvisionedProfile(store.ProfileIDFor(*exhaustedServerID, deref(m.lastEntryServerID)))
		}
		serverPlan, _ := awaitCall(m, func() ([]string, error) { return m.resolveTrayServerPlan(exhaustedServerID), nil })
		if serverPlan == nil {
			fail("no server available")
			return nil
		}

		entry, ok := m.entryForMain(serverPlan[0])
		if !ok {
			fail("multihop: no entry server available")
			return nil
		}
		result, err := awaitCall(m, func() (connectResult, error) { return m.provisionAndConnect(serverPlan, entry) })
		if err != nil {
			return err
		}
		if !result.OK {
			fail("connect request failed")
		}
		return nil
	}()
	if err != nil {
		m.consoleWarn("tray connect failed", sanitizeLog(err))
		fail("connect failed")
	}
}

func (m *Main) disconnectFromTray() {
	if m.trayActionInProgress {
		return
	}

	m.userDisconnected = true
	// Same as the renderer's Disconnect: an in-flight cascade would otherwise
	// bring the tunnel straight back up after the daemon disconnect.
	m.attempts.Cancel()
	m.trayActionInProgress = true
	m.updateTrayMenu()
	explicitFailure := false
	defer func() {
		m.trayActionInProgress = false
		if explicitFailure {
			m.updateTrayMenu()
		} else {
			m.refreshTrayStatus()
		}
	}()
	lockdown := m.lockdownEnabled
	result, err := withDaemonRestartOnUnavailable(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
		return m.daemon.Disconnect(ctx, daemonclient.DisconnectOptions{KeepKillSwitch: lockdown, Reason: "tray"})
	}, "tray disconnect", retryOptions{})
	if err != nil {
		m.consoleWarn("tray disconnect failed", sanitizeLog(err))
		m.trayStatusState = "ERROR"
		m.trayStatusDetail = "disconnect failed"
		explicitFailure = true
		return
	}
	if !result.OK {
		m.trayStatusState = "ERROR"
		m.trayStatusDetail = "disconnect request failed"
		explicitFailure = true
	}
}

// retryServer reads a hub server for the retry plan.
func retryServer(server any) app.RetryServer {
	id, _ := getString(server, "id")
	rs := app.RetryServer{ID: id}
	if load, ok := get(server, "load").(float64); ok {
		rs.Load = &load
	}
	return rs
}

func (m *Main) resolveTrayServerPlan(failedServerID *string) []string {
	servers, err := await(m, func(ctx context.Context) ([]any, error) { return m.api.GetServers(ctx) })
	if err != nil || len(servers) == 0 {
		// no servers available
		return nil
	}
	initialServerID, _ := getString(servers[0], "id")
	if m.lastServerID != nil {
		for _, s := range servers {
			if id, _ := getString(s, "id"); id == *m.lastServerID {
				initialServerID = *m.lastServerID
				break
			}
		}
	}
	retry := make([]app.RetryServer, len(servers))
	for i, s := range servers {
		retry[i] = retryServer(s)
	}
	plan := app.PlanAfterServerExhausted(app.BuildServerRetryOrder(retry, initialServerID), failedServerID)
	if len(plan) == 0 {
		return nil
	}
	return plan
}

/** Opens the hub through a Lockdown lock and, mid-session, routes it around the
 *  tunnel: a switch must not depend on the tunnel it is leaving. Best-effort. */
func (m *Main) permitHubBeforeProvisioning() {
	hubIP, ok := m.api.GetHubIp()
	hosts := []string{}
	if ok && hubIP != "" {
		hosts = []string{hubIP}
	}
	_, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) { return m.daemon.PermitHosts(ctx, hosts) })
	if err != nil {
		m.consoleWarn("hub permit failed", sanitizeLog(err))
	}
}

// hopServer lets a cached hub server take part in entry selection.
type hopServer struct{ o *clientkit.OrderedJSObject }

func (s hopServer) HopServer() profile.HopServer {
	id, _ := getString(s.o, "id")
	h := profile.HopServer{ID: id, Multihop: get(s.o, "multihop") == true}
	if load, ok := get(s.o, "load").(float64); ok {
		h.Load = &load
	}
	return h
}

/** The entry a main-driven connect must use. Not ok: multihop is on and nothing qualifies. */
func (m *Main) entryForMain(exitServerID string) (entry string, ok bool) {
	if !m.multihopPrefs.Enabled {
		return "", true
	}
	chosen := m.multihopPrefs.EntryServerID
	if chosen == nil {
		chosen = m.lastEntryServerID
	}
	cached := m.api.GetCachedServers()
	servers := make([]hopServer, len(cached))
	for i, s := range cached {
		servers[i] = hopServer{s}
	}
	found, ok := profile.ResolveEntry(servers, exitServerID, deref(chosen))
	if !ok {
		return "", false
	}
	return found.HopServer().ID, true
}

func findCached(servers []*clientkit.OrderedJSObject, id string) any {
	for _, s := range servers {
		if sid, _ := getString(s, "id"); sid == id {
			return s
		}
	}
	return nil
}

func (m *Main) fingerprintForServer(serverID, entryServerID string) string {
	servers := m.api.GetCachedServers()
	exit := findCached(servers, serverID)
	var server any = store.FingerprintedServer(exit)
	if entryServerID != "" {
		server = obj("exit", store.FingerprintedServer(exit), "entry", store.FingerprintedServer(findCached(servers, entryServerID)))
	}
	return store.ProfileFingerprint(store.FingerprintInput{
		WireguardMTU: float64(m.api.GetWireguardMtu()),
		CustomDNS:    m.api.GetCustomDns(),
		HubInTunnel:  m.api.GetHubInTunnel(),
		Server:       server,
	})
}

// noProfileID is for a hub that has none of our keys any more.
const noProfileID = "none"

// evicted: registering any other server since has ended this peer hub-side.
func (m *Main) evicted(profileID string) bool {
	if m.registeredProfileID != "" {
		return m.registeredProfileID != profileID
	}
	_, recorded := m.provisionedProfiles.Get(profileID)
	return recorded && !store.IsLatestProvision(m.provisionedProfiles, profileID)
}

// The still-fresh peer the hub registered on an earlier run, if any — reusing
// it turns a reconnect into zero hub round trips; the caller re-provisions on failure.
func (m *Main) reusableProfileForServer(serverID, entryServerID string) any {
	profileID := store.ProfileIDFor(serverID, entryServerID)
	var record *store.ProfileRecord
	if rec, ok := m.provisionedProfiles.Get(profileID); ok {
		record = &rec
	}
	if !store.IsReusable(record, m.fingerprintForServer(serverID, entryServerID), m.nowMs()) {
		return nil
	}
	if m.evicted(profileID) {
		return nil
	}
	config, err := m.daemonConfig("reuse-config", false)
	if err != nil {
		m.consoleWarn("reuse: could not read daemon config", sanitizeLog(err))
		return nil
	}
	for _, p := range profilesOf(config) {
		if idOf(p) == profileID {
			return p
		}
	}
	return nil
}

func (m *Main) provisionProfileForServer(serverID string, ctx context.Context, entryServerID string) (_ any, err error) {
	m.permitHubBeforeProvisioning()
	defer func() {
		// The hub knows one key per device. A register that went out may have cost every other server its peer,
		// for one we now know nothing about, so none of those is good for a reconnect any more.
		if err != nil && !api.NeverSent(err) && m.provisionedProfiles.Len() > 0 {
			m.provisionedProfiles = store.NewProfileRecords()
			m.spawn(func() { m.persistProvisionedProfiles() })
		}
	}()
	prof, err := awaitCtx(m, ctx, func(ctx context.Context) (*clientkit.OrderedJSObject, error) {
		return m.api.Provision(ctx, serverID, entryServerID)
	})
	if err != nil {
		// The hub had moved the device by the time the node refused it, so the server before is lost. The node's
		// own peer for us, if it had one, is still the old one.
		asked := store.ProfileIDFor(serverID, entryServerID)
		if strings.Contains(err.Error(), "NODE_PUSH_FAILED") && (m.evicted(asked) || deref(m.lastConnectedProfileID) != asked) {
			m.registeredProfileID = noProfileID
		}
		return nil, err
	}

	id := idOf(prof)
	m.registeredProfileID = id

	config, err := m.daemonConfig("provision-config", false)
	if err != nil {
		return nil, err
	}

	profiles := []any{}
	for _, p := range profilesOf(config) {
		if idOf(p) != id {
			profiles = append(profiles, p)
		}
	}
	profiles = append(profiles, prof)

	if _, err := m.daemonSetConfig(profiles, "provision-setConfig"); err != nil {
		return nil, err
	}
	m.rememberProvisionedProfile(id, serverID, entryServerID)
	return prof, nil
}

func (m *Main) rememberProvisionedProfile(profileID, serverID, entryServerID string) {
	m.provisionedProfiles = store.RecordProvision(m.provisionedProfiles, profileID, store.ProfileRecord{
		ServerID:      serverID,
		ProvisionedAt: m.nowMs(),
		Fingerprint:   m.fingerprintForServer(serverID, entryServerID),
	})
	m.spawn(func() { m.persistProvisionedProfiles() })
}

func (m *Main) forgetProvisionedProfile(profileID string) {
	m.provisionedProfiles = store.ForgetProfile(m.provisionedProfiles, profileID)
	m.spawn(func() { m.persistProvisionedProfiles() })
}

/** Forgets every cached peer and strips the app's own from the daemon's config, recorded or not. */
func (m *Main) discardProvisionedProfiles() {
	held := m.provisionedProfiles.Len() > 0 || m.lastConnectedProfileID != nil
	m.provisionedProfiles = store.NewProfileRecords()
	m.registeredProfileID = ""
	m.persistProvisionedProfiles()
	if !held {
		return
	}
	err := func() error {
		raw, err := await(m, func(ctx context.Context) (json.RawMessage, error) { return m.daemon.GetConfig(ctx) })
		if err != nil {
			return err
		}
		config, err := parseJSON(raw)
		if err != nil {
			return err
		}
		keep := []any{}
		for _, p := range profilesOf(config) {
			if _, ours := store.ServerIDForProfile(idOf(p)); !ours {
				keep = append(keep, p)
			}
		}
		_, err = await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
			return m.daemon.SetConfig(ctx, toJSON(keep))
		})
		return err
	}()
	if err != nil {
		m.consoleWarn("could not drop cached peers from the daemon config", sanitizeLog(err))
	}
}

func normalizeServerPlan(value any) ([]string, error) {
	list, ok := value.([]any)
	if !ok || len(list) == 0 || len(list) > 128 {
		return nil, newError("Invalid server retry plan")
	}
	serverIDs := []string{}
	for _, candidate := range list {
		s, ok := candidate.(string)
		if !ok || clientkit.JSTrim(s) == "" {
			return nil, newError("Invalid server retry plan")
		}
		serverID := clientkit.JSTrim(s)
		if !slices.Contains(serverIDs, serverID) {
			serverIDs = append(serverIDs, serverID)
		}
	}
	return serverIDs, nil
}

// dialOutcome is DialOutcome.
type dialOutcome struct {
	profile any
	result  daemonclient.OkResponse
}

func (m *Main) dialServer(prof any, index int, mode string, attempt *app.ConnectAttempt) (dialOutcome, error) {
	// Provisioning is several round trips; Stop must win before the daemon
	// receives a connect or switch request.
	if m.attempts.IsCancelled(attempt) {
		return dialOutcome{}, &api.ConnectCancelledError{}
	}

	id := idOf(prof)
	var result daemonclient.OkResponse
	var err error
	if mode == "switch" && index == 0 {
		opts := m.connectionOptions()
		result, err = withDaemonRestartOnUnavailable(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
			return m.daemon.Switch(ctx, id, opts)
		}, "switch", retryOptions{})
	} else {
		result, err = m.connectWithRecovery(id)
	}
	if err != nil {
		return dialOutcome{}, err
	}

	// Daemon connect can't be un-sent. If Stop landed mid-flight, tear it
	// back down while preserving Lockdown's kill switch.
	if m.attempts.IsCancelled(attempt) {
		if result.OK {
			m.disconnectQuietly("cancel-dial", "cancel: disconnect failed")
		}
		return dialOutcome{}, &api.ConnectCancelledError{}
	}
	return dialOutcome{profile: prof, result: result}, nil
}

/** Nil when the cached peer did not get us connected, having forgotten it. */
func (m *Main) dialReusedProfile(prof any, index int, mode string, attempt *app.ConnectAttempt) (*dialOutcome, error) {
	outcome, err := m.dialServer(prof, index, mode, attempt)
	if err != nil {
		if isConnectCancelled(err) || errors.Is(err, daemonclient.ErrHostOffline) || m.attempts.IsCancelled(attempt) {
			return nil, err
		}
		m.consoleWarn("reuse: "+idOf(prof)+" failed, re-provisioning", sanitizeLog(err))
		m.forgetProvisionedProfile(idOf(prof))
		return nil, nil
	}
	if outcome.result.OK {
		return &outcome, nil
	}
	m.forgetProvisionedProfile(idOf(prof))
	return nil, nil
}

func (m *Main) provisionAcrossServers(serverIDs []string, mode string, entryServerID string) (result connectResult, err error) {
	if m.connectionAttemptRunning {
		return connectResult{OK: false, Error: "connect-in-progress"}, nil
	}
	m.connectionAttemptRunning = true
	// A user-driven attempt outranks the cooldown from the last failed cascade.
	m.api.RetryHubNow()
	attempt := m.attempts.Begin()
	var initialProfiles []any
	haveInitial := false
	configChanged := false
	committed := false
	provisioned := map[string]any{}
	defer func() {
		if configChanged && !committed && haveInitial {
			// Re-provisioning a server made its node drop the key in the snapshot's profile; keep the live one.
			restored := make([]any, len(initialProfiles))
			for i, p := range initialProfiles {
				if live, ok := provisioned[idOf(p)]; ok {
					restored[i] = live
				} else {
					restored[i] = p
				}
			}
			if _, rerr := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
				return m.daemon.SetConfig(ctx, toJSON(restored))
			}); rerr != nil {
				m.consoleWarn("connect: profile restore failed", sanitizeLog(rerr))
			}
		}
		cancelledDuringCleanup := !committed && m.attempts.IsCancelled(attempt)
		m.attempts.End(attempt)
		m.connectionAttemptRunning = false
		if cancelledDuringCleanup {
			result, err = connectResult{OK: false, Error: "cancelled"}, nil
		}
	}()

	result, err = func() (connectResult, error) {
		initialConfig, err := m.daemonConfig("connect-config-snapshot", false)
		if err != nil {
			return connectResult{}, err
		}
		initialProfiles = profilesOf(initialConfig)
		haveInitial = true
		if entryServerID != "" {
			entry := findCached(m.api.GetCachedServers(), entryServerID)
			if entry == nil || !clientkit.JSTruthy(get(entry, "multihop")) {
				return connectResult{OK: false, Error: "entry-unavailable"}, nil
			}
		}
		// The hub refuses a hop whose two ends are the same node.
		exits := []string{}
		for _, id := range serverIDs {
			if id != entryServerID {
				exits = append(exits, id)
			}
		}
		if len(exits) == 0 {
			return connectResult{OK: false, Error: "no-exit"}, nil
		}
		candidates := exits
		if m.preferredTransport != "auto" {
			candidates = exits[:1]
		}
		outcome, err := app.RunServerFallback(context.Background(), candidates,
			func(_ context.Context, serverID string, index int) (dialOutcome, error) {
				reused := m.reusableProfileForServer(serverID, entryServerID)
				if reused != nil {
					// The hub may have dropped the peer behind our back, so a failure
					// here re-provisions the same server rather than cascading away.
					out, err := m.dialReusedProfile(reused, index, mode, attempt)
					if err != nil {
						return dialOutcome{}, err
					}
					if out != nil {
						return *out, nil
					}
				}

				if m.attempts.IsCancelled(attempt) {
					return dialOutcome{}, &api.ConnectCancelledError{}
				}
				prof, err := m.provisionProfileForServer(serverID, attempt.Context(), entryServerID)
				if err != nil {
					return dialOutcome{}, err
				}
				provisioned[idOf(prof)] = prof
				configChanged = true
				return m.dialServer(prof, index, mode, attempt)
			},
			func(_ context.Context, err error) (bool, error) {
				return m.preferredTransport == "auto" && errors.Is(err, daemonclient.ErrTransportExhausted), nil
			})
		if err != nil {
			return connectResult{}, err
		}

		if outcome.Value.result.OK {
			m.provisionedProfiles = store.DropExpired(m.provisionedProfiles, m.nowMs())
			committedProfiles := store.CommitProfileSet(initialProfiles, outcome.Value.profile,
				m.provisionedProfiles.Keys(), idOf)
			if _, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
				return m.daemon.SetConfig(ctx, toJSON(committedProfiles))
			}); err != nil {
				m.consoleWarn("connect: profile cleanup failed", sanitizeLog(err))
			}
			ids := make([]string, len(committedProfiles))
			for i, p := range committedProfiles {
				ids[i] = idOf(p)
			}
			m.provisionedProfiles = store.RetainOnly(m.provisionedProfiles, ids)
			m.spawn(func() { m.persistProvisionedProfiles() })
			if m.attempts.IsCancelled(attempt) {
				m.disconnectQuietly("cancel-cleanup", "cancel: disconnect after cleanup failed")
				return connectResult{}, &api.ConnectCancelledError{}
			}
			committed = true
			m.attempts.Commit(attempt)
			winner := idOf(outcome.Value.profile)
			m.managedProfileID = &winner
			m.lastServerID = strPtr(outcome.ServerID)
			if entryServerID != "" {
				m.lastEntryServerID = strPtr(entryServerID)
			} else {
				m.lastEntryServerID = nil
			}
			m.setLastConnectedProfileID(strPtr(winner))
			m.spawn(func() { m.persistLastConnection() })
		}
		return connectResult{OK: outcome.Value.result.OK, ServerID: outcome.ServerID, EntryServerID: entryServerID}, nil
	}()
	if err != nil {
		// A cancelled attempt aborts its in-flight request, which surfaces here.
		if isConnectCancelled(err) || m.attempts.IsCancelled(attempt) {
			return connectResult{OK: false, Error: "cancelled"}, nil
		}
		if errors.Is(err, daemonclient.ErrTransportExhausted) {
			var surveyed *string
			if len(serverIDs) > 0 && serverIDs[0] != "" {
				surveyed = strPtr(store.ProfileIDFor(serverIDs[0], entryServerID))
			}
			m.surveyAfterExhaustion(surveyed)
			return connectResult{OK: false, Error: "all-servers-exhausted"}, nil
		}
		// The daemon is holding the session (kill switch armed) and connects
		// itself once the host has a network.
		if errors.Is(err, daemonclient.ErrHostOffline) {
			return connectResult{OK: false, Error: "offline"}, nil
		}
		return connectResult{}, err
	}
	return result, nil
}

// Provisions and connects, falling back to the profile the daemon already
// holds when the hub is unreachable. Switching has no such fallback.
func (m *Main) provisionAndConnect(serverIDs []string, entryServerID string) (connectResult, error) {
	result, err := awaitCall(m, func() (connectResult, error) {
		return m.provisionAcrossServers(serverIDs, "connect", entryServerID)
	})
	if err == nil {
		return result, nil
	}
	if !isHubReachabilityFailure(err) {
		return connectResult{}, err
	}
	m.consoleWarn("connect: hub unreachable, trying the last working profile", sanitizeLog(err))
	reconnected, fallbackErr := awaitCall(m, m.reconnectExistingProfile)
	if fallbackErr != nil {
		if errors.Is(fallbackErr, daemonclient.ErrHostOffline) {
			return connectResult{OK: false, Error: "offline"}, nil
		}
		if isConnectCancelled(fallbackErr) {
			return connectResult{OK: false, Error: "cancelled"}, nil
		}
		return connectResult{}, fallbackErr
	}
	if reconnected {
		return connectResult{OK: true, ServerID: deref(m.lastServerID), EntryServerID: deref(m.lastEntryServerID)}, nil
	}
	return connectResult{}, err
}

func (m *Main) provisionAndSwitch(serverIDs []string, entryServerID string) (connectResult, error) {
	return m.provisionAcrossServers(serverIDs, "switch", entryServerID)
}

/** Stop the in-flight connect attempt; never tears down a wanted connection. */
func (m *Main) cancelConnectAttempt() {
	if m.attempts.Cancel() == nil {
		return
	}

	// Straight to disconnect, with no status round-trip first.
	lockdown := m.lockdownEnabled
	if _, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
		return m.daemon.Disconnect(ctx, daemonclient.DisconnectOptions{KeepKillSwitch: lockdown, Reason: "cancel-attempt"})
	}); err != nil {
		m.consoleWarn("cancel: daemon teardown failed", sanitizeLog(err))
	}
	m.refreshTrayStatus()
}

func (m *Main) connectionOptions() daemonclient.ConnectOptions {
	opts := daemonclient.ConnectOptions{AllowLAN: m.allowLanEnabled, Lockdown: m.lockdownEnabled}
	if m.preferredTransport != "auto" {
		opts.PreferredTransport = m.preferredTransport
	}
	// Racing only ever applies to auto mode, so a pinned transport never sends it.
	if m.preferredTransport == "auto" && !m.transportRaceEnabled {
		opts.DisableTransportRace = true
	}
	if m.gamingModeEnabled {
		opts.GamingMode = true
	}
	return opts
}

// daemonConfig is `await withDaemonRestartOnUnavailable(() =>
// daemonClient.getConfig(), action, {allowRestart})`, parsed.
func (m *Main) daemonConfig(action string, allowRestart bool) (any, error) {
	raw, err := withDaemonRestartOnUnavailable(m, func(ctx context.Context) (json.RawMessage, error) {
		return m.daemon.GetConfig(ctx)
	}, action, retryOptions{allowRestart: &allowRestart})
	if err != nil {
		return nil, err
	}
	return parseJSON(raw)
}

// daemonSetConfig is withDaemonRestartOnUnavailable(() => setConfig(profiles), action).
func (m *Main) daemonSetConfig(profiles []any, action string) (daemonclient.OkResponse, error) {
	body := toJSON(profiles)
	return withDaemonRestartOnUnavailable(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
		return m.daemon.SetConfig(ctx, body)
	}, action, retryOptions{})
}

func hasProfile(config any, id string) bool {
	for _, p := range profilesOf(config) {
		if idOf(p) == id {
			return true
		}
	}
	return false
}
