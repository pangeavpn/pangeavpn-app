package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// index.ts lines 2144–2717: switching servers, disconnect, rotation, and the
// settings toggles (hub methods, network, startup, notifications, panic wipe,
// lockdown).

// Where this rotation cycle has been. Persisted so a relaunch resumes the
// cycle instead of handing back the server the user just left.
const rotationKey = "pangea:rotationVisited"

type stateC struct {
	rotationVisited []string

	hubMethodToggles     map[string]*dom.Node
	hubMethodNames       []string
	hubMethodBadges      map[string]*dom.Node
	hubMethodResults     map[string]*dom.Node
	hubMethodTestButtons map[string]*dom.Node
}

func (p *Presenter) moduleC() {
	// Deliberately not `async`: the teardown runs detached so the screen goes idle
	// on the click, not on the daemon's reply. A blocked hub used to strand it here.
	onClick(p.serverDisconnectBtn, func() {
		// Mid-connect this is Stop: cancel the attempt in main, or it brings the
		// tunnel up a moment later. Its own finally clears the busy state.
		stoppingAttempt := p.connectInFlight

		if p.clearActiveConnectionMessages != nil {
			p.clearActiveConnectionMessages()
		}
		p.ac.NotifyUserDisconnected()
		p.beginOptimisticDisconnect()
		if stoppingAttempt {
			p.setUiMessage(p.t("connect.cancelled"))
		} else {
			p.setUiMessage(p.t("connect.disconnecting"))
		}

		p.async(func() {
			var err error
			if stoppingAttempt {
				// cancelConnect() is a no-op once main has committed the attempt, so
				// follow with an explicit teardown — a redundant disconnect is a no-op.
				err = p.await(p.invoke(bridge.ChCancelConnect))
				if err == nil {
					err = p.await(p.invoke(bridge.ChDisconnect))
				}
			} else {
				type okResponse struct {
					OK bool `json:"ok"`
				}
				var result okResponse
				result, err = call[okResponse](p, bridge.ChDisconnect)
				if err == nil && !result.OK {
					p.setUiMessage(p.t("connect.disconnectFailed"))
				}
			}
			if err != nil {
				errorContext := "serverDisconnect"
				if stoppingAttempt {
					errorContext = "cancelConnect"
				}
				p.setUiMessage(p.reportError(errorContext, err))
			}
			p.reconcileDisconnect()
		})
	})

	onClick(p.serverRotateBtn, func() { p.async(p.rotateServer) })

	p.rotationVisited = p.readRotation()

	// Settings toggles sit under the overlay that covers #uiMessage, so feedback
	// goes through showToast; each reverts its checkbox if the backend call fails.
	on(p.settingsOverlay, "change", func(*dom.Event) { p.updateSettingsSummaries() })

	p.hubMethodToggles = map[string]*dom.Node{
		"directIp":    p.hubDirectIpToggle,
		"reality":     p.hubRealityToggle,
		"shadowsocks": p.hubShadowsocksToggle,
		"fronted":     p.hubFrontedToggle,
		"normal":      p.hubNormalToggle,
	}

	// Object.keys(hubMethodToggles): the literal's order.
	p.hubMethodNames = view.HubMethodNames

	p.hubMethodBadges = map[string]*dom.Node{}
	for _, name := range p.hubMethodNames {
		p.hubMethodBadges[name] = p.hubMethodElement(name, "Badge")
	}
	p.hubMethodResults = map[string]*dom.Node{}
	for _, name := range p.hubMethodNames {
		p.hubMethodResults[name] = p.hubMethodElement(name, "Result")
	}
	p.hubMethodTestButtons = map[string]*dom.Node{}
	for _, name := range p.hubMethodNames {
		p.hubMethodTestButtons[name] = p.hubMethodElement(name, "TestBtn")
	}

	for _, name := range p.hubMethodNames {
		p.wireHubMethodToggle(name)
	}

	for _, name := range p.hubMethodNames {
		p.wireHubMethodTest(name)
	}

	p.wireBooleanToggle(
		p.allowLanToggle,
		func(value bool) *loop.Promise { return p.invoke(bridge.ChSetAllowLan, value) },
		wireBooleanToggleKeys{on: "toggle.allowLan.on", off: "toggle.allowLan.off"},
		"allowLan",
	)

	p.wireBooleanToggle(
		p.transportRaceToggle,
		func(value bool) *loop.Promise { return p.invoke(bridge.ChSetTransportRace, value) },
		wireBooleanToggleKeys{on: "toggle.transportRace.on", off: "toggle.transportRace.off"},
		"transportRace",
	)

	p.wireBooleanToggle(
		p.gamingModeToggle,
		func(value bool) *loop.Promise { return p.invoke(bridge.ChSetGamingMode, value) },
		wireBooleanToggleKeys{on: "toggle.gamingMode.on", off: "toggle.gamingMode.off"},
		"gamingMode",
	)

	p.wireBooleanToggle(
		p.postQuantumToggle,
		func(value bool) *loop.Promise { return p.invoke(bridge.ChSetPostQuantum, value) },
		wireBooleanToggleKeys{on: "toggle.postQuantum.on", off: "toggle.postQuantum.off"},
		"postQuantum",
	)

	p.wireBooleanToggle(
		p.hubInTunnelToggle,
		func(value bool) *loop.Promise { return p.invoke(bridge.ChSetHubInTunnel, value) },
		wireBooleanToggleKeys{on: "toggle.hubInTunnel.on", off: "toggle.hubInTunnel.off"},
		"hubInTunnel",
	)

	// Commits on blur/Enter. Main owns validation and returns what it actually
	// stored, so the field always ends up showing the truth rather than the typo.
	p.onAsync(p.wireguardMtuInput, "change", func() {
		requested := strings.TrimSpace(p.wireguardMtuInput.Value())
		requestedNum := parseJSNumber(requested)
		// IPC carried NaN/Infinity as numbers; JSON cannot. Main's normalizeMtu
		// rejects them exactly as it rejects null, so null stands in.
		var arg any = requestedNum
		if math.IsNaN(requestedNum) || math.IsInf(requestedNum, 0) {
			arg = nil
		}
		reply, err := call[json.RawMessage](p, bridge.ChSetWireguardMtu, arg)
		if err != nil {
			current, gerr := call[float64](p, bridge.ChGetWireguardMtu)
			if gerr != nil {
				current = mtuDefault
			}
			p.wireguardMtuInput.SetValue(jsNum(current))
			p.showToast(p.reportError("wireguardMtu", err, p.t("toggle.updateFailed")), 5000, false)
			return
		}
		// Always show what was actually stored; the field self-corrects, so there's
		// no invalid state to style — the toast explains why it changed.
		// The reply is whatever main sent: String(stored) and the !== compare
		// work on the JS value, not a number decoded from it.
		var stored any
		_ = json.Unmarshal(reply, &stored)
		p.wireguardMtuInput.SetValue(clientkit.JSString(stored))
		storedNum, isNum := stored.(float64)
		rejected := requested == "" || !isNum || requestedNum != storedNum
		if rejected {
			p.showToast(p.t("settings.network.mtu.invalid", "min", mtuMin, "max", mtuMax), 5000, false)
		} else {
			p.showToast(p.t("settings.network.mtu.saved", "mtu", stored), 4000, true)
		}
	})

	p.onAsync(p.dnsPresetSelect, "change", func() {
		choice := p.dnsPresetSelect.Value()
		servers, ok := view.DNSServersFor(choice)
		if !ok {
			p.customDnsField.SetHidden(false)
			p.customDnsInput.Focus()
			p.customDnsInput.Select()
			return
		}
		p.saveDns(strings.Join(servers, ", "))
	})

	p.onAsync(p.customDnsInput, "change", func() {
		p.saveDns(strings.TrimSpace(p.customDnsInput.Value()))
	})

	p.onAsync(p.preferredTransportSelect, "change", func() {
		previous, ok := p.preferredTransportSelect.Data("previousValue")
		if !ok {
			previous = "auto"
		}
		choice := p.preferredTransportSelect.Value()
		if err := p.await(p.invoke(bridge.ChSetPreferredTransport, choice)); err != nil {
			p.preferredTransportSelect.SetValue(previous)
			// The revert lands after the change event, so the picker needs telling.
			p.syncTransportChoice()
			p.showToast(p.reportError("preferredTransport", err, p.t("toggle.updateFailed")), 5000, false)
			return
		}
		p.preferredTransportSelect.SetData("previousValue", choice)
		// Re-filter the server list: hide servers that don't support the new choice.
		p.renderServers()
		p.showToast(p.t("toggle.preferredTransport.updated"), 4000, true)
	})

	p.onAsync(p.launchAtStartupToggle, "change", func() {
		if err := p.await(p.invoke(bridge.ChSetLaunchAtStartup, p.launchAtStartupToggle.Checked())); err != nil {
			p.launchAtStartupToggle.SetChecked(!p.launchAtStartupToggle.Checked())
			p.showToast(p.reportError("launchAtStartup", err, p.t("toggle.launch.failed")), 5000, false)
			return
		}
		if p.launchAtStartupToggle.Checked() {
			p.showToast(p.t("toggle.launch.on"), 3000, true)
		} else {
			p.showToast(p.t("toggle.launch.off"), 3000, true)
		}
	})

	p.onAsync(p.autoConnectToggle, "change", func() {
		p.autoConnectLocal = p.autoConnectToggle.Checked()
		if err := p.await(p.invoke(bridge.ChSetAutoConnect, p.autoConnectLocal)); err != nil {
			p.autoConnectLocal = !p.autoConnectLocal
			p.autoConnectToggle.SetChecked(p.autoConnectLocal)
			p.showToast(p.reportError("autoConnect", err, p.t("toggle.autoConnect.failed")), 5000, false)
			return
		}
		p.ac.NotifyToggleChanged(p.autoConnectLocal)
		if p.autoConnectLocal {
			p.showToast(p.t("toggle.autoConnect.on"), 4000, true)
			p.ac.AttemptInitialAutoConnect(nil)
		} else {
			p.showToast(p.t("toggle.autoConnect.off"), 4000, true)
		}
	})

	p.onAsync(p.notificationsToggle, "change", func() {
		requested := p.notificationsToggle.Checked()
		if err := p.await(p.invoke(bridge.ChSetNotifications, requested)); err != nil {
			p.notificationsToggle.SetChecked(!requested)
			p.showToast(p.reportError("notifications", err, p.t("toggle.notifications.failed")), 5000, false)
			return
		}
		key := "toggle.notifications.off"
		if requested {
			key = "toggle.notifications.on"
		}
		p.showToast(p.t(key), 4000, true)
	})

	// Only macOS has a Dock; elsewhere the row stays hidden.
	p.showInDockRow.SetHidden(p.platform != "darwin")
	p.onAsync(p.showInDockToggle, "change", func() {
		requested := p.showInDockToggle.Checked()
		if err := p.await(p.invoke(bridge.ChSetShowInDock, requested)); err != nil {
			p.showInDockToggle.SetChecked(!requested)
			p.showToast(p.reportError("showInDock", err, p.t("toggle.dock.failed")), 5000, false)
		}
	})

	p.onAsync(p.iconMatchesAccentToggle, "change", func() {
		requested := p.iconMatchesAccentToggle.Checked()
		if err := p.await(p.invoke(bridge.ChSetIconMatchesAccent, requested)); err != nil {
			p.iconMatchesAccentToggle.SetChecked(!requested)
			p.showToast(p.reportError("iconMatchesAccent", err, p.t("toggle.dock.failed")), 5000, false)
		}
	})

	p.onAsync(p.panicWipeToggle, "change", func() {
		requested := p.panicWipeToggle.Checked()
		if err := p.await(p.invoke(bridge.ChSetPanicWipe, requested)); err != nil {
			p.panicWipeToggle.SetChecked(!requested)
			p.showToast(p.reportError("panicWipe", err, p.t("toggle.panic.failed")), 5000, false)
			return
		}
		key := "toggle.panic.off"
		if requested {
			key = "toggle.panic.on"
		}
		p.showToast(p.t(key), 4000, true)
	})

	p.onAsync(p.deadDropToggle, "change", func() {
		requested := p.deadDropToggle.Checked()
		if err := p.await(p.invoke(bridge.ChSetDeadDrop, requested)); err != nil {
			p.deadDropToggle.SetChecked(!requested)
			p.showToast(p.reportError("deadDrop", err, p.t("toggle.updateFailed")), 5000, false)
			return
		}
		if requested {
			p.showToast(p.t("toggle.deadDrop.on"), 4000, true)
		} else {
			p.showToast(p.t("toggle.deadDrop.off"), 4000, true)
		}
	})

	p.onAsync(p.lockdownToggle, "change", func() {
		p.lockdownLocal = p.lockdownToggle.Checked()
		if err := p.await(p.invoke(bridge.ChSetLockdown, p.lockdownLocal)); err != nil {
			p.lockdownLocal = !p.lockdownLocal
			p.lockdownToggle.SetChecked(p.lockdownLocal)
			p.showToast(p.reportError("lockdown", err, p.t("toggle.lockdown.failed")), 5000, false)
			return
		}
		if p.lockdownLocal {
			p.showToast(p.t("toggle.lockdown.on"), 5000, true)
		} else {
			p.showToast(p.t("toggle.lockdown.off"), 5000, true)
		}
	})
}

// A hub error thrown after the daemon already recovered on its own would
// stick a scary message under a live tunnel; trust the daemon's answer.
func (p *Presenter) showErrorUnlessConnected(message string) {
	status := p.refreshStatus()
	if status != nil && status.State == "CONNECTED" && p.ac.UserIntent() != "disconnected" {
		p.setUiMessage(p.t("connect.connected"))
		p.ac.NotifyUserConnected()
	} else {
		p.setUiMessage(message)
	}
}

// landedOn: the daemon is up on the requested exit (with or without a hop)
// and the user still wants it.
func (p *Presenter) landedOn(status *StatusResponse, serverId string) bool {
	return status != nil && status.State == "CONNECTED" && status.ServerID == serverId && p.ac.UserIntent() != "disconnected"
}

// switchToServer: plan defaults to serverRetryPlan(serverId) in TS; callers
// pass it explicitly.
func (p *Presenter) switchToServer(serverId string, plan []string) *ConnectResult {
	if serverId == "" {
		return nil
	}
	hop, ok := p.hopFor(serverId)
	if !ok {
		p.setUiMessage(p.t("connect.noEntry"))
		return nil
	}

	p.ac.NotifyConnectRequested()
	p.serverWorking = true
	p.connectInFlight = true
	connectingSince := p.showConnectingState()
	p.updateServerControlStates()
	p.setUiMessage(p.t("connect.switching"))
	clearProgressMessages := p.startConnectionProgressMessages()
	defer func() {
		clearProgressMessages()
		p.connectingVisual = false
		p.serverWorking = false
		p.connectInFlight = false
		p.updateServerControlStates()
	}()
	switchFailed := false

	exits := []string{}
	for _, id := range plan {
		if id != hop {
			exits = append(exits, id)
		}
	}
	// preload: entryServerId ?? null.
	var entry any
	if hop != "" {
		entry = hop
	}
	result, err := call[ConnectResult](p, bridge.ChProvisionAndSwitch, exits, entry)
	if err == nil {
		clearProgressMessages()
		if result.OK && p.ac.UserIntent() == "disconnected" {
			p.setUiMessage(p.t("connect.cancelled"))
		} else if result.OK {
			p.applyConnectedServer(result.ServerID, result.EntryServerID)
			p.setUiMessage(p.t("connect.connected"))
			p.ac.NotifyUserConnected()
			p.async(p.refreshLastServer)
		} else if result.Error == "cancelled" {
			p.setUiMessage(p.t("connect.cancelled"))
		} else if result.Error == "offline" {
			p.setUiMessage(p.t("connect.offline"))
		} else {
			switchFailed = true
		}
		p.settleConnectingState(connectingSince)
		status := p.refreshStatus()
		// Only a tunnel that ended up on the chosen server counts; still sitting on
		// the old one is a failed switch, however healthy it is.
		if switchFailed {
			if p.landedOn(status, serverId) {
				p.setUiMessage(p.t("connect.connected"))
			} else {
				p.setUiMessage(p.t("connect.switchFailed"))
			}
		}
		return &result
	}

	clearProgressMessages()
	// A null reply would throw on .authenticated, which the TS swallows.
	if state, aerr := call[*AuthState](p, bridge.ChAuthGetState); aerr == nil && state != nil {
		if !state.Authenticated {
			p.authState = AuthState{Authenticated: false, User: nil}
			p.servers = []*Server{}
			p.updateAuthUI()
			p.renderServers()
			p.showToast(p.t("auth.signedOutRetry"), 5000, false)
			return nil
		}
	}
	message := p.reportError("serverSwitch", err)
	p.settleConnectingState(connectingSince)
	if p.landedOn(p.refreshStatus(), serverId) {
		p.setUiMessage(p.t("connect.connected"))
		p.ac.NotifyUserConnected()
	} else {
		p.setUiMessage(message)
	}
	return nil
}

// reconcileDisconnect polls until the daemon confirms the teardown the user
// already sees, so a tunnel that outlived its optimistic window is not left
// misreported.
func (p *Presenter) reconcileDisconnect() {
	for attempt := 0; attempt < 6; attempt++ {
		status := p.refreshStatus()
		// A newer Connect supersedes this Stop — bail before touching its message.
		if !p.disconnectingVisual {
			return
		}
		if status == nil || status.State == "DISCONNECTED" {
			if status != nil {
				p.setUiMessage(p.t("connect.disconnected"))
			}
			return
		}
		p.sleep(750)
	}
}

func (p *Presenter) readRotation() []string {
	raw, ok := p.getItem(rotationKey)
	if !ok {
		raw = "[]"
	}
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return []string{}
	}
	list, isArray := parsed.([]any)
	if !isArray {
		return []string{}
	}
	out := []string{}
	for _, v := range list {
		if id, isString := v.(string); isString {
			out = append(out, id)
		}
	}
	return out
}

func (p *Presenter) saveRotation() {
	// JSON.stringify: no HTML escaping.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p.rotationVisited); err != nil {
		// Losing the list costs at most one repeat, so carry on.
		return
	}
	p.setItem(rotationKey, strings.TrimSuffix(buf.String(), "\n"))
}

func (p *Presenter) rotationFrom(serverId string) view.RotationPlan {
	visible := []view.ServerInfo{}
	for _, s := range p.getVisibleServers() {
		visible = append(visible, s.view())
	}
	return view.PlanRotation(view.BuildServerRetryOrder(visible, serverId), serverId, p.rotationVisited)
}

func (p *Presenter) canRotate() bool {
	if p.currentDaemonState != "CONNECTED" || p.serverWorking || p.connectInFlight || p.disconnectingVisual {
		return false
	}
	if !p.authState.Authenticated || (p.entitled != nil && !*p.entitled) {
		return false
	}
	return len(p.rotationFrom(p.serverSelect.Value()).Plan) > 0
}

// rotateServer: the plan lands on the first server that answers; everything
// before it is remembered as tried so the next press moves on rather than
// retrying it.
func (p *Presenter) rotateServer() {
	if !p.canRotate() {
		return
	}
	leaving := p.serverSelect.Value()
	rotation := p.rotationFrom(leaving)
	plan, visited := rotation.Plan, rotation.Visited
	region := view.RegionOfServer(p.visibleRegions, plan[0])
	if region != nil {
		p.rememberRegion(region.Key)
	}
	p.serverSelect.SetValue(plan[0])
	p.syncServerPicker()
	result := p.switchToServer(plan[0], plan)
	// A Stop that raced the switch is neither a landing nor a failed attempt.
	cancelled := p.ac.UserIntent() == "disconnected"
	landed := ""
	if result != nil && result.OK && !cancelled {
		landed = result.ServerID
	}
	if !cancelled {
		p.rotationVisited = view.RecordRotation(visited, leaving, plan, landed)
		p.saveRotation()
	}
	if landed != "" {
		p.pinnedNodeId = landed
	} else {
		p.serverSelect.SetValue(leaving)
		p.syncServerPicker()
	}
	p.renderServers()
}

func (p *Presenter) hubMethodElement(name string, suffix string) *dom.Node {
	id := "hub" + strings.ToUpper(name[:1]) + name[1:] + suffix
	return p.byID(id)
}

// renderHubMethods mirrors main-process state onto the switches, and locks
// the last one on so the user cannot leave the app with no way to reach the hub.
func (p *Presenter) renderHubMethods(methods HubMethodFlags) {
	enabled := 0
	for _, name := range p.hubMethodNames {
		if methods[name] {
			enabled++
		}
	}
	for _, name := range p.hubMethodNames {
		toggle := p.hubMethodToggles[name]
		toggle.SetChecked(methods[name])
		toggle.SetDisabled(enabled == 1 && methods[name])
		if toggle.Disabled() {
			toggle.SetTitle(p.t("settings.provisioning.lastMethod"))
		} else {
			toggle.SetTitle("")
		}
	}
	p.updateSettingsSummaries()
}

// hubMethodSetResult is pangeaApi.setHubMethod's reply.
type hubMethodSetResult struct {
	Methods HubMethodFlags `json:"methods"`
	Applied bool           `json:"applied"`
}

func (p *Presenter) wireHubMethodToggle(name string) {
	p.onAsync(p.hubMethodToggles[name], "change", func() {
		requested := p.hubMethodToggles[name].Checked()
		result, err := call[hubMethodSetResult](p, bridge.ChSetHubMethod, name, requested)
		if err == nil && result.Methods == nil {
			// renderHubMethods(undefined) threw reading the first method.
			err = errors.New("TypeError: Cannot read properties of undefined (reading '" + p.hubMethodNames[0] + "')")
		}
		if err != nil {
			p.hubMethodToggles[name].SetChecked(!requested)
			p.showToast(p.reportError("hubMethod:"+name, err, p.t("toggle.updateFailed")), 5000, false)
			return
		}
		p.renderHubMethods(result.Methods)
		if !result.Applied {
			p.showToast(p.t("settings.provisioning.lastMethod"), 4000, true)
			return
		}
		state := p.t("toggle.hubMethod.off")
		if requested {
			state = p.t("toggle.hubMethod.on")
		}
		p.showToast(p.t(view.HubMethodTitleKeys[name])+" — "+state, 3000, true)
	})
}

// renderHubStatus names the method carrying account traffic right now, on
// the row and in the line above the list.
func (p *Presenter) renderHubStatus(status view.HubStatus) {
	for _, name := range p.hubMethodNames {
		p.hubMethodBadges[name].SetHidden(status.Active != name)
	}
	if status.Active != "" {
		p.hubActiveDot.SetData("state", "live")
	} else {
		p.hubActiveDot.SetData("state", "idle")
	}
	p.hubActiveTextEl.SetTextContent(view.HubActiveText(status, p.vt))
}

// wireHubMethodTest probes one method on demand. Every button is locked while
// a probe runs — the main process only tests one at a time.
func (p *Presenter) wireHubMethodTest(name string) {
	p.onAsync(p.hubMethodTestButtons[name], "click", func() {
		output := p.hubMethodResults[name]
		output.SetHidden(false)
		output.SetData("state", "pending")
		output.SetTextContent(p.t("settings.provisioning.testing"))
		for _, other := range p.hubMethodNames {
			p.hubMethodTestButtons[other].SetDisabled(true)
		}
		err := func() error {
			raw, err := call[json.RawMessage](p, bridge.ChTestHubMethod, name)
			if err != nil {
				return err
			}
			var result view.HubMethodTestResult
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(raw, &result)
			_ = json.Unmarshal(raw, &fields)
			tr := p.vt
			if _, hasMs := fields["ms"]; !hasMs {
				// A reply without ms interpolates `${undefined}`, as the template did.
				tr = func(key string, params []view.Param) string {
					for i := range params {
						if params[i].Name == "ms" {
							params[i].Value = "undefined"
						}
					}
					return p.vt(key, params)
				}
			}
			switch {
			case result.OK:
				output.SetData("state", "ok")
			case result.Unavailable != "":
				output.SetData("state", "unavailable")
			default:
				output.SetData("state", "fail")
			}
			output.SetTextContent(view.HubTestText(result, tr))
			status, err := call[view.HubStatus](p, bridge.ChGetHubStatus)
			if err != nil {
				return err
			}
			p.renderHubStatus(status)
			return nil
		}()
		if err != nil {
			output.SetData("state", "fail")
			output.SetTextContent(p.reportError("hubTest:"+name, err, p.t("settings.provisioning.result.fail")))
		}
		for _, other := range p.hubMethodNames {
			p.hubMethodTestButtons[other].SetDisabled(false)
		}
	})
}

// wireBooleanToggleKeys is wireBooleanToggle's messageKeys.
type wireBooleanToggleKeys struct {
	on, off string
}

// wireBooleanToggle wires a plain boolean settings toggle: persist, toast,
// revert on failure.
func (p *Presenter) wireBooleanToggle(toggle *dom.Node, setter func(value bool) *loop.Promise, messageKeys wireBooleanToggleKeys, errorContext string) {
	p.onAsync(toggle, "change", func() {
		if err := p.await(setter(toggle.Checked())); err != nil {
			toggle.SetChecked(!toggle.Checked())
			p.showToast(p.reportError(errorContext, err, p.t("toggle.updateFailed")), 5000, false)
			return
		}
		key := messageKeys.off
		if toggle.Checked() {
			key = messageKeys.on
		}
		p.showToast(p.t(key), 4000, true)
	})
}

func (p *Presenter) syncDnsControls(servers []string) {
	choice := view.DNSChoiceFor(servers)
	p.dnsPresetSelect.SetValue(choice)
	p.customDnsField.SetHidden(choice != "custom")
	p.customDnsInput.SetValue(strings.Join(servers, ", "))
}

func (p *Presenter) saveDns(requested string) {
	p.dnsPresetSelect.SetDisabled(true)
	p.customDnsInput.SetDisabled(true)
	var stored []string
	reply, err := call[json.RawMessage](p, bridge.ChSetCustomDns, requested)
	if err == nil && json.Unmarshal(reply, &stored) != nil {
		// syncDnsControls threw on a reply that is not a list (servers.join).
		err = errors.New("TypeError: servers.join is not a function")
	}
	if err == nil {
		p.syncDnsControls(stored)
		if len(stored) > 0 {
			p.showToast(p.t("settings.network.dns.saved", "dns", strings.Join(stored, ", ")), 4000, true)
		} else {
			p.showToast(p.t("settings.network.dns.defaultSaved"), 4000, true)
		}
	} else {
		current, gerr := call[[]string](p, bridge.ChGetCustomDns)
		if gerr != nil {
			current = []string{}
		}
		p.syncDnsControls(current)
		invalid := strings.Contains(errMessage(err), "Custom DNS")
		if invalid {
			p.showToast(p.t("settings.network.dns.invalid"), 5000, false)
		} else {
			p.showToast(p.reportError("customDns", err, p.t("toggle.updateFailed")), 5000, false)
		}
	}
	p.dnsPresetSelect.SetDisabled(false)
	p.customDnsInput.SetDisabled(false)
	p.updateSettingsSummaries()
}

func (p *Presenter) panicChordLabel() string {
	isMac := p.platform == "darwin"
	if p.opts.UserAgentMac != nil {
		isMac = *p.opts.UserAgentMac
	}
	if isMac {
		return strings.Join([]string{"⌘", "⌥", "⇧", "F12"}, " + ")
	}
	return strings.Join([]string{"Ctrl", "Alt", "Shift", "F12"}, " + ")
}

func (p *Presenter) applyPanicHint() {
	if p.panicWipeHint != nil {
		p.panicWipeHint.SetTextContent(p.t("settings.panic.enable.hint", "keys", p.panicChordLabel()))
	}
}

var (
	jsDecimalNumber = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
	jsRadixNumber   = regexp.MustCompile(`^0([xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
)

// parseJSNumber is Number(s) for an already-trimmed string: "" is 0,
// anything unparseable NaN.
func parseJSNumber(s string) float64 {
	switch s {
	case "":
		return 0
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if jsRadixNumber.MatchString(s) {
		base := 16.0
		switch s[1] {
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		n := 0.0
		for _, c := range strings.ToLower(s[2:]) {
			d := float64(strings.IndexRune("0123456789abcdef", c))
			n = n*base + d
		}
		return n
	}
	if jsDecimalNumber.MatchString(s) {
		// Out-of-range values come back as ±Inf, as in JS.
		n, _ := strconv.ParseFloat(s, 64)
		return n
	}
	return math.NaN()
}
