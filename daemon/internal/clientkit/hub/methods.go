package hub

// Port of src/shared/hubMethods.ts.

import "slices"

// HubMethod is a way the app may reach the hub. ensureHub tries each enabled
// one in order.
type HubMethod string

const (
	MethodDirectIP    HubMethod = "directIp"
	MethodReality     HubMethod = "reality"
	MethodShadowsocks HubMethod = "shadowsocks"
	MethodFronted     HubMethod = "fronted"
	MethodNormal      HubMethod = "normal"
)

// HubMethods are the user's switches, one per method.
type HubMethods struct {
	// DirectIP is the cached hub IP, and DoH-resolved IP with no SNI. Survives a Lockdown lock.
	DirectIP bool `json:"directIp"`
	// Reality is hub traffic through the daemon's REALITY proxy, to a user pinned to the hub.
	Reality bool `json:"reality"`
	// Shadowsocks is hub traffic through the daemon's Shadowsocks proxy.
	Shadowsocks bool `json:"shadowsocks"`
	// Fronted is the envelope relayed by an edge worker on shared CDN address space.
	Fronted bool `json:"fronted"`
	// Normal is plain HTTPS to the hub domain — a normal DNS lookup and a cleartext SNI.
	Normal bool `json:"normal"`
}

// Get is `methods[method]`; false for a name that is not a method.
func (m HubMethods) Get(method HubMethod) bool {
	switch method {
	case MethodDirectIP:
		return m.DirectIP
	case MethodReality:
		return m.Reality
	case MethodShadowsocks:
		return m.Shadowsocks
	case MethodFronted:
		return m.Fronted
	case MethodNormal:
		return m.Normal
	}
	return false
}

// With is `{ ...m, [method]: enabled }`.
func (m HubMethods) With(method HubMethod, enabled bool) HubMethods {
	switch method {
	case MethodDirectIP:
		m.DirectIP = enabled
	case MethodReality:
		m.Reality = enabled
	case MethodShadowsocks:
		m.Shadowsocks = enabled
	case MethodFronted:
		m.Fronted = enabled
	case MethodNormal:
		m.Normal = enabled
	}
	return m
}

// hubMethodOrder is the attempt order: directIp needs no lookup, REALITY
// passes for TLS where SS-2022 is flagged as random, fronted only leaks
// timing, normal names the hub in cleartext.
var hubMethodOrder = []HubMethod{
	MethodDirectIP,
	MethodReality,
	MethodShadowsocks,
	MethodFronted,
	MethodNormal,
}

// HubMethodOrder returns a copy of the attempt order (TS: HUB_METHOD_ORDER).
func HubMethodOrder() []HubMethod {
	return slices.Clone(hubMethodOrder)
}

// DefaultHubMethods is every method except the cleartext-domain one (TS:
// DEFAULT_HUB_METHODS). A value, so callers always hold their own copy.
var DefaultHubMethods = HubMethods{
	DirectIP:    true,
	Reality:     true,
	Shadowsocks: true,
	Fronted:     true,
	Normal:      false,
}

// HubMethodsRev is bumped when a method's default changes; NormalizeHubMethods
// re-applies the new default once for anything stored below this. Persisted as `rev`.
const HubMethodsRev = 2

// revDefaults lists the methods whose default flipped on at each rev.
var revDefaults = []struct {
	rev     float64
	methods []HubMethod
}{
	{rev: 1, methods: []HubMethod{MethodShadowsocks, MethodFronted}},
	{rev: 2, methods: []HubMethod{MethodReality}},
}

// IsHubMethod reports whether value is a known method name.
func IsHubMethod(value any) bool {
	s, ok := value.(string)
	return ok && slices.Contains(hubMethodOrder, HubMethod(s))
}

// EnabledHubMethods lists the enabled methods in attempt order.
func EnabledHubMethods(methods HubMethods) []HubMethod {
	out := []HubMethod{}
	for _, method := range hubMethodOrder {
		if methods.Get(method) {
			out = append(out, method)
		}
	}
	return out
}

// ApplyHubMethod applies one switch. Refuses (applied false) to disable the
// last one, so the caller can say why nothing moved rather than silently
// correcting it.
func ApplyHubMethod(current HubMethods, method HubMethod, enabled bool) (methods HubMethods, applied bool) {
	if current.Get(method) == enabled {
		return current, true
	}
	if !enabled && len(EnabledHubMethods(current)) == 1 {
		return current, false
	}
	return current.With(method, enabled), true
}

// NormalizeHubMethods reads the persisted shape, migrating the old
// directIpEnabled/directIpOnly pair. Always returns at least one enabled method.
func NormalizeHubMethods(raw any) HubMethods {
	// `(raw ?? {}) as Record<string, unknown>`: reading a key of anything but
	// an object yields undefined, so every non-object behaves as {}.
	source, _ := raw.(map[string]any)

	var methods HubMethods
	explicit := false
	for _, method := range hubMethodOrder {
		if _, ok := source[string(method)].(bool); ok {
			explicit = true
			break
		}
	}
	if explicit {
		methods = HubMethods{
			DirectIP:    source["directIp"] == true,
			Reality:     source["reality"] == true,
			Shadowsocks: source["shadowsocks"] == true,
			Fronted:     source["fronted"] == true,
			Normal:      source["normal"] == true,
		}
		storedRev := 0.0
		if rev, ok := jsNumber(source["rev"]); ok {
			storedRev = rev
		}
		for _, r := range revDefaults {
			// A NaN rev compares false, as in JavaScript, so it re-applies every flip.
			if storedRev >= r.rev {
				continue
			}
			for _, method := range r.methods {
				methods = methods.With(method, DefaultHubMethods.Get(method))
			}
		}
	} else {
		// Migration: directIpOnly defaulted true ("never touch the domain"), so
		// normal is its inverse; a file this old predates the two newer methods.
		methods = HubMethods{
			DirectIP:    source["directIpEnabled"] != false,
			Reality:     DefaultHubMethods.Reality,
			Shadowsocks: DefaultHubMethods.Shadowsocks,
			Fronted:     DefaultHubMethods.Fronted,
			Normal:      source["directIpOnly"] == false,
		}
	}

	// directIp alone cannot produce a request without a cached hub IP or DoH, so
	// an all-off rescue restores the full default set rather than just one method.
	if len(EnabledHubMethods(methods)) == 0 {
		return DefaultHubMethods
	}
	return methods
}

// PersistableHubMethods is the shape written to settings.json: the switches
// plus the rev that says which default changes this file has already seen.
func PersistableHubMethods(methods HubMethods) map[string]any {
	return map[string]any{
		"directIp":    methods.DirectIP,
		"reality":     methods.Reality,
		"shadowsocks": methods.Shadowsocks,
		"fronted":     methods.Fronted,
		"normal":      methods.Normal,
		"rev":         HubMethodsRev,
	}
}

// HubMethodUnavailable says why a method could not even be attempted, so the
// UI can say more than "failed".
type HubMethodUnavailable string

const (
	UnavailableNoAddress     HubMethodUnavailable = "noAddress"
	UnavailableNoCredentials HubMethodUnavailable = "noCredentials"
	UnavailableNoRelay       HubMethodUnavailable = "noRelay"
	UnavailableBusy          HubMethodUnavailable = "busy"
)

// HubMethodTestResult is one method's probe.
type HubMethodTestResult struct {
	Method HubMethod `json:"method"`
	OK     bool      `json:"ok"`
	// Detail is the address, relay host, or node the probe reached.
	Detail string `json:"detail,omitempty"`
	// Unavailable is set instead of a failure when the method had nothing to try.
	Unavailable HubMethodUnavailable `json:"unavailable,omitempty"`
	// MS is the round trip of the probe, in milliseconds.
	MS float64 `json:"ms"`
}

// HubStatus says which method is carrying hub traffic right now, alongside the switches.
type HubStatus struct {
	Methods HubMethods `json:"methods"`
	Active  *HubMethod `json:"active"`
	Detail  *string    `json:"detail"`
}
