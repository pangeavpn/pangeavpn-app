package api

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	corehub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// TokenLoginResponse is the hub's sign-in answer.
type TokenLoginResponse struct {
	// VPNAccessToken is the credential the client now holds.
	VPNAccessToken string
	// Data is the whole reply as the hub sent it (vpnAccessToken, user,
	// servers, frontedEndpoints, ...).
	Data any
}

// TokenLogin signs in with an account number or app token.
func (c *Client) TokenLogin(ctx context.Context, vpnAccessToken string) (*TokenLoginResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	body := newObject().set("vpnAccessToken", clientkit.JSTrim(vpnAccessToken))
	if c.identityPubkey != nil && *c.identityPubkey != "" {
		body.set("identityPubkey", *c.identityPubkey)
	}
	text, _ := stringify(body.o)
	response, err := c.hubFetch("/api/client/token-login", hubFetchOptions{
		method:  "POST",
		headers: sealedEnvelopeHeaders(),
		body:    text,
		cancel:  ctx,
	})
	if err != nil {
		return nil, err
	}

	if !response.ok() {
		if strings.Contains(response.text, "SUBSCRIPTION_EXPIRED") {
			return nil, &SubscriptionExpiredError{Message: "This account's subscription has expired. Top up or resubscribe, then sign in again."}
		}
		return nil, &LoginRejectedError{Message: "Token login failed (" + jsNum(float64(response.status)) + "): " + response.text, Status: response.status}
	}

	data, err := parseJSON(response.text)
	if err != nil {
		return nil, err
	}
	rawToken, err := read(data, "vpnAccessToken")
	if err != nil {
		return nil, err
	}
	token, err := c.acceptLicenseKey(rawToken, "Token login")
	if err != nil {
		return nil, err
	}
	servers := get(data, "servers")
	c.rememberServers(servers)
	if err := c.rememberHubShadowsocks(servers); err != nil {
		return nil, err
	}
	if err := c.rememberHubReality(servers); err != nil {
		return nil, err
	}
	c.rememberFrontedEndpoints(get(data, "frontedEndpoints"))
	return &TokenLoginResponse{VPNAccessToken: token, Data: data}, nil
}

// RedeemedDesktopLink is a browser sign-in's hand-back.
type RedeemedDesktopLink struct {
	Sealed string
	// NamesWrapSealed is nil when the browser had no names wrap key.
	NamesWrapSealed *string
}

// RedeemDesktopLink trades a browser sign-in code for this app's own sign-in
// token, sealed to its ephemeral key, plus the browser's sealed names wrap
// key when it had one. Anonymous: the code is the only thing tying it to
// anyone, and the hub only ever relays ciphertext. A refused code is an
// *app.DesktopLinkCodeError.
func (c *Client) RedeemDesktopLink(ctx context.Context, code string) (*RedeemedDesktopLink, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	text, _ := stringify(newObject().set("code", code).o)
	response, err := c.hubFetch(app.DesktopLinkRedeemRoute, hubFetchOptions{
		method:  "POST",
		headers: sealedEnvelopeHeaders(),
		body:    text,
		cancel:  ctx,
	})
	if err != nil {
		return nil, err
	}
	if response.status == 429 || response.status >= 500 {
		return nil, &LoginRejectedError{Message: "Browser sign-in redeem failed (" + jsNum(float64(response.status)) + ")", Status: response.status}
	}
	if !response.ok() {
		// Unknown, used and expired read the same; the body adds nothing worth logging.
		return nil, &app.DesktopLinkCodeError{Message: "Browser sign-in code rejected (" + jsNum(float64(response.status)) + ")"}
	}
	data, err := parseJSON(response.text)
	if err != nil {
		return nil, err
	}
	sealedValue, err := read(data, "sealed")
	if err != nil {
		return nil, err
	}
	sealed, ok := sealedValue.(string)
	if !ok {
		return nil, &app.DesktopLinkCodeError{Message: "Browser sign-in redeem returned no sealed credential"}
	}
	out := &RedeemedDesktopLink{Sealed: sealed}
	if wrap, ok := get(data, "namesWrapSealed").(string); ok {
		out.NamesWrapSealed = &wrap
	}
	return out, nil
}

// RevokeAppToken signs this app's own token out on the server. Only
// meaningful for an app token: an account number is the account, not a
// revocable sign-in.
func (c *Client) RevokeAppToken(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.hubRequest("POST", "/api/client/app-token/revoke", newObject().o, ctx, nil)
	return err
}

// RevokeUnusedAppToken revokes a token this client never finished signing in with.
func (c *Client) RevokeUnusedAppToken(ctx context.Context, token string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	response, err := c.hubFetch("/api/client/app-token/revoke", hubFetchOptions{
		method:  "POST",
		headers: []corehub.Header{{Name: "Content-Type", Value: "application/json"}, {Name: "X-License-Key", Value: token}},
		body:    "{}",
		cancel:  ctx,
	})
	if err != nil {
		return err
	}
	if !response.ok() {
		return newError("app token revoke failed: HTTP %d", response.status)
	}
	return nil
}

// GetServers is the node list, falling back to the cached one when the hub
// is unreachable. An AuthError or expired subscription still propagates —
// that's the hub answering "no". The result is the hub's list as sent (or a
// copy of the cache); entries are normally *clientkit.OrderedJSObject.
func (c *Client) GetServers(ctx context.Context) ([]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.licenseKey == nil || *c.licenseKey == "" {
		return nil, newError("Not authenticated")
	}
	// Send identityPubkey so the hub returns this device's own cloakUid and
	// re-pushes it to every region. Older hubs ignore the param and fall back to LIMIT-1.
	route := "/api/client/regions"
	if c.identityPubkey != nil && *c.identityPubkey != "" {
		route = "/api/client/regions?identityPubkey=" + encodeURIComponent(*c.identityPubkey)
	}
	list, err := c.getServers(ctx, route)
	if err == nil {
		return list, nil
	}
	var authErr *AuthError
	var expired *SubscriptionExpiredError
	var cancelled *ConnectCancelledError
	if errors.As(err, &authErr) || errors.As(err, &expired) || errors.As(err, &cancelled) {
		return nil, err
	}
	if len(c.cachedServers) == 0 {
		return nil, err
	}
	c.logf("[getServers] hub unreachable, using %d cached node(s): %s", len(c.cachedServers), sanitizeLog(err))
	out := make([]any, len(c.cachedServers))
	for i, s := range c.cachedServers {
		out[i] = s
	}
	return out, nil
}

func (c *Client) getServers(ctx context.Context, route string) ([]any, error) {
	data, err := c.hubRequest("GET", route, clientkit.Undefined, ctx, nil)
	if err != nil {
		return nil, err
	}
	c.rememberServers(data)
	if err := c.rememberHubShadowsocks(data); err != nil {
		return nil, err
	}
	if err := c.rememberHubReality(data); err != nil {
		return nil, err
	}
	// data.find((s) => s.frontedEndpoints)?.frontedEndpoints
	list, isArray := data.([]any)
	if !isArray {
		return nil, &TypeError{Message: "data.find is not a function"}
	}
	var advertised any = clientkit.Undefined
	for _, s := range list {
		endpoints, err := read(s, "frontedEndpoints")
		if err != nil {
			return nil, err
		}
		if truthy(endpoints) {
			advertised = endpoints
			break
		}
	}
	c.rememberFrontedEndpoints(advertised)
	return list, nil
}

// encodeURIComponent escapes everything but A-Z a-z 0-9 - _ . ! ~ * ' ( ).
func encodeURIComponent(s string) string {
	escaped := url.QueryEscape(s)
	// QueryEscape writes a space as + and escapes ! ' ( ) * ~, which
	// encodeURIComponent leaves alone.
	r := strings.NewReplacer("+", "%20", "%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*", "%7E", "~")
	return r.Replace(escaped)
}

// RegisterDevice sends only the generated label; a names v2 reply's label
// wins over the hub-opened name. friendlyName "" is none. The reply is the
// hub's object with friendlyName set to label || friendlyName || null.
func (c *Client) RegisterDevice(ctx context.Context, identityPubkey, friendlyName string) (*clientkit.OrderedJSObject, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	body := newObject().set("licenseKey", c.licenseKeyValue()).set("identityPubkey", identityPubkey)
	if friendlyName != "" {
		body.set("friendlyName", friendlyName)
	}
	data, err := c.hubRequest("POST", "/api/device/register", body.o, ctx, nil)
	if err != nil {
		return nil, err
	}
	// { ...data, friendlyName: data.label || data.friendlyName || null }
	label, err := read(data, "label")
	if err != nil {
		return nil, err
	}
	name := label
	if !truthy(name) {
		name = get(data, "friendlyName")
	}
	if !truthy(name) {
		name = nil
	}
	out := newObject().spread(data)
	if s, isString := data.(string); isString {
		// Spreading a string copies its characters as indexed keys.
		for i, u := range clientkit.JSUnits(s) {
			out.set(jsNum(float64(i)), clientkit.JSFromUnits([]uint16{u}))
		}
	}
	out.o.Set("friendlyName", name)
	return out.o, nil
}

func (c *Client) licenseKeyValue() any {
	if c.licenseKey == nil {
		return nil
	}
	return *c.licenseKey
}

// DeregisterDevice frees this device's slot.
func (c *Client) DeregisterDevice(ctx context.Context, identityPubkey string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	body := newObject().set("licenseKey", c.licenseKeyValue()).set("identityPubkey", identityPubkey)
	_, err := c.hubRequest("POST", "/api/device/deregister", body.o, ctx, nil)
	return err
}

// ListDevices is the account's devices with their names opened
// (deviceName.ts shownDevices). Each row is a *clientkit.OrderedJSObject.
func (c *Client) ListDevices(ctx context.Context) ([]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := c.hubRequest("GET", "/api/device/list", clientkit.Undefined, ctx, parseJSONObjects)
	if err != nil {
		return nil, err
	}
	shown, err := app.ShownDevices(data, c.licenseKey, c.namesWrapKey)
	if err != nil {
		return nil, err
	}
	// ShownDevices speaks clientkit.JSObject; hand back the ordered objects
	// the rest of the client returns, which encoding/json writes as the TS did.
	text, ok := clientkit.JSONStringify(shown, "")
	if !ok {
		return []any{}, nil
	}
	ordered, err := clientkit.DecodeOrderedJSON([]byte(text))
	if err != nil {
		return nil, err
	}
	list, _ := ordered.([]any)
	return list, nil
}

// RemoveDevice removes another device from the account.
func (c *Client) RemoveDevice(ctx context.Context, deviceID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.hubRequest("POST", "/api/device/remove", newObject().set("deviceId", deviceID).o, ctx, nil)
	return err
}

// RenameDevice renames a device, sealing the name on a names v2 hub.
func (c *Client) RenameDevice(ctx context.Context, deviceID string, name any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	call := func(ctx context.Context, method, route string, body any) (any, error) {
		if body == nil {
			body = clientkit.Undefined
		}
		return c.hubRequest(method, route, toOrdered(body), ctx, parseJSONObjects)
	}
	return app.RenameDevice(ctx, call, c.licenseKey, deviceID, name, c.namesWrapKey)
}

// SetCachedSubscription restores the cached subscription at startup.
func (c *Client) SetCachedSubscription(stored any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cached, ok := hub.RestoreCachedSubscription(toPlain(stored)); ok {
		c.cachedSubscription = &cached
	} else {
		c.cachedSubscription = nil
	}
}

// GetCachedSubscription returns the cache; nil is null.
func (c *Client) GetCachedSubscription() *hub.CachedSubscription {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cachedSubscription
}

// OnSubscriptionResolved is called when a fresh answer arrives, so the
// caller can persist it (nil: the hub said there is no plan).
func (c *Client) OnSubscriptionResolved(fn func(*hub.CachedSubscription)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onSubscription = fn
}

// GetSubscription falls back to the last answer the hub gave: unreachable
// must not read as "no subscription" to a user who is paying for one. nil
// is null; otherwise the hub's SubscriptionInfo object (or the cached one,
// a map, with entitled re-derived).
func (c *Client) GetSubscription(ctx context.Context) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	subscription, err := c.getSubscription(ctx)
	if err == nil {
		return subscription, nil
	}
	// A definitive hub "no" must revoke, not fall through to the cache.
	var authErr *AuthError
	var expired *SubscriptionExpiredError
	if errors.As(err, &authErr) || errors.As(err, &expired) {
		return nil, err
	}
	c.logf("[getSubscription] %s", sanitizeLog(err))
	cached := c.cachedSubscription
	if cached == nil {
		return nil, nil
	}
	// Serve the cache with entitlement re-derived from the stored expiry, so
	// a plan that has since lapsed does not read as still valid.
	out := make(map[string]any, len(cached.Subscription)+1)
	for k, v := range cached.Subscription {
		out[k] = v
	}
	out["entitled"] = hub.CachedEntitlement(*cached, c.nowMs())
	return out, nil
}

func (c *Client) getSubscription(ctx context.Context) (any, error) {
	data, err := c.hubRequest("GET", "/api/client/subscription", clientkit.Undefined, ctx, nil)
	if err != nil {
		return nil, err
	}
	value, err := read(data, "subscription")
	if err != nil {
		return nil, err
	}
	subscription := orElse(value, nil)
	c.rememberSubscription(subscription)
	return subscription, nil
}

// rememberSubscription: a null answer is cached too: the hub said this
// account has no plan.
func (c *Client) rememberSubscription(subscription any) {
	if !truthy(subscription) {
		c.cachedSubscription = nil
		if fn := c.onSubscription; fn != nil {
			c.emit(func() { fn(nil) })
		}
		return
	}
	plain, _ := toPlain(subscription).(map[string]any)
	if plain == nil {
		plain = map[string]any{}
	}
	cached := &hub.CachedSubscription{Subscription: plain, CachedAt: c.nowMs()}
	c.cachedSubscription = cached
	if fn := c.onSubscription; fn != nil {
		c.emit(func() { fn(cached) })
	}
}

// rememberServers records the node list the hub just gave us. An empty list
// is ignored — more likely a truncated response or a mid-deploy hub than an
// instruction to forget servers.
func (c *Client) rememberServers(servers any) {
	list, ok := servers.([]any)
	if !ok || len(list) == 0 {
		return
	}
	// Same shape check the disk cache enforces, so a malformed hub entry is
	// dropped here instead of reaching provision() as a bad profile.
	valid := []*clientkit.OrderedJSObject{}
	for _, s := range list {
		if o, isObject := s.(*clientkit.OrderedJSObject); isObject && hub.IsCachedServer(toPlain(o)) {
			valid = append(valid, o)
		}
	}
	if len(valid) == 0 {
		return
	}
	c.cachedServers = valid
	if fn := c.onServers; fn != nil {
		c.emit(func() { fn(append([]*clientkit.OrderedJSObject{}, valid...)) })
	}
}

// rememberFrontedEndpoints reports whether the list changed.
func (c *Client) rememberFrontedEndpoints(advertised any) bool {
	merged, ok := hub.MergeFrontedEndpoints(c.frontedEndpoints, toPlain(advertised))
	if !ok {
		return false
	}
	c.frontedEndpoints = merged
	if fn := c.onFrontedEndpoints; fn != nil {
		list := append([]string{}, merged...)
		c.emit(func() { fn(list) })
	}
	return true
}

// advertisedField is servers.map((s) => s[key]); ok false when servers is no array.
func advertisedField(servers any, key string) ([]any, bool, error) {
	list, ok := servers.([]any)
	if !ok {
		return nil, false, nil
	}
	out := make([]any, len(list))
	for i, s := range list {
		v, err := read(s, key)
		if err != nil {
			return nil, true, err
		}
		out[i] = toPlain(v)
	}
	return out, true, nil
}

func (c *Client) rememberHubReality(servers any) error {
	advertised, ok, err := advertisedField(servers, "controlPlaneReality")
	if !ok || err != nil {
		return err
	}
	merged, ok := hub.MergeAdvertised(hub.RealityCreds, c.hubReality, advertised)
	if !ok {
		return nil
	}
	c.hubReality = merged
	if fn := c.onHubReality; fn != nil {
		c.emit(func() { fn(merged) })
	}
	return nil
}

func (c *Client) rememberHubShadowsocks(servers any) error {
	advertised, ok, err := advertisedField(servers, "controlPlaneShadowsocks")
	if !ok || err != nil {
		return err
	}
	merged, ok := hub.MergeAdvertisedCreds(c.hubShadowsocks, advertised)
	if !ok {
		return nil
	}
	c.hubShadowsocks = merged
	if fn := c.onHubShadowsocks; fn != nil {
		c.emit(func() { fn(merged) })
	}
	return nil
}
