package mainproc

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/auth"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonclient"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

func (m *Main) handleConnectIpc(rawProfileID any) (any, error) {
	profileID, ok := rawProfileID.(string)
	if !ok || clientkit.JSTrim(profileID) == "" {
		return daemonclient.OkResponse{OK: false}, nil
	}
	if m.connectionAttemptRunning {
		return daemonclient.OkResponse{OK: false}, nil
	}
	m.userDisconnected = false
	m.connectionAttemptRunning = true
	attempt := m.attempts.Begin()
	defer func() {
		m.attempts.End(attempt)
		m.connectionAttemptRunning = false
		m.spawn(func() { m.refreshTrayStatus() })
	}()
	// The daemon is the authority on which profiles exist; refuse to chase
	// a profileId it doesn't recognize.
	config, err := m.daemonConfig("connect-profile-check", false)
	if err != nil {
		return nil, err
	}
	if !hasProfile(config, profileID) {
		return daemonclient.OkResponse{OK: false}, nil
	}
	if m.attempts.IsCancelled(attempt) {
		return daemonclient.OkResponse{OK: false}, nil
	}
	result, err := m.connectWithRecovery(profileID)
	if err != nil {
		return nil, err
	}
	if m.attempts.IsCancelled(attempt) {
		// Stop landed while the daemon was connecting; it can't be un-sent.
		if result.OK {
			lockdown := m.lockdownEnabled
			if _, err := await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
				return m.daemon.Disconnect(ctx, daemonclient.DisconnectOptions{KeepKillSwitch: lockdown})
			}); err != nil {
				m.consoleWarn("cancel: connect teardown failed", sanitizeLog(err))
			}
		}
		return daemonclient.OkResponse{OK: false}, nil
	}
	if result.OK {
		m.setLastConnectedProfileID(&profileID)
		m.spawn(func() { m.persistLastConnection() })
		// The tunnel is up, so the hub is reachable through it even when it was
		// not before — the most reliable point to re-cache the renewal date.
		m.refreshSubscriptionCache("connect")
	}
	return result, nil
}

// authState is AuthState as the renderer receives it.
func authState(authenticated bool, user any, extra ...any) *clientkit.OrderedJSObject {
	return obj(append([]any{"authenticated", authenticated, "user", user}, extra...)...)
}

// fromAuth is {...authState} for one auth.ts returned.
func fromAuth(s auth.AuthState, extra ...any) *clientkit.OrderedJSObject {
	user := s.User
	return authState(s.Authenticated, user, extra...)
}

func failedAuth(code any, extra ...any) *clientkit.OrderedJSObject {
	return authState(false, nil, append([]any{"error", code}, extra...)...)
}

// loginFailureOf is what classifyLoginError read off a thrown value.
func loginFailureOf(err error) app.LoginFailure {
	msg := err.Error()
	f := app.LoginFailure{IsError: true, Name: errName(err), Message: &msg}
	var (
		ae *api.AuthError
		lr *api.LoginRejectedError
		dh *daemonclient.DaemonHTTPError
	)
	switch {
	case errors.As(err, &ae):
		s := float64(ae.Status)
		f.Status = &s
	case errors.As(err, &lr):
		s := float64(lr.Status)
		f.Status = &s
	case errors.As(err, &dh):
		s := float64(dh.Status)
		f.Status = &s
	}
	if code := store.NodeErrorCode(err); code != "" {
		f.Code = &code
	}
	return f
}

func classifyLoginError(err error) string { return string(app.ClassifyLoginError(loginFailureOf(err))) }

func (m *Main) handleAuthLoginIpc(rawToken any) (any, error) {
	vpnToken, ok := rawToken.(string)
	if !ok || vpnToken == "" || len(clientkit.JSTrim(vpnToken)) == 0 {
		return failedAuth("INVALID_ACCOUNT_NUMBER"), nil
	}

	state, err := func() (any, error) {
		data, err := await(m, func(ctx context.Context) (*api.TokenLoginResponse, error) {
			return m.api.TokenLogin(ctx, clientkit.JSTrim(vpnToken))
		})
		if err != nil {
			return nil, err
		}
		if err := m.do(func(context.Context) error { return m.auth.SaveLicenseKey(data.VPNAccessToken) }); err != nil {
			return nil, err
		}

		// Generate identity keypair for device registration
		privRaw, pubRaw, err := m.d.X25519()
		if err != nil {
			return nil, err
		}
		identityPrivateKey := base64.StdEncoding.EncodeToString(privRaw)
		identityPublicKey := base64.StdEncoding.EncodeToString(pubRaw)

		// Generate a friendly name for this device
		friendlyName := m.generateFriendlyName()

		// Reserves a device slot (max 4 per user). The hub returns the *effective*
		// name, which differs from ours if this identityPubkey already had one.
		var effectiveFriendlyName any = friendlyName
		regResponse, regErr := await(m, func(ctx context.Context) (*clientkit.OrderedJSObject, error) {
			return m.api.RegisterDevice(ctx, identityPublicKey, friendlyName)
		})
		if regErr == nil {
			if name := get(regResponse, "friendlyName"); clientkit.JSTruthy(name) {
				effectiveFriendlyName = name
			}
		} else {
			m.consoleWarn("device registration failed:", sanitizeLog(regErr))
			message := regErr.Error()

			// Device limit: keep the key in memory so the renderer can list/remove
			// devices. The on-disk key is cleared, re-saved on a successful retry.
			if strings.Contains(message, "DEVICE_LIMIT_REACHED") || strings.Contains(message, "Device limit") {
				m.do(func(context.Context) error { m.auth.ClearLicenseKey(); return nil })
				// Do NOT call clearCache() — licenseKey must remain for device management
				return failedAuth("DEVICE_LIMIT_REACHED"), nil
			}

			m.do(func(context.Context) error { m.auth.ClearLicenseKey(); return nil })
			m.api.ClearCache()
			classified := classifyLoginError(regErr)
			if classified == "UNKNOWN" {
				classified = "REGISTRATION_FAILED"
			}
			return failedAuth(classified), nil
		}

		// Registration succeeded — persist identity keypair and set on API client.
		// A failure past this point must not leave the hub's device slot orphaned.
		result, postRegErr := func() (any, error) {
			keys := auth.IdentityKeyPair{PrivateKey: identityPrivateKey, PublicKey: identityPublicKey}
			if err := m.do(func(context.Context) error { return m.auth.SaveIdentityKeyPair(keys) }); err != nil {
				return nil, err
			}
			m.api.SetIdentityPubkey(identityPublicKey)

			user := get(data.Data, "user")
			st, err := await(m, func(context.Context) (auth.AuthState, error) {
				return m.auth.LoginWithToken(data.VPNAccessToken, user)
			})
			if err != nil {
				return nil, err
			}
			// The hub is demonstrably reachable right now.
			m.refreshSubscriptionCache("sign-in")
			return fromAuth(st, "friendlyName", effectiveFriendlyName, "signInMethod", signInMethodFor(&data.VPNAccessToken)), nil
		}()
		if postRegErr != nil {
			m.consoleWarn("post-registration setup failed:", sanitizeLog(postRegErr))
			_ = m.do(func(ctx context.Context) error { return m.api.DeregisterDevice(ctx, identityPublicKey) })
			m.do(func(context.Context) error { m.auth.ClearLicenseKey(); return nil })
			m.api.ClearCache()
			classified := classifyLoginError(postRegErr)
			if classified == "UNKNOWN" {
				classified = "REGISTRATION_FAILED"
			}
			return failedAuth(classified), nil
		}
		return result, nil
	}()
	if err != nil {
		// The message stays in the log for support; the user gets a code.
		m.consoleWarn("token login failed:", sanitizeLog(err))
		return failedAuth(classifyLoginError(err)), nil
	}
	return state, nil
}

func (m *Main) handleAuthLogoutIpc() (any, error) {
	// Stop any in-flight cascade first, or it can resume after we've cleared
	// the license key and claim a managed profile for the wrong account.
	m.attempts.Cancel()
	m.endBrowserSignIn(m.browserSignIn)
	m.pendingBrowserCredential = nil

	func() {
		raw, err := await(m, func(ctx context.Context) ([]byte, error) { return m.daemon.GetStatusJSON(ctx) })
		if err != nil {
			return // daemon may be unavailable
		}
		status, err := parseJSON(raw)
		if err != nil {
			return
		}
		if st := get(status, "state"); st == "CONNECTED" || st == "CONNECTING" {
			lockdown := m.lockdownEnabled
			_, _ = await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
				return m.daemon.Disconnect(ctx, daemonclient.DisconnectOptions{KeepKillSwitch: lockdown, Reason: "logout"})
			})
		}
	}()

	// Best-effort deregister device from hub before clearing local state
	func() {
		identityKeys, ok := mustAwait(m, func() (auth.IdentityKeyPair, bool) { return m.auth.LoadIdentityKeyPair() })
		if key, has := m.api.GetLicenseKey(); ok && has && key != "" {
			_ = m.do(func(ctx context.Context) error { return m.api.DeregisterDevice(ctx, identityKeys.PublicKey) })
		}
	}()

	// A browser sign-in's token is this computer's own sign-in: end it on the
	// server too. Last, because the deregister above still authenticates with it.
	if m.isAppTokenKey() {
		if err := m.do(func(ctx context.Context) error { return m.api.RevokeAppToken(ctx) }); err != nil {
			m.consoleWarn("app token revoke failed:", sanitizeLog(err))
		}
	}

	if m.managedProfileID != nil && *m.managedProfileID != "" {
		managed := *m.managedProfileID
		func() {
			raw, err := await(m, func(ctx context.Context) ([]byte, error) { return m.daemon.GetConfig(ctx) })
			if err != nil {
				return
			}
			config, err := parseJSON(raw)
			if err != nil {
				return
			}
			keep := []any{}
			for _, p := range profilesOf(config) {
				if idOf(p) != managed {
					keep = append(keep, p)
				}
			}
			_, _ = await(m, func(ctx context.Context) (daemonclient.OkResponse, error) {
				return m.daemon.SetConfig(ctx, toJSON(keep))
			})
		}()
		m.managedProfileID = nil
	}

	// The cached peers belong to the account that is signing out.
	m.discardProvisionedProfiles()
	m.api.ClearCache()
	m.do(func(context.Context) error { m.auth.Logout(); return nil })
	m.spawn(func() { m.refreshTrayStatus() })
	return nil, nil
}

// mustAwait is await for an auth.ts call that cannot fail here.
func mustAwait[T any](m *Main, op func() (T, bool)) (T, bool) {
	type pair struct {
		v  T
		ok bool
	}
	p, _ := await(m, func(context.Context) (pair, error) {
		v, ok := op()
		return pair{v, ok}, nil
	})
	return p.v, p.ok
}

// isAppTokenKey is isAppToken(pangeaApiClient.getLicenseKey()).
func (m *Main) isAppTokenKey() bool {
	key, ok := m.api.GetLicenseKey()
	if !ok {
		return app.IsAppToken(nil)
	}
	return app.IsAppToken(&key)
}

// ---- Browser sign-in (desktop link) ----

func signInMethodFor(credential *string) string {
	if app.IsAppToken(credential) {
		return "browser"
	}
	return "accountNumber"
}

/** Drops the session, and with it the only copy of the ephemeral key. */
func (m *Main) endBrowserSignIn(session *browserSignInSession) {
	if session == nil {
		return
	}
	if m.browserSignIn == session {
		m.browserSignIn = nil
	}
	session.loopback.Close()
}

func browserSignInPageText(raw any) *app.LoopbackPageText {
	o, ok := raw.(*clientkit.OrderedJSObject)
	if !ok {
		return nil
	}
	done, ok1 := getString(o, "done")
	invalid, ok2 := getString(o, "invalid")
	if !ok1 || !ok2 {
		return nil
	}
	dl, il := clientkit.JSLength(done), clientkit.JSLength(invalid)
	if dl == 0 || il == 0 || dl > 300 || il > 300 {
		return nil
	}
	return &app.LoopbackPageText{Done: done, Invalid: invalid}
}

func (m *Main) rememberAccountNumberSecret(accountNumber string) error {
	trimmed := clientkit.JSTrim(accountNumber)
	// A token is this computer's sign-in, not an account number to offer again.
	if app.IsAppToken(&trimmed) {
		return nil
	}
	dir := m.rememberedDir()
	if err := m.do(func(context.Context) error { return m.files.MkdirAll(dir) }); err != nil {
		return err
	}
	return m.do(func(context.Context) error {
		return m.files.WriteSecret(joinPath(dir, "remembered-account.dat"), trimmed)
	})
}

func (m *Main) rememberedDir() string { return joinPath(m.d.Paths.AppData, "pangeavpn-desktop") }

/** The typed-number path with the app's own token. */
func (m *Main) finishBrowserSignIn(token string, namesWrap []byte) (*clientkit.OrderedJSObject, error) {
	stateAny, err := m.handleAuthLoginIpc(token)
	if err != nil {
		return nil, err
	}
	state := stateAny.(*clientkit.OrderedJSObject)
	if get(state, "authenticated") == true {
		m.pendingBrowserCredential = nil
		m.storeNamesWrapKey(namesWrap)
	} else if get(state, "error") == "DEVICE_LIMIT_REACHED" {
		m.pendingBrowserCredential = &pendingCredential{token: token, namesWrap: namesWrap}
		// The device-limit screen lists devices by name, which needs the wrap key now.
		m.api.SetNamesWrapKey(namesWrap)
	} else {
		m.pendingBrowserCredential = nil
		m.revokeUnusedToken(token)
	}
	return state, nil
}

func (m *Main) revokeUnusedToken(token string) {
	m.spawn(func() {
		if err := m.do(func(ctx context.Context) error { return m.api.RevokeUnusedAppToken(ctx, token) }); err != nil {
			m.consoleWarn("unused app token revoke failed:", sanitizeLog(err))
		}
	})
}

/** Leaving the device-limit screen without Continue: the held token will never be used. */
func (m *Main) dropPendingBrowserCredential() {
	if m.pendingBrowserCredential != nil {
		m.revokeUnusedToken(m.pendingBrowserCredential.token)
	}
	m.pendingBrowserCredential = nil
}

/** Device names degrade to labels without it, so a failure here never fails sign-in. */
func (m *Main) storeNamesWrapKey(namesWrap []byte) {
	m.api.SetNamesWrapKey(namesWrap)
	err := m.do(func(context.Context) error {
		if namesWrap != nil {
			return m.auth.SaveNamesWrapKey(namesWrap)
		}
		m.auth.ClearNamesWrapKey()
		return nil
	})
	if err != nil {
		m.consoleWarn("storing names wrap key failed:", sanitizeLog(err))
	}
}

func (m *Main) openNamesWrap(sealed *string, keys app.DesktopLinkKeys) []byte {
	if sealed == nil || *sealed == "" {
		return nil
	}
	key, err := m.d.DesktopLink.OpenNamesWrap(*sealed, keys)
	if err != nil {
		m.consoleWarn("names wrap key did not open; device names stay as labels:", sanitizeLog(err))
		return nil
	}
	return key
}

func (m *Main) redeemBrowserSignIn(session *browserSignInSession, code string) any {
	session.busy = true
	defer func() { session.busy = false }()
	state, err := func() (any, error) {
		redeemed, err := await(m, func(ctx context.Context) (*api.RedeemedDesktopLink, error) {
			return m.api.RedeemDesktopLink(ctx, code)
		})
		if err != nil {
			return nil, err
		}
		token, err := m.d.DesktopLink.OpenSeal(redeemed.Sealed, session.keys)
		if err != nil {
			return nil, err
		}
		// Browser sign-in only ever hands over the app's own token, never an account number.
		if !app.IsAppToken(&token) {
			return nil, &app.DesktopLinkSealError{Message: "browser sign-in did not return an app token"}
		}
		namesWrap := m.openNamesWrap(redeemed.NamesWrapSealed, session.keys)
		// Cancelled or replaced while redeeming: don't sign in behind the user's back.
		if m.browserSignIn != session {
			m.revokeUnusedToken(token)
			return authState(false, nil, "sessionEnded", true), nil
		}
		m.endBrowserSignIn(session)
		st, err := m.finishBrowserSignIn(token, namesWrap)
		if err != nil {
			return nil, err
		}
		if get(st, "authenticated") == true || get(st, "error") == "DEVICE_LIMIT_REACHED" {
			return st, nil
		}
		return spread(st, "sessionEnded", true), nil
	}()
	if err != nil {
		// A typo or a network blip leaves the session up so the user can try the code again.
		m.consoleWarn("browser sign-in redeem failed:", sanitizeLog(err))
		return failedAuth(classifyLoginError(err))
	}
	return state
}

func (m *Main) sendBrowserSignInResult(state any) {
	m.showMainWindow()
	if m.mainWindow {
		_ = m.bus.Send(bridge.ChAuthBrowserSignInResult, state)
	}
}

func (m *Main) watchBrowserSignInRedirect(session *browserSignInSession) {
	session.loopback.OnCode(func(code string, err error) {
		m.post(func() {
			if err == nil {
				m.spawn(func() {
					if m.browserSignIn != session || session.busy {
						return
					}
					m.sendBrowserSignInResult(m.redeemBrowserSignIn(session, code))
				})
				return
			}
			// Cancelled or replaced: nobody is waiting. Timed out: tell the screen.
			if m.browserSignIn != session {
				return
			}
			m.endBrowserSignIn(session)
			m.sendBrowserSignInResult(authState(false, nil, "error", "INVALID_CODE", "sessionEnded", true))
		})
	})
}

func (m *Main) handleBrowserSignInStart(rawText any) (any, error) {
	m.endBrowserSignIn(m.browserSignIn)
	m.dropPendingBrowserCredential()
	var session *browserSignInSession
	result, err := func() (any, error) {
		keys, err := m.d.DesktopLink.GenerateKeys()
		if err != nil {
			return nil, err
		}
		state := m.d.DesktopLink.NewState()
		opts := app.LoopbackOptions{State: state, TimeoutMs: browserSignInTTLMs, Text: browserSignInPageText(rawText)}
		loopback, err := await(m, func(context.Context) (LoopbackCallback, error) { return m.d.Loopback.Start(opts) })
		if err != nil {
			return nil, err
		}
		session = &browserSignInSession{keys: keys, loopback: loopback}
		m.browserSignIn = session
		m.watchBrowserSignInRedirect(session)
		url := app.BuildDesktopLinkURL(keys.K, state, strconv.Itoa(loopback.Port()))
		if !app.IsSafeExternalURL(url) {
			return nil, newError("browser sign-in URL refused")
		}
		if err := m.do(func(context.Context) error { return m.host.OpenExternal(url) }); err != nil {
			return nil, err
		}
		return obj("ok", true, "pairingCode", app.DesktopLinkPairingCode(keys.PublicKey)), nil
	}()
	if err != nil {
		m.consoleWarn("browser sign-in start failed:", sanitizeLog(err))
		m.endBrowserSignIn(session)
		return obj("ok", false, "error", "UNKNOWN"), nil
	}
	return result, nil
}

func (m *Main) handleBrowserSignInCode(rawCode any) (any, error) {
	code := ""
	ok := false
	if s, isString := rawCode.(string); isString {
		code, ok = app.NormalizeDesktopLinkCode(s)
	}
	session := m.browserSignIn
	// No session means no key to open the seal with: the code can't work here.
	if session == nil {
		return authState(false, nil, "error", "INVALID_CODE", "sessionEnded", true), nil
	}
	if !ok {
		return failedAuth("INVALID_CODE"), nil
	}
	if session.busy {
		return failedAuth("UNKNOWN"), nil
	}
	return m.redeemBrowserSignIn(session, code), nil
}

func (m *Main) registerBrowserSignInHandlers() {
	m.handle(bridge.ChAuthBrowserSignInStart, func(args []any) (any, error) { return m.handleBrowserSignInStart(arg(args, 0)) })
	m.handle(bridge.ChAuthBrowserSignInCode, func(args []any) (any, error) { return m.handleBrowserSignInCode(arg(args, 0)) })
	m.handle(bridge.ChAuthBrowserSignInRetry, func([]any) (any, error) {
		if m.pendingBrowserCredential == nil {
			return failedAuth("INVALID_CODE"), nil
		}
		return m.finishBrowserSignIn(m.pendingBrowserCredential.token, m.pendingBrowserCredential.namesWrap)
	})
	m.handle(bridge.ChAuthBrowserSignInCancel, func([]any) (any, error) {
		m.endBrowserSignIn(m.browserSignIn)
		m.dropPendingBrowserCredential()
		return nil, nil
	})
}
