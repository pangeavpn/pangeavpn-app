package api

// The differential proof of the port. A recorder drove the Electron app's
// TS PangeaApiClient through every scenario against a fake network and
// recorded, in order, every request it sent (decrypted), every daemon, proxy
// and dead-drop call, every hook, every log line and every result. This test
// plays the same scenarios, with the same rules engine, against the Go
// Client and requires the same record.
//
// The TS client and its recorder left the repository with the Electron app,
// so fixtures.json is what that client did, for good: a scenario is added
// here by hand now, with what the Go Client should do.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/deaddrop"
	dhub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

type diffFixtures struct {
	Scenarios []diffScenario `json:"scenarios"`
}

type diffScenario struct {
	Name        string                       `json:"name"`
	Now         *float64                     `json:"now"`
	Network     string                       `json:"network"`
	Networks    json.RawMessage              `json:"networks"`
	Rules       []diffRule                   `json:"rules"`
	Proxies     []string                     `json:"proxies"`
	PostQuantum *bool                        `json:"postQuantum"`
	Steps       []json.RawMessage            `json:"steps"`
	Events      []map[string]json.RawMessage `json:"events"`
}

type diffRule struct {
	Kind    string            `json:"kind"`
	Target  *string           `json:"target"`
	Route   *string           `json:"route"`
	Probe   *bool             `json:"probe"`
	Reply   json.RawMessage   `json:"reply"`
	Replies []json.RawMessage `json:"replies"`
}

type diffReply map[string]json.RawMessage

func (r diffReply) has(key string) bool { _, ok := r[key]; return ok }

func (r diffReply) str(key string) string {
	var s string
	_ = json.Unmarshal(r[key], &s)
	return s
}

func (r diffReply) isNull(key string) bool {
	raw, ok := r[key]
	return !ok || string(bytes.TrimSpace(raw)) == "null"
}

func (r diffReply) truthy(key string) bool {
	var v any
	if json.Unmarshal(r[key], &v) != nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case nil:
		return false
	case float64:
		return t != 0
	case string:
		return t != ""
	}
	return true
}

// The harness's fixed keys (harness.mjs).
var (
	diffServerPrivRaw   = bytes.Repeat([]byte{0x42}, 32)
	diffKEMCiphertext   = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x07}, 1088))
	diffKEMSharedSecret = bytes.Repeat([]byte{0x09}, 32)
	diffFixedPrivRaw    = bytes.Repeat([]byte{0x11}, 32)
	diffReplyIV         = bytes.Repeat([]byte{0x05}, 12)
)

// fakeNet is harness.mjs: the rules, the clock, the interfaces and the record.
type fakeNet struct {
	t          *testing.T
	mu         sync.Mutex
	now        float64
	rules      []diffRule
	counters   map[int]int
	events     []map[string]json.RawMessage
	networks   map[string][]dhub.NamedInterface
	network    string
	serverPriv *ecdh.PrivateKey
}

func rawJSON(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return json.RawMessage(bytes.TrimRight(b.Bytes(), "\n"))
}

// jsonString is JSON.stringify(v) as a string value.
func jsonString(v any) string {
	if v == nil {
		return "null"
	}
	return string(rawJSON(v))
}

func (f *fakeNet) record(fields ...any) {
	ev := map[string]json.RawMessage{}
	for i := 0; i+1 < len(fields); i += 2 {
		ev[fields[i].(string)] = rawJSON(fields[i+1])
	}
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
}

func (f *fakeNet) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.UnixMilli(int64(f.now))
}

func (f *fakeNet) currentInterfaces() []dhub.NamedInterface {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.networks[f.network]
}

// nextReply is the first rule for this call and its next reply (the last
// one repeats). nil pointers are undefined. A rule's route matches the
// inner route without its query string.
func (f *fakeNet) nextReply(kind string, target, route *string, probe *bool) diffReply {
	f.mu.Lock()
	defer f.mu.Unlock()
	var routePath *string
	if route != nil {
		p, _, _ := strings.Cut(*route, "?")
		routePath = &p
	}
	for i, rule := range f.rules {
		if rule.Kind != kind {
			continue
		}
		if rule.Target != nil && (target == nil || *rule.Target != *target) {
			continue
		}
		if rule.Route != nil && (routePath == nil || *rule.Route != *routePath) {
			continue
		}
		if rule.Probe != nil && (probe == nil || *rule.Probe != *probe) {
			continue
		}
		used := f.counters[i]
		f.counters[i] = used + 1
		replies := rule.Replies
		if replies == nil {
			reply := rule.Reply
			if reply == nil {
				reply = json.RawMessage("{}")
			}
			replies = []json.RawMessage{reply}
		}
		raw := replies[min(used, len(replies)-1)]
		var out diffReply
		if err := json.Unmarshal(raw, &out); err != nil {
			f.t.Fatalf("bad reply %s: %v", raw, err)
		}
		return out
	}
	return nil
}

func ptr[T any](v T) *T { return &v }

// sealedCall is one sealed request on the wire: opened, logged, answered.
func (f *fakeNet) sealedCall(kind, target, method, path string, headers []dhub.Header, body string, extra ...any) (*dhub.Response, error) {
	var env struct{ Eph, Kem, Iv, Ct, Tag string }
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		f.t.Errorf("%s %s: envelope is not JSON: %v", kind, target, err)
		return nil, err
	}
	b64 := func(s string) []byte {
		out, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			f.t.Fatalf("envelope base64 %q: %v", s, err)
		}
		return out
	}
	ephPub, err := ecdh.X25519().NewPublicKey(b64(env.Eph))
	if err != nil {
		f.t.Fatalf("eph: %v", err)
	}
	dh, err := f.serverPriv.ECDH(ephPub)
	if err != nil {
		f.t.Fatalf("ecdh: %v", err)
	}
	c2s, s2c, err := dhub.DeriveV2Keys(dh, diffKEMSharedSecret)
	if err != nil {
		f.t.Fatalf("derive: %v", err)
	}
	aad := dhub.V2AssociatedData(env.Eph, env.Kem)
	plain, err := gcmOpenTest(c2s, b64(env.Iv), append(b64(env.Ct), b64(env.Tag)...), aad)
	if err != nil {
		f.t.Fatalf("open envelope: %v", err)
	}
	innerValue, err := clientkit.DecodeOrderedJSON(plain)
	if err != nil {
		f.t.Fatalf("inner request: %v", err)
	}
	inner := innerValue.(*clientkit.OrderedJSObject)
	inner.Delete("ts")
	innerText, _ := clientkit.StringifyJSON(inner)
	probe := true
	if h, ok := inner.Get("headers"); ok {
		if ho, ok := h.(*clientkit.OrderedJSObject); ok {
			if _, has := ho.Get("X-Pangea-App"); has {
				probe = false
			}
		}
	}
	var route *string
	if r, ok := inner.Get("route"); ok {
		if s, ok := r.(string); ok {
			route = &s
		}
	}
	outerHeaders := clientkit.NewOrderedJSObject()
	for _, h := range headers {
		outerHeaders.Set(h.Name, h.Value)
	}
	fields := append([]any{"net", kind, "target", target, "method", method, "path", path, "headers", outerHeaders, "inner", innerText}, extra...)
	f.record(fields...)

	reply := f.nextReply(kind, &target, route, &probe)
	switch {
	case reply == nil:
		return nil, errors.New("connect ECONNREFUSED " + target)
	case reply.has("error"):
		return nil, errors.New(reply.str("error"))
	case reply.has("outerStatus"):
		var status int
		_ = json.Unmarshal(reply["outerStatus"], &status)
		return &dhub.Response{Status: status, Body: reply.str("text")}, nil
	case reply.truthy("html"):
		return &dhub.Response{Status: 200, Body: "\n  <html><body>blocked</body></html>"}, nil
	case reply.truthy("garbage"):
		return &dhub.Response{Status: 200, Body: `{"iv":"AAAAAAAAAAAAAAAA","ct":"","tag":"AAAAAAAAAAAAAAAAAAAAAA=="}`}, nil
	}
	var innerReply []byte
	if raw, ok := reply["innerRaw"]; ok {
		var b bytes.Buffer
		_ = json.Compact(&b, raw)
		innerReply = b.Bytes()
	} else {
		status := json.RawMessage("200")
		if raw, ok := reply["status"]; ok {
			status = raw
		}
		var b bytes.Buffer
		b.WriteString(`{"status":`)
		_ = json.Compact(&b, status)
		if raw, ok := reply["body"]; ok {
			b.WriteString(`,"body":`)
			_ = json.Compact(&b, raw)
		}
		b.WriteString("}")
		innerReply = b.Bytes()
	}
	ct, err := gcmSealTest(s2c, diffReplyIV, innerReply, aad)
	if err != nil {
		f.t.Fatalf("seal reply: %v", err)
	}
	text := fmt.Sprintf(`{"iv":%q,"ct":%q,"tag":%q}`,
		base64.StdEncoding.EncodeToString(diffReplyIV),
		base64.StdEncoding.EncodeToString(ct[:len(ct)-16]),
		base64.StdEncoding.EncodeToString(ct[len(ct)-16:]))
	return &dhub.Response{Status: 200, Body: text}, nil
}

func gcmOpenTest(key, iv, sealed, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, iv, sealed, aad)
}

func gcmSealTest(key, iv, plain, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, iv, plain, aad), nil
}

// plainCall is a call to a fake collaborator: the daemon, its proxies, the dead drop.
func (f *fakeNet) plainCall(kind string, target *string, args any) (diffReply, error) {
	fields := []any{"call", kind}
	if target != nil {
		fields = append(fields, "target", *target)
	}
	fields = append(fields, "args", jsonString(args))
	f.record(fields...)
	reply := f.nextReply(kind, target, nil, nil)
	if reply.has("error") {
		return reply, errors.New(reply.str("error"))
	}
	return reply, nil
}

// diffTransport is the fake network behind the Transport interface.
type diffTransport struct{ f *fakeNet }

func headerObject(headers []dhub.Header) *clientkit.OrderedJSObject {
	out := clientkit.NewOrderedJSObject()
	for _, h := range headers {
		out.Set(h.Name, h.Value)
	}
	return out
}

func (d diffTransport) Fetch(ctx context.Context, rawURL string, headers []dhub.Header) (*dhub.Response, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	path := u.EscapedPath()
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	host := u.Host
	d.f.record("net", "doh", "target", host, "path", path, "headers", headerObject(headers))
	reply := d.f.nextReply("doh", &host, nil, nil)
	if reply == nil {
		return nil, errors.New("fetch failed")
	}
	if reply.has("error") {
		return nil, errors.New(reply.str("error"))
	}
	status := 200
	if reply.has("status") {
		_ = json.Unmarshal(reply["status"], &status)
	}
	text := "{}"
	if reply.has("text") {
		text = reply.str("text")
	} else if raw, ok := reply["json"]; ok {
		var b bytes.Buffer
		_ = json.Compact(&b, raw)
		text = b.String()
	}
	return &dhub.Response{Status: status, Body: text}, nil
}

func (d diffTransport) HTTPSRequest(ctx context.Context, ip, path, method string, headers []dhub.Header, body string) (*dhub.Response, error) {
	return d.f.sealedCall("https", ip, method, path, headers, body)
}

func (d diffTransport) NetFetch(ctx context.Context, rawURL, method string, headers []dhub.Header, body string) (*dhub.Response, error) {
	if ctx.Err() != nil {
		return nil, errors.New("This operation was aborted")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	path := u.EscapedPath()
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}
	if method == "" {
		method = "GET"
	}
	return d.f.sealedCall("net", u.Host, method, path, headers, body)
}

func (d diffTransport) FetchViaConnectProxy(ctx context.Context, proxyPort int, ip, hostname, path string, opts dhub.ConnectProxyOptions) (*dhub.Response, error) {
	if ctx.Err() != nil {
		return nil, errors.New("Request aborted")
	}
	method := opts.Method
	if method == "" {
		method = "GET"
	}
	var timeout, user, pass any
	if opts.TimeoutMs != nil {
		timeout = *opts.TimeoutMs
	}
	if opts.ProxyUsername != "" {
		user = opts.ProxyUsername
	}
	if opts.ProxyPassword != "" {
		pass = opts.ProxyPassword
	}
	return d.f.sealedCall("proxy", strconv.Itoa(proxyPort), method, path, opts.Headers, opts.Body,
		"ip", ip, "hostname", hostname, "timeoutMs", timeout, "proxyUsername", user, "proxyPassword", pass)
}

// diffPQ is the fake daemon's post-quantum routes.
type diffPQ struct{ f *fakeNet }

func (p diffPQ) PQOffer(ctx context.Context) (*dhub.PostQuantumOffer, error) {
	reply, err := p.f.plainCall("pqOffer", nil, nil)
	if err != nil {
		return nil, err
	}
	if reply.isNull("value") {
		return nil, nil
	}
	var offer dhub.PostQuantumOffer
	err = json.Unmarshal(reply["value"], &offer)
	return &offer, err
}

func (p diffPQ) PQFinish(ctx context.Context, id string, answer dhub.PostQuantumAnswer) (string, error) {
	args := clientkit.NewOrderedJSObject()
	args.Set("id", id)
	args.Set("answer", answer)
	reply, err := p.f.plainCall("pqFinish", nil, args)
	if err != nil {
		return "", err
	}
	return reply.str("value"), nil
}

func (p diffPQ) PQEncapsulate(ctx context.Context, algorithm, kemPublicKey string) (*dhub.Encapsulation, error) {
	reply := p.f.nextReply("encapsulate", nil, nil, nil)
	if reply.has("error") {
		return nil, errors.New(reply.str("error"))
	}
	if reply.has("value") {
		if reply.isNull("value") {
			return nil, nil
		}
		var kem dhub.Encapsulation
		err := json.Unmarshal(reply["value"], &kem)
		return &kem, err
	}
	return &dhub.Encapsulation{KEMCiphertext: diffKEMCiphertext, SharedSecret: base64.StdEncoding.EncodeToString(diffKEMSharedSecret)}, nil
}

// diffProxy is the fake daemon's hub proxy.
type diffProxy[C any] struct {
	f      *fakeNet
	prefix string
	host   func(C) string
}

func (p diffProxy[C]) Start(ctx context.Context, creds C) (*HubProxyEndpoint, error) {
	host := p.host(creds)
	reply, err := p.f.plainCall(p.prefix+"Start", &host, creds)
	if err != nil {
		return nil, err
	}
	if reply.isNull("value") {
		return nil, nil
	}
	var ep HubProxyEndpoint
	err = json.Unmarshal(reply["value"], &ep)
	return &ep, err
}

func (p diffProxy[C]) Stop(ctx context.Context) error {
	_, _ = p.f.plainCall(p.prefix+"Stop", nil, nil)
	return nil
}

func diffInterfaces(t *testing.T, raw json.RawMessage) map[string][]dhub.NamedInterface {
	out := map[string][]dhub.NamedInterface{}
	if len(raw) == 0 {
		return out
	}
	v, err := clientkit.DecodeOrderedJSON(raw)
	if err != nil {
		t.Fatalf("networks: %v", err)
	}
	all := v.(*clientkit.OrderedJSObject)
	for _, name := range all.Keys() {
		netValue, _ := all.Get(name)
		network := netValue.(*clientkit.OrderedJSObject)
		var list []dhub.NamedInterface
		for _, ifName := range network.Keys() {
			addrsValue, _ := network.Get(ifName)
			var addrs []dhub.NetworkInterfaceInfo
			if err := json.Unmarshal(rawJSON(addrsValue), &addrs); err != nil {
				t.Fatalf("interface %s: %v", ifName, err)
			}
			list = append(list, dhub.NamedInterface{Name: ifName, Addrs: addrs})
		}
		out[name] = list
	}
	return out
}

func TestDifferentialAgainstTS(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "differential", "fixtures.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixtures diffFixtures
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures.Scenarios) == 0 {
		t.Fatal("no scenarios recorded")
	}
	for _, scenario := range fixtures.Scenarios {
		t.Run(scenario.Name, func(t *testing.T) {
			t.Parallel()
			events, steps := replayScenario(t, scenario)
			compareRecords(t, scenario, steps, events)
		})
	}
}

func replayScenario(t *testing.T, scenario diffScenario) ([]map[string]json.RawMessage, [][]any) {
	serverPriv, err := ecdh.X25519().NewPrivateKey(diffServerPrivRaw)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeNet{
		t:          t,
		now:        1_700_000_000_000,
		rules:      scenario.Rules,
		counters:   map[int]int{},
		networks:   diffInterfaces(t, scenario.Networks),
		network:    scenario.Network,
		serverPriv: serverPriv,
	}
	if f.network == "" {
		f.network = "home"
	}
	if scenario.Now != nil {
		f.now = *scenario.Now
	}
	fixedPriv, err := ecdh.X25519().NewPrivateKey(diffFixedPrivRaw)
	if err != nil {
		t.Fatal(err)
	}
	client := New(Options{
		AppVersion: "9.9.9",
		Transport:  diffTransport{f},
		Now:        f.clock,
		Interfaces: f.currentInterfaces,
		Logf: func(format string, args ...any) {
			f.record("log", fmt.Sprintf(format, args...))
		},
		Seal: func(ctx context.Context, method, route string, headers []dhub.Header, body []byte, encapsulate dhub.Encapsulator) (*dhub.SealedRequest, error) {
			// secureChannel.ts sealRequest, sealing to the test hub's key
			// (stub-secureChannel.mjs).
			if encapsulate == nil {
				return nil, &dhub.SecureChannelUnavailableError{Detail: "no daemon to encapsulate"}
			}
			kem, err := encapsulate(ctx, dhub.PQAlgorithm, dhub.ServerKEMPublicKeyB64)
			if err != nil {
				return nil, &dhub.SecureChannelUnavailableError{Detail: err.Error()}
			}
			if kem == nil {
				return nil, &dhub.SecureChannelUnavailableError{Detail: "daemon has no encapsulate route"}
			}
			return dhub.EncryptRequestV2(method, route, headers, body, *kem, serverPriv.PublicKey().Bytes())
		},
		DeadDrop: func(ctx context.Context, options deaddrop.FetchOptions) (deaddrop.Result, bool) {
			keys := clientkit.NewOrderedJSObject()
			keys.Set("active", options.Keys.Active)
			keys.Set("reserve", options.Keys.Reserve)
			args := clientkit.NewOrderedJSObject()
			args.Set("minSeq", options.MinSeq)
			args.Set("nowMs", options.NowMs)
			args.Set("keys", keys)
			reply, err := f.plainCall("deaddrop", nil, args)
			if err != nil || reply.isNull("value") {
				return deaddrop.Result{}, false
			}
			var result deaddrop.Result
			if err := json.Unmarshal(reply["value"], &result); err != nil {
				t.Fatalf("dead drop reply: %v", err)
			}
			return result, true
		},
		GenerateKeyPair: func() (string, string, error) {
			return base64.StdEncoding.EncodeToString(fixedPriv.Bytes()), base64.StdEncoding.EncodeToString(fixedPriv.PublicKey().Bytes()), nil
		},
	})

	hook := func(name string, value any) { f.record("hook", name, "value", jsonString(value)) }
	client.OnHubIp(func(ip string) { hook("hubIp", ip) })
	client.OnHubStatusChanged(func(s hub.HubStatus) { hook("hubStatus", s) })
	client.OnHubShadowsocksResolved(func(c []hub.HubShadowsocksCreds) { hook("hubShadowsocks", c) })
	client.OnHubRealityResolved(func(c []hub.HubRealityCreds) { hook("hubReality", c) })
	client.OnHubRoutesChanged(func(r dhub.HubRoutes) { hook("hubRoutes", r) })
	client.OnCdnEdgesChanged(func(e map[string]CdnEdge) { hook("cdnEdges", e) })
	client.OnFrontedEndpointsResolved(func(e []string) { hook("frontedEndpoints", e) })
	client.OnDeadDropStateChanged(func(s DeadDropState) { hook("deadDropState", s) })
	client.OnServersResolved(func(s []*clientkit.OrderedJSObject) { hook("servers", s) })
	client.OnSubscriptionResolved(func(s *hub.CachedSubscription) {
		if s == nil {
			hook("subscription", nil)
			return
		}
		hook("subscription", s)
	})
	if scenario.PostQuantum == nil || *scenario.PostQuantum {
		client.SetPostQuantum(diffPQ{f})
	}
	for _, kind := range scenario.Proxies {
		switch kind {
		case "shadowsocks":
			client.SetShadowsocksHubProxy(diffProxy[hub.HubShadowsocksCreds]{f, "ss", func(c hub.HubShadowsocksCreds) string { return c.RemoteHost }})
		case "reality":
			client.SetRealityHubProxy(diffProxy[hub.HubRealityCreds]{f, "reality", func(c hub.HubRealityCreds) string { return c.RemoteHost }})
		}
	}

	var steps [][]any
	for index, rawStep := range scenario.Steps {
		decoded, err := clientkit.DecodeOrderedJSON(rawStep)
		if err != nil {
			t.Fatalf("step %d: %v", index, err)
		}
		step := decoded.([]any)
		steps = append(steps, step)
		value, err := runDiffStep(t, f, client, step)
		switch {
		case err != nil:
			f.record("step", index, "error", errorRecord(err))
		case value == clientkit.Undefined:
			f.record("step", index, "undefined", true)
		default:
			f.record("step", index, "json", jsonString(value))
		}
	}
	// Let fire-and-forget work (a proxy stop) land before the record closes.
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]json.RawMessage(nil), f.events...), steps
}

func errorRecord(err error) *clientkit.OrderedJSObject {
	out := clientkit.NewOrderedJSObject()
	name := "Error"
	var status *int
	var (
		auth        *AuthError
		rejected    *LoginRejectedError
		expired     *SubscriptionExpiredError
		cancelled   *ConnectCancelledError
		unreachable *HubUnreachableError
		unanswered  *HubRequestUnansweredError
		typeErr     *TypeError
		syntaxErr   *SyntaxError
		rangeErr    *RangeError
		linkErr     *app.DesktopLinkCodeError
		secureErr   *dhub.SecureChannelUnavailableError
	)
	switch {
	case errors.As(err, &auth):
		name, status = "AuthError", &auth.Status
	case errors.As(err, &rejected):
		name, status = "LoginRejectedError", &rejected.Status
	case errors.As(err, &expired):
		name = "SubscriptionExpiredError"
	case errors.As(err, &cancelled):
		name = "ConnectCancelledError"
	case errors.As(err, &unreachable):
		name = "HubUnreachableError"
	case errors.As(err, &unanswered):
		name = "HubRequestUnansweredError"
	case errors.As(err, &typeErr):
		name = "TypeError"
	case errors.As(err, &syntaxErr):
		name = "SyntaxError"
	case errors.As(err, &rangeErr):
		name = "RangeError"
	case errors.As(err, &linkErr):
		name = "DesktopLinkCodeError"
	case errors.As(err, &secureErr):
		name = "SecureChannelUnavailableError"
	}
	out.Set("name", name)
	out.Set("message", err.Error())
	if status != nil {
		out.Set("status", float64(*status))
	}
	return out
}

func nullable[T any](v T, ok bool) any {
	if !ok {
		return nil
	}
	return v
}

// runDiffStep is record.mjs runStep: one call on the client.
func runDiffStep(t *testing.T, f *fakeNet, c *Client, step []any) (any, error) {
	name := step[0].(string)
	arg := func(i int) any {
		if i+1 < len(step) {
			return step[i+1]
		}
		return clientkit.Undefined
	}
	str := func(i int) string {
		s, _ := arg(i).(string)
		return s
	}
	boolean := func(i int) bool {
		b, _ := arg(i).(bool)
		return b
	}
	ctx := context.Background()
	undefined := clientkit.Undefined
	switch name {
	case "advance":
		f.mu.Lock()
		f.now += arg(0).(float64)
		f.mu.Unlock()
		return undefined, nil
	case "setNetwork":
		f.mu.Lock()
		f.network = str(0)
		f.mu.Unlock()
		return undefined, nil
	case "setIdentityPubkey":
		c.SetIdentityPubkey(str(0))
		return undefined, nil
	case "setNamesWrapKey":
		key, err := base64.StdEncoding.DecodeString(str(0))
		if err != nil {
			t.Fatal(err)
		}
		c.SetNamesWrapKey(key)
		return undefined, nil
	case "provision", "provisionCancelled":
		if name == "provisionCancelled" {
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			ctx = cancelled
		}
		profile, err := c.Provision(ctx, str(0), str(1))
		if err != nil {
			return nil, err
		}
		return profile, nil
	case "anonymousRequest":
		body := arg(2)
		if body == nil {
			body = undefined
		}
		status, reply, err := c.AnonymousRequest(ctx, str(0), str(1), body, arg(3).(float64))
		if err != nil {
			return nil, err
		}
		out := clientkit.NewOrderedJSObject()
		out.Set("status", float64(status))
		if reply != undefined {
			out.Set("body", reply)
		}
		return out, nil
	case "setLicenseKey":
		c.SetLicenseKey(str(0))
	case "getLicenseKey":
		return nullable(c.GetLicenseKey()), nil
	case "setCachedHubIp":
		c.SetCachedHubIp(arg(0))
	case "getHubIp":
		return nullable(c.GetHubIp()), nil
	case "setHubMethods":
		var methods hub.HubMethods
		if err := json.Unmarshal(rawJSON(arg(0)), &methods); err != nil {
			t.Fatal(err)
		}
		c.SetHubMethods(methods)
	case "getHubMethods":
		return c.GetHubMethods(), nil
	case "getHubStatus":
		return c.GetHubStatus(), nil
	case "setDohEnabled":
		c.SetDohEnabled(boolean(0))
	case "isDohEnabled":
		return c.IsDohEnabled(), nil
	case "getServers":
		return c.GetServers(ctx)
	case "setCachedServers":
		c.SetCachedServers(arg(0))
	case "getCachedServers":
		return c.GetCachedServers(), nil
	case "hubPathReady":
		return c.HubPathReady(), nil
	case "retryHubNow":
		c.RetryHubNow()
	case "clearCache":
		c.ClearCache()
	case "setCachedFrontedEndpoints":
		c.SetCachedFrontedEndpoints(arg(0))
	case "getCachedFrontedEndpoints":
		return c.GetCachedFrontedEndpoints(), nil
	case "getFrontedHost":
		return nullable(c.GetFrontedHost()), nil
	case "setCachedHubShadowsocks":
		c.SetCachedHubShadowsocks(arg(0))
	case "getCachedHubShadowsocks":
		return c.GetCachedHubShadowsocks(), nil
	case "setCachedHubReality":
		c.SetCachedHubReality(arg(0))
	case "getCachedHubReality":
		return c.GetCachedHubReality(), nil
	case "setCachedHubRoutes":
		c.SetCachedHubRoutes(arg(0))
	case "setCachedCdnEdges":
		c.SetCachedCdnEdges(arg(0))
	case "getHubProxyPort":
		return nullable(c.GetHubProxyPort()), nil
	case "testHubMethod":
		return c.TestHubMethod(hub.HubMethod(str(0))), nil
	case "getSubscription":
		return c.GetSubscription(ctx)
	case "getCachedSubscription":
		if s := c.GetCachedSubscription(); s != nil {
			return s, nil
		}
		return nil, nil
	case "setCachedSubscription":
		c.SetCachedSubscription(arg(0))
	case "tokenLogin":
		res, err := c.TokenLogin(ctx, str(0))
		if err != nil {
			return nil, err
		}
		return res.Data, nil
	case "redeemDesktopLink":
		res, err := c.RedeemDesktopLink(ctx, str(0))
		if err != nil {
			return nil, err
		}
		out := clientkit.NewOrderedJSObject()
		out.Set("sealed", res.Sealed)
		if res.NamesWrapSealed != nil {
			out.Set("namesWrapSealed", *res.NamesWrapSealed)
		} else {
			out.Set("namesWrapSealed", nil)
		}
		return out, nil
	case "revokeAppToken":
		return undefined, c.RevokeAppToken(ctx)
	case "revokeUnusedAppToken":
		return undefined, c.RevokeUnusedAppToken(ctx, str(0))
	case "registerDevice":
		res, err := c.RegisterDevice(ctx, str(0), str(1))
		if err != nil {
			return nil, err
		}
		return res, nil
	case "deregisterDevice":
		return undefined, c.DeregisterDevice(ctx, str(0))
	case "removeDevice":
		return undefined, c.RemoveDevice(ctx, str(0))
	case "listDevices":
		return c.ListDevices(ctx)
	case "renameDevice":
		return undefined, c.RenameDevice(ctx, str(0), arg(1))
	case "setPostQuantumEnabled":
		c.SetPostQuantumEnabled(boolean(0))
	case "isPostQuantumEnabled":
		return c.IsPostQuantumEnabled(), nil
	case "setCustomDns":
		return c.SetCustomDns(arg(0))
	case "getCustomDns":
		return c.GetCustomDns(), nil
	case "setWireguardMtu":
		return float64(c.SetWireguardMtu(arg(0))), nil
	case "getWireguardMtu":
		return float64(c.GetWireguardMtu()), nil
	case "setHubInTunnel":
		c.SetHubInTunnel(arg(0))
	case "getHubInTunnel":
		return c.GetHubInTunnel(), nil
	case "setDeadDropState":
		c.SetDeadDropState(arg(0), arg(1))
	case "setDeadDropEnabled":
		c.SetDeadDropEnabled(boolean(0))
	case "getDeadDropEnabled":
		return c.GetDeadDropEnabled(), nil
	default:
		t.Fatalf("no Go mapping for step %q", name)
	}
	return undefined, nil
}

// --- comparison ---

func eventKind(ev map[string]json.RawMessage) string {
	for _, k := range []string{"step", "log", "hook", "net", "call"} {
		if _, ok := ev[k]; ok {
			return k
		}
	}
	return "?"
}

func isStopCall(ev map[string]json.RawMessage) bool {
	var call string
	_ = json.Unmarshal(ev["call"], &call)
	return strings.HasSuffix(call, "Stop")
}

func evString(ev map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(ev[key], &s)
	return s
}

func compactRaw(raw json.RawMessage) string {
	if raw == nil {
		return "<absent>"
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return string(raw)
	}
	return b.String()
}

func sameJSONValue(a, b string) bool {
	var va, vb any
	if json.Unmarshal([]byte(a), &va) != nil || json.Unmarshal([]byte(b), &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

// strictStep are the steps whose result must match byte for byte (key
// order included): the WireGuard profile the daemon is handed.
var strictStep = map[string]bool{"provision": true, "provisionCancelled": true}

func eventString(ev map[string]json.RawMessage) string {
	keys := make([]string, 0, len(ev))
	for k := range ev {
		keys = append(keys, k)
	}
	var b strings.Builder
	b.WriteString("{")
	for i, k := range sortedKeys(keys) {
		if i > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "%s=%s", k, compactRaw(ev[k]))
	}
	b.WriteString("}")
	return b.String()
}

func sortedKeys(keys []string) []string {
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

// compareEvent says whether two events match: mismatch is a failure, note
// is a difference only in JSON key order of a value the TS never ordered.
func compareEvent(steps [][]any, want, got map[string]json.RawMessage) (mismatch, note string) {
	kind := eventKind(want)
	if eventKind(got) != kind {
		return "different kind of event", ""
	}
	field := func(key string) bool { return compactRaw(want[key]) == compactRaw(got[key]) }
	jsonField := func(key string, strict bool) (string, string) {
		w, g := evString(want, key), evString(got, key)
		if w == g {
			return "", ""
		}
		if !strict && sameJSONValue(w, g) {
			return "", key + " differs in key order only"
		}
		return key + " differs", ""
	}
	switch kind {
	case "step":
		if !field("step") {
			return "different step", ""
		}
		var index int
		_ = json.Unmarshal(want["step"], &index)
		stepName := ""
		if index < len(steps) {
			stepName, _ = steps[index][0].(string)
		}
		switch {
		case want["error"] != nil:
			if got["error"] == nil {
				return "want an error", ""
			}
			var we, ge struct {
				Name    string   `json:"name"`
				Message string   `json:"message"`
				Status  *float64 `json:"status"`
			}
			_ = json.Unmarshal(want["error"], &we)
			_ = json.Unmarshal(got["error"], &ge)
			if we.Name != ge.Name {
				return "error name differs", ""
			}
			if !reflect.DeepEqual(we.Status, ge.Status) {
				return "error status differs", ""
			}
			if we.Message != ge.Message {
				if we.Name == "SyntaxError" {
					return "", "SyntaxError message differs (JSON.parse wording)"
				}
				return "error message differs", ""
			}
		case want["undefined"] != nil:
			if got["undefined"] == nil {
				return "want undefined", ""
			}
		default:
			if got["json"] == nil {
				return "want a value", ""
			}
			return jsonField("json", strictStep[stepName])
		}
	case "log":
		if !field("log") {
			return "log line differs", ""
		}
	case "hook":
		if !field("hook") {
			return "different hook", ""
		}
		return jsonField("value", false)
	case "net":
		for _, key := range []string{"net", "target", "method", "path", "headers", "inner"} {
			if !field(key) {
				return key + " differs", ""
			}
		}
		if evString(want, "net") == "proxy" {
			for _, key := range []string{"ip", "hostname", "timeoutMs", "proxyUsername", "proxyPassword"} {
				if !field(key) {
					return key + " differs", ""
				}
			}
		}
	case "call":
		if !field("call") || !field("target") {
			return "different call", ""
		}
		return jsonField("args", false)
	}
	return "", ""
}

func compareRecords(t *testing.T, scenario diffScenario, steps [][]any, got []map[string]json.RawMessage) {
	t.Helper()
	split := func(events []map[string]json.RawMessage) (ordered []map[string]json.RawMessage, stops []string) {
		for _, ev := range events {
			if eventKind(ev) == "call" && isStopCall(ev) {
				stops = append(stops, evString(ev, "call"))
				continue
			}
			ordered = append(ordered, ev)
		}
		return ordered, stops
	}
	want, wantStops := split(scenario.Events)
	have, haveStops := split(got)
	if os.Getenv("DIFF_DUMP") != "" {
		for i, ev := range have {
			t.Logf("Go %d: %s", i, eventString(ev))
		}
	}
	// A proxy stop is fire-and-forget in both; only that it happened is compared.
	if !reflect.DeepEqual(wantStops, haveStops) {
		t.Errorf("proxy stops: TS %v, Go %v", wantStops, haveStops)
	}
	failures := 0
	for i := 0; i < max(len(want), len(have)); i++ {
		if i >= len(want) {
			t.Errorf("event %d: Go has an extra event %s", i, eventString(have[i]))
			failures++
		} else if i >= len(have) {
			t.Errorf("event %d: Go is missing %s", i, eventString(want[i]))
			failures++
		} else if mismatch, note := compareEvent(steps, want[i], have[i]); mismatch != "" {
			t.Errorf("event %d: %s\n  TS: %s\n  Go: %s", i, mismatch, eventString(want[i]), eventString(have[i]))
			failures++
		} else if note != "" {
			t.Logf("event %d: %s\n  TS: %s\n  Go: %s", i, note, eventString(want[i]), eventString(have[i]))
		}
		if failures >= 3 {
			t.Errorf("stopping after %d differences (TS %d events, Go %d)", failures, len(want), len(have))
			return
		}
	}
}
