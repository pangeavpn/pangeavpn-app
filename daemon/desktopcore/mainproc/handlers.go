package mainproc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/appcatalog"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/auth"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/splittunnel"
)

// ── ipcMain.handle ─────────────────────────────────────────────

// handle is ipcMain.handle(channel, async (_event, ...args) => fn(args)).
// args are the invoke's arguments as JSON.parse read them; arg reads one,
// Undefined past the end.
func (m *Main) handle(channel string, fn func(args []any) (any, error)) {
	if _, dup := m.handlers[channel]; dup {
		panic(fmt.Sprintf("Attempted to register a second handler for '%s'", channel))
	}
	m.handlers[channel] = fn
	if m.bus == nil {
		return
	}
	m.bus.MustHandle(channel, func(ctx context.Context, raw []json.RawMessage) (any, error) {
		type reply struct {
			v   any
			err error
		}
		done := make(chan reply, 1)
		m.post(func() {
			m.Invoke(channel, raw, func(v any, err error) { done <- reply{v, err} })
		})
		select {
		case r := <-done:
			return r.v, r.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
}

func arg(args []any, i int) any {
	if i < len(args) {
		return args[i]
	}
	return clientkit.Undefined
}

// Invoke runs channel's handler as an IPC message arriving: on the loop,
// as an async function. reply is called on the loop once its promise
// settles, with the value the renderer receives (undefined as nil) or the
// rejection as Electron words it. Loop only.
func (m *Main) Invoke(channel string, raw []json.RawMessage, reply func(any, error)) {
	fn := m.handlers[channel]
	if fn == nil {
		reply(nil, &bridge.RemoteError{Channel: channel, Message: fmt.Sprintf("No handler registered for '%s'", channel)})
		return
	}
	args := make([]any, len(raw))
	for i, r := range raw {
		v, err := clientkit.DecodeOrderedJSON(r)
		if err != nil {
			v = nil
		}
		args[i] = v
	}
	p := m.async(func() (any, error) { return fn(args) })
	p.Then(func(v any, err error) {
		if err != nil {
			reply(nil, &bridge.RemoteError{Channel: channel, Message: err.Error(), Name: errName(err)})
			return
		}
		if v == clientkit.Undefined {
			v = nil
		}
		reply(v, nil)
	})
}

// send is mainWindow?.webContents.send(channel, payload).
func (m *Main) send(channel string, payload any) {
	if m.mainWindow && m.bus != nil {
		_ = m.bus.Send(channel, payload)
	}
}

// ── Diagnostics host snapshot ──────────────────────────────────

/** Probes each candidate name against the node's 443, so one report says which
 *  disguises reach the node untouched and which something decrypts. */
func (m *Main) collectDarwinSnapshotWithSniProbe(ctx context.Context) (string, error) {
	return m.d.Diagnostics.DarwinHostSnapshot(ctx, m.sniProbeTargets(ctx), hub.SNIProbeCandidates())
}

const surveyAfterExhaustionGapMs = 30 * 60 * 1000

// surveyPlan is runNetworkSurvey up to its request: the groups to ask about
// (the last session's server unless told which, plus one offering wss when
// that one doesn't).
func (m *Main) surveyPlan(profileID *string) []profile.SurveyGroup {
	cached := m.api.GetCachedServers()
	servers := make([]any, len(cached))
	for i, s := range cached {
		servers[i] = s
	}
	return profile.PlanSurvey(servers, deref(profileID))
}

func surveyTargets(groups []profile.SurveyGroup) []profile.SurveyTarget {
	targets := []profile.SurveyTarget{}
	for _, group := range groups {
		targets = append(targets, group.Targets...)
	}
	return targets
}

const noSurveyRoute = "<no cached server has a route the survey can ask about>"

/** Asks the daemon how this network treats each name the server's routes dial: the last
 *  session's server unless told which, plus one offering wss when that one doesn't. */
func (m *Main) runNetworkSurvey(profileID *string) (string, error) {
	groups := m.surveyPlan(profileID)
	if len(groups) == 0 {
		return noSurveyRoute, nil
	}
	lines, err := await(m, func(ctx context.Context) ([]string, error) {
		return m.daemon.Survey(ctx, surveyTargets(groups))
	})
	if err != nil {
		return "", err
	}
	return profile.FormatSurvey(groups, lines, m.nowMs())
}

/** Once every transport has failed, the network that refused them is the one worth asking
 *  about, and it may be gone by the time a report is sent: survey it now, log it, and keep
 *  it for the next report. At most once every half hour. */
func (m *Main) surveyAfterExhaustion(profileID *string) {
	now := m.nowMs()
	if now-m.lastExhaustionSurveyAtMs < surveyAfterExhaustionGapMs {
		return
	}
	m.lastExhaustionSurveyAtMs = now
	// void runNetworkSurvey(profileId).then(...).catch(...): the survey runs
	// now, up to its request; what follows it is a microtask at the earliest.
	run := m.async(func() (any, error) { return m.runNetworkSurvey(profileID) })
	run.Then(func(v any, err error) {
		if err != nil {
			// .catch sits one promise further down the chain.
			m.loop.Microtask(func() {
				m.consoleWarn("[survey] could not run after every transport failed:", sanitizeLog(err))
			})
			return
		}
		text, _ := v.(string)
		m.shared.Lock()
		m.shared.lastExhaustionSurvey = &text
		m.shared.Unlock()
		for _, line := range strings.Split(text, "\n") {
			m.consoleInfo("[survey] " + line)
		}
	})
}

/** The report's survey: a fresh one, and the one taken when every transport last failed. */
// It runs off the loop (inside diagnostics collection), so it reads
// lastConnectedProfileId and the kept survey from the shared mirror.
func (m *Main) networkSurveyForReport(ctx context.Context) (string, error) {
	m.shared.Lock()
	lastID := m.shared.lastConnectedProfileID
	m.shared.Unlock()
	fresh, err := func() (string, error) {
		groups := m.surveyPlan(lastID)
		if len(groups) == 0 {
			return noSurveyRoute, nil
		}
		lines, err := m.daemon.Survey(ctx, surveyTargets(groups))
		if err != nil {
			return "", err
		}
		return profile.FormatSurvey(groups, lines, m.nowMs())
	}()
	if err != nil {
		fresh = "<survey could not run: " + err.Error() + ">"
	}
	m.shared.Lock()
	kept := m.shared.lastExhaustionSurvey
	m.shared.Unlock()
	if kept != nil && *kept != "" {
		return fresh + "\n\nwhen every transport last failed:\n" + *kept, nil
	}
	return fresh, nil
}

// sniProbeTargets runs off the loop (inside diagnostics collection), so it
// reads lastConnectedProfileId from the shared mirror.
func (m *Main) sniProbeTargets(ctx context.Context) []dhub.SniProbeTarget {
	raw, err := m.daemon.GetConfig(ctx)
	if err != nil {
		return []dhub.SniProbeTarget{}
	}
	config, err := parseJSON(raw)
	if err != nil {
		return []dhub.SniProbeTarget{}
	}
	m.shared.Lock()
	lastID := m.shared.lastConnectedProfileID
	m.shared.Unlock()
	profiles := profilesOf(config)
	// One node answers for the whole network, so probe the one in use.
	var preferred any
	for _, p := range profiles {
		if lastID != nil && idOf(p) == *lastID {
			preferred = p
			break
		}
	}
	if preferred == nil {
		for _, p := range profiles {
			if clientkit.JSTruthy(get(p, "tectonic")) || clientkit.JSTruthy(get(p, "reality")) {
				preferred = p
				break
			}
		}
	}
	if preferred == nil {
		return []dhub.SniProbeTarget{}
	}
	targets := []dhub.SniProbeTarget{}
	tectonic, reality := get(preferred, "tectonic"), get(preferred, "reality")
	var node *profile.NodeAddress
	if clientkit.JSTruthy(tectonic) {
		s, _ := getString(tectonic, "node")
		n := profile.SplitNode(s)
		node = &n
	} else if clientkit.JSTruthy(reality) {
		s, _ := getString(reality, "remoteHost")
		n := profile.SplitNode(s)
		node = &n
	}
	// REALITY's host is the node's address too, so 443 is probed either way.
	if node != nil {
		port := node.Port
		if port == 0 {
			port = 443
		}
		pins := []string{}
		if list, ok := get(tectonic, "pins").([]any); ok {
			for _, p := range list {
				if s, ok := p.(string); ok {
					pins = append(pins, s)
				}
			}
		}
		targets = append(targets, dhub.SniProbeTarget{Host: node.Host, Port: port, Pins: pins})
	}
	if clientkit.JSTruthy(reality) {
		h, _ := getString(reality, "remoteHost")
		port, _ := get(reality, "remotePort").(float64)
		targets = append(targets, dhub.SniProbeTarget{Host: h, Port: int(port), Pins: []string{}, IssuerOnly: true})
	}
	return targets
}

// ── Handlers ───────────────────────────────────────────────────

func (m *Main) registerConnectionHandlers() {
	m.handle(bridge.ChGetStatus, func([]any) (any, error) {
		raw, err := withDaemonRestartOnUnavailable(m, func(ctx context.Context) (json.RawMessage, error) {
			return m.daemon.GetStatusJSON(ctx)
		}, "status", retryOptions{allowRestart: boolPtr(false)})
		if err != nil {
			return nil, err
		}
		status, err := parseJSON(raw)
		if err != nil {
			return nil, err
		}
		profileID, _ := get(status, "profileId").(string)
		if profileID != "" {
			if serverID, ok := store.ServerIDForProfile(profileID); ok && serverID != "" {
				return spread(status, "serverId", serverID), nil
			}
		}
		return status, nil
	})
	m.handle(bridge.ChConnect, func(args []any) (any, error) { return m.handleConnectIpc(arg(args, 0)) })
	m.handle(bridge.ChDisconnect, func([]any) (any, error) {
		m.userDisconnected = true
		// Stop any main-process cascade (network recovery, launch auto-connect)
		// so it can't silently reconnect moments after the user's Disconnect.
		m.attempts.Cancel()
		lockdown := m.lockdownEnabled
		result, err := withDaemonRestartOnUnavailable(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
			return m.daemon.Disconnect(ctx, daemonclient.DisconnectOptions{KeepKillSwitch: lockdown, Reason: "user"})
		}, "disconnect", retryOptions{})
		if err != nil {
			return nil, err
		}
		m.spawn(func() { m.refreshTrayStatus() })
		return result, nil
	})
	m.handle(bridge.ChGetLogs, func(args []any) (any, error) {
		var since *float64
		if n, ok := arg(args, 0).(float64); ok {
			since = &n
		}
		return withDaemonRestartOnUnavailable(m, func(ctx context.Context) (json.RawMessage, error) {
			return m.daemon.GetLogs(ctx, since)
		}, "logs", retryOptions{allowRestart: boolPtr(false)})
	})
	m.handle(bridge.ChGetConfig, func([]any) (any, error) {
		config, err := m.daemonConfig("config", false)
		if err != nil {
			return nil, err
		}
		return redactConfigForRenderer(config)
	})
	m.handle(bridge.ChSetConfig, func(args []any) (any, error) {
		// The sender-frame check (only the app's own file:// page) is the
		// shell's: nothing else can reach the bus.
		parsed, ok := asProfilePayload(arg(args, 0))
		if !ok {
			return nil, newError("Invalid profiles payload")
		}
		return m.daemonSetConfig(parsed, "setConfig")
	})
	m.handle(bridge.ChRestartDaemon, func([]any) (any, error) {
		m.daemonRecoveryInProg = true
		defer func() { m.daemonRecoveryInProg = false }()
		err := m.do(func(ctx context.Context) error {
			return m.d.DaemonProcess.RestartElevated(ctx, func() {
				m.post(func() { m.daemonRecoveryInProg = false })
			})
		})
		if err != nil {
			m.consoleWarn("elevated daemon recovery failed", sanitizeLog(err))
			return obj("ok", false, "error", sanitizeLog(err)), nil
		}
		m.lastDaemonRestartAtMs = 0
		m.spawn(func() { m.refreshTrayStatus() })
		return obj("ok", true), nil
	})
	// A macOS account outside the pangeavpn group: Restart service joins it, so say so.
	m.handle(bridge.ChNeedsAccountSetup, func([]any) (any, error) {
		return m.platform == "darwin" && m.d.DaemonProcess.DaemonTokenUnreadable(), nil
	})
	m.handle(bridge.ChGetAppVersion, func([]any) (any, error) { return m.d.Version, nil })

	m.handle(bridge.ChOpenExternal, func(args []any) (any, error) {
		url, _ := arg(args, 0).(string)
		if app.IsSafeExternalURL(url) {
			if err := m.do(func(context.Context) error { return m.host.OpenExternal(url) }); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})

	m.handle(bridge.ChOpenLogsFolder, func([]any) (any, error) {
		dir := m.d.Paths.Logs
		failure, _ := await(m, func(context.Context) (string, error) { return m.host.OpenPath(dir), nil })
		return len(failure) == 0, nil
	})

	m.handle(bridge.ChSendDiagnostics, func(args []any) (any, error) {
		result, err := func() (any, error) {
			var note *string
			if s, ok := arg(args, 0).(string); ok {
				note = &s
			}
			sources := diag.Sources{
				AppVersion:    m.d.Version,
				Platform:      m.platform,
				Arch:          m.d.Arch,
				OSRelease:     m.d.OSRelease,
				LogDir:        m.d.Paths.Logs,
				AppSupportDir: m.d.Paths.AppSupportDir,
				CrashDumpsDir: m.d.Paths.CrashDumps,
				LogFileName:   store.LogFileName,
				DaemonRing: func(ctx context.Context) ([]diag.RingEntry, error) {
					zero := 0.0
					return ringEntries(m.daemon.GetLogs(ctx, &zero))
				},
				DaemonFileLog: func(ctx context.Context) ([]diag.RingEntry, error) {
					return ringEntries(m.daemon.GetFileLogs(ctx, nil))
				},
				DaemonCrashLog: func(ctx context.Context) (string, error) { return m.daemon.GetCrashLog(ctx, nil) },
				DaemonStatus: func(ctx context.Context) (any, error) {
					raw, err := m.daemon.GetStatusJSON(ctx)
					if err != nil {
						return nil, err
					}
					return raw, nil
				},
				NetworkSurvey: m.networkSurveyForReport,
				CoreCrashLogs: true,
				ShellLogPath:  filepath.Join(m.d.Paths.UserStateDir, "logs", diag.ShellLogName),
				Note:          note,
			}
			switch m.platform {
			case "win32":
				sources.HostSnapshot = m.d.Diagnostics.WindowsHostSnapshot
			case "darwin":
				sources.HostSnapshot = m.collectDarwinSnapshotWithSniProbe
			}
			payload, err := await(m, func(ctx context.Context) (*diag.Payload, error) {
				return m.d.Diagnostics.Collect(ctx, sources)
			})
			if err != nil {
				return nil, err
			}
			// The hub can be unreachable for minutes at a time; keep the report beside
			// the logs so a failed send still leaves something to attach or re-send.
			logs := m.d.Paths.Logs
			if _, err := await(m, func(context.Context) (string, error) { return m.d.Diagnostics.Spool(payload, logs) }); err != nil {
				m.consoleWarn("diagnostics: could not spool the report", sanitizeLog(err))
			}
			timeout := float64(diagnosticsUploadTimeMs)
			return await(m, func(ctx context.Context) (diag.UploadResult, error) {
				return m.d.Diagnostics.Upload(ctx, payload, diag.UploadOptions{
					Send: func(ctx context.Context, route string, report *diag.Payload) (diag.SendResult, error) {
						status, body, err := m.api.AnonymousRequest(ctx, "POST", route, report, timeout)
						if err != nil {
							return diag.SendResult{}, err
						}
						return diag.SendResult{Status: float64(status), Body: body}, nil
					},
				}), nil
			})
		}()
		if err != nil {
			m.consoleWarn("sendDiagnostics failed", sanitizeLog(err))
			return diag.UploadResult{OK: false, Reason: "unreachable"}, nil
		}
		return result, nil
	})
}

// ringEntries reads a daemon log reply as DaemonRingEntry[].
func ringEntries(raw json.RawMessage, err error) ([]diag.RingEntry, error) {
	if err != nil {
		return nil, err
	}
	var out []diag.RingEntry
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (m *Main) registerAuthHandlers() {
	m.handle(bridge.ChAuthLogin, func(args []any) (any, error) { return m.handleAuthLoginIpc(arg(args, 0)) })

	m.handle(bridge.ChAuthLogout, func([]any) (any, error) { return m.handleAuthLogoutIpc() })
	m.registerBrowserSignInHandlers()

	m.handle(bridge.ChAuthGetState, func([]any) (any, error) {
		state, _ := await(m, func(context.Context) (authStateResult, error) {
			return authStateResult{m.auth.GetAuthState()}, nil
		})
		// If authenticated and license key loaded but not yet in API client, restore it
		if _, has := m.api.GetLicenseKey(); state.Authenticated && !has {
			if savedKey, ok := mustAwait(m, m.auth.LoadLicenseKey); ok && savedKey != "" {
				m.api.SetLicenseKey(savedKey)
				if app.IsAppToken(&savedKey) {
					key, _ := mustAwait(m, m.auth.LoadNamesWrapKey)
					m.api.SetNamesWrapKey(key)
				}
			}
		}
		if !state.Authenticated {
			return state.AuthState, nil
		}
		credential, ok := m.api.GetLicenseKey()
		if !ok {
			credential, ok = mustAwait(m, m.auth.LoadLicenseKey)
		}
		var cred *string
		if ok {
			cred = &credential
		}
		return fromAuth(state.AuthState, "signInMethod", signInMethodFor(cred)), nil
	})
}

type authStateResult struct{ auth.AuthState }

func (m *Main) registerTransportSettingsHandlers() {
	m.registerBoolSetting(settingChannels{bridge.ChGetDoh, bridge.ChSetDoh}, "dohEnabled", "DoH setting",
		func(enabled any) (bool, error) {
			value, _ := enabled.(bool)
			m.api.SetDohEnabled(value)
			return value, nil
		},
		func() bool { return m.api.IsDohEnabled() })

	// settings.json is hand-editable and IPC is callable directly, so this is
	// the authority on the invariant (never zero enabled methods); the UI only reflects it.
	m.handle(bridge.ChSetHubMethod, func(args []any) (any, error) {
		current := m.api.GetHubMethods()
		method, ok := hubMethodOf(arg(args, 0))
		if !ok {
			return obj("methods", current, "applied", false), nil
		}
		methods, applied := hub.ApplyHubMethod(current, method, arg(args, 1) == true)
		if !applied {
			return obj("methods", current, "applied", false), nil
		}
		m.api.SetHubMethods(methods)
		m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
			// Stamped with the rev, so this deliberate choice is not overwritten by
			// the next default change the way a pre-rev file's would be.
			settings.Set("hubMethods", persistableHubMethods(methods))
			// Drop the keys this replaced so a later downgrade cannot resurrect them.
			settings.Delete("directIpEnabled")
			settings.Delete("directIpOnly")
		}, "hubMethods setting"))
		return obj("methods", methods, "applied", true), nil
	})

	m.registerBoolSetting(settingChannels{bridge.ChGetDeadDrop, bridge.ChSetDeadDrop}, "deadDrop", "dead drop setting",
		func(enabled any) (bool, error) {
			on := enabled == true
			m.api.SetDeadDropEnabled(on)
			return on, nil
		},
		func() bool { return m.api.GetDeadDropEnabled() })

	m.handle(bridge.ChGetHubMethods, func([]any) (any, error) { return m.api.GetHubMethods(), nil })

	m.handle(bridge.ChGetHubStatus, func([]any) (any, error) { return m.api.GetHubStatus(), nil })

	// Probes one method on demand. Rejecting an unknown name rather than
	// defaulting keeps a stray IPC call from starting the daemon's proxy.
	m.handle(bridge.ChTestHubMethod, func(args []any) (any, error) {
		method, ok := hubMethodOf(arg(args, 0))
		if !ok {
			return nil, newError("Unknown hub method")
		}
		return await(m, func(context.Context) (hub.HubMethodTestResult, error) { return m.api.TestHubMethod(method), nil })
	})

	m.registerBoolSetting(settingChannels{bridge.ChGetPostQuantum, bridge.ChSetPostQuantum}, "postQuantum", "postQuantum setting",
		func(enabled any) (bool, error) {
			value := clientkit.JSTruthy(enabled)
			m.api.SetPostQuantumEnabled(value)
			return value, nil
		},
		func() bool { return m.api.IsPostQuantumEnabled() })

	// Returns the stored MTU, which differs from the requested one when it was
	// rejected — the renderer uses that mismatch to flag invalid input.
	m.registerStoredSetting(settingChannels{bridge.ChGetWireguardMtu, bridge.ChSetWireguardMtu}, "wireguardMtu", "wireguardMtu setting",
		func(mtu any) (any, error) { return m.api.SetWireguardMtu(mtu), nil },
		func() any { return m.api.GetWireguardMtu() })

	m.registerStoredSetting(settingChannels{bridge.ChGetCustomDns, bridge.ChSetCustomDns}, "customDns", "customDns setting",
		func(value any) (any, error) {
			dns, err := m.api.SetCustomDns(value)
			if err != nil {
				return nil, err
			}
			return dns, nil
		},
		func() any { return m.api.GetCustomDns() })

	m.registerBoolSetting(settingChannels{bridge.ChGetHubInTunnel, bridge.ChSetHubInTunnel}, "hubInTunnel", "hubInTunnel setting",
		func(enabled any) (bool, error) {
			m.api.SetHubInTunnel(enabled == true)
			return m.api.GetHubInTunnel(), nil
		},
		func() bool { return m.api.GetHubInTunnel() })

	m.handle(bridge.ChSetPreferredTransport, func(args []any) (any, error) {
		value, _ := arg(args, 0).(string)
		if pinnableTransports[value] {
			m.preferredTransport = value
		} else {
			m.preferredTransport = "auto"
		}
		preferred := m.preferredTransport
		m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
			settings.Set("preferredTransport", preferred)
		}, "preferredTransport setting"))
		return nil, nil
	})

	m.handle(bridge.ChGetPreferredTransport, func([]any) (any, error) { return m.preferredTransport, nil })

	m.registerBoolSetting(settingChannels{bridge.ChGetTransportRace, bridge.ChSetTransportRace}, "transportRace", "transportRace setting",
		func(enabled any) (bool, error) {
			m.transportRaceEnabled = clientkit.JSTruthy(enabled)
			return m.transportRaceEnabled, nil
		},
		func() bool { return m.transportRaceEnabled })

	m.registerBoolSetting(settingChannels{bridge.ChGetGamingMode, bridge.ChSetGamingMode}, "gamingMode", "gamingMode setting",
		func(enabled any) (bool, error) {
			m.gamingModeEnabled = clientkit.JSTruthy(enabled)
			return m.gamingModeEnabled, nil
		},
		func() bool { return m.gamingModeEnabled })
}

// persistableHubMethods is {...methods, rev}, in HubMethods' key order.
func persistableHubMethods(methods hub.HubMethods) *clientkit.OrderedJSObject {
	p := hub.PersistableHubMethods(methods)
	return obj("directIp", p["directIp"], "reality", p["reality"], "shadowsocks", p["shadowsocks"],
		"fronted", p["fronted"], "normal", p["normal"], "rev", p["rev"])
}

func (m *Main) registerStartupSettingsHandlers() {
	m.registerBoolSetting(settingChannels{bridge.ChGetAllowLan, bridge.ChSetAllowLan}, "allowLan", "allowLan setting",
		func(enabled any) (bool, error) {
			m.allowLanEnabled = clientkit.JSTruthy(enabled)
			return m.allowLanEnabled, nil
		},
		func() bool { return m.allowLanEnabled })

	m.handle(bridge.ChSetLaunchAtStartup, func(args []any) (any, error) {
		m.launchAtStartupEnabled = clientkit.JSTruthy(arg(args, 0))
		enabled := m.launchAtStartupEnabled
		m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
			settings.Set("launchAtStartup", enabled)
		}, "launchAtStartup setting"))
		if err := m.applyLoginItem(); err != nil {
			m.consoleWarn("Failed to apply login item:", err)
		}
		return nil, nil
	})

	m.handle(bridge.ChGetLaunchAtStartup, func([]any) (any, error) {
		// Lockdown and auto-connect force the login item on, so return the stored
		// preference rather than the OS state.
		if m.lockdownEnabled || m.autoConnectEnabled {
			return m.launchAtStartupEnabled, nil
		}
		// Self-heal: re-derive from OS in case the user toggled it elsewhere, and
		// persist the correction so a relaunch doesn't resurrect the stale value.
		live, err := await(m, func(context.Context) (bool, error) { return m.d.LoginItem.IsEnabled() })
		if err != nil {
			return m.launchAtStartupEnabled, nil
		}
		if live != m.launchAtStartupEnabled {
			m.launchAtStartupEnabled = live
			m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
				settings.Set("launchAtStartup", live)
			}, "launchAtStartup setting"))
		}
		return live, nil
	})

	m.handle(bridge.ChSetLockdown, func(args []any) (any, error) {
		previouslyEnabled := m.lockdownEnabled
		m.lockdownEnabled = clientkit.JSTruthy(arg(args, 0))
		m.persistStartupSettings()
		if err := m.applyLoginItem(); err != nil {
			m.consoleWarn("Failed to apply login item for lockdown:", err)
		}
		if !previouslyEnabled && m.lockdownEnabled {
			// Sent unconditionally: while connected the daemon only records it as a
			// Lockdown lock, and skipping left Locked:false on disk, cleared as stale.
			opts := daemonclient.EngageKillSwitchOptions{ProfileID: deref(m.lastConnectedProfileID), AllowLAN: m.allowLanEnabled}
			if _, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
				return m.daemon.EngageKillSwitch(ctx, opts)
			}); err != nil {
				m.consoleWarn("Failed to engage kill switch on lockdown on:", err)
			}
		} else if previouslyEnabled && !m.lockdownEnabled {
			err := func() error {
				raw, err := await(m, func(ctx context.Context) (json.RawMessage, error) { return m.daemon.GetStatusJSON(ctx) })
				if err != nil {
					return err
				}
				status, err := parseJSON(raw)
				if err != nil {
					return err
				}
				if st := get(status, "state"); st != "CONNECTED" && st != "CONNECTING" {
					_, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) { return m.daemon.ClearKillSwitch(ctx) })
					return err
				}
				return nil
			}()
			if err != nil {
				m.consoleWarn("Failed to clear kill switch on lockdown off:", err)
			}
		}
		return nil, nil
	})

	m.handle(bridge.ChGetLockdown, func([]any) (any, error) { return m.lockdownEnabled, nil })

	m.handle(bridge.ChSetAutoConnect, func(args []any) (any, error) {
		m.autoConnectEnabled = clientkit.JSTruthy(arg(args, 0))
		if m.autoConnectEnabled {
			m.userDisconnected = false
		}
		m.persistStartupSettings()
		if err := m.applyLoginItem(); err != nil {
			m.consoleWarn("Failed to apply login item for auto-connect:", err)
		}
		return nil, nil
	})

	m.handle(bridge.ChGetAutoConnect, func([]any) (any, error) { return m.autoConnectEnabled, nil })

	m.registerBoolSetting(settingChannels{bridge.ChGetNotifications, bridge.ChSetNotifications}, "notifications", "notifications setting",
		func(enabled any) (bool, error) {
			m.notificationsEnabled = clientkit.JSTruthy(enabled)
			return m.notificationsEnabled, nil
		},
		func() bool { return m.notificationsEnabled })

	m.registerBoolSetting(settingChannels{bridge.ChGetShowInDock, bridge.ChSetShowInDock}, "showInDock", "showInDock setting",
		func(enabled any) (bool, error) {
			m.showInDockEnabled = clientkit.JSTruthy(enabled)
			m.setDockIconVisible(m.showInDockEnabled)
			return m.showInDockEnabled, nil
		},
		func() bool { return m.showInDockEnabled })

	m.registerBoolSetting(settingChannels{bridge.ChGetIconMatchesAccent, bridge.ChSetIconMatchesAccent}, "iconMatchesAccent", "iconMatchesAccent setting",
		func(enabled any) (bool, error) {
			m.iconMatchesAccentEnabled = clientkit.JSTruthy(enabled)
			m.applyDockIcon()
			return m.iconMatchesAccentEnabled, nil
		},
		func() bool { return m.iconMatchesAccentEnabled })

	m.handle(bridge.ChSetIconAccent, func(args []any) (any, error) {
		accent := arg(args, 0)
		if !isDockIconAccent(accent) {
			return nil, newError("unknown accent")
		}
		if accent == m.iconAccent {
			return nil, nil
		}
		m.iconAccent = accent.(string)
		m.applyDockIcon()
		chosen := m.iconAccent
		m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
			settings.Set("iconAccent", chosen)
		}, "iconAccent setting"))
		return nil, nil
	})

	m.registerBoolSetting(settingChannels{bridge.ChGetPanicWipe, bridge.ChSetPanicWipe}, "panicWipe", "panic wipe setting",
		func(enabled any) (bool, error) {
			m.panicWipeEnabled = clientkit.JSTruthy(enabled)
			if !m.applyPanicShortcut() && m.panicWipeEnabled {
				m.panicWipeEnabled = false
				return false, newError("the panic wipe shortcut is held by another app")
			}
			return m.panicWipeEnabled, nil
		},
		func() bool { return m.panicWipeEnabled && m.host.IsShortcutRegistered(store.PanicWipeAccelerator) })

	m.handle(bridge.ChGetLastServer, func([]any) (any, error) {
		return obj("lastServerId", orNil(m.lastServerID), "lastProfileId", orNil(m.lastConnectedProfileID),
			"lastEntryServerId", orNil(m.lastEntryServerID)), nil
	})

	m.handle(bridge.ChClearLastServer, func([]any) (any, error) {
		m.lastServerID = nil
		m.setLastConnectedProfileID(nil)
		m.lastEntryServerID = nil
		m.persistLastConnection()
		return nil, nil
	})

	m.handle(bridge.ChGetMultihop, func([]any) (any, error) { return multihopJSON(m.multihopPrefs), nil })

	m.handle(bridge.ChSetMultihop, func(args []any) (any, error) {
		m.multihopPrefs = profile.NormalizeMultihopPrefs(plainMap(arg(args, 0)))
		prefs := multihopJSON(m.multihopPrefs)
		m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
			settings.Set("multihop", prefs)
		}, "multihop"))
		return nil, nil
	})

	m.handle(bridge.ChGetLocale, func([]any) (any, error) { return m.localePref, nil })

	m.handle(bridge.ChSetLocale, func(args []any) (any, error) {
		// Persist only — the change is applied on next launch (both the renderer
		// and the tray/menu read the locale once at startup).
		if s, ok := arg(args, 0).(string); ok && len(s) > 0 {
			m.localePref = s
		} else {
			m.localePref = "system"
		}
		pref := m.localePref
		m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
			settings.Set("locale", pref)
		}, "locale setting"))
		return nil, nil
	})

	m.handle(bridge.ChGetIsPackaged, func([]any) (any, error) { return m.d.IsPackaged, nil })
}

// multihopJSON is MultihopPrefs as the renderer and settings.json hold it.
func multihopJSON(p profile.MultihopPrefs) *clientkit.OrderedJSObject {
	return obj("enabled", p.Enabled, "entryServerId", orNil(p.EntryServerID))
}

// plainMap is `value` as normalizeMultihopPrefs reads it (anything but an
// object has none of its fields).
func plainMap(v any) map[string]any {
	m, _ := plain(v).(map[string]any)
	return m
}

// toPublicServerInfo strips per-node transport credentials before a server
// list crosses into the renderer (shared/publicServerInfo.ts).
func toPublicServerInfo(server any) *clientkit.OrderedJSObject {
	return hub.ToPublicServerInfo(server)
}

// authInvalidated is the AuthError branch the provisioning handlers share.
func (m *Main) authInvalidated() {
	m.api.ClearCache()
	m.do(func(context.Context) error { m.auth.Logout(); return nil })
	m.send(bridge.ChAuthInvalidated, nil)
}

func (m *Main) registerServerAndDeviceHandlers() {
	m.handle(bridge.ChGetCachedServers, func([]any) (any, error) {
		raw, err := m.readStateFile("server-cache.json")
		if err != nil {
			return []any{}, nil
		}
		parsed, err := parseJSON(raw)
		if err != nil {
			return []any{}, nil
		}
		return sanitizePublicServers(parsed), nil
	})

	m.handle(bridge.ChCacheServers, func(args []any) (any, error) {
		servers, ok := arg(args, 0).([]any)
		if !ok || len(servers) > 4096 {
			return nil, nil
		}
		safe := sanitizePublicServers(servers)
		err := func() error {
			dir, err := await(m, func(context.Context) (string, error) { return m.files.EnsureUserStateDir() })
			if err != nil {
				return err
			}
			finalPath := joinPath(dir, "server-cache.json")
			tmpPath := fmt.Sprintf("%s.tmp-%d-%s", finalPath, m.d.Pid, clientkit.JSNumberToString(m.nowMs()))
			data := []byte(toJSON(safe))
			if err := m.do(func(context.Context) error { return m.files.WriteFile(tmpPath, data) }); err != nil {
				return err
			}
			return m.do(func(context.Context) error { return m.files.Rename(tmpPath, finalPath) })
		}()
		if err != nil {
			m.consoleWarn("Failed to persist server cache:", sanitizeLog(err))
		}
		return nil, nil
	})

	m.handle(bridge.ChGetServers, func([]any) (any, error) {
		servers, err := await(m, func(ctx context.Context) ([]any, error) { return m.api.GetServers(ctx) })
		if err != nil {
			if isAuthError(err) {
				m.authInvalidated()
				return []any{}, nil
			}
			return nil, err
		}
		out := make([]any, len(servers))
		for i, s := range servers {
			out[i] = toPublicServerInfo(s)
		}
		return out, nil
	})

	m.handle(bridge.ChRememberAccountNumber, func(args []any) (any, error) {
		accountNumber, ok := arg(args, 0).(string)
		if !ok || len(clientkit.JSTrim(accountNumber)) == 0 {
			return nil, nil
		}
		return nil, m.rememberAccountNumberSecret(accountNumber)
	})

	m.handle(bridge.ChGetRememberedAccountNumber, func([]any) (any, error) {
		file := joinPath(m.rememberedDir(), "remembered-account.dat")
		remembered, ok := mustAwait(m, func() (string, bool) { return m.files.ReadSecret(file) })
		// Never offer a token on the cached-number button, whatever wrote it.
		trimmed := clientkit.JSTrim(remembered)
		if ok && remembered != "" && !app.IsAppToken(&trimmed) {
			return remembered, nil
		}
		return nil, nil
	})

	m.handle(bridge.ChGetAccountNumber, func([]any) (any, error) {
		state, _ := await(m, func(context.Context) (authStateResult, error) {
			return authStateResult{m.auth.GetAuthState()}, nil
		})
		if !state.Authenticated {
			return obj("kind", "none"), nil
		}
		credential, ok := mustAwait(m, m.auth.LoadLicenseKey)
		if !ok || credential == "" {
			return obj("kind", "none"), nil
		}
		// A browser sign-in holds its own token, not the account number: say so instead.
		if app.IsAppToken(&credential) {
			return obj("kind", "browser"), nil
		}
		return obj("kind", "number", "value", credential), nil
	})

	m.handle(bridge.ChClearRememberedAccountNumber, func([]any) (any, error) {
		file := joinPath(m.rememberedDir(), "remembered-account.dat")
		_ = m.do(func(context.Context) error { return m.files.RemoveAll(file) }) // best-effort
		return nil, nil
	})

	m.handle(bridge.ChListDevices, func([]any) (any, error) {
		devices, err := await(m, func(ctx context.Context) ([]any, error) { return m.api.ListDevices(ctx) })
		if err != nil {
			return nil, err
		}
		// Flag our row by pubkey (rename-proof); strip the pubkey from the renderer.
		myPubkey, hasPubkey := m.api.IdentityPubkey()
		out := make([]any, len(devices))
		for i, d := range devices {
			row := clientkit.NewOrderedJSObject()
			var identity any = clientkit.Undefined
			if o, ok := d.(*clientkit.OrderedJSObject); ok {
				for _, k := range o.Keys() {
					v, _ := o.Get(k)
					if k == "identityPubkey" {
						identity = v
						continue
					}
					row.Set(k, v)
				}
			}
			row.Set("isCurrentDevice", hasPubkey && myPubkey != "" && identity == myPubkey)
			out[i] = row
		}
		return out, nil
	})

	m.handle(bridge.ChRemoveDevice, func(args []any) (any, error) {
		deviceID, _ := arg(args, 0).(string)
		return nil, m.do(func(ctx context.Context) error { return m.api.RemoveDevice(ctx, deviceID) })
	})

	m.handle(bridge.ChRenameDevice, func(args []any) (any, error) {
		deviceID, _ := arg(args, 0).(string)
		name := arg(args, 1)
		return nil, m.do(func(ctx context.Context) error { return m.api.RenameDevice(ctx, deviceID, name) })
	})

	m.handle(bridge.ChGetSubscription, func([]any) (any, error) {
		return await(m, func(ctx context.Context) (any, error) { return m.api.GetSubscription(ctx) })
	})

	provision := func(run func([]string, string) (connectResult, error)) func(args []any) (any, error) {
		return func(args []any) (any, error) {
			m.userDisconnected = false
			result, err := func() (connectResult, error) {
				plan, err := normalizeServerPlan(arg(args, 0))
				if err != nil {
					return connectResult{}, err
				}
				entry, _, err := profile.NormalizeEntryServer(arg(args, 1))
				if err != nil {
					return connectResult{}, err
				}
				return awaitCall(m, func() (connectResult, error) { return run(plan, entry) })
			}()
			if err != nil {
				if isAuthError(err) {
					m.authInvalidated()
					return obj("ok", false), nil
				}
				return nil, err
			}
			m.spawn(func() { m.refreshTrayStatus() })
			return result, nil
		}
	}
	m.handle(bridge.ChProvisionAndConnect, provision(m.provisionAndConnect))

	m.handle(bridge.ChCancelConnect, func([]any) (any, error) {
		m.cancelConnectAttempt()
		return nil, nil
	})

	m.handle(bridge.ChProvisionAndSwitch, provision(m.provisionAndSwitch))
}

// boundedStrings checks an IPC list of strings.
func boundedStrings(value any, max int, channel string) ([]string, error) {
	list, ok := value.([]any)
	fail := newError("%s: expected at most %d strings", channel, max)
	if !ok || len(list) > max {
		return nil, fail
	}
	out := make([]string, len(list))
	for i, item := range list {
		s, ok := item.(string)
		if !ok || clientkit.JSLength(s) > 4096 {
			return nil, fail
		}
		out[i] = s
	}
	return out, nil
}

// Electron logs a rejected handler's error to app.log, and daemon bodies or fs errors can quote app paths.
func withoutPaths(err error, label string) error {
	if err == nil {
		return nil
	}
	var he *daemonclient.DaemonHTTPError
	if errors.As(err, &he) {
		return newError("%s: daemon request failed (%d)", label, he.Status)
	}
	if code := store.NodeErrorCode(err); code != "" {
		return newError("%s: %s", label, code)
	}
	return err
}

// errSplitTunnelUnsupported is SplitTunnelUnsupportedError.
type splitTunnelUnsupportedError struct{}

func (splitTunnelUnsupportedError) Error() string { return splittunnel.ErrUnsupported.Error() }
func (splitTunnelUnsupportedError) JSName() string {
	return "SplitTunnelUnsupportedError"
}

// splitTunnelWriter is createSplitTunnelWriter, on the main loop: each
// change re-reads the daemon's config and posts it back in order.
type splitTunnelWriter struct {
	m     *Main
	chain *loop.Promise
}

func (w *splitTunnelWriter) serial(op func() (any, error)) (any, error) {
	previous := w.chain
	run := w.m.async(func() (any, error) {
		_, _ = w.m.awaitPromise(previous)
		return op()
	})
	settled := w.m.loop.NewPromise()
	run.Then(func(any, error) { settled.Resolve(nil) })
	w.chain = settled
	return w.m.awaitPromise(run)
}

func (w *splitTunnelWriter) update(change func(current daemonclient.SplitTunnelConfig) daemonclient.SplitTunnelWriteBody, cidrTokens []string) (any, error) {
	m := w.m
	current, err := withDaemonRestartOnUnavailable(m, func(ctx context.Context) (*daemonclient.SplitTunnelConfig, error) {
		return m.daemon.GetSplitTunnel(ctx)
	}, "split tunnel", retryOptions{allowRestart: boolPtr(false)})
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, splitTunnelUnsupportedError{}
	}
	body := change(*current)
	protect := splittunnel.ProtectRulesFor(m.d.ExecPath, m.platform)
	if protect == nil {
		protect = []string{}
	}
	body.Protect = &protect
	reply, err := withDaemonRestartOnUnavailable(m, func(ctx context.Context) (*daemonclient.SplitTunnelResult, error) {
		return m.daemon.SetSplitTunnel(ctx, body, current)
	}, "split tunnel update", retryOptions{})
	if err != nil {
		return nil, err
	}
	if reply == nil {
		return nil, splitTunnelUnsupportedError{}
	}
	if reply.OK {
		return reply, nil
	}
	invalid := make([]any, len(reply.Invalid))
	for i, item := range reply.Invalid {
		list := body.Cidrs
		if item.Field == "apps" {
			list = body.Apps
		} else if cidrTokens != nil {
			list = cidrTokens
		}
		row := obj("field", item.Field, "index", item.Index, "code", item.Code)
		if idx := int(item.Index); float64(idx) == item.Index && idx >= 0 && idx < len(list) {
			row.Set("value", list[idx])
		}
		invalid[i] = row
	}
	return obj("ok", false, "invalid", invalid), nil
}

func (w *splitTunnelWriter) setEnabled(enabled bool) (any, error) {
	return w.serial(func() (any, error) {
		return w.update(func(current daemonclient.SplitTunnelConfig) daemonclient.SplitTunnelWriteBody {
			return daemonclient.SplitTunnelWriteBody{Enabled: enabled, Apps: current.Apps, Cidrs: current.Cidrs}
		}, nil)
	})
}

func (w *splitTunnelWriter) setApp(rule string, excluded bool) (any, error) {
	return w.serial(func() (any, error) {
		return w.update(func(current daemonclient.SplitTunnelConfig) daemonclient.SplitTunnelWriteBody {
			return daemonclient.SplitTunnelWriteBody{Enabled: current.Enabled,
				Apps: splittunnel.WithAppChange(current.Apps, rule, excluded, w.m.platform), Cidrs: current.Cidrs}
		}, nil)
	})
}

func (w *splitTunnelWriter) setCidrs(text string) (any, error) {
	parsed := splittunnel.ParseCidrText(text)
	if len(parsed.Invalid) > 0 {
		return obj("ok", false, "invalid", parsed.Invalid), nil
	}
	return w.serial(func() (any, error) {
		return w.update(func(current daemonclient.SplitTunnelConfig) daemonclient.SplitTunnelWriteBody {
			return daemonclient.SplitTunnelWriteBody{Enabled: current.Enabled, Apps: current.Apps, Cidrs: parsed.Cidrs}
		}, parsed.Tokens)
	})
}

func (m *Main) registerSplitTunnelHandlers() {
	catalog := m.d.AppCatalog
	m.catalog = catalog
	readConfig := func() (*daemonclient.SplitTunnelConfig, error) {
		return withDaemonRestartOnUnavailable(m, func(ctx context.Context) (*daemonclient.SplitTunnelConfig, error) {
			return m.daemon.GetSplitTunnel(ctx)
		}, "split tunnel", retryOptions{allowRestart: boolPtr(false)})
	}
	writer := &splitTunnelWriter{m: m, chain: m.loop.Resolved(nil)}
	m.splitWriter = writer

	m.handle(bridge.ChGetSplitTunnel, func([]any) (any, error) {
		config, err := readConfig()
		if err != nil {
			return nil, withoutPaths(err, "getSplitTunnel")
		}
		if config == nil {
			return nil, nil
		}
		return config, nil
	})

	m.handle(bridge.ChSetSplitTunnelEnabled, func(args []any) (any, error) {
		enabled, ok := arg(args, 0).(bool)
		if !ok {
			return nil, newError("setSplitTunnelEnabled: expected a boolean")
		}
		v, err := writer.setEnabled(enabled)
		return v, withoutPaths(err, "setSplitTunnelEnabled")
	})

	m.handle(bridge.ChSetSplitTunnelApp, func(args []any) (any, error) {
		rule, ok := arg(args, 0).(string)
		excluded, isBool := arg(args, 1).(bool)
		if !ok || len(rule) == 0 || clientkit.JSLength(rule) > 4096 || !isBool {
			return nil, newError("setSplitTunnelApp: expected a rule and a boolean")
		}
		v, err := writer.setApp(rule, excluded)
		return v, withoutPaths(err, "setSplitTunnelApp")
	})

	m.handle(bridge.ChSetSplitTunnelCidrs, func(args []any) (any, error) {
		text, ok := arg(args, 0).(string)
		if !ok || clientkit.JSLength(text) > 65536 {
			return nil, newError("setSplitTunnelCidrs: expected text")
		}
		v, err := writer.setCidrs(text)
		return v, withoutPaths(err, "setSplitTunnelCidrs")
	})

	m.handle(bridge.ChSplitTunnelListApps, func(args []any) (any, error) {
		refresh := get(arg(args, 0), "refresh") == true
		v, err := await(m, func(context.Context) (any, error) { return catalog.List(refresh) })
		return v, withoutPaths(err, "listSplitTunnelApps")
	})

	m.handle(bridge.ChSplitTunnelDescribeApps, func(args []any) (any, error) {
		rules, err := boundedStrings(arg(args, 0), 512, "describeSplitTunnelApps")
		if err != nil {
			return nil, err
		}
		v, err := await(m, func(context.Context) (any, error) { return catalog.Describe(rules) })
		return v, withoutPaths(err, "describeSplitTunnelApps")
	})

	m.handle(bridge.ChSplitTunnelGetIcons, func(args []any) (any, error) {
		keys, err := boundedStrings(arg(args, 0), 256, "getSplitTunnelIcons")
		if err != nil {
			return nil, err
		}
		v, err := await(m, func(context.Context) (any, error) { return catalog.Icons(keys), nil })
		return v, withoutPaths(err, "getSplitTunnelIcons")
	})

	m.handle(bridge.ChSplitTunnelBrowseApp, func([]any) (any, error) {
		if !m.mainWindow || m.nativeDialogOpen {
			return nil, nil
		}
		m.nativeDialogOpen = true
		options := catalog.DialogOptions()
		result, _ := await(m, func(context.Context) (host.OpenDialogResult, error) {
			return m.host.ShowOpenDialog(dialogOptions(options)), nil
		})
		picked := ""
		if !result.Canceled && len(result.FilePaths) > 0 {
			picked = result.FilePaths[0]
		}
		m.nativeDialogOpen = false
		if m.mainWindow && m.windowVisible() {
			m.host.FocusWindow()
		}
		if picked == "" {
			return nil, nil
		}
		v, err := await(m, func(context.Context) (any, error) { return catalog.DescribePick(picked) })
		return v, withoutPaths(err, "browseSplitTunnelApp")
	})
}

// dialogOptions is catalog.dialogOptions() as the shell's dialog takes it.
func dialogOptions(o appcatalog.OpenDialogOptions) host.OpenDialogOptions {
	var filters []host.FileFilter
	for _, f := range o.Filters {
		filters = append(filters, host.FileFilter{Name: f.Name, Extensions: f.Extensions})
	}
	return host.OpenDialogOptions{Title: o.Title, DefaultPath: o.DefaultPath, ButtonLabel: o.ButtonLabel,
		Properties: o.Properties, Filters: filters}
}

func (m *Main) registerIpcHandlers() {
	m.registerConnectionHandlers()
	m.registerAuthHandlers()
	m.registerTransportSettingsHandlers()
	m.registerStartupSettingsHandlers()
	m.registerServerAndDeviceHandlers()
	m.registerSplitTunnelHandlers()
}
