// Package api is the port of apps/desktop/src/main/pangeaApiClient.ts: the
// app's client for the Pangea hub. It finds a way to the hub (cached or DoH
// IP, the daemon's REALITY and Shadowsocks proxies, an edge relay, the plain
// domain, and the dead drop when all of those fail), seals every request on
// /v2/secure, and carries sign-in, browser sign-in, devices, servers, the
// subscription and provisioning over it, with the same caches the TS kept.
//
// The TS class ran on one JavaScript thread: its code between two awaits
// never interleaved with other code. Client keeps that model with one lock,
// held while its code runs and released wherever the TS awaited (network,
// the daemon, timers, the shared path search). Methods may be called from
// any goroutine.
//
// Hooks (the on* setters) are called with that lock released, from whichever
// goroutine made the change; they may call back into the Client.
package api

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"log"
	"math"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/deaddrop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// How long a fully failed cascade is believed before it is attempted again.
const hubRetryCooldownMs = 20000

// A path is re-probed on a network change before the ladder is re-walked:
// long enough to keep a live route, short enough not to pay a timeout for a
// dead one.
const hubNetworkChangeProbeMs = 4000

// An unanswered register may still have replaced this device's peer, so it
// is asked again on the same route this many times before the connect gives up.
const registerRetries = 1

// A daemon that is restarting cannot encapsulate for a moment; sealing is
// retried this many times, this far apart, before the request is refused.
const (
	sealRetries    = 2
	sealRetryDelay = 1000 * time.Millisecond
)

// Consecutive hubFetch failures tolerated on a resolved path before it is
// invalidated and the connection cascade is forced to re-run.
const hubFailureLimit = 2

// The client's own request deadline.
const defaultTimeoutMs = 15000

// HubProxyEndpoint is a started daemon proxy: its loopback port and CONNECT auth.
type HubProxyEndpoint struct {
	Port          int    `json:"port"`
	ProxyUsername string `json:"proxyUsername"`
	ProxyPassword string `json:"proxyPassword"`
}

// HubProxy is a daemon-side CONNECT proxy ensureHub routes the secure
// envelope through. Injected so the client keeps no daemon dependency of its own.
type HubProxy[C any] interface {
	// Start returns the proxy's loopback port and CONNECT auth, or nil when unavailable.
	Start(ctx context.Context, creds C) (*HubProxyEndpoint, error)
	Stop(ctx context.Context) error
}

// ShadowsocksHubProxy is the daemon's Shadowsocks hub proxy.
type ShadowsocksHubProxy = HubProxy[hub.HubShadowsocksCreds]

// RealityHubProxy is the daemon's REALITY hub proxy.
type RealityHubProxy = HubProxy[hub.HubRealityCreds]

// DeadDropState is what onDeadDropStateChanged hears.
type DeadDropState struct {
	Seq           float64 `json:"seq"`
	ReserveSeq    float64 `json:"reserveSeq,omitempty"`
	LastAttemptMs float64 `json:"lastAttemptMs"`
}

// SealFunc seals one request for /v2/secure (secureChannel.ts sealRequest
// with the pinned hub keys). A test plays the hub by sealing to its own keys.
type SealFunc func(ctx context.Context, method, route string, headers []dhub.Header, body []byte, encapsulate dhub.Encapsulator) (*dhub.SealedRequest, error)

// DeadDropFetch is deadDrop.ts fetchDeadDropPayload.
type DeadDropFetch func(ctx context.Context, options deaddrop.FetchOptions) (deaddrop.Result, bool)

// Options are what the TS took from Electron and Node.
type Options struct {
	// AppVersion is app.getVersion(), sent as X-Pangea-App: desktop/<version>.
	AppVersion string
	// Transport is the network; nil uses DefaultTransport.
	Transport Transport
	// Now is Date.now(); nil uses the wall clock.
	Now func() time.Time
	// Interfaces is os.networkInterfaces(); nil uses hub.SystemInterfaces.
	Interfaces func() []dhub.NamedInterface
	// Logf is console.log/console.warn; nil uses log.Printf.
	Logf func(format string, args ...any)
	// Seal replaces the pinned-key sealing (tests only); nil is the real one.
	Seal SealFunc
	// DeadDrop replaces the dead-drop fetch (tests only).
	DeadDrop DeadDropFetch
	// GenerateKeyPair replaces the WireGuard key generator (tests only).
	GenerateKeyPair func() (privateKey, publicKey string, err error)
}

// activeProxy is the daemon proxy carrying our traffic, the node it runs
// through and how to stop it.
type activeProxy struct {
	method   hub.HubMethod
	node     string
	endpoint HubProxyEndpoint
	stop     func(ctx context.Context) error
}

type resolution struct {
	done chan struct{}
	err  error
}

// Client is the PangeaApiClient class.
type Client struct {
	mu sync.Mutex

	transport  Transport
	now        func() time.Time
	interfaces func() []dhub.NamedInterface
	logger     func(format string, args ...any)
	seal       SealFunc
	deadDrop   DeadDropFetch
	genKeyPair func() (string, string, error)
	appVersion string

	timeoutMs float64
	// The last node list the hub gave us, restored from settings.json at
	// startup — persisted so a client that cannot reach the hub still has
	// somewhere to connect.
	cachedServers    []*clientkit.OrderedJSObject
	onServers        func([]*clientkit.OrderedJSObject)
	licenseKey       *string
	dohEnabled       bool
	hubMethods       hub.HubMethods
	normalHost       string
	wireguardMtu     int
	customDNSServers []string
	hubInTunnel      bool
	identityPubkey   *string

	// When DoH resolves an IP, we store it here and use fetchDohResolved()
	// to connect directly with no SNI (invisible to DPI).
	dohResolvedIP string
	hubReady      bool

	// Last hub IP that worked, restored at startup — the only path in while
	// a Lockdown lock permits it but blocks DNS/DoH. Survives resetHubResolution().
	cachedHubIP     string
	onHubIPResolved func(ip string)

	activeProxy         *activeProxy
	shadowsocksHubProxy ShadowsocksHubProxy
	realityHubProxy     RealityHubProxy
	// The daemon's post-quantum key material. Every hub request needs it:
	// without it nothing can be sealed for /v2/secure, so nothing is sent.
	postQuantum dhub.PostQuantumProvider
	// Closed once the daemon's startup has run, so launch-time hub calls wait
	// for it instead of failing to seal before it is up. Nil: already done.
	daemonStarted <-chan struct{}
	// Off unless the user asks for it. Gates the tunnel pre-shared key only;
	// the hub channel stays on v2, which is not the user's to weaken.
	postQuantumEnabled bool
	// Control-plane credentials from the last good /api/client/regions, else
	// the shipped seed. Every node, not just one — a rotated node's key leaves
	// the others as the way back.
	hubShadowsocks   []hub.HubShadowsocksCreds
	onHubShadowsocks func([]hub.HubShadowsocksCreds)
	hubReality       []hub.HubRealityCreds
	onHubReality     func([]hub.HubRealityCreds)

	// Edge relays that will forward the envelope, refreshed from what the hub
	// advertises.
	frontedEndpoints   []string
	onFrontedEndpoints func([]string)

	// Signed public file of last resort: addresses to try when every carrier
	// has failed. Inbound only — it re-seeds this cache, it never carries a request.
	deadDropEnabled       bool
	deadDropSeq           float64
	deadDropReserveSeq    float64
	deadDropLastAttemptMs float64
	onDeadDropState       func(DeadDropState)
	// The relay currently carrying our traffic; "" when the method is off or
	// not the path in use.
	frontedHost string

	// Stands between an unreachable hub and a paying user being told they
	// have no subscription. Restored from settings.json at startup.
	cachedSubscription *hub.CachedSubscription
	onSubscription     func(*hub.CachedSubscription)

	// The method whose probe last won, and the address it won on —
	// diagnostics for the settings pane, never an input to any decision.
	activeHubMethod *hub.HubMethod
	activeHubDetail *string
	onHubStatus     func(hub.HubStatus)
	// Which method last won on each network, and the network the route in
	// use was found on.
	hubRoutes   dhub.HubRoutes
	onHubRoutes func(dhub.HubRoutes)
	hubNetwork  string
	// Where each node's CDN name was last found: the only way to an edge
	// behind a lock, which no lookup gets through. See cdnedge.go.
	cdnEdges   map[string]CdnEdge
	onCdnEdges func(map[string]CdnEdge)
	// One test at a time: a proxy probe borrows one of the daemon's proxies,
	// so two overlapping tests would fight over it.
	hubTestInFlight bool

	// One shared cascade, so concurrent callers don't each pay ensureHub's
	// full probe sequence against a hub that is down.
	hubResolution           *resolution
	hubResolutionFailedAtMs float64
	hubFailureStreak        int
	namesWrapKey            []byte

	// The hub's last reply, for the time in it, and when it came. See clock.go.
	timeReply   *dhub.Response
	timeReplyAt time.Time
	hubRoots    *x509.CertPool // nil for the real ones
}

// New is `new PangeaApiClient()`.
func New(opts Options) *Client {
	c := &Client{
		transport:        opts.Transport,
		now:              opts.Now,
		interfaces:       opts.Interfaces,
		logger:           opts.Logf,
		seal:             opts.Seal,
		deadDrop:         opts.DeadDrop,
		genKeyPair:       opts.GenerateKeyPair,
		appVersion:       opts.AppVersion,
		timeoutMs:        defaultTimeoutMs,
		cachedServers:    []*clientkit.OrderedJSObject{},
		dohEnabled:       true,
		hubMethods:       hub.DefaultHubMethods,
		normalHost:       hub.HubHostname,
		wireguardMtu:     clientkit.NormalizeMTUOrDefault(clientkit.Undefined),
		hubShadowsocks:   hub.SeedCachedCreds(nil),
		hubReality:       hub.SeedRealityCreds(nil),
		frontedEndpoints: hub.SeedFrontedEndpoints(nil),
		deadDropEnabled:  true,
		hubRoutes:        dhub.HubRoutes{},
		cdnEdges:         map[string]CdnEdge{},
	}
	if c.transport == nil {
		c.transport = DefaultTransport{}
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.interfaces == nil {
		c.interfaces = func() []dhub.NamedInterface {
			list, _ := dhub.SystemInterfaces()
			return list
		}
	}
	if c.logger == nil {
		c.logger = log.Printf
	}
	if c.seal == nil {
		c.seal = func(ctx context.Context, method, route string, headers []dhub.Header, body []byte, encapsulate dhub.Encapsulator) (*dhub.SealedRequest, error) {
			return dhub.SealRequest(ctx, method, route, headers, body, encapsulate, dhub.ServerKEMPublicKeyB64)
		}
	}
	if c.deadDrop == nil {
		c.deadDrop = deaddrop.FetchDeadDropPayload
	}
	if c.genKeyPair == nil {
		c.genKeyPair = generateWireGuardKeyPair
	}
	return c
}

func (c *Client) nowMs() float64 { return float64(c.now().UnixMilli()) }

func (c *Client) logf(format string, args ...any) { c.logger(format, args...) }

func sanitizeLog(v any) string { return diag.SanitizeLog(v) }

// await runs f with the loop released, as an await in the TS did.
func (c *Client) await(f func()) {
	c.mu.Unlock()
	defer c.mu.Lock()
	f()
}

// emit calls a hook with the loop released.
func (c *Client) emit(f func()) {
	c.await(f)
}

func generateWireGuardKeyPair() (string, string, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(key.Bytes()), base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

// SetDohEnabled switches the DoH lookup.
func (c *Client) SetDohEnabled(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dohEnabled = enabled
	c.resetHubResolution()
}

// IsDohEnabled reports the DoH switch.
func (c *Client) IsDohEnabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dohEnabled
}

// SetHubMethods replaces which hub-connection methods ensureHub may attempt.
// The at-least-one-enabled invariant is enforced by the caller
// (clientkit/hub.ApplyHubMethod).
func (c *Client) SetHubMethods(methods hub.HubMethods) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hubMethods = methods
	c.resetHubResolution()
}

// GetHubMethods returns the switches.
func (c *Client) GetHubMethods() hub.HubMethods {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hubMethods
}

// GetHubStatus is the switches plus which method is carrying hub traffic right now.
func (c *Client) GetHubStatus() hub.HubStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hubStatus()
}

func (c *Client) hubStatus() hub.HubStatus {
	status := hub.HubStatus{Methods: c.hubMethods}
	if c.activeHubMethod != nil {
		m := *c.activeHubMethod
		status.Active = &m
	}
	if c.activeHubDetail != nil {
		d := *c.activeHubDetail
		status.Detail = &d
	}
	return status
}

// OnHubStatusChanged is called whenever the path in use changes, so the UI
// can follow it. Nil removes it.
func (c *Client) OnHubStatusChanged(fn func(hub.HubStatus)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onHubStatus = fn
}

// setActiveHubMethod: method "" is null; detail nil is null.
func (c *Client) setActiveHubMethod(method hub.HubMethod, detail *string) {
	same := (c.activeHubMethod == nil && method == "") || (c.activeHubMethod != nil && *c.activeHubMethod == method)
	sameDetail := (c.activeHubDetail == nil && detail == nil) || (c.activeHubDetail != nil && detail != nil && *c.activeHubDetail == *detail)
	if same && sameDetail {
		return
	}
	if method == "" {
		c.activeHubMethod = nil
	} else {
		m := method
		c.activeHubMethod = &m
	}
	c.activeHubDetail = detail
	if fn := c.onHubStatus; fn != nil {
		status := c.hubStatus()
		c.emit(func() { fn(status) })
	}
}

func strPtr(s string) *string { return &s }

// SetShadowsocksHubProxy supplies the Shadowsocks hub proxy. Until one is
// wired in, the shadowsocks method is a no-op that ensureHub skips over.
func (c *Client) SetShadowsocksHubProxy(proxy ShadowsocksHubProxy) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.shadowsocksHubProxy = proxy
	c.resetHubResolution()
}

// SetRealityHubProxy supplies the REALITY hub proxy, on the same terms.
func (c *Client) SetRealityHubProxy(proxy RealityHubProxy) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.realityHubProxy = proxy
	c.resetHubResolution()
}

// SetPostQuantum supplies the daemon's post-quantum routes.
func (c *Client) SetPostQuantum(provider dhub.PostQuantumProvider) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.postQuantum = provider
}

// SetDaemonStarted: hub requests wait for started to be closed before
// sealing. It must close, never stay open forever. Nil means started.
func (c *Client) SetDaemonStarted(started <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.daemonStarted = started
}

// SetPostQuantumEnabled takes effect on the next connect: the key is agreed
// at registration.
func (c *Client) SetPostQuantumEnabled(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.postQuantumEnabled = enabled
}

// IsPostQuantumEnabled reports the switch.
func (c *Client) IsPostQuantumEnabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.postQuantumEnabled
}

// offerPostQuantum: a daemon that cannot offer an exchange is no reason not to connect.
func (c *Client) offerPostQuantum(ctx context.Context) *dhub.PostQuantumOffer {
	if !c.postQuantumEnabled || c.postQuantum == nil {
		return nil
	}
	provider := c.postQuantum
	var offer *dhub.PostQuantumOffer
	var err error
	c.await(func() { offer, err = provider.PQOffer(ctx) })
	if err != nil {
		c.logf("[PQ] No offer from the daemon; registering without a pre-shared key: %s", sanitizeLog(err))
		return nil
	}
	return offer
}

// finishPostQuantum is "" when nobody answered the offer; a broken answer
// fails, because the node has already keyed its side of the peer.
func (c *Client) finishPostQuantum(ctx context.Context, offer *dhub.PostQuantumOffer, raw any) (string, error) {
	answer, err := dhub.ParsePostQuantumAnswer(offer, toPlain(raw))
	if err != nil {
		return "", err
	}
	if offer == nil || answer == nil || c.postQuantum == nil {
		if offer != nil {
			c.logf("[PQ] Server did not answer the post-quantum offer; peer is not post-quantum keyed")
		}
		return "", nil
	}
	provider := c.postQuantum
	var key string
	c.await(func() { key, err = provider.PQFinish(ctx, offer.ID, *answer) })
	return key, err
}

// sealRequest seals a hub request for /v2/secure, or fails with
// *hub.SecureChannelUnavailableError.
func (c *Client) sealRequest(method, route string, headers []dhub.Header, body []byte) (*dhub.SealedRequest, error) {
	started := c.daemonStarted
	c.await(func() {
		if started != nil {
			<-started
		}
	})
	provider := c.postQuantum
	var encapsulate dhub.Encapsulator
	if provider != nil {
		encapsulate = provider.PQEncapsulate
	}
	for attempt := 0; ; attempt++ {
		var sealed *dhub.SealedRequest
		var err error
		c.await(func() { sealed, err = c.seal(context.Background(), method, route, headers, body, encapsulate) })
		if err == nil {
			return sealed, nil
		}
		if !isSecureChannelUnavailable(err) || attempt >= sealRetries {
			return nil, err
		}
		c.await(func() { time.Sleep(sealRetryDelay) })
	}
}

// GetHubProxyPort is the proxy port currently carrying hub traffic, for
// diagnostics; ok false is null.
func (c *Client) GetHubProxyPort() (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeProxy == nil {
		return 0, false
	}
	return c.activeProxy.endpoint.Port, true
}

// SetCachedHubShadowsocks restores cached control-plane credentials at
// startup, or the shipped seed. stored is the settings value.
func (c *Client) SetCachedHubShadowsocks(stored any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hubShadowsocks = hub.SeedCachedCreds(toPlain(stored))
}

// GetCachedHubShadowsocks returns the credentials in try order.
func (c *Client) GetCachedHubShadowsocks() []hub.HubShadowsocksCreds {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hubShadowsocks
}

// OnHubShadowsocksResolved is called when fresh credentials arrive, so the
// caller can persist them.
func (c *Client) OnHubShadowsocksResolved(fn func([]hub.HubShadowsocksCreds)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onHubShadowsocks = fn
}

// SetCachedHubReality restores cached REALITY control-plane credentials at
// startup, or the shipped seed.
func (c *Client) SetCachedHubReality(stored any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hubReality = hub.SeedRealityCreds(toPlain(stored))
}

// GetCachedHubReality returns the credentials in try order.
func (c *Client) GetCachedHubReality() []hub.HubRealityCreds {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hubReality
}

// OnHubRealityResolved is called when fresh REALITY credentials arrive.
func (c *Client) OnHubRealityResolved(fn func([]hub.HubRealityCreds)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onHubReality = fn
}

// SetCachedHubRoutes restores the per-network route memory at startup.
func (c *Client) SetCachedHubRoutes(stored any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var raw []byte
	if text, ok := stringify(stored); ok {
		raw = []byte(text)
	}
	c.hubRoutes = dhub.RestoreHubRoutes(raw)
}

// OnHubRoutesChanged is called when a network's remembered route changes,
// so the caller can persist it.
func (c *Client) OnHubRoutesChanged(fn func(dhub.HubRoutes)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onHubRoutes = fn
}

// SetCachedServers restores the cached node list at startup. stored is the
// settings value, ideally as clientkit.DecodeOrderedJSON left it.
func (c *Client) SetCachedServers(stored any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cachedServers = restoreCachedServers(stored)
}

// restoreCachedServers is cachedServers.ts restoreCachedServers over ordered
// objects: the stored objects themselves, validated, first per id.
func restoreCachedServers(stored any) []*clientkit.OrderedJSObject {
	out := []*clientkit.OrderedJSObject{}
	list, ok := stored.([]any)
	if !ok {
		return out
	}
	seen := map[string]bool{}
	for _, candidate := range list {
		server := asOrderedObject(candidate)
		if server == nil || !hub.IsCachedServer(toPlain(server)) {
			continue
		}
		id, _ := get(server, "id").(string)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, server)
	}
	return out
}

// asOrderedObject is v as an ordered object; a plain map is ordered by key.
func asOrderedObject(v any) *clientkit.OrderedJSObject {
	switch t := v.(type) {
	case *clientkit.OrderedJSObject:
		return t
	case map[string]any, clientkit.JSObject:
		o, _ := toOrdered(t).(*clientkit.OrderedJSObject)
		return o
	}
	return nil
}

// GetCachedServers returns a copy of the cached node list.
func (c *Client) GetCachedServers() []*clientkit.OrderedJSObject {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*clientkit.OrderedJSObject{}, c.cachedServers...)
}

// OnServersResolved is called when a fresh node list arrives, so the caller
// can persist it.
func (c *Client) OnServersResolved(fn func([]*clientkit.OrderedJSObject)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onServers = fn
}

// SetCachedFrontedEndpoints restores cached edge relays at startup.
func (c *Client) SetCachedFrontedEndpoints(stored any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.frontedEndpoints = hub.SeedFrontedEndpoints(toPlain(stored))
	c.resetHubResolution()
}

// GetCachedFrontedEndpoints returns a copy of the relays.
func (c *Client) GetCachedFrontedEndpoints() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string{}, c.frontedEndpoints...)
}

// OnFrontedEndpointsResolved is called when a fresh relay list arrives.
func (c *Client) OnFrontedEndpointsResolved(fn func([]string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onFrontedEndpoints = fn
}

// SetDeadDropEnabled restores the dead-drop switch at startup.
func (c *Client) SetDeadDropEnabled(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadDropEnabled = enabled
}

// GetDeadDropEnabled reports the switch.
func (c *Client) GetDeadDropEnabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deadDropEnabled
}

// SetDeadDropState restores the replay guard from settings at startup;
// either value is untrusted.
func (c *Client) SetDeadDropState(seq, lastAttemptMs any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadDropSeq = 0
	if f, ok := seq.(float64); ok && clientkit.IsJSInteger(f) && f >= -(1<<53-1) && f <= 1<<53-1 && f >= 0 {
		c.deadDropSeq = f
	}
	c.deadDropLastAttemptMs = 0
	if f, ok := lastAttemptMs.(float64); ok && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
		c.deadDropLastAttemptMs = f
	}
}

// SetDeadDropReserveSeq restores the reserve key's replay guard; untrusted.
func (c *Client) SetDeadDropReserveSeq(seq any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadDropReserveSeq = 0
	if f, ok := seq.(float64); ok && clientkit.IsJSInteger(f) && f >= 0 && f <= 1<<53-1 {
		c.deadDropReserveSeq = f
	}
}

// OnDeadDropStateChanged is called when the replay guard moves.
func (c *Client) OnDeadDropStateChanged(fn func(DeadDropState)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onDeadDropState = fn
}

// GetFrontedHost is the relay currently carrying hub traffic, for
// diagnostics; ok false is null.
func (c *Client) GetFrontedHost() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.frontedHost, c.frontedHost != ""
}

// SetWireguardMtu returns the value actually stored, which differs from the
// requested one when rejected — invalid input leaves the current value
// alone, not the default.
func (c *Client) SetWireguardMtu(mtu any) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if normalized, ok := clientkit.NormalizeMTU(mtu); ok {
		c.wireguardMtu = normalized
	}
	return c.wireguardMtu
}

// GetWireguardMtu returns the MTU.
func (c *Client) GetWireguardMtu() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.wireguardMtu
}

// SetHubInTunnel is the developer option to route hub traffic through the
// tunnel, not around it. Only a literal true turns it on.
func (c *Client) SetHubInTunnel(enabled any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hubInTunnel = enabled == true
}

// GetHubInTunnel reports the option.
func (c *Client) GetHubInTunnel() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hubInTunnel
}

// SetCustomDns stores the user's DNS servers and returns what was stored.
func (c *Client) SetCustomDns(value any) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	normalized, ok := clientkit.NormalizeCustomDNS(toPlain(value))
	if !ok {
		return nil, &TypeError{Message: "Custom DNS must contain only IPv4 addresses reachable through the tunnel"}
	}
	if len(normalized) > 0 {
		c.customDNSServers = normalized
	} else {
		c.customDNSServers = nil
	}
	return c.customDNS(), nil
}

// GetCustomDns returns a copy of the custom DNS servers ([] for none).
func (c *Client) GetCustomDns() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.customDNS()
}

func (c *Client) customDNS() []string {
	return append([]string{}, c.customDNSServers...)
}

// SetCachedHubIp seeds the last known good hub IP (from settings) at startup.
func (c *Client) SetCachedHubIp(ip any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cachedHubIP = ""
	if s, ok := ip.(string); ok && clientkit.IsIPv4Literal(clientkit.JSTrim(s)) {
		c.cachedHubIP = clientkit.JSTrim(s)
	}
}

// GetHubIp is the hub's IP on the current path, or the last known good one;
// ok false is null. The daemon needs it to punch a control-plane hole in an
// engaged Lockdown lock.
func (c *Client) GetHubIp() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ip := c.hubIP()
	return ip, ip != ""
}

func (c *Client) hubIP() string {
	if c.dohResolvedIP != "" {
		return c.dohResolvedIP
	}
	return c.cachedHubIP
}

// OnHubIp is called whenever a new hub IP proves to work, so it can be persisted.
func (c *Client) OnHubIp(listener func(ip string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onHubIPResolved = listener
}

func (c *Client) rememberHubIP(ip string) {
	if c.cachedHubIP == ip {
		return
	}
	c.cachedHubIP = ip
	if fn := c.onHubIPResolved; fn != nil {
		c.emit(func() { fn(ip) })
	}
}

// SetLicenseKey stores the credential, trimmed.
func (c *Client) SetLicenseKey(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	trimmed := clientkit.JSTrim(key)
	c.licenseKey = &trimmed
}

// acceptLicenseKey rejects a hub response that reports success but omits a
// usable token, rather than silently downgrading every later call to
// unauthenticated.
func (c *Client) acceptLicenseKey(vpnAccessToken any, context string) (string, error) {
	token, ok := vpnAccessToken.(string)
	if !ok || clientkit.JSTrim(token) == "" {
		return "", newError("%s returned no usable access token", context)
	}
	c.licenseKey = &token
	return token, nil
}

// GetLicenseKey returns the credential; ok false is null.
func (c *Client) GetLicenseKey() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.licenseKey == nil {
		return "", false
	}
	return *c.licenseKey, true
}

// SetIdentityPubkey is the TS's public `identityPubkey` field; "" is null.
func (c *Client) SetIdentityPubkey(pubkey string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pubkey == "" {
		c.identityPubkey = nil
		return
	}
	c.identityPubkey = &pubkey
}

// IdentityPubkey reads the field; ok false is null.
func (c *Client) IdentityPubkey() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.identityPubkey == nil {
		return "", false
	}
	return *c.identityPubkey, true
}

func (c *Client) resetHubResolution() {
	c.dohResolvedIP = ""
	c.frontedHost = ""
	c.hubReady = false
	c.setActiveHubMethod("", nil)
	// Every caller of this is a deliberate change of plan, so the cooldown
	// from the last failure must not hold the new one back.
	c.hubResolutionFailedAtMs = 0
	// Drop the proxy too: the next ensureHub re-decides whether to use it,
	// and leaving it running would keep a listener open for a path we abandoned.
	c.stopHubProxy()
}

// stopHubProxy is best-effort: it stops the proxy if one is running,
// ignoring failure, without waiting for it.
func (c *Client) stopHubProxy() {
	active := c.activeProxy
	if active == nil {
		return
	}
	c.activeProxy = nil
	go func() { _ = active.stop(context.Background()) }()
}

// SetNamesWrapKey is the wrap key a browser sign-in was handed for the
// device-names key; anything but 32 bytes is none.
func (c *Client) SetNamesWrapKey(key []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(key) == 32 {
		c.namesWrapKey = key
	} else {
		c.namesWrapKey = nil
	}
}

// RetryHubNow drops the post-failure cooldown. Pressing Connect is the user
// asking for the cascade to be tried again, not to be told it failed a
// minute ago.
func (c *Client) RetryHubNow() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hubResolutionFailedAtMs = 0
}

// HubPathReady is whether a hub path has already been found by ordinary app
// traffic, so a background caller can wait for one rather than start the
// cascade itself.
func (c *Client) HubPathReady() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hubReady
}

// ClearCache forgets the account: the credential, the names key, the node
// list and the subscription.
func (c *Client) ClearCache() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.licenseKey = nil
	c.namesWrapKey = nil
	c.cachedServers = []*clientkit.OrderedJSObject{}
	// The node list is account-scoped, so it goes when the account does. The
	// hub IP, relays and control-plane credentials survive: they let a
	// signed-out client sign in again.
	if fn := c.onServers; fn != nil {
		c.emit(func() { fn([]*clientkit.OrderedJSObject{}) })
	}
	if len(c.cdnEdges) > 0 {
		c.setCdnEdges(map[string]CdnEdge{})
	}
	// Account-scoped like the node list: the next user of this machine must
	// not inherit the last one's renewal date.
	c.cachedSubscription = nil
	if fn := c.onSubscription; fn != nil {
		c.emit(func() { fn(nil) })
	}
	c.resetHubResolution()
	c.identityPubkey = nil
}

func isSecureChannelUnavailable(err error) bool {
	_, ok := err.(*dhub.SecureChannelUnavailableError)
	return ok
}

// headerValue finds a header by exact name.
func headerList(pairs ...string) []dhub.Header {
	out := make([]dhub.Header, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, dhub.Header{Name: pairs[i], Value: pairs[i+1]})
	}
	return out
}
