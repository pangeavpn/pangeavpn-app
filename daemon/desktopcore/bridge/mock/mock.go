// Package mock is the Go port of the renderer's preview bridge,
// apps/desktop/scripts/preview/mock-bridge.js. It answers every channel the
// renderer invokes with canned data, so the UI can run without a daemon or
// a hub. The query string picks the scenario, exactly as the browser
// preview's location.search did.
package mock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

// Preview is one preview scenario, parsed from the query string the
// renderer's preview server takes.
type Preview struct {
	Query url.Values
	// Platform is window.appPlatform: q.get("platform") || "darwin".
	Platform string
	// Storage holds the localStorage writes the mock makes before the app
	// runs: theme=… sets "pangea-vpn-theme", region=… the region list's
	// layout ("pangea-vpn-region-style").
	Storage map[string]string
	// LoadClicks are the elements the mock clicks after load: login=browser
	// clicks browserSignInBtn 300 ms after load.
	LoadClicks []LoadClick
	// Pushes are what the mock's on* subscriptions deliver after load:
	// update=available announces 0.12.0 at 400 ms, update=progress also
	// reports a download under way at 900 ms.
	Pushes []LoadPush
	// Now is the clock for wireguard.lastHandshakeUnix; nil means time.Now.
	Now func() time.Time

	mu            sync.Mutex
	sub           string
	authenticated bool
	calls         []Call
	split         *splitConfig // ?split='s stored config (split.go)
}

// LoadClick is a click on the element with ID, DelayMs after the page loads.
type LoadClick struct {
	ID      string
	DelayMs int
}

// LoadPush is a push on Channel with Payload, DelayMs after the page loads.
type LoadPush struct {
	Channel string
	Payload json.RawMessage
	DelayMs int
}

// Call is one logged bridge call, as an entry of window.__calls.
type Call struct {
	API, Method string
	Args        []json.RawMessage
}

// Parse reads a scenario from query, with or without a leading "?". Like
// URLSearchParams it accepts any input, so the error is always nil today.
func Parse(query string) (*Preview, error) {
	q := parseQuery(query)
	p := &Preview{
		Query:         q,
		Platform:      or(q.Get("platform"), "darwin"),
		Storage:       map[string]string{},
		sub:           or(q.Get("sub"), "active"),
		authenticated: q.Get("auth") != "0",
	}
	if theme := q.Get("theme"); theme != "" {
		p.Storage["pangea-vpn-theme"] = theme
	}
	if region := q.Get("region"); region != "" {
		p.Storage["pangea-vpn-region-style"] = region
	}
	if q.Get("login") == "browser" {
		p.LoadClicks = append(p.LoadClicks, LoadClick{ID: "browserSignInBtn", DelayMs: 300})
	}
	// The JS subscriptions fire their timers when the renderer subscribes,
	// which it does while loading.
	if update := q.Get("update"); update != "" {
		p.Pushes = append(p.Pushes, LoadPush{Channel: bridge.ChUpdateAvailable, Payload: json.RawMessage(`{"version":"0.12.0"}`), DelayMs: 400})
		if update == "progress" {
			p.Pushes = append(p.Pushes, LoadPush{Channel: bridge.ChUpdateProgress, Payload: json.RawMessage(`{"percent":42,"phase":"downloading"}`), DelayMs: 900})
		}
	}
	return p, nil
}

// Calls returns a copy of every call logged so far, like window.__calls.
func (p *Preview) Calls() []Call {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Call, len(p.calls))
	for i, c := range p.calls {
		out[i] = Call{API: c.API, Method: c.Method, Args: cloneArgs(c.Args)}
	}
	return out
}

// SetSub switches the plan getSubscription answers with, like window.__setSub.
func (p *Preview) SetSub(next string) {
	p.mu.Lock()
	p.sub = next
	p.mu.Unlock()
}

// Register installs a handler on bus for every channel preload.ts invokes.
// Push-only channels get none: what the mock pushes is in Pushes.
func (p *Preview) Register(bus *bridge.Bus) error {
	for _, m := range methods {
		if err := bus.Handle(m.Channel, p.handler(m)); err != nil {
			return err
		}
	}
	return nil
}

func (p *Preview) handler(m method) bridge.Handler {
	return func(ctx context.Context, args []json.RawMessage) (any, error) {
		if m.API == apiWindow {
			return p.window(m.Method, args), nil
		}
		p.log(m.API, m.Method, args)
		return p.answer(ctx, m.Method, args)
	}
}

func (p *Preview) log(api, method string, args []json.RawMessage) {
	p.mu.Lock()
	p.calls = append(p.calls, Call{API: api, Method: method, Args: cloneArgs(args)})
	p.mu.Unlock()
}

// window answers the bare window.* helpers, which the JS defines outside the
// Proxy: only openExternal logs its call.
func (p *Preview) window(method string, args []json.RawMessage) any {
	switch method {
	case "openExternal":
		p.log(apiWindow, method, args)
		return nil
	case "openLogsFolder":
		return true
	case "sendDiagnostics":
		return json.RawMessage(`{"ok":true,"reportCode":"PREV-IEW0"}`)
	}
	return nil
}

var errDaemonUnavailable = errors.New("daemon unavailable")

// answer is the JS answers table, keyed by method name; anything unlisted
// answers like an idle install: getters false, actions {ok:true}.
func (p *Preview) answer(ctx context.Context, method string, args []json.RawMessage) (any, error) {
	q := p.Query
	if v, ok := p.splitAnswer(method, args); ok {
		return v, nil
	}
	switch method {
	case "getStatus":
		// ?daemon=down fails every status poll.
		if q.Get("daemon") != "" {
			return nil, errDaemonUnavailable
		}
		return p.status(), nil
	case "needsAccountSetup":
		// ?daemon=setup also reports a Mac account outside the group.
		return q.Get("daemon") == "setup", nil
	case "login":
		if q.Get("login") == "fail" {
			return json.RawMessage(`{"authenticated":false,"user":null,"error":"INVALID_ACCOUNT_NUMBER"}`), nil
		}
		// ?login=limit: the account already has its maximum number of devices.
		if q.Get("login") == "limit" {
			return json.RawMessage(`{"authenticated":false,"user":null,"error":"DEVICE_LIMIT_REACHED"}`), nil
		}
		p.setAuthenticated(true)
		return json.RawMessage(`{"authenticated":true,"user":{"email":"","name":""}}`), nil
	case "logout":
		p.setAuthenticated(false)
		return nil, nil
	case "getAuthState":
		// ?signin=browser previews a computer signed in through the browser
		// (no account number on it).
		p.mu.Lock()
		authed := p.authenticated
		p.mu.Unlock()
		if !authed {
			return json.RawMessage(`{"authenticated":false,"user":null}`), nil
		}
		return authState{Authenticated: true, User: user{}, SignInMethod: p.signInMethod()}, nil
	case "submitBrowserSignInCode":
		p.setAuthenticated(true)
		return json.RawMessage(`{"authenticated":true,"user":{"email":"","name":""},"signInMethod":"browser"}`), nil
	case "getServers", "getCachedServers":
		return p.servers(), nil
	case "getSubscription":
		if d := latency(q.Get("latency")); d > 0 {
			t := time.NewTimer(d)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return nil, ctx.Err()
			}
		}
		// The JS reads sub when the timer fires, so a __setSub during the
		// delay wins.
		p.mu.Lock()
		sub := p.sub
		p.mu.Unlock()
		if plan, ok := plans[sub]; ok {
			return plan, nil
		}
		return json.RawMessage("null"), nil
	case "getLocale":
		return or(q.Get("lang"), "en"), nil
	case "getPreferredTransport":
		return or(q.Get("transport"), "auto"), nil
	case "listDevices":
		return p.devices(), nil
	case "getLogs":
		return p.logs(args), nil
	case "getAccountNumber":
		if q.Get("signin") == "browser" {
			return json.RawMessage(`{"kind":"browser"}`), nil
		}
		return json.RawMessage(`{"kind":"number","value":"ABCD-EFGH-JKMN-PQRS"}`), nil
	}
	if raw, ok := staticAnswers[method]; ok {
		return json.RawMessage(raw), nil
	}
	if strings.HasPrefix(method, "get") {
		return false, nil
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (p *Preview) setAuthenticated(v bool) {
	p.mu.Lock()
	p.authenticated = v
	p.mu.Unlock()
}

func (p *Preview) signInMethod() string {
	if p.Query.Get("signin") == "browser" {
		return "browser"
	}
	return "accountNumber"
}

const hubMethodsJSON = `{"directIp":true,"reality":true,"shadowsocks":true,"fronted":true,"normal":true}`

// staticAnswers are the JS answers that are plain values, as JSON.
var staticAnswers = map[string]string{
	"getAppVersion":              `"0.0.0-preview"`,
	"getConfig":                  `{"profiles":[]}`,
	"startBrowserSignIn":         `{"ok":true,"pairingCode":"297 264"}`,
	"getHubMethods":              hubMethodsJSON,
	"getHubStatus":               `{"methods":` + hubMethodsJSON + `,"active":"directIp","detail":null}`,
	"getMultihop":                `{"enabled":false,"entryServerId":null}`,
	"getLastServer":              `{"lastServerId":"us-east-1","lastProfileId":null,"lastEntryServerId":null}`,
	"getSplitTunnel":             `null`,
	"getWireguardMtu":            `1280`,
	"getCustomDns":               `[]`,
	"getTransportRace":           `true`,
	"getGamingMode":              `false`,
	"getRememberedAccountNumber": `null`,
	"getIsPackaged":              `false`,
	"getDoh":                     `true`,
}

// deviceNames are ?devices=<n>'s devices, this one first.
var deviceNames = []string{"Swift Fox", "Calm Owl", "Iron Stag", "Pale Wren", "Bold Hawk"}

type device struct {
	ID              string `json:"id"`
	FriendlyName    string `json:"friendlyName"`
	CreatedAt       string `json:"createdAt"`
	Status          string `json:"status"`
	IsCurrentDevice bool   `json:"isCurrentDevice"`
}

// devices lists ?devices=<n> devices, added a month apart (Number(n) || 0,
// sliced like the JS: a negative count drops that many from the end).
func (p *Preview) devices() []device {
	n := jsCount(p.Query.Get("devices"))
	names := deviceNames
	switch {
	case n < 0:
		names = names[:max(0, len(names)+n)]
	case n < len(names):
		names = names[:n]
	}
	out := []device{}
	for i, name := range names {
		out = append(out, device{
			ID:              "dev-" + strconv.Itoa(i+1),
			FriendlyName:    name,
			CreatedAt:       "2026-0" + strconv.Itoa(9-i) + "-1" + strconv.Itoa(i) + "T12:00:00Z",
			Status:          "active",
			IsCurrentDevice: i == 0,
		})
	}
	return out
}

// jsCount is Number(s || 0) truncated as slice() truncates it; NaN is 0.
func jsCount(s string) int {
	if s == "" {
		return 0
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) {
		return 0
	}
	return int(math.Max(-1e6, math.Min(1e6, math.Trunc(f))))
}

type logEntry struct {
	TS     int64  `json:"ts"`
	Level  string `json:"level"`
	Source string `json:"source"`
	Msg    string `json:"msg"`
}

// previewLogs are ?logs=1's lines, seven seconds apart from 2026-11-06 09:41 UTC.
var previewLogs = [][3]string{
	{"info", "daemon", "service started (pid 4120)"},
	{"info", "hub", "provisioned via directIp in 182ms"},
	{"warn", "transport", "reality handshake slow (1.9s), keeping it"},
	{"info", "wireguard", "tunnel up on utun4, mtu 1280"},
	{"error", "dns", "resolver 10.64.0.1 timed out, retrying"},
	{"info", "killswitch", "armed: 3 rules installed"},
}

// logs answers getLogs(since): the lines at or after since (since || 0).
func (p *Preview) logs(args []json.RawMessage) []logEntry {
	out := []logEntry{}
	if p.Query.Get("logs") != "1" {
		return out
	}
	var since float64
	if len(args) > 0 {
		_ = json.Unmarshal(args[0], &since)
	}
	base := time.Date(2026, 11, 6, 9, 41, 0, 0, time.UTC).UnixMilli()
	for i, l := range previewLogs {
		e := logEntry{TS: base + int64(i)*7000, Level: l[0], Source: l[1], Msg: l[2]}
		if float64(e.TS) >= since {
			out = append(out, e)
		}
	}
	return out
}

type user struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

type authState struct {
	Authenticated bool   `json:"authenticated"`
	User          user   `json:"user"`
	SignInMethod  string `json:"signInMethod"`
}

type plan struct {
	Status    string `json:"status"`
	Entitled  bool   `json:"entitled"`
	Renews    bool   `json:"renews"`
	ExpiresAt string `json:"expiresAt"`
}

// plans maps ?sub= to the plan; "none" and anything unknown answer null.
var plans = map[string]plan{
	"active":  {Status: "active", Entitled: true, Renews: true, ExpiresAt: "2026-11-06T12:00:00Z"},
	"expired": {Status: "active", Entitled: false, Renews: false, ExpiresAt: "2026-10-06T12:00:00Z"},
}

// server's reality and multihop are only ever true or absent in the JS.
type server struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Region   string `json:"region"`
	Country  string `json:"country"`
	Load     int    `json:"load"`
	Reality  bool   `json:"reality,omitempty"`
	Multihop bool   `json:"multihop,omitempty"`
}

var baseServers = []server{
	{ID: "us-east-1", Name: "New Jersey", Region: "us-east", Country: "US", Load: 20, Reality: true, Multihop: true},
	{ID: "eu-west-1", Name: "London", Region: "eu-west", Country: "GB", Load: 35, Reality: true, Multihop: true},
	{ID: "eu-west-2", Name: "Amsterdam", Region: "eu-west-2", Country: "NL", Load: 10},
	{ID: "eu-central-2", Name: "Frankfurt", Region: "eu-central", Country: "DE", Load: 55, Reality: true, Multihop: true},
}

// manyServers are appended for ?servers=many.
var manyServers = []server{
	{ID: "us-west-1", Name: "Los Angeles", Region: "us-west", Country: "US", Load: 42},
	{ID: "us-west-2", Name: "Los Angeles", Region: "us-west", Country: "US", Load: 81},
	{ID: "ca-east-1", Name: "Toronto", Region: "ca-east", Country: "CA", Load: 18},
	{ID: "fr-par-1", Name: "Paris", Region: "fr-par", Country: "FR", Load: 64},
	{ID: "es-mad-1", Name: "Madrid", Region: "es-mad", Country: "ES", Load: 27},
	{ID: "ch-zrh-1", Name: "Zurich", Region: "ch-zrh", Country: "CH", Load: 12, Multihop: true},
	{ID: "se-sto-1", Name: "Stockholm", Region: "se-sto", Country: "SE", Load: 33, Multihop: true},
	{ID: "pl-waw-1", Name: "Warsaw", Region: "pl-waw", Country: "PL", Load: 93},
	{ID: "jp-tyo-1", Name: "Tokyo", Region: "jp-tyo", Country: "JP", Load: 71},
	{ID: "jp-tyo-2", Name: "Tokyo", Region: "jp-tyo", Country: "JP", Load: 48},
	{ID: "sg-sin-1", Name: "Singapore", Region: "sg-sin", Country: "SG", Load: 39},
	{ID: "au-syd-1", Name: "Sydney", Region: "au-syd", Country: "AU", Load: 22},
	{ID: "br-sao-1", Name: "São Paulo", Region: "br-sao", Country: "BR", Load: 58},
}

func (p *Preview) servers() []server {
	out := append([]server(nil), baseServers...)
	if p.Query.Get("servers") == "many" {
		out = append(out, manyServers...)
	}
	return out
}

type proc struct {
	Running bool `json:"running"`
	PID     *int `json:"pid"`
}

// inspectedProc is the wss block of ?inspect=1: { ...running, interceptor }.
type inspectedProc struct {
	proc
	Interceptor string `json:"interceptor"`
}

type wireguard struct {
	Running           bool   `json:"running"`
	Detail            string `json:"detail"`
	BytesIn           int64  `json:"bytesIn"`
	BytesOut          int64  `json:"bytesOut"`
	LastHandshakeUnix int64  `json:"lastHandshakeUnix"`
	PostQuantum       bool   `json:"postQuantum"`
}

// status is the daemon status, members in the JS object's order. The JS
// always sends a wss block, idle unless ?inspect=1; the idle one is left out
// here, which index.ts reads the same (status.wss?.interceptor ?? ""), as a
// daemon from before wss sends none.
type status struct {
	State               string         `json:"state"`
	Detail              string         `json:"detail"`
	ActiveTransport     string         `json:"activeTransport"`
	ConnectingTransport string         `json:"connectingTransport"`
	Cloak               proc           `json:"cloak"`
	Naive               proc           `json:"naive"`
	Reality             proc           `json:"reality"`
	Hysteria2           proc           `json:"hysteria2"`
	Shadowsocks         proc           `json:"shadowsocks"`
	Tectonic            proc           `json:"tectonic"`
	Anytls              proc           `json:"anytls"`
	Tuic                proc           `json:"tuic"`
	WSS                 *inspectedProc `json:"wss,omitempty"`
	CDN                 proc           `json:"cdn"`
	CDNWS               proc           `json:"cdnws"`
	Snowflake           proc           `json:"snowflake"`
	Wireguard           wireguard      `json:"wireguard"`
	KillSwitchActive    bool           `json:"killSwitchActive"`
	Reconnecting        bool           `json:"reconnecting"`
	TransportsExhausted bool           `json:"transportsExhausted"`
	Offline             bool           `json:"offline"`
	TailscaleDNS        bool           `json:"tailscaleDns,omitempty"`
	ServerID            string         `json:"serverId,omitempty"`
}

func (p *Preview) status() status {
	state := or(p.Query.Get("state"), "DISCONNECTED")
	live := state == "CONNECTED"
	// ?inspect=1: a wss session carried through a TLS-inspecting filter the device trusts.
	inspected := live && p.Query.Get("inspect") == "1"
	now := time.Now
	if p.Now != nil {
		now = p.Now
	}
	idle := proc{}
	running := proc{Running: live}
	s := status{
		State:       state,
		Cloak:       idle,
		Naive:       idle,
		Reality:     running,
		Hysteria2:   idle,
		Shadowsocks: idle,
		Tectonic:    idle,
		Anytls:      idle,
		Tuic:        idle,
		CDN:         idle,
		CDNWS:       idle,
		Snowflake:   idle,
		Wireguard: wireguard{
			Running:           live,
			LastHandshakeUnix: floorDiv(now().UnixMilli(), 1000),
			PostQuantum:       true,
		},
		KillSwitchActive: live || p.Query.Get("ks") == "1",
		// ?tsdns=1: a session beside a Tailscale network that overrides DNS servers.
		TailscaleDNS: live && p.Query.Get("tsdns") == "1",
	}
	if state == "CONNECTING" {
		s.ConnectingTransport = "reality"
	}
	if live {
		pid := 1
		s.Reality.PID = &pid
		s.ActiveTransport = "reality"
		if inspected {
			s.ActiveTransport = "wss"
			s.Reality = idle
			s.WSS = &inspectedProc{proc: proc{Running: true, PID: &pid}, Interceptor: "Zscaler Intermediate Root CA"}
		}
		s.Wireguard.BytesIn = 123456789
		s.Wireguard.BytesOut = 23456789
		s.ServerID = "us-east-1"
	}
	return s
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

// latency is the setTimeout delay for Number(q.get("latency") || 0):
// NaN, infinities and negatives are 0; the rest truncate and wrap to a
// 32-bit long, as WebIDL converts the timeout.
func latency(v string) time.Duration {
	n := jsNumber(v)
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0
	}
	ms := int32(uint32(int64(math.Mod(math.Trunc(n), 1<<32))))
	if ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

// jsNumber is JavaScript's Number(string).
func jsNumber(s string) float64 {
	s = strings.TrimFunc(s, isJSSpace)
	if s == "" {
		return 0
	}
	if len(s) > 2 && s[0] == '0' {
		base := 0
		switch s[1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			digits := s[2:]
			var n float64
			for _, c := range digits {
				d, err := strconv.ParseUint(string(c), base, 8)
				if err != nil {
					return math.NaN()
				}
				n = n*float64(base) + float64(d)
			}
			return n
		}
	}
	body := strings.TrimLeft(s, "+-")
	if len(s)-len(body) > 1 {
		return math.NaN()
	}
	if body == "Infinity" {
		if s[0] == '-' {
			return math.Inf(-1)
		}
		return math.Inf(1)
	}
	for _, c := range body {
		if !(c >= '0' && c <= '9' || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') {
			return math.NaN()
		}
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		var ne *strconv.NumError
		if errors.As(err, &ne) && errors.Is(ne.Err, strconv.ErrRange) {
			return n
		}
		return math.NaN()
	}
	return n
}

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// parseQuery is URLSearchParams' parser (application/x-www-form-urlencoded):
// one leading "?" dropped, "&"-separated, "+" is a space, and malformed
// percent escapes stay literal instead of failing.
func parseQuery(s string) url.Values {
	s = strings.TrimPrefix(s, "?")
	v := url.Values{}
	for _, seq := range strings.Split(s, "&") {
		if seq == "" {
			continue
		}
		name, value, _ := strings.Cut(seq, "=")
		v.Add(formDecode(name), formDecode(value))
	}
	return v
}

func formDecode(s string) string {
	var b bytes.Buffer
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '+':
			b.WriteByte(' ')
		case c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			b.WriteByte(unhex(s[i+1])<<4 | unhex(s[i+2]))
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	out := b.String()
	if !utf8.ValidString(out) {
		out = strings.ToValidUTF8(out, "�")
	}
	return out
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	}
	return c - '0'
}

func or(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func cloneArgs(args []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, len(args))
	for i, a := range args {
		out[i] = bytes.Clone(a)
	}
	return out
}
