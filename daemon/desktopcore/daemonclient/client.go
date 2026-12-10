// Package daemonclient is a port of apps/desktop/src/main/daemonClient.ts.
// Behaviour — timeouts, token fall-through, error kinds and messages, one
// socket per request — must stay identical: the old daemonClient.test.ts runs
// against this through apps/desktop/conformance. desktopcore re-exports it
// under its old names.
package daemonclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// DefaultDaemonURL is where the privileged daemon serves its local API.
const DefaultDaemonURL = "http://127.0.0.1:8787"

const (
	defaultRequestTimeout = 5 * time.Second
	// Auto mode can spend 10s proving each configured transport end-to-end.
	connectTimeout    = 120 * time.Second
	disconnectTimeout = 45 * time.Second
	pingTimeout       = 1 * time.Second
	// A hub-proxy start dials a node before it can answer: on a filtered
	// network that outlasts the 5 s default, which aborted starts that were
	// still working.
	hubProxyStartTimeout = 15 * time.Second
	// Kill-switch ops hold opMu and touch WFP; allow more than the 5s default
	// so a busy daemon isn't falsely reported unreachable.
	killSwitchTimeout = 15 * time.Second
	uninstallTimeout  = 30 * time.Second
	updateTimeout     = 120 * time.Second
	maxReplyBytes     = 16 << 20
)

// ErrTransportExhausted is TransportExhaustedError: no configured transport
// got traffic through.
var ErrTransportExhausted = errors.New("All configured transports failed")

// ErrHostOffline is HostOfflineError: the daemon found no route out and is
// holding the session until one returns.
var ErrHostOffline = errors.New("No internet connection")

// ErrNoDaemonToken: no token could be read at all.
var ErrNoDaemonToken = errors.New("daemon token not found")

// ErrDaemonUnauthorized: every token was refused.
var ErrDaemonUnauthorized = errors.New("daemon unauthorized (token mismatch)")

// DaemonHTTPError is DaemonHttpError: any non-2xx reply other than 401; the
// status tells an old daemon from a broken one.
type DaemonHTTPError struct {
	Status int
	Body   string
}

func (e *DaemonHTTPError) Error() string {
	return fmt.Sprintf("daemon request failed (%d): %s", e.Status, e.Body)
}

// DaemonRequestError is a request the client's own timer or its caller ended.
type DaemonRequestError struct {
	Cancelled bool // the caller's context ended it, not the timer
	Method    string
	Route     string
}

func (e *DaemonRequestError) Error() string {
	if e.Cancelled {
		return fmt.Sprintf("daemon request cancelled (%s %s)", e.Method, e.Route)
	}
	return fmt.Sprintf("daemon request timeout (%s %s)", e.Method, e.Route)
}

// DaemonClientOptions mirror the TS constructor's options.
type DaemonClientOptions struct {
	DefaultRequestTimeout time.Duration
	// SignRequests nil means "not on Windows": any interactive Windows user
	// can already read the token, so a bearer header leaks nothing there and
	// keeps working against an older daemon.
	SignRequests *bool
	// UserRoots returns the user's trusted roots as PEM, shared with the
	// daemon before each connect and switch.
	UserRoots func() string
}

// DaemonClient calls the daemon's local API.
type DaemonClient struct {
	baseURL        string
	tokens         func(context.Context) ([]string, error)
	defaultTimeout time.Duration
	sign           bool
	userRoots      func() string
	http           *http.Client
}

// NewDaemonClient builds a client. tokens returns the candidate tokens, most
// authoritative first.
func NewDaemonClient(baseURL string, tokens func(context.Context) ([]string, error), opts DaemonClientOptions) *DaemonClient {
	c := &DaemonClient{
		baseURL:        baseURL,
		tokens:         tokens,
		defaultTimeout: opts.DefaultRequestTimeout,
		sign:           runtime.GOOS != "windows",
		userRoots:      opts.UserRoots,
		// One fresh socket per request (agent: false in the TS client): a
		// pooled keep-alive socket that dies quietly turns every later poll
		// into a timeout on a live daemon.
		http: &http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil}},
	}
	if c.defaultTimeout <= 0 {
		c.defaultTimeout = defaultRequestTimeout
	}
	if opts.SignRequests != nil {
		c.sign = *opts.SignRequests
	}
	if c.userRoots == nil {
		c.userRoots = userTrustedRootsPEM
	}
	return c
}

// OkResponse is the daemon's {"ok":true}.
type OkResponse struct {
	OK bool `json:"ok"`
}

// ConnectOptions are connect's and switch's optional fields. Each is sent
// only when set, so an older daemon never sees a field it does not know.
type ConnectOptions struct {
	AllowLAN             bool   `json:"allowLAN,omitempty"`
	Lockdown             bool   `json:"lockdown,omitempty"`
	PreferredTransport   string `json:"preferredTransport,omitempty"`
	DisableTransportRace bool   `json:"disableTransportRace,omitempty"`
	GamingMode           bool   `json:"gamingMode,omitempty"`
}

type ConnectBody struct {
	ProfileID string `json:"profileId"`
	ConnectOptions
}

// DisconnectOptions: reason names the teardown path for the daemon log, so a
// diagnostics report can attribute a disconnect after the app log has rolled.
type DisconnectOptions struct {
	KeepKillSwitch bool   `json:"keepKillSwitch,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// GetStatus returns the daemon's session state.
func (c *DaemonClient) GetStatus(ctx context.Context) (state.StatusResponse, error) {
	var out state.StatusResponse
	err := c.request(ctx, http.MethodGet, "/status", nil, 0, &out)
	return out, err
}

// GetStatusJSON is GetStatus with the reply as the daemon wrote it, for a
// caller that hands it on whole (the renderer's getStatus).
func (c *DaemonClient) GetStatusJSON(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.request(ctx, http.MethodGet, "/status", nil, 0, &out)
	return out, err
}

// Connect starts a session on a profile already stored with the daemon.
func (c *DaemonClient) Connect(ctx context.Context, profileID string, opts ConnectOptions) (OkResponse, error) {
	return c.connectLike(ctx, "/connect", profileID, opts)
}

// Switch moves a running session onto another profile.
func (c *DaemonClient) Switch(ctx context.Context, profileID string, opts ConnectOptions) (OkResponse, error) {
	return c.connectLike(ctx, "/switch", profileID, opts)
}

func (c *DaemonClient) connectLike(ctx context.Context, route, profileID string, opts ConnectOptions) (OkResponse, error) {
	c.shareUserRoots(ctx)
	var out OkResponse
	err := c.request(ctx, http.MethodPost, route, ConnectBody{ProfileID: profileID, ConnectOptions: opts}, connectTimeout, &out)
	return out, err
}

// Best effort: an older daemon answers 404, and its CDN dial keeps the system store alone.
func (c *DaemonClient) shareUserRoots(ctx context.Context) {
	err := c.request(ctx, http.MethodPost, "/user-roots", map[string]string{"pem": c.userRoots()}, 0, nil)
	var he *DaemonHTTPError
	if err != nil && !(errors.As(err, &he) && he.Status == http.StatusNotFound) {
		log.Printf("could not share the user's trusted roots with the daemon: %v", err)
	}
}

// surveyTimeout: the daemon bounds a survey at 40s; up to three handshakes a
// name, four names at a time.
const surveyTimeout = 50 * time.Second

// Survey asks, from outside any tunnel, how the network treats each name
// (POST /diagnostics/survey).
func (c *DaemonClient) Survey(ctx context.Context, targets []profile.SurveyTarget) ([]string, error) {
	// Without the user's roots the daemon can't tell a filter's trusted root
	// from no trust at all.
	c.shareUserRoots(ctx)
	var reply struct {
		Lines json.RawMessage `json:"lines"`
	}
	if targets == nil {
		targets = []profile.SurveyTarget{}
	}
	body := struct {
		Targets []profile.SurveyTarget `json:"targets"`
	}{targets}
	if err := c.request(ctx, http.MethodPost, "/diagnostics/survey", body, surveyTimeout, &reply); err != nil {
		return nil, err
	}
	// Array.isArray(reply.lines) ? reply.lines.map(String) : []
	out := []string{}
	if len(reply.Lines) == 0 {
		return out, nil
	}
	parsed, err := clientkit.JSONParse(reply.Lines)
	if err != nil {
		return out, nil
	}
	if list, ok := parsed.([]any); ok {
		for _, line := range list {
			out = append(out, clientkit.JSString(line))
		}
	}
	return out, nil
}

// Disconnect ends the session. With no options it sends no body at all.
func (c *DaemonClient) Disconnect(ctx context.Context, opts DisconnectOptions) (OkResponse, error) {
	var body any
	if opts.KeepKillSwitch || opts.Reason != "" {
		body = opts
	}
	var out OkResponse
	err := c.request(ctx, http.MethodPost, "/disconnect", body, disconnectTimeout, &out)
	return out, err
}

// Ping reports whether a daemon answers /ping (which needs no token) within 1s.
func (c *DaemonClient) Ping(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	status, _, err := c.httpRequest(ctx, http.MethodGet, "/ping", nil, nil)
	return err == nil && status == http.StatusOK
}

// Do sends one authenticated request, as daemonClient.ts request() does for
// every route. A zero timeout uses the client's default; out may be nil.
func (c *DaemonClient) Do(ctx context.Context, method, route string, body any, timeout time.Duration, out any) error {
	return c.request(ctx, method, route, body, timeout, out)
}

// request is daemonClient.ts request(): each token gets its own timer, which
// stays armed through the whole body read; 401 moves on to the next token.
func (c *DaemonClient) request(ctx context.Context, method, route string, body any, timeout time.Duration, out any) error {
	raw, err := c.tokens(ctx)
	if err != nil {
		return err
	}
	var tokens []string
	seen := map[string]bool{}
	for _, t := range raw {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		tokens = append(tokens, t)
	}
	if len(tokens) == 0 {
		return ErrNoDaemonToken
	}

	// JSON.stringify's bytes (key order kept, no HTML escaping): they are
	// what the request signature covers.
	var payload []byte
	if body != nil {
		text, ok := clientkit.StringifyJSON(body)
		if !ok {
			return fmt.Errorf("daemon request body for %s %s is not JSON", method, route)
		}
		payload = []byte(text)
	}
	if timeout <= 0 {
		timeout = c.defaultTimeout
	}

	for _, token := range tokens {
		auth := "Bearer " + token
		if c.sign {
			if auth, err = SignedAuthorization(token, method, route, payload, time.Now()); err != nil {
				return err
			}
		}
		headers := map[string]string{"Content-Type": "application/json", "Authorization": auth}

		attempt, cancel := context.WithTimeout(ctx, timeout)
		status, text, err := c.httpRequest(attempt, method, route, headers, payload)
		timedOut := errors.Is(attempt.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return &DaemonRequestError{Cancelled: true, Method: method, Route: route}
			}
			if timedOut {
				return &DaemonRequestError{Method: method, Route: route}
			}
			return err
		}

		if status == http.StatusUnauthorized {
			continue
		}
		if status < 200 || status >= 300 {
			var reply struct {
				Error any `json:"error"`
			}
			if json.Unmarshal(text, &reply) == nil {
				switch reply.Error {
				case "transport_exhausted":
					return ErrTransportExhausted
				case "host_offline":
					return ErrHostOffline
				}
			}
			return &DaemonHTTPError{Status: status, Body: string(text)}
		}
		// The TS parses every 2xx reply, so a body that is not JSON fails the
		// call even when the caller ignores the value.
		if out == nil {
			var discard json.RawMessage
			return json.Unmarshal(text, &discard)
		}
		return json.Unmarshal(text, out)
	}
	return ErrDaemonUnauthorized
}

func (c *DaemonClient) httpRequest(ctx context.Context, method, route string, headers map[string]string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+route, reader)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, text, nil
}

// SignedAuthorization is signedAuthorization: the Pangea-HMAC header for one
// request at now. It must match requestSignature in
// daemon/internal/auth/middleware.go.
func SignedAuthorization(token, method, route string, body []byte, now time.Time) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	nonce := hex.EncodeToString(raw[:])
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	bodyHash := sha256.Sum256(body)
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(method + "\n" + route + "\n" + ts + "\n" + nonce + "\n" + hex.EncodeToString(bodyHash[:])))
	return "Pangea-HMAC ts=" + ts + ",nonce=" + nonce + ",sig=" + hex.EncodeToString(mac.Sum(nil)), nil
}

// userTrustedRootsPEM is the default userRoots option, as userTrustedRootsPem
// is in the TS client: the roots this user's OS trusts that the daemon
// cannot see from its own account.
func userTrustedRootsPEM() string { return store.UserTrustedRootsPEM(nil) }

var _ hub.PostQuantumProvider = (*DaemonClient)(nil)

// orNullOnMissingRoute: a daemon from before a route answers 404; callers
// treat that as "not offered". It reports missing=true then.
func orNullOnMissingRoute(err error) (missing bool, _ error) {
	var he *DaemonHTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return true, nil
	}
	return false, err
}

// PQOffer is the daemon's half of a WireGuard pre-shared key exchange; nil
// when the daemon predates it.
func (c *DaemonClient) PQOffer(ctx context.Context) (*hub.PostQuantumOffer, error) {
	var out *hub.PostQuantumOffer
	err := c.request(ctx, http.MethodPost, "/pq/offer", nil, 0, &out)
	if missing, err := orNullOnMissingRoute(err); missing || err != nil {
		return nil, err
	}
	return out, nil
}

// PQFinish hands the node's answer to the daemon and returns the base64
// pre-shared key.
func (c *DaemonClient) PQFinish(ctx context.Context, id string, answer hub.PostQuantumAnswer) (string, error) {
	body := struct {
		ID string `json:"id"`
		hub.PostQuantumAnswer
	}{id, answer}
	var reply any
	if err := c.request(ctx, http.MethodPost, "/pq/finish", body, 0, &reply); err != nil {
		return "", err
	}
	m, _ := reply.(map[string]any)
	psk, ok := m["presharedKey"].(string)
	if !ok || psk == "" {
		return "", errors.New("daemon returned no pre-shared key")
	}
	return psk, nil
}

// PQEncapsulate encapsulates against someone else's key; nil when the daemon
// predates the route.
func (c *DaemonClient) PQEncapsulate(ctx context.Context, algorithm, kemPublicKey string) (*hub.Encapsulation, error) {
	body := struct {
		Algorithm    string `json:"algorithm"`
		KEMPublicKey string `json:"kemPublicKey"`
	}{algorithm, kemPublicKey}
	var out *hub.Encapsulation
	err := c.request(ctx, http.MethodPost, "/pq/encapsulate", body, 0, &out)
	if missing, err := orNullOnMissingRoute(err); missing || err != nil {
		return nil, err
	}
	return out, nil
}

// SplitTunnelConfig is GET /split-tunnel. Apps keep the case they were picked in.
type SplitTunnelConfig struct {
	Enabled       bool     `json:"enabled"`
	Apps          []string `json:"apps"`
	Cidrs         []string `json:"cidrs"`
	AppsSupported bool     `json:"appsSupported"`
	// UnavailableReason is "" or a daemon code: classifierFailed,
	// egressFailed, permitFailed, stackFailed, strictReversePath.
	UnavailableReason string `json:"unavailableReason"`
	Active            bool   `json:"active"`
	// Pending: saved, but not yet applied to the live tunnel.
	Pending bool `json:"pending"`
	// CidrsDropped: the ranges stay in the tunnel on this connection, the
	// server's routes can't fit them.
	CidrsDropped bool `json:"cidrsDropped"`
}

// DefaultSplitTunnelConfig is DEFAULT_SPLIT_TUNNEL_CONFIG.
var DefaultSplitTunnelConfig = SplitTunnelConfig{Apps: []string{}, Cidrs: []string{}}

// SplitTunnelWriteBody is POST /split-tunnel's body; the daemon rejects any
// other field. Protect nil leaves the field out.
type SplitTunnelWriteBody struct {
	Enabled bool      `json:"enabled"`
	Apps    []string  `json:"apps"`
	Cidrs   []string  `json:"cidrs"`
	Protect *[]string `json:"protect,omitempty"`
}

// SplitTunnelInvalid points into the list that was sent.
type SplitTunnelInvalid struct {
	Field string  `json:"field"`
	Index float64 `json:"index"`
	// Code is a daemon error code; "invalid" stands in for one this build
	// doesn't know (a newer daemon).
	Code string `json:"code"`
}

// SplitTunnelResult is {ok: true, config} or {ok: false, invalid}.
type SplitTunnelResult struct {
	OK      bool
	Config  SplitTunnelConfig
	Invalid []SplitTunnelInvalid
}

// MarshalJSON writes the TS union's shape.
func (r SplitTunnelResult) MarshalJSON() ([]byte, error) {
	if r.OK {
		return json.Marshal(struct {
			OK     bool              `json:"ok"`
			Config SplitTunnelConfig `json:"config"`
		}{true, r.Config})
	}
	invalid := r.Invalid
	if invalid == nil {
		invalid = []SplitTunnelInvalid{}
	}
	return json.Marshal(struct {
		OK      bool                 `json:"ok"`
		Invalid []SplitTunnelInvalid `json:"invalid"`
	}{false, invalid})
}

var splitTunnelKnownCodes = map[string]bool{
	"notAbsolute": true, "tooLong": true, "nul": true, "unsupportedForm": true, "systemProcess": true,
	"tooBroad": true, "ownImage": true, "tooMany": true, "duplicate": true,
	"notIPv4": true, "prefixTooShort": true, "tooManyRoutes": true, "invalid": true,
}

// normalizeSplitTunnelConfig is shared/splitTunnel.ts normalizeSplitTunnelConfig:
// it reads a daemon reply defensively; fields it lacks come from fallback.
// TODO(port): use clientkit's port of shared/splitTunnel.ts once it lands.
func normalizeSplitTunnelConfig(raw any, fallback SplitTunnelConfig) SplitTunnelConfig {
	value, _ := raw.(map[string]any) // an array or a primitive has none of these fields
	boolOr := func(key string, fb bool) bool {
		if b, ok := value[key].(bool); ok {
			return b
		}
		return fb
	}
	stringList := func(key string, fb []string) []string {
		list, ok := value[key].([]any)
		if !ok {
			return append([]string{}, fb...)
		}
		out := []string{}
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	reason := fallback.UnavailableReason
	if s, ok := value["unavailableReason"].(string); ok {
		reason = s
	}
	return SplitTunnelConfig{
		Enabled:           boolOr("enabled", fallback.Enabled),
		Apps:              stringList("apps", fallback.Apps),
		Cidrs:             stringList("cidrs", fallback.Cidrs),
		AppsSupported:     boolOr("appsSupported", fallback.AppsSupported),
		UnavailableReason: reason,
		Active:            boolOr("active", fallback.Active),
		Pending:           boolOr("pending", fallback.Pending),
		// The daemon omits it when false, so a reply without it must not inherit a stale true.
		CidrsDropped: value["cidrsDropped"] == true,
	}
}

// parseSplitTunnelInvalid is shared/splitTunnel.ts parseSplitTunnelInvalid:
// the invalid list of a 400 invalid_split_tunnel body, or nil for any other body.
func parseSplitTunnelInvalid(body string) []SplitTunnelInvalid {
	var payload any
	if json.Unmarshal([]byte(body), &payload) != nil {
		return nil
	}
	m, _ := payload.(map[string]any)
	invalid, ok := m["invalid"].([]any)
	if m["error"] != "invalid_split_tunnel" || !ok {
		return nil
	}
	out := []SplitTunnelInvalid{}
	for _, item := range invalid {
		entry, _ := item.(map[string]any)
		field, _ := entry["field"].(string)
		if field != "apps" && field != "cidrs" {
			continue
		}
		index, ok := entry["index"].(float64)
		if !ok || !clientkit.IsJSInteger(index) || index < 0 {
			continue
		}
		code, _ := entry["code"].(string)
		if !splitTunnelKnownCodes[code] {
			code = "invalid"
		}
		out = append(out, SplitTunnelInvalid{Field: field, Index: index, Code: code})
	}
	return out
}

// GetSplitTunnel is nil on a daemon from before split tunnelling.
func (c *DaemonClient) GetSplitTunnel(ctx context.Context) (*SplitTunnelConfig, error) {
	var raw any
	err := c.request(ctx, http.MethodGet, "/split-tunnel", nil, 0, &raw)
	if missing, err := orNullOnMissingRoute(err); missing || err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	config := normalizeSplitTunnelConfig(raw, DefaultSplitTunnelConfig)
	return &config, nil
}

// SetSplitTunnel saves the rules. Rejected entries come back as OK false;
// any other failure is an error; nil on a daemon from before split
// tunnelling. current fills the fields the reply lacks (nil: the defaults).
func (c *DaemonClient) SetSplitTunnel(ctx context.Context, body SplitTunnelWriteBody, current *SplitTunnelConfig) (*SplitTunnelResult, error) {
	var raw any
	err := c.request(ctx, http.MethodPost, "/split-tunnel", body, 0, &raw)
	missing, err := orNullOnMissingRoute(err)
	if err != nil {
		var he *DaemonHTTPError
		if errors.As(err, &he) && he.Status == http.StatusBadRequest {
			if invalid := parseSplitTunnelInvalid(he.Body); invalid != nil {
				return &SplitTunnelResult{OK: false, Invalid: invalid}, nil
			}
		}
		return nil, err
	}
	if missing || raw == nil {
		return nil, nil
	}
	fallback := DefaultSplitTunnelConfig
	if current != nil {
		fallback = *current
	}
	return &SplitTunnelResult{OK: true, Config: normalizeSplitTunnelConfig(raw, fallback)}, nil
}

// HubProxy is a started hub proxy: its loopback port and CONNECT auth.
type HubProxy struct {
	Port          int    `json:"port"`
	ProxyUsername string `json:"proxyUsername"`
	ProxyPassword string `json:"proxyPassword"`
}

// SsProxyProfile is the hub Shadowsocks endpoint.
type SsProxyProfile struct {
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Method     string `json:"method"`
	Password   string `json:"password"`
}

// RealityProxyProfile is the hub REALITY endpoint.
type RealityProxyProfile struct {
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	PublicKey  string `json:"publicKey"`
	ShortID    string `json:"shortId"`
	ServerName string `json:"serverName"`
}

type hubProxyReply struct {
	OK            any `json:"ok"`
	Port          any `json:"port"`
	ProxyUsername any `json:"proxyUsername"`
	ProxyPassword any `json:"proxyPassword"`
	Error         any `json:"error"`
}

// jsTruthy is JavaScript's ToBoolean over a decoded JSON value.
func jsTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	}
	return true
}

// failure is new Error(res.error || fallback).
func (r hubProxyReply) failure(fallback string) error {
	if !jsTruthy(r.Error) {
		return errors.New(fallback)
	}
	switch t := r.Error.(type) {
	case string:
		return errors.New(t)
	case float64:
		return errors.New(clientkit.JSNumberToString(t))
	case bool:
		return errors.New("true")
	}
	return errors.New("[object Object]") // only a malformed daemon reply gets here
}

// proxyPort reads a truthy numeric port. A daemon only ever sends a number;
// anything else is treated as no port.
func proxyPort(v any) (int, bool) {
	f, ok := v.(float64)
	return int(f), ok && jsTruthy(f)
}

func stringOrEmpty(v any) string {
	s, _ := v.(string)
	return s
}

// StartSsProxy starts the hub Shadowsocks proxy.
func (c *DaemonClient) StartSsProxy(ctx context.Context, profile SsProxyProfile) (HubProxy, error) {
	var res hubProxyReply
	if err := c.request(ctx, http.MethodPost, "/ssproxy/start", profile, hubProxyStartTimeout, &res); err != nil {
		return HubProxy{}, err
	}
	port, ok := proxyPort(res.Port)
	if !jsTruthy(res.OK) || !ok {
		return HubProxy{}, res.failure("shadowsocks proxy failed to start")
	}
	// A daemon older than the proxy credentials answers with the port alone,
	// and its inbound wants no Proxy-Authorization.
	return HubProxy{Port: port, ProxyUsername: stringOrEmpty(res.ProxyUsername), ProxyPassword: stringOrEmpty(res.ProxyPassword)}, nil
}

// StopSsProxy stops the hub Shadowsocks proxy.
func (c *DaemonClient) StopSsProxy(ctx context.Context) (OkResponse, error) {
	return c.post(ctx, "/ssproxy/stop", nil, 0)
}

// StartRealityProxy starts the hub REALITY proxy; it needs credentials.
func (c *DaemonClient) StartRealityProxy(ctx context.Context, profile RealityProxyProfile) (HubProxy, error) {
	var res hubProxyReply
	if err := c.request(ctx, http.MethodPost, "/realityproxy/start", profile, hubProxyStartTimeout, &res); err != nil {
		return HubProxy{}, err
	}
	port, ok := proxyPort(res.Port)
	if !jsTruthy(res.OK) || !ok || !jsTruthy(res.ProxyUsername) || !jsTruthy(res.ProxyPassword) {
		return HubProxy{}, res.failure("reality proxy failed to start")
	}
	return HubProxy{Port: port, ProxyUsername: stringOrEmpty(res.ProxyUsername), ProxyPassword: stringOrEmpty(res.ProxyPassword)}, nil
}

// StopRealityProxy stops the hub REALITY proxy.
func (c *DaemonClient) StopRealityProxy(ctx context.Context) (OkResponse, error) {
	return c.post(ctx, "/realityproxy/stop", nil, 0)
}

func (c *DaemonClient) post(ctx context.Context, route string, body any, timeout time.Duration) (OkResponse, error) {
	var out OkResponse
	err := c.request(ctx, http.MethodPost, route, body, timeout, &out)
	return out, err
}

// ClearTransportMemory forgets the daemon's per-network last-good-transport
// cache. Called at startup so a new app session never inherits the last
// one's cascade order.
func (c *DaemonClient) ClearTransportMemory(ctx context.Context) (OkResponse, error) {
	return c.post(ctx, "/transport-memory/clear", nil, 0)
}

// ClearKillSwitch lowers the kill switch.
func (c *DaemonClient) ClearKillSwitch(ctx context.Context) (OkResponse, error) {
	return c.post(ctx, "/killswitch/clear", nil, killSwitchTimeout)
}

// SelfUninstall is the privileged self-removal: the daemon tears down
// tunnel/lock, then spawns the detached uninstall under its own token (no
// OS elevation prompt).
func (c *DaemonClient) SelfUninstall(ctx context.Context, appPID float64) (OkResponse, error) {
	return c.post(ctx, "/uninstall", map[string]any{"appPid": appPID}, uninstallTimeout)
}

// InstallUpdate (macOS): the root daemon verifies a downloaded release pkg
// and installs it. A refusal fails with the daemon's reason.
func (c *DaemonClient) InstallUpdate(ctx context.Context, pkgPath, sha256 string) error {
	body := struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	}{pkgPath, sha256}
	_, err := c.post(ctx, "/update/install", body, updateTimeout)
	var he *DaemonHTTPError
	if err == nil || !errors.As(err, &he) {
		return err
	}
	detail := ""
	var payload any
	if json.Unmarshal([]byte(he.Body), &payload) == nil {
		// Not a JSON refusal: the status line says enough.
		if m, ok := payload.(map[string]any); ok {
			detail, _ = m["detail"].(string)
		}
	}
	if detail != "" {
		return errors.New("the daemon refused the update: " + detail)
	}
	return errors.New(he.Error())
}

// PermitHosts takes IP literals only: a Lockdown kill switch blocks DNS
// too, so a hostname could never resolve. An empty list falls back to the
// last profile's hub IP.
func (c *DaemonClient) PermitHosts(ctx context.Context, hosts []string) (OkResponse, error) {
	if hosts == nil {
		hosts = []string{}
	}
	return c.post(ctx, "/killswitch/permit", map[string]any{"hosts": hosts}, killSwitchTimeout)
}

// EngageKillSwitchOptions are engageKillSwitch's optional fields; each is
// sent only when set.
type EngageKillSwitchOptions struct {
	ProfileID string `json:"profileId,omitempty"`
	AllowLAN  bool   `json:"allowLAN,omitempty"`
}

// EngageKillSwitch raises the kill switch; with no options it sends no body.
func (c *DaemonClient) EngageKillSwitch(ctx context.Context, opts EngageKillSwitchOptions) (OkResponse, error) {
	var body any
	if opts.ProfileID != "" || opts.AllowLAN {
		body = opts
	}
	return c.post(ctx, "/killswitch/engage", body, killSwitchTimeout)
}

// numberQuery is `?<key>=${n}` when n is set.
func numberQuery(key string, n *float64) string {
	if n == nil {
		return ""
	}
	return "?" + key + "=" + clientkit.JSNumberToString(*n)
}

// GetLogs returns the daemon's in-memory log since a sequence number, as
// the daemon sent it (LogEntry[]).
func (c *DaemonClient) GetLogs(ctx context.Context, since *float64) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.request(ctx, http.MethodGet, "/logs"+numberQuery("since", since), nil, 0, &out)
	return out, err
}

// GetFileLogs: the daemon reads its own file log. The service's copy is
// admin-only here, and only the file remembers the sessions before this boot.
func (c *DaemonClient) GetFileLogs(ctx context.Context, maxBytes *float64) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.request(ctx, http.MethodGet, "/logs/file"+numberQuery("max", maxBytes), nil, 0, &out)
	return out, err
}

// GetCrashLog returns the daemon's last crash text ("" when the reply has none).
func (c *DaemonClient) GetCrashLog(ctx context.Context, maxBytes *float64) (string, error) {
	var reply struct {
		Text string `json:"text"`
	}
	err := c.request(ctx, http.MethodGet, "/logs/crash"+numberQuery("max", maxBytes), nil, 0, &reply)
	return reply.Text, err
}

// GetConfig returns the daemon's stored profiles as it sent them.
func (c *DaemonClient) GetConfig(ctx context.Context) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.request(ctx, http.MethodGet, "/config", nil, 0, &out)
	return out, err
}

// SetConfig replaces the daemon's profiles. profiles is the JSON array to
// store, passed through as given.
func (c *DaemonClient) SetConfig(ctx context.Context, profiles json.RawMessage) (OkResponse, error) {
	return c.post(ctx, "/config", map[string]any{"profiles": profiles}, 0)
}
