package api

import (
	"context"
	"encoding/json"
	"strings"

	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/deaddrop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

	corehub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
)

// probePath is one fully-specified way to reach the hub, holding no
// instance state, so a probe can run against a path the client is not
// currently using (TS: HubProbePath, in hubProbePath.ts). A proxy path
// carries the method and node it runs through, for the log line only.
type probePath struct {
	kind     string // "ip", "proxy", "fronted" or "domain"
	ip       string
	method   hub.HubMethod // proxy: "reality" or "shadowsocks"
	node     string        // proxy: the node it runs through; "" when not known
	port     int
	username string
	password string
	host     string
}

// HubProbePath is probePath as hubProbePath.ts's tests build one.
type HubProbePath struct {
	Kind   string
	IP     string
	Method string
	Node   string
	Host   string
}

// DescribeHubProbePath is describeHubProbePath.
func DescribeHubProbePath(p HubProbePath) string {
	return describeHubProbePath(probePath{kind: p.Kind, ip: p.IP, method: hub.HubMethod(p.Method), node: p.Node, host: p.Host})
}

// describeHubProbePath names the rung a probe ran on and what it dialled, so
// a failure line says which one timed out. Addresses go out as they are: the
// diagnostics redactor blanks public ones. Never the proxy's port or
// credentials.
func describeHubProbePath(path probePath) string {
	switch path.kind {
	case "ip":
		return "method=directIp host=" + path.ip
	case "proxy":
		if path.node != "" {
			return "method=" + string(path.method) + " host=" + path.node
		}
		return "method=" + string(path.method)
	case "fronted":
		return "method=fronted host=" + path.host
	default:
		return "method=normal host=" + path.host
	}
}

// sealedEnvelopeHeaders: every sealed envelope goes out as JSON.
func sealedEnvelopeHeaders() []corehub.Header {
	return []corehub.Header{{Name: "Content-Type", Value: "application/json"}}
}

func isOK(status int) bool { return status >= 200 && status <= 299 }

func startsWithMarkup(text string) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(text, clientkit.IsJSWhitespace), "<")
}

// trySecureProbeCurrentPath verifies the secure route is reachable and
// decryptable on the current transport path; uses /api/client/regions since
// the hub rejects unauthenticated /health with 403. timeoutMs 0 is the
// path's default.
func (c *Client) trySecureProbeCurrentPath(timeoutMs float64) (bool, error) {
	return c.probeSecurePath(c.currentProbePath(), timeoutMs)
}

// currentProbePath is the path the next hub request would take.
func (c *Client) currentProbePath() probePath {
	if c.activeProxy != nil {
		e := c.activeProxy.endpoint
		return probePath{kind: "proxy", method: c.activeProxy.method, node: c.activeProxy.node, port: e.Port, username: e.ProxyUsername, password: e.ProxyPassword}
	}
	if c.frontedHost != "" {
		return probePath{kind: "fronted", host: c.frontedHost}
	}
	if c.dohResolvedIP != "" {
		return probePath{kind: "ip", ip: c.dohResolvedIP}
	}
	return probePath{kind: "domain", host: c.normalHost}
}

func orMs(timeoutMs, fallback float64) float64 {
	if timeoutMs == 0 {
		return fallback
	}
	return timeoutMs
}

// probeSecurePath fails only when nothing could be sealed; every network or
// reply failure is a false.
func (c *Client) probeSecurePath(path probePath, timeoutMs float64) (bool, error) {
	sealed, err := c.sealRequest("GET", "/api/client/regions", []corehub.Header{}, nil)
	if err != nil {
		return false, err
	}
	envelope, _ := json.Marshal(sealed.Envelope)
	envelopeJSON := string(envelope)

	var raw *corehub.Response
	c.await(func() {
		switch path.kind {
		case "proxy":
			ms := orMs(timeoutMs, 8000)
			raw, err = c.transport.FetchViaConnectProxy(context.Background(), path.port, hub.HubHostname, hub.HubHostname, sealed.Route, corehub.ConnectProxyOptions{
				Method:        "POST",
				Headers:       sealedEnvelopeHeaders(),
				Body:          envelopeJSON,
				TimeoutMs:     &ms,
				ProxyUsername: path.username,
				ProxyPassword: path.password,
			})
		case "fronted":
			raw, err = c.fetchFronted(path.host, sealed.Route, fetchOptions{method: "POST", headers: sealedEnvelopeHeaders(), body: envelopeJSON, timeoutMs: orMs(timeoutMs, 8000)})
		case "ip":
			raw, err = c.fetchDohResolved(path.ip, sealed.Route, fetchOptions{method: "POST", headers: sealedEnvelopeHeaders(), body: envelopeJSON, timeoutMs: orMs(timeoutMs, 5000)})
		default:
			raw, err = c.netFetchWithTimer("https://"+path.host+sealed.Route, fetchOptions{method: "POST", headers: sealedEnvelopeHeaders(), body: envelopeJSON, timeoutMs: orMs(timeoutMs, 5000)})
		}
	})
	c.noteHubTime(raw)
	if err == nil {
		// An answer that is not the hub's (a filter's block page, say) fails
		// as surely as a timeout, so it gets a line too.
		if !isOK(raw.Status) {
			c.logf("[HubURL] Secure probe failed: HTTP %d (%s)", raw.Status, describeHubProbePath(path))
			return false, nil
		}
		if startsWithMarkup(raw.Body) {
			c.logf("[HubURL] Secure probe failed: an HTML page, not the hub (%s)", describeHubProbePath(path))
			return false, nil
		}
		_, err = openReply(sealed, raw.Body)
	}
	if err != nil {
		c.logf("[HubURL] Secure probe failed: %s (%s)", sanitizeLog(err), describeHubProbePath(path))
		return false, nil
	}
	return true, nil
}

// openReply is JSON.parse(text) as EncryptedResponse, then sealed.open: the
// inner response as a JSON value.
func openReply(sealed *corehub.SealedRequest, text string) (any, error) {
	parsed, err := parseJSON(text)
	if err != nil {
		return nil, err
	}
	var encrypted corehub.EncryptedResponse
	if obj, ok := parsed.(*clientkit.OrderedJSObject); ok {
		encrypted.IV, _ = get(obj, "iv").(string)
		encrypted.CT, _ = get(obj, "ct").(string)
		encrypted.Tag, _ = get(obj, "tag").(string)
	} else if isNullish(parsed) {
		return nil, &TypeError{Message: "Cannot read properties of null (reading 'iv')"}
	}
	plain, err := sealed.Open(encrypted)
	if err != nil {
		return nil, err
	}
	return parseJSON(string(plain))
}

// ensureHub ensures a working connection strategy to the hub API, trying
// enabled methods in order: cached/DoH IP, the proxies, fronted relay, then
// cleartext domain last. Called with the loop held.
func (c *Client) ensureHub() error {
	// A route found on another network says nothing about this one, but a
	// path that still answers has survived the move — cheaper than
	// re-walking the ladder.
	network := ""
	if c.hubReady && c.hubNetwork != "" {
		network = corehub.NetworkKeyOf(c.interfaces())
	}
	if network != "" && network != c.hubNetwork {
		ok, err := c.trySecureProbeCurrentPath(hubNetworkChangeProbeMs)
		if err != nil {
			return err
		}
		if ok {
			c.logf("[HubURL] The hub path survived the network change")
			c.hubNetwork = network
		} else {
			c.logf("[HubURL] The network changed, finding the hub again")
			c.resetHubResolution()
		}
	}
	if c.hubReady {
		return nil
	}
	// Join the cascade already running instead of starting a second one.
	if r := c.hubResolution; r != nil {
		c.await(func() { <-r.done })
		return r.err
	}
	// Less than nothing: the clock was set back since, which must not hold the hub off until it catches up.
	sinceFailure := c.nowMs() - c.hubResolutionFailedAtMs
	if c.hubResolutionFailedAtMs > 0 && sinceFailure >= 0 && sinceFailure < hubRetryCooldownMs {
		return newHubUnreachableError(hubRetryCooldownMs-sinceFailure, "")
	}

	r := &resolution{done: make(chan struct{})}
	c.hubResolution = r
	go c.runResolution(r)
	c.await(func() { <-r.done })
	return r.err
}

// runResolution is the shared cascade. Seal once before searching: if the
// daemon cannot encapsulate, every probe would fail and the search would
// fall through to DoH and the dead drop for a fault that is local.
func (c *Client) runResolution(r *resolution) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.sealRequest("GET", "/api/client/regions", []corehub.Header{}, nil)
	if err == nil {
		var confirmed bool
		confirmed, err = c.resolveHubPath(false)
		if err == nil {
			// An unconfirmed path still gets this call's real request, but it
			// opens the cooldown so the next caller fails fast instead of
			// hanging again.
			if confirmed {
				c.hubResolutionFailedAtMs = 0
			} else {
				c.hubResolutionFailedAtMs = c.nowMs()
			}
		}
	}
	// Nothing could be sealed, which says nothing about the hub, so it must
	// not hold every caller off for the cooldown.
	if err != nil && !isSecureChannelUnavailable(err) {
		c.hubResolutionFailedAtMs = c.nowMs()
	}
	c.hubResolution = nil
	r.err = err
	close(r.done)
}

func coreMethods(m hub.HubMethods) corehub.HubMethods {
	return corehub.HubMethods{DirectIP: m.DirectIP, Reality: m.Reality, Shadowsocks: m.Shadowsocks, Fronted: m.Fronted, Normal: m.Normal}
}

func (c *Client) resolveHubPath(reseeded bool) (bool, error) {
	c.logf("[HubURL] Finding working API connection...")

	// The route that last worked on this network goes first: the ladder's
	// order costs a blocked network a timeout per rung, every time it is walked.
	network := corehub.NetworkKeyOf(c.interfaces())
	remembered, _ := corehub.RememberedHubRoute(c.hubRoutes, network, c.nowMs())
	if remembered != "" {
		c.logf("[HubURL] %s worked on this network before, trying it first", remembered)
	}

	for _, method := range corehub.HubMethodAttemptOrder(coreMethods(c.hubMethods), remembered) {
		c.dohResolvedIP = ""
		worked, err := c.tryHubMethod(hub.HubMethod(method))
		if err != nil {
			return false, err
		}
		if !worked {
			continue
		}
		c.hubReady = true
		c.hubNetwork = network
		// A remembered route keeps its date, so the ladder is walked again once it lapses.
		if method != remembered && network != "" {
			c.hubRoutes = corehub.RecordHubRoute(c.hubRoutes, network, method, c.nowMs())
			if fn := c.onHubRoutes; fn != nil {
				routes := c.hubRoutes
				c.emit(func() { fn(routes) })
			}
		}
		return true, nil
	}

	c.dohResolvedIP = ""

	// Every carrier is out of addresses that work. The dead drop is the only
	// remaining source of new ones, so spend it before giving up.
	if !reseeded && c.reseedFromDeadDrop() {
		return c.resolveHubPath(true)
	}

	if !c.hubMethods.Normal {
		// Fail closed: falling back to the domain here would leak the SNI the
		// user switched that method off to avoid.
		return false, newHubUnreachableError(hubRetryCooldownMs,
			"Hub unreachable: every enabled connection method failed, and the normal (cleartext domain) method is switched off")
	}

	// The probe is stricter than a real request (shorter timeout), so give
	// the domain one genuine attempt — but do not record the path as confirmed.
	c.logf("[HubURL] All strategies failed, falling back to direct domain")
	return false, nil
}

// tryHubMethod is one rung of the ladder: true when the method now carries hub traffic.
func (c *Client) tryHubMethod(method hub.HubMethod) (bool, error) {
	switch method {
	case hub.MethodDirectIP:
		return c.tryDirectIPPath()
	case hub.MethodReality:
		// The daemon proxies the envelope to a node user pinned to the hub.
		if !c.tryRealityHubPath() {
			return false, nil
		}
		c.logf("[HubURL] REALITY hub path works")
		var detail *string
		if len(c.hubReality) > 0 {
			detail = strPtr(c.hubReality[0].RemoteHost)
		}
		c.setActiveHubMethod(hub.MethodReality, detail)
		return true, nil
	case hub.MethodShadowsocks:
		if !c.tryShadowsocksHubPath() {
			return false, nil
		}
		c.logf("[HubURL] Shadowsocks hub path works")
		var detail *string
		if len(c.hubShadowsocks) > 0 {
			detail = strPtr(c.hubShadowsocks[0].RemoteHost)
		}
		c.setActiveHubMethod(hub.MethodShadowsocks, detail)
		return true, nil
	case hub.MethodFronted:
		// The CDN forwards the envelope to the hub for us.
		if !c.tryFrontedPath() {
			return false, nil
		}
		c.logf("[HubURL] Fronted relay works")
		var detail *string
		if c.frontedHost != "" {
			detail = strPtr(c.frontedHost)
		}
		c.setActiveHubMethod(hub.MethodFronted, detail)
		return true, nil
	case hub.MethodNormal:
		return c.tryNormalPath()
	}
	return false, nil
}

func (c *Client) tryDirectIPPath() (bool, error) {
	// Last known good IP — no lookup, so it works under a lockdown lock.
	if c.cachedHubIP != "" {
		ip := c.cachedHubIP
		c.logf("[HubURL] Trying cached hub IP %s", ip)
		c.dohResolvedIP = ip
		ok, err := c.trySecureProbeCurrentPath(0)
		if err != nil {
			return false, err
		}
		if ok {
			c.logf("[HubURL] Cached hub IP works")
			c.setActiveHubMethod(hub.MethodDirectIP, strPtr(ip))
			return true, nil
		}
		c.logf("[HubURL] Cached hub IP failed")
		c.dohResolvedIP = ""
	}

	// DoH — resolve via encrypted DNS, connect to the IP with no SNI.
	resolvedIP := ""
	if c.dohEnabled {
		resolvedIP = c.resolveViaDoH(hub.HubHostname)
	}
	if resolvedIP == "" {
		return false, nil
	}
	c.logf("[HubURL] Trying DoH-resolved IP %s", resolvedIP)
	c.dohResolvedIP = resolvedIP
	ok, err := c.trySecureProbeCurrentPath(0)
	if err != nil {
		return false, err
	}
	if ok {
		c.logf("[HubURL] DoH secure probe works")
		c.rememberHubIP(resolvedIP)
		c.setActiveHubMethod(hub.MethodDirectIP, strPtr(resolvedIP))
		return true, nil
	}
	c.logf("[HubURL] DoH secure probe failed")
	c.dohResolvedIP = ""
	return false, nil
}

// tryNormalPath is plain HTTPS to the domain: the only rung whose SNI names
// the hub in cleartext.
func (c *Client) tryNormalPath() (bool, error) {
	for _, host := range hub.NormalHubHosts() {
		c.logf("[HubURL] Trying direct domain: https://%s", host)
		c.normalHost = host
		ok, err := c.trySecureProbeCurrentPath(0)
		if err != nil {
			return false, err
		}
		if ok {
			c.logf("[HubURL] Direct domain secure probe works")
			c.setActiveHubMethod(hub.MethodNormal, strPtr(host))
			return true, nil
		}
		c.logf("[HubURL] Direct domain failed: %s", host)
	}
	// Nothing answered; do not strand later requests on the mirror.
	c.normalHost = hub.HubHostname
	return false, nil
}

// resolveViaDoH resolves hostname via DNS-over-HTTPS, racing every
// provider; "" is null. Overlapped, not taken in turn: on a network that
// drops DoH, four 3s timeouts in a row held the hub's relay paths back by
// 12s and timed out the user's connect.
func (c *Client) resolveViaDoH(hostname string) string {
	c.logf("[DoH] Resolving %s via %d providers...", hostname, len(dohProviders))
	var ip string
	c.await(func() { ip = c.raceDoH(context.Background(), hostname) })
	if ip == "" {
		c.logf("[DoH] All providers failed for %s", hostname)
	}
	return ip
}

// raceDoH is the race itself, called with the lock released; ctx ends it early.
func (c *Client) raceDoH(ctx context.Context, hostname string) string {
	raceDone, abort := context.WithCancel(ctx)
	defer abort()
	won, _ := hub.FastestWorking(raceDone, dohProviders, func(ctx context.Context, provider struct{ url, accept string }, _ int) (string, bool, error) {
		if ctx.Err() != nil {
			return "", false, nil
		}
		ip := c.tryDoHProvider(provider.url, provider.accept, hostname, ctx)
		return ip, ip != "", nil
	}, dohStagger)
	return won.Value
}

// reseedFromDeadDrop pulls the signed public bootstrap file and folds it
// into the caches the ladder reads; returns whether anything changed. Never
// fails — an unreachable drop is a no-op.
func (c *Client) reseedFromDeadDrop() bool {
	if !c.deadDropEnabled {
		return false
	}
	now := c.nowMs()
	if !dhub.DeadDropDue(c.deadDropLastAttemptMs, now) {
		c.logf("[HubURL] Dead drop rate limited, skipping")
		return false
	}
	c.deadDropLastAttemptMs = now
	c.emitDeadDropState(c.deadDropState(now))

	var result dhub.Result
	var ok bool
	options := dhub.FetchOptions{Keys: dhub.DeadDropKeys, MinSeq: c.deadDropSeq, ReserveMinSeq: c.deadDropReserveSeq, NowMs: now}
	c.await(func() { result, ok = c.deadDrop(context.Background(), options) })
	if !ok {
		c.logf("[HubURL] Dead drop had nothing usable")
		return false
	}

	c.logf("[HubURL] Dead drop seq %s from %s", jsNum(result.Payload.Seq), result.URL)
	if result.Payload.Reserve {
		c.deadDropReserveSeq = result.Payload.Seq
	} else {
		c.deadDropSeq = result.Payload.Seq
	}
	c.emitDeadDropState(c.deadDropState(now))

	changed := c.rememberFrontedEndpoints(stringsToAny(result.Payload.FrontedEndpoints))

	// Only one hub IP is cached at a time, so take the first the blob names
	// and leave the rest for the next pass if this one does not work out.
	if len(result.Payload.HubIPs) > 0 {
		hubIP := result.Payload.HubIPs[0]
		if hubIP != "" && hubIP != c.cachedHubIP {
			c.rememberHubIP(hubIP)
			changed = true
		}
	}
	return changed
}

func (c *Client) deadDropState(lastAttemptMs float64) DeadDropState {
	return DeadDropState{Seq: c.deadDropSeq, ReserveSeq: c.deadDropReserveSeq, LastAttemptMs: lastAttemptMs}
}

func (c *Client) emitDeadDropState(state DeadDropState) {
	if fn := c.onDeadDropState; fn != nil {
		c.emit(func() { fn(state) })
	}
}

// tryShadowsocksHubPath attempts the hub through the daemon's Shadowsocks
// proxy. Returns false — never fails — so ensureHub can fall through to the
// remaining methods.
func (c *Client) tryShadowsocksHubPath() bool {
	won, ok := tryProxyHubPath(c, hub.MethodShadowsocks, c.shadowsocksHubProxy, c.hubShadowsocks, func(cr hub.HubShadowsocksCreds) string { return cr.RemoteHost })
	if !ok {
		return false
	}
	c.promoteHubShadowsocks(won)
	return true
}

// tryRealityHubPath is the same through the daemon's REALITY proxy.
func (c *Client) tryRealityHubPath() bool {
	won, ok := tryProxyHubPath(c, hub.MethodReality, c.realityHubProxy, c.hubReality, func(cr hub.HubRealityCreds) string { return cr.RemoteHost })
	if !ok {
		return false
	}
	c.promoteHubReality(won)
	return true
}

// tryProxyHubPath tries each cached node on one daemon proxy, leaving the
// winner running as the active path. Returns the winning index, or ok
// false — never fails.
func tryProxyHubPath[C any](c *Client, method hub.HubMethod, proxy HubProxy[C], list []C, remoteHost func(C) string) (int, bool) {
	if proxy == nil || len(list) == 0 {
		c.logf("[HubURL] %s hub path unavailable (no proxy or no cached credentials)", method)
		return 0, false
	}
	won, ok := hub.FirstWorking(context.Background(), list, func(ctx context.Context, creds C, _ int) (int, bool, error) {
		var endpoint *HubProxyEndpoint
		var err error
		c.await(func() { endpoint, err = proxy.Start(ctx, creds) })
		if err != nil {
			return 0, false, err
		}
		if endpoint == nil {
			return 0, false, nil
		}
		c.activeProxy = &activeProxy{method: method, node: remoteHost(creds), endpoint: *endpoint, stop: proxy.Stop}
		probed, err := c.trySecureProbeCurrentPath(0)
		if err != nil {
			return 0, false, err
		}
		if probed {
			return endpoint.Port, true, nil
		}
		c.activeProxy = nil
		c.await(func() { err = proxy.Stop(ctx) })
		if err != nil {
			return 0, false, err
		}
		return 0, false, nil
	}, func(err error, index int) {
		c.logf("[HubURL] %s hub node %d failed: %s", method, index+1, sanitizeLog(err))
		c.activeProxy = nil
	})
	if !ok {
		return 0, false
	}
	return won.Index, true
}

// tryFrontedPath attempts the hub through each cached edge relay in turn.
// Returns false — never fails — so ensureHub can fall through.
func (c *Client) tryFrontedPath() bool {
	if len(c.frontedEndpoints) == 0 {
		c.logf("[HubURL] Fronted path unavailable (no relay configured)")
		return false
	}
	for index, host := range append([]string{}, c.frontedEndpoints...) {
		c.frontedHost = host
		ok, err := c.trySecureProbeCurrentPath(0)
		if err != nil {
			c.logf("[HubURL] Fronted relay %d failed: %s", index+1, sanitizeLog(err))
			continue
		}
		if ok {
			c.promoteFronted(index)
			return true
		}
	}
	c.frontedHost = ""
	return false
}

func (c *Client) promoteFronted(index int) {
	promoted, ok := hub.PromoteEntry(c.frontedEndpoints, index)
	if !ok {
		return
	}
	c.frontedEndpoints = promoted
	if fn := c.onFrontedEndpoints; fn != nil {
		list := append([]string{}, promoted...)
		c.emit(func() { fn(list) })
	}
}

func (c *Client) promoteHubShadowsocks(index int) {
	promoted, ok := hub.PromoteEntry(c.hubShadowsocks, index)
	if !ok {
		return
	}
	c.hubShadowsocks = promoted
	if fn := c.onHubShadowsocks; fn != nil {
		c.emit(func() { fn(promoted) })
	}
}

func (c *Client) promoteHubReality(index int) {
	promoted, ok := hub.PromoteEntry(c.hubReality, index)
	if !ok {
		return
	}
	c.hubReality = promoted
	if fn := c.onHubReality; fn != nil {
		c.emit(func() { fn(promoted) })
	}
}

// TestHubMethod probes one method on its own, leaving the path in use
// untouched. Never fails — a failure is a result the settings pane renders.
func (c *Client) TestHubMethod(method hub.HubMethod) hub.HubMethodTestResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hubTestInFlight {
		return hub.HubMethodTestResult{Method: method, OK: false, Unavailable: hub.UnavailableBusy, MS: 0}
	}
	c.hubTestInFlight = true
	defer func() { c.hubTestInFlight = false }()
	startedAt := c.nowMs()
	outcome, err := c.runHubMethodTest(method)
	if err != nil {
		c.logf("[HubTest] %s failed: %s", method, sanitizeLog(err))
		return hub.HubMethodTestResult{Method: method, OK: false, MS: c.nowMs() - startedAt}
	}
	outcome.Method = method
	outcome.MS = c.nowMs() - startedAt
	return outcome
}

func (c *Client) runHubMethodTest(method hub.HubMethod) (hub.HubMethodTestResult, error) {
	switch method {
	case hub.MethodDirectIP:
		return c.testDirectIPPath()
	case hub.MethodReality:
		return testProxyPath(c, hub.MethodReality, c.realityHubProxy, c.hubReality, func(cr hub.HubRealityCreds) string { return cr.RemoteHost })
	case hub.MethodShadowsocks:
		return testProxyPath(c, hub.MethodShadowsocks, c.shadowsocksHubProxy, c.hubShadowsocks, func(cr hub.HubShadowsocksCreds) string { return cr.RemoteHost })
	case hub.MethodFronted:
		return c.testFrontedPath()
	case hub.MethodNormal:
		for _, host := range hub.NormalHubHosts() {
			ok, err := c.probeSecurePath(probePath{kind: "domain", host: host}, 0)
			if err != nil {
				return hub.HubMethodTestResult{}, err
			}
			if ok {
				return hub.HubMethodTestResult{OK: true, Detail: host}, nil
			}
		}
		return hub.HubMethodTestResult{OK: false}, nil
	}
	// A name that is no method: the TS switch fell through to undefined,
	// and spreading undefined left only method and ms.
	return hub.HubMethodTestResult{}, nil
}

func (c *Client) testDirectIPPath() (hub.HubMethodTestResult, error) {
	var candidates []string
	if c.cachedHubIP != "" {
		candidates = append(candidates, c.cachedHubIP)
	}
	if c.dohEnabled {
		resolved := c.resolveViaDoH(hub.HubHostname)
		if resolved != "" && !contains(candidates, resolved) {
			candidates = append(candidates, resolved)
		}
	}
	if len(candidates) == 0 {
		return hub.HubMethodTestResult{OK: false, Unavailable: hub.UnavailableNoAddress}, nil
	}
	for _, ip := range candidates {
		ok, err := c.probeSecurePath(probePath{kind: "ip", ip: ip}, 0)
		if err != nil {
			return hub.HubMethodTestResult{}, err
		}
		if ok {
			return hub.HubMethodTestResult{OK: true, Detail: ip}, nil
		}
	}
	return hub.HubMethodTestResult{OK: false}, nil
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

func (c *Client) testFrontedPath() (hub.HubMethodTestResult, error) {
	if len(c.frontedEndpoints) == 0 {
		return hub.HubMethodTestResult{OK: false, Unavailable: hub.UnavailableNoRelay}, nil
	}
	for _, host := range append([]string{}, c.frontedEndpoints...) {
		ok, err := c.probeSecurePath(probePath{kind: "fronted", host: host}, 0)
		if err != nil {
			return hub.HubMethodTestResult{}, err
		}
		if ok {
			return hub.HubMethodTestResult{OK: true, Detail: host}, nil
		}
	}
	return hub.HubMethodTestResult{OK: false}, nil
}

func testProxyPath[C any](c *Client, method hub.HubMethod, proxy HubProxy[C], list []C, remoteHost func(C) string) (hub.HubMethodTestResult, error) {
	if proxy == nil || len(list) == 0 {
		return hub.HubMethodTestResult{OK: false, Unavailable: hub.UnavailableNoCredentials}, nil
	}
	// Borrow the running proxy rather than restarting the one carrying traffic.
	if c.activeProxy != nil && c.activeProxy.method == method {
		ok, err := c.probeSecurePath(c.currentProbePath(), 0)
		if err != nil {
			return hub.HubMethodTestResult{}, err
		}
		if ok {
			return hub.HubMethodTestResult{OK: true, Detail: remoteHost(list[0])}, nil
		}
		return hub.HubMethodTestResult{OK: false}, nil
	}
	for _, creds := range list {
		var started *HubProxyEndpoint
		var err error
		c.await(func() { started, err = proxy.Start(context.Background(), creds) })
		if err != nil {
			c.logf("[HubTest] %s proxy start failed: %s", method, sanitizeLog(err))
		}
		if started == nil || err != nil {
			continue
		}
		ok, err := c.probeSecurePath(probePath{kind: "proxy", method: method, node: remoteHost(creds), port: started.Port, username: started.ProxyUsername, password: started.ProxyPassword}, 0)
		if err != nil {
			return hub.HubMethodTestResult{}, err
		}
		c.await(func() { err = proxy.Stop(context.Background()) })
		if err != nil {
			return hub.HubMethodTestResult{}, err
		}
		if ok {
			return hub.HubMethodTestResult{OK: true, Detail: remoteHost(creds)}, nil
		}
	}
	return hub.HubMethodTestResult{OK: false}, nil
}
