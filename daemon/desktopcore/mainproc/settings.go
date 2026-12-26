package mainproc

import (
	"context"
	"path/filepath"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/api"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

func (m *Main) getSettingsPath() string {
	return filepath.Join(m.d.Paths.UserStateDir, "settings.json")
}

// Reads a desktop state file, falling back to the copy the daemon's directory
// may still hold from before these moved to the user directory.
func (m *Main) readStateFile(fileName string) ([]byte, error) {
	primary := filepath.Join(m.d.Paths.UserStateDir, fileName)
	data, err := await(m, func(context.Context) ([]byte, error) { return m.files.ReadFile(primary) })
	if err == nil {
		return data, nil
	}
	legacyPath, ok := m.d.Paths.LegacyStateFile(fileName)
	if !ok || !store.IsMissingFile(err) {
		return nil, err
	}
	return await(m, func(context.Context) ([]byte, error) { return m.files.ReadFile(legacyPath) })
}

// Reads the user copy, falling back to one an older build left in the daemon's
// directory. Read-only: the next write lands in the user directory for good.
func (m *Main) readSettingsFile() (any, error) {
	paths := store.SettingsPaths{Primary: m.getSettingsPath()}
	if legacy, ok := m.d.Paths.LegacyStateFile("settings.json"); ok {
		paths.Legacy = legacy
	}
	raw, err := await(m, func(context.Context) ([]byte, error) {
		r, err := m.files.ReadSettings(paths)
		return r, err
	})
	if err != nil {
		return nil, err
	}
	return parseJSON(raw)
}

func (m *Main) writeSettingsFile(settings any) error {
	dir, err := await(m, func(context.Context) (string, error) { return m.files.EnsureUserStateDir() })
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "settings.json")
	return m.do(func(context.Context) error { return m.files.WriteSettings(path, settings) })
}

// Serializes every settings.json read-modify-write behind one queue, so two
// unserialized writers can't interleave and resurrect a key the other deleted.
func (m *Main) updateSettings(mutate func(settings *clientkit.OrderedJSObject), label string) *loop.Promise {
	previous := m.settingsWriteChain
	run := m.async(func() (any, error) {
		// settingsWriteChain.catch(() => {}).then(...): two promise jobs.
		_, _ = m.awaitPromise(previous)
		_, _ = m.awaitPromise(m.loop.Resolved(nil))
		err := func() error {
			settings, err := m.readSettingsFile()
			if err != nil {
				return err
			}
			switch s := settings.(type) {
			case *clientkit.OrderedJSObject:
				mutate(s)
			case []any:
				// Properties set on an array are not part of its JSON.
			default:
				return &api.TypeError{Message: "Cannot create property on " + clientkit.JSString(settings)}
			}
			return m.writeSettingsFile(settings)
		}()
		if err != nil {
			m.consoleWarn("Failed to persist "+label+":", sanitizeLog(err))
		}
		return nil, nil
	})
	m.settingsWriteChain = run
	return run
}

// awaitSettings is `await updateSettings(...)`.
func (m *Main) awaitSettings(p *loop.Promise) { _, _ = m.awaitPromise(p) }

type settingChannels struct{ get, set string }

// Registers a get/set IPC pair for a simple boolean toggle. apply performs
// the side effect and returns the exact value to persist and to hand back on get.
func (m *Main) registerBoolSetting(channels settingChannels, settingsKey, label string,
	apply func(value any) (bool, error), read func() bool) {
	m.handle(channels.set, func(args []any) (any, error) {
		stored, err := apply(arg(args, 0))
		if err != nil {
			return nil, err
		}
		m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
			settings.Set(settingsKey, stored)
		}, label))
		return nil, nil
	})
	m.handle(channels.get, func([]any) (any, error) { return read(), nil })
}

// Same as registerBoolSetting, but the set channel returns the stored value —
// used when the renderer needs to see a request get normalized or rejected.
func (m *Main) registerStoredSetting(channels settingChannels, settingsKey, label string,
	apply func(value any) (any, error), read func() any) {
	m.handle(channels.set, func(args []any) (any, error) {
		stored, err := apply(arg(args, 0))
		if err != nil {
			return nil, err
		}
		m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
			settings.Set(settingsKey, stored)
		}, label))
		return stored, nil
	})
	m.handle(channels.get, func([]any) (any, error) { return read(), nil })
}

/** Writes both flags together and drops the pre-split `alwaysConnected` key. */
func (m *Main) persistStartupSettings() {
	lockdown, autoConnect, notifications := m.lockdownEnabled, m.autoConnectEnabled, m.notificationsEnabled
	m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
		settings.Set("lockdown", lockdown)
		settings.Set("autoConnect", autoConnect)
		settings.Set("notifications", notifications)
		settings.Delete("alwaysConnected")
	}, "lockdown/auto-connect settings"))
}

func (m *Main) persistSetting(key string, value any, label string) {
	m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
		settings.Set(key, value)
	}, label))
}

func (m *Main) persistHubIp(ip string) { m.persistSetting("hubIp", ip, "hub IP") }

func (m *Main) persistHubRoutes(routes any) { m.persistSetting("hubRoutes", routes, "hub routes") }

func (m *Main) persistHubShadowsocks(creds []hub.HubShadowsocksCreds) {
	m.persistSetting("hubShadowsocks", creds, "hub Shadowsocks credentials")
}

func (m *Main) persistHubReality(creds []hub.HubRealityCreds) {
	m.persistSetting("hubReality", creds, "hub REALITY credentials")
}

func (m *Main) persistFrontedEndpoints(endpoints []string) {
	m.persistSetting("frontedEndpoints", endpoints, "fronted endpoints")
}

func (m *Main) persistDeadDropState(state api.DeadDropState) {
	m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
		settings.Set("deadDropSeq", state.Seq)
		settings.Set("deadDropLastAttempt", state.LastAttemptMs)
		if state.ReserveSeq > 0 {
			settings.Set("deadDropReserveSeq", state.ReserveSeq)
		}
	}, "dead drop state"))
}

/** The node list, so a client that cannot reach the hub still knows where the
 *  servers are. Cleared on logout, which passes an empty list. */
func (m *Main) persistServers(servers []*clientkit.OrderedJSObject) {
	m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
		if len(servers) == 0 {
			settings.Delete("servers")
		} else {
			settings.Set("servers", servers)
		}
	}, "server list"))
}

// Reconstructs a clean object from known-safe fields only, so stray properties
// (e.g. leftover credentials) never survive into the renderer-facing cache.
func sanitizePublicServer(candidate any) *clientkit.OrderedJSObject {
	s, ok := candidate.(*clientkit.OrderedJSObject)
	if !ok {
		return nil
	}
	id, ok := getString(s, "id")
	if !ok || clientkit.JSTrim(id) == "" {
		return nil
	}
	name, ok := getString(s, "name")
	if !ok || clientkit.JSTrim(name) == "" {
		return nil
	}
	region, ok1 := getString(s, "region")
	country, ok2 := getString(s, "country")
	if !ok1 || !ok2 {
		return nil
	}
	var load any
	if l, ok := get(s, "load").(float64); ok {
		load = l
	}
	out := obj("id", id, "name", name, "region", region, "country", country, "load", load)
	for _, k := range []string{"naive", "reality", "hysteria2", "shadowsocks", "anytls", "tuic", "wss", "cdn", "cdnws", "snowflake"} {
		out.Set(k, clientkit.JSTruthy(get(s, k)))
	}
	return out
}

/** Validated, deduplicated (by id, order preserved) list for the on-disk
 *  renderer-facing server cache — never trust a user-writable file blind. */
func sanitizePublicServers(stored any) []any {
	list, ok := stored.([]any)
	out := []any{}
	if !ok {
		return out
	}
	seen := map[string]bool{}
	for _, candidate := range list {
		safe := sanitizePublicServer(candidate)
		if safe == nil {
			continue
		}
		id, _ := getString(safe, "id")
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, safe)
	}
	return out
}

// The renderer is untrusted input to a privileged daemon, so validate the shape here.
func asProfilePayload(value any) ([]any, bool) {
	list, ok := value.([]any)
	if !ok || len(list) > maxSetConfigProfiles {
		return nil, false
	}
	for _, entry := range list {
		o, ok := entry.(*clientkit.OrderedJSObject)
		if !ok {
			return nil, false
		}
		if id, ok := getString(o, "id"); !ok || id == "" {
			return nil, false
		}
		if name, ok := getString(o, "name"); !ok || name == "" {
			return nil, false
		}
	}
	return list, true
}

// spread is {...base, k1: v1, ...}: base's keys keep their places, new keys
// go last; a nil or primitive base spreads nothing.
func spread(base any, kv ...any) *clientkit.OrderedJSObject {
	out := clientkit.NewOrderedJSObject()
	if o, ok := base.(*clientkit.OrderedJSObject); ok {
		for _, k := range o.Keys() {
			v, _ := o.Get(k)
			out.Set(k, v)
		}
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out.Set(kv[i].(string), kv[i+1])
	}
	return out
}

// Blanks WireGuard keys and per-transport passwords before a daemon config
// crosses into the renderer, which only ever displays it in diagnostics.
func redactConfigForRenderer(config any) (any, error) {
	const r = "<redacted>"
	list, ok := get(config, "profiles").([]any)
	if !ok {
		return nil, &api.TypeError{Message: "Cannot read properties of undefined (reading 'map')"}
	}
	profiles := make([]any, len(list))
	for i, p := range list {
		redactIf := func(key string, fields ...string) any {
			v := get(p, key)
			if !clientkit.JSTruthy(v) {
				return v
			}
			kv := make([]any, 0, len(fields)*2)
			for _, f := range fields {
				kv = append(kv, f, r)
			}
			return spread(v, kv...)
		}
		wireguard := get(p, "wireguard")
		if wireguard == clientkit.Undefined || wireguard == nil {
			return nil, &api.TypeError{Message: "Cannot read properties of " + jsNullish(wireguard) + " (reading 'configText')"}
		}
		configText, _ := get(wireguard, "configText").(string)
		profiles[i] = spread(p,
			"cloak", spread(get(p, "cloak"), "uid", r, "password", r),
			"naive", redactIf("naive", "password"),
			"reality", redactIf("reality", "uuid", "shortId"),
			"hysteria2", redactIf("hysteria2", "password", "obfsPassword"),
			"shadowsocks", redactIf("shadowsocks", "password"),
			"anytls", redactIf("anytls", "password"),
			"tuic", redactIf("tuic", "uuid", "password"),
			"tectonic", redactIf("tectonic", "keyId", "deviceKey"),
			"wss", redactIf("wss", "uuid", "path"),
			"cdn", redactIf("cdn", "uuid", "path"),
			"cdnws", redactIf("cdnws", "uuid", "path"),
			"wireguard", spread(wireguard, "configText", redactWireGuardKeys(configText)),
		)
	}
	return spread(config, "profiles", profiles), nil
}

func jsNullish(v any) string {
	if v == nil {
		return "null"
	}
	return "undefined"
}

var (
	lineBreak        = clientkit.MustCompileJS(`\r?\n`, "")
	privateKeyLine   = clientkit.MustCompileJS(`^\s*PrivateKey\s*=`, "")
	presharedKeyLine = clientkit.MustCompileJS(`^\s*PresharedKey\s*=`, "")
)

func redactWireGuardKeys(configText string) string {
	lines := lineBreak.Split(configText, -1)
	out := ""
	for i, line := range lines {
		if privateKeyLine.Test(line) || presharedKeyLine.Test(line) {
			key := clientkit.JSTrim(splitFirst(line, "="))
			line = key + " = <redacted>"
		}
		if i > 0 {
			out += "\n"
		}
		out += line
	}
	return out
}

func splitFirst(s, sep string) string {
	for i := 0; i+len(sep) <= len(s); i++ {
		if s[i:i+len(sep)] == sep {
			return s[:i]
		}
	}
	return s
}

func (m *Main) persistProvisionedProfiles() {
	records := m.provisionedProfiles
	m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
		settings.Set("provisionedProfiles", records)
	}, "provisioned profiles"))
}

/** The hub's last word on the plan, so an unreachable hub does not present a
 *  paying user with "no subscription". Cleared on logout, which passes null. */
func (m *Main) persistSubscription(cached *hub.CachedSubscription) {
	m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
		if cached == nil {
			settings.Delete("subscription")
		} else {
			settings.Set("subscription", cached)
		}
	}, "subscription"))
}

/** Refreshes the cached subscription in the background; never throws. */
func (m *Main) refreshSubscriptionCache(reason string) {
	if key, ok := m.api.GetLicenseKey(); !ok || key == "" {
		return
	}
	m.spawn(func() {
		if _, err := await(m, func(ctx context.Context) (any, error) { return m.api.GetSubscription(ctx) }); err != nil {
			m.consoleWarn("subscription refresh ("+reason+") failed:", sanitizeLog(err))
		}
	})
}

func (m *Main) persistLastConnection() {
	m.awaitSettings(m.updateSettings(func(settings *clientkit.OrderedJSObject) {
		// Read when the write runs, as the TS closure did.
		settings.Set("lastServerId", orNil(m.lastServerID))
		settings.Set("lastProfileId", orNil(m.lastConnectedProfileID))
		settings.Set("lastEntryServerId", orNil(m.lastEntryServerID))
	}, "last connection"))
}

var friendlyAdjectives = []string{
	"Swift", "Bold", "Bright", "Calm", "Cool", "Dark", "Fast", "Free",
	"Grand", "Iron", "Kind", "Light", "Neat", "Nord", "Open", "Pale",
	"Pure", "Rare", "Rich", "Safe", "Slim", "Star", "True", "Wild",
}

var friendlyNouns = []string{
	"Bear", "Buck", "Crow", "Deer", "Dove", "Eagle", "Elk", "Falcon",
	"Fox", "Hawk", "Jay", "Kite", "Lion", "Lynx", "Moose", "Owl",
	"Puma", "Raven", "Stag", "Swan", "Tiger", "Wolf", "Wren",
}

func (m *Main) generateFriendlyName() string {
	adj := friendlyAdjectives[int(m.d.Random()*float64(len(friendlyAdjectives)))]
	noun := friendlyNouns[int(m.d.Random()*float64(len(friendlyNouns)))]
	return adj + " " + noun
}
