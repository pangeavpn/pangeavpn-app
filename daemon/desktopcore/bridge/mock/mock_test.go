package mock

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

// pushOnly are the channels preload.ts only listens on (ipcRenderer.on);
// the renderer never invokes them (the mock pushes some, see Pushes).
var pushOnly = []string{
	bridge.ChHubStatusChanged,
	bridge.ChUpdateAvailable,
	bridge.ChUpdateNotAvailable,
	bridge.ChUpdateError,
	bridge.ChUpdateProgress,
	bridge.ChAuthInvalidated,
	bridge.ChAuthBrowserSignInResult,
}

var fixedNow = func() time.Time { return time.Unix(1700000000, 999_000_000) }

func newPreview(t *testing.T, query string) (*Preview, *bridge.Bus) {
	t.Helper()
	p, err := Parse(query)
	if err != nil {
		t.Fatal(err)
	}
	p.Now = fixedNow
	bus := bridge.NewBus()
	if err := p.Register(bus); err != nil {
		t.Fatal(err)
	}
	return p, bus
}

func invoke(t *testing.T, bus *bridge.Bus, channel string, args ...any) string {
	t.Helper()
	raw, err := bus.Invoke(context.Background(), channel, args...)
	if err != nil {
		t.Fatalf("%s: %v", channel, err)
	}
	return string(raw)
}

func TestMethodTableMatchesChannels(t *testing.T) {
	known := map[string]bool{}
	for _, ch := range bridge.Channels {
		known[ch] = true
	}
	seen := map[string]bool{}
	names := map[string]bool{}
	for _, m := range methods {
		if !known[m.Channel] {
			t.Errorf("%s.%s: channel %q not in bridge.Channels", m.API, m.Method, m.Channel)
		}
		if seen[m.Channel] {
			t.Errorf("channel %q listed twice", m.Channel)
		}
		if names[m.Method] {
			t.Errorf("method %q listed twice", m.Method)
		}
		seen[m.Channel], names[m.Method] = true, true
	}
	for _, ch := range bridge.Channels {
		if !seen[ch] && !slices.Contains(pushOnly, ch) {
			t.Errorf("invokable channel %q has no mock method", ch)
		}
		if seen[ch] && slices.Contains(pushOnly, ch) {
			t.Errorf("push-only channel %q has a mock method", ch)
		}
	}
	_, bus := newPreview(t, "")
	for _, ch := range bridge.Channels {
		if bus.Handled(ch) == slices.Contains(pushOnly, ch) {
			t.Errorf("channel %q: handled=%v", ch, bus.Handled(ch))
		}
	}
}

// TestMethodTableMatchesPreload checks the table against preload.ts itself.
func TestMethodTableMatchesPreload(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "apps", "desktop", "src", "main", "preload.ts"))
	if err != nil {
		t.Skip("preload.ts not found:", err)
	}
	text := string(src)
	ch := map[string]string{}
	chBlock := text[strings.Index(text, "const CH = {"):strings.Index(text, "} as const;")]
	for _, m := range regexp.MustCompile(`(\w+): "([^"]+)"`).FindAllStringSubmatch(chBlock, -1) {
		ch[m[1]] = m[2]
	}
	invokeRe := regexp.MustCompile(`(\w+): \([^)]*\)\s*=>\s*ipcRenderer\.invoke\(CH\.(\w+)`)
	section := func(start, end string) string {
		i := strings.Index(text, start)
		j := strings.Index(text[i:], end)
		return text[i : i+j]
	}
	var want []method
	for _, s := range []struct{ api, start string }{
		{apiDaemon, "const daemonApi = {"},
		{apiPangea, "const pangeaApi = {"},
		{apiAutoUpdater, "const autoUpdaterApi = {"},
	} {
		for _, m := range invokeRe.FindAllStringSubmatch(section(s.start, "\n};"), -1) {
			want = append(want, method{s.api, m[1], ch[m[2]]})
		}
	}
	windowRe := regexp.MustCompile(`exposeInMainWorld\("(\w+)",\s*\([^)]*\)\s*=>\s*ipcRenderer\.invoke\(CH\.(\w+)`)
	for _, m := range windowRe.FindAllStringSubmatch(text, -1) {
		want = append(want, method{apiWindow, m[1], ch[m[2]]})
	}
	if !reflect.DeepEqual(methods, want) {
		t.Fatalf("methods table drifted from preload.ts:\n got %v\nwant %v", methods, want)
	}
}

func TestDefaultStatus(t *testing.T) {
	_, bus := newPreview(t, "")
	idle := `{"running":false,"pid":null}`
	want := `{"state":"DISCONNECTED","detail":"","activeTransport":"","connectingTransport":"",` +
		`"cloak":` + idle + `,"naive":` + idle + `,"reality":` + idle + `,"hysteria2":` + idle +
		`,"shadowsocks":` + idle + `,"tectonic":` + idle + `,"anytls":` + idle + `,"tuic":` + idle +
		`,"cdn":` + idle + `,"cdnws":` + idle + `,"snowflake":` + idle +
		`,"wireguard":{"running":false,"detail":"","bytesIn":0,"bytesOut":0,"lastHandshakeUnix":1700000000,"postQuantum":true},` +
		`"killSwitchActive":false,"reconnecting":false,"transportsExhausted":false,"offline":false}`
	if got := invoke(t, bus, bridge.ChGetStatus); got != want {
		t.Fatalf("status:\n got %s\nwant %s", got, want)
	}
}

func TestConnectedStatus(t *testing.T) {
	_, bus := newPreview(t, "?state=CONNECTED")
	var s map[string]any
	if err := json.Unmarshal([]byte(invoke(t, bus, bridge.ChGetStatus)), &s); err != nil {
		t.Fatal(err)
	}
	check := func(name string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	check("state", s["state"], "CONNECTED")
	check("activeTransport", s["activeTransport"], "reality")
	check("connectingTransport", s["connectingTransport"], "")
	check("reality", s["reality"], map[string]any{"running": true, "pid": 1.0})
	check("cloak", s["cloak"], map[string]any{"running": false, "pid": nil})
	wg := s["wireguard"].(map[string]any)
	check("wireguard.running", wg["running"], true)
	check("wireguard.bytesIn", wg["bytesIn"], 123456789.0)
	check("wireguard.bytesOut", wg["bytesOut"], 23456789.0)
	check("killSwitchActive", s["killSwitchActive"], true)
	check("serverId", s["serverId"], "us-east-1")

	_, bus = newPreview(t, "state=CONNECTING&ks=1")
	s = nil
	if err := json.Unmarshal([]byte(invoke(t, bus, bridge.ChGetStatus)), &s); err != nil {
		t.Fatal(err)
	}
	check("connecting.connectingTransport", s["connectingTransport"], "reality")
	check("connecting.activeTransport", s["activeTransport"], "")
	check("connecting.killSwitchActive", s["killSwitchActive"], true)
	if _, ok := s["serverId"]; ok {
		t.Error("serverId present while not live")
	}
}

// ?inspect=1: a connected wss session whose certificate a filter signed.
func TestInspectedStatus(t *testing.T) {
	_, bus := newPreview(t, "state=CONNECTED&inspect=1")
	got := invoke(t, bus, bridge.ChGetStatus)
	for _, want := range []string{
		`"activeTransport":"wss"`,
		`"reality":{"running":false,"pid":null}`,
		`"tuic":{"running":false,"pid":null},"wss":{"running":true,"pid":1,"interceptor":"Zscaler Intermediate Root CA"},"cdn":`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("status lacks %s:\n%s", want, got)
		}
	}

	// Only a live session is inspected.
	for _, q := range []string{"inspect=1", "state=CONNECTING&inspect=1", "state=CONNECTED", "state=CONNECTED&inspect=0"} {
		_, bus := newPreview(t, q)
		if got := invoke(t, bus, bridge.ChGetStatus); strings.Contains(got, "interceptor") || strings.Contains(got, `"activeTransport":"wss"`) {
			t.Errorf("%s: %s", q, got)
		}
	}
}

// ?tsdns=1: a session beside a Tailscale network that overrides DNS servers.
func TestTailscaleDNSStatus(t *testing.T) {
	for q, want := range map[string]bool{
		"state=CONNECTED&tsdns=1": true, "tsdns=1": false, "state=CONNECTING&tsdns=1": false, "state=CONNECTED": false,
	} {
		_, bus := newPreview(t, q)
		if got := invoke(t, bus, bridge.ChGetStatus); strings.Contains(got, `"tailscaleDns":true`) != want || strings.Contains(got, "tailscaleDns") != want {
			t.Errorf("%s: %s", q, got)
		}
	}
}

func TestServers(t *testing.T) {
	_, bus := newPreview(t, "")
	want := `[{"id":"us-east-1","name":"New Jersey","region":"us-east","country":"US","load":20,"reality":true,"multihop":true},` +
		`{"id":"eu-west-1","name":"London","region":"eu-west","country":"GB","load":35,"reality":true,"multihop":true},` +
		`{"id":"eu-west-2","name":"Amsterdam","region":"eu-west-2","country":"NL","load":10},` +
		`{"id":"eu-central-2","name":"Frankfurt","region":"eu-central","country":"DE","load":55,"reality":true,"multihop":true}]`
	if got := invoke(t, bus, bridge.ChGetServers); got != want {
		t.Fatalf("servers:\n got %s\nwant %s", got, want)
	}
	if got := invoke(t, bus, bridge.ChGetCachedServers); got != want {
		t.Fatalf("cached servers:\n got %s\nwant %s", got, want)
	}

	_, bus = newPreview(t, "servers=many")
	var many []map[string]any
	if err := json.Unmarshal([]byte(invoke(t, bus, bridge.ChGetServers)), &many); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(many))
	for i, s := range many {
		ids[i] = s["id"].(string)
	}
	wantIDs := []string{"us-east-1", "eu-west-1", "eu-west-2", "eu-central-2",
		"us-west-1", "us-west-2", "ca-east-1", "fr-par-1", "es-mad-1", "ch-zrh-1", "se-sto-1",
		"pl-waw-1", "jp-tyo-1", "jp-tyo-2", "sg-sin-1", "au-syd-1", "br-sao-1"}
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("ids = %v", ids)
	}
	last := many[len(many)-1]
	if last["name"] != "São Paulo" || last["load"] != 58.0 {
		t.Fatalf("last = %v", last)
	}
	zrh := many[9]
	if zrh["multihop"] != true {
		t.Fatalf("zurich = %v", zrh)
	}
	if _, ok := zrh["reality"]; ok {
		t.Fatalf("zurich has reality: %v", zrh)
	}
}

func TestAuthFlow(t *testing.T) {
	p, bus := newPreview(t, "auth=0")
	if got := invoke(t, bus, bridge.ChAuthGetState); got != `{"authenticated":false,"user":null}` {
		t.Fatalf("initial state %s", got)
	}
	if got := invoke(t, bus, bridge.ChAuthLogin, "ABCDEFGHJKMNPQRS"); got != `{"authenticated":true,"user":{"email":"","name":""}}` {
		t.Fatalf("login %s", got)
	}
	if got := invoke(t, bus, bridge.ChAuthGetState); got != `{"authenticated":true,"user":{"email":"","name":""},"signInMethod":"accountNumber"}` {
		t.Fatalf("state after login %s", got)
	}
	if got := invoke(t, bus, bridge.ChAuthLogout); got != "null" {
		t.Fatalf("logout %s", got)
	}
	if got := invoke(t, bus, bridge.ChAuthGetState); got != `{"authenticated":false,"user":null}` {
		t.Fatalf("state after logout %s", got)
	}
	if got := invoke(t, bus, bridge.ChAuthBrowserSignInCode, "297264"); got != `{"authenticated":true,"user":{"email":"","name":""},"signInMethod":"browser"}` {
		t.Fatalf("browser code %s", got)
	}
	if got := invoke(t, bus, bridge.ChAuthGetState); !strings.Contains(got, `"authenticated":true`) {
		t.Fatalf("state after browser code %s", got)
	}

	calls := p.Calls()
	wantMethods := []string{"getAuthState", "login", "getAuthState", "logout", "getAuthState", "submitBrowserSignInCode", "getAuthState"}
	if len(calls) != len(wantMethods) {
		t.Fatalf("calls = %v", calls)
	}
	for i, c := range calls {
		if c.API != "pangeaApi" || c.Method != wantMethods[i] {
			t.Fatalf("call %d = %+v", i, c)
		}
	}
	if len(calls[1].Args) != 1 || string(calls[1].Args[0]) != `"ABCDEFGHJKMNPQRS"` {
		t.Fatalf("login args = %s", calls[1].Args)
	}

	_, bus = newPreview(t, "signin=browser")
	if got := invoke(t, bus, bridge.ChAuthGetState); got != `{"authenticated":true,"user":{"email":"","name":""},"signInMethod":"browser"}` {
		t.Fatalf("browser state %s", got)
	}
	if got := invoke(t, bus, bridge.ChGetAccountNumber); got != `{"kind":"browser"}` {
		t.Fatalf("browser account number %s", got)
	}
}

func TestLoginFail(t *testing.T) {
	_, bus := newPreview(t, "auth=0&login=fail")
	if got := invoke(t, bus, bridge.ChAuthLogin, "x"); got != `{"authenticated":false,"user":null,"error":"INVALID_ACCOUNT_NUMBER"}` {
		t.Fatalf("login %s", got)
	}
	if got := invoke(t, bus, bridge.ChAuthGetState); got != `{"authenticated":false,"user":null}` {
		t.Fatalf("state %s", got)
	}
}

func TestLoginLimit(t *testing.T) {
	_, bus := newPreview(t, "auth=0&login=limit")
	if got := invoke(t, bus, bridge.ChAuthLogin, "x"); got != `{"authenticated":false,"user":null,"error":"DEVICE_LIMIT_REACHED"}` {
		t.Fatalf("login %s", got)
	}
}

// mock-bridge.js: ?devices=<n> names that many devices, this one first,
// createdAt `2026-0${9 - i}-1${i}T12:00:00Z`.
func TestDevices(t *testing.T) {
	_, bus := newPreview(t, "devices=3")
	want := `[{"id":"dev-1","friendlyName":"Swift Fox","createdAt":"2026-09-10T12:00:00Z","status":"active","isCurrentDevice":true},` +
		`{"id":"dev-2","friendlyName":"Calm Owl","createdAt":"2026-08-11T12:00:00Z","status":"active","isCurrentDevice":false},` +
		`{"id":"dev-3","friendlyName":"Iron Stag","createdAt":"2026-07-12T12:00:00Z","status":"active","isCurrentDevice":false}]`
	if got := invoke(t, bus, bridge.ChListDevices); got != want {
		t.Fatalf("devices=3 %s", got)
	}
	for q, n := range map[string]int{"devices=9": 5, "devices=-2": 3, "devices=x": 0, "devices=2.7": 2} {
		_, bus := newPreview(t, q)
		var got []json.RawMessage
		if err := json.Unmarshal([]byte(invoke(t, bus, bridge.ChListDevices)), &got); err != nil || len(got) != n {
			t.Errorf("%s: %d devices (%v), want %d", q, len(got), err, n)
		}
	}
}

// ?logs=1: six lines from Date.UTC(2026, 10, 6, 9, 41, i * 7), filtered by since.
func TestLogs(t *testing.T) {
	_, bus := newPreview(t, "logs=1")
	var all []struct {
		TS    int64  `json:"ts"`
		Level string `json:"level"`
		Msg   string `json:"msg"`
	}
	if err := json.Unmarshal([]byte(invoke(t, bus, bridge.ChGetLogs, 0)), &all); err != nil {
		t.Fatal(err)
	}
	if len(all) != 6 || all[0].TS != 1793958060000 || all[5].TS != 1793958095000 || all[4].Level != "error" {
		t.Fatalf("logs %+v", all)
	}
	if got := invoke(t, bus, bridge.ChGetLogs, 1793958088000); !strings.HasPrefix(got, `[{"ts":1793958088000,"level":"error","source":"dns",`) {
		t.Fatalf("since %s", got)
	}
	if got := invoke(t, bus, bridge.ChGetLogs, 1793958095001); got != `[]` {
		t.Fatalf("after the last %s", got)
	}
}

func TestUpdatePushes(t *testing.T) {
	for q, want := range map[string][]LoadPush{
		"":                 {},
		"update=available": {{Channel: bridge.ChUpdateAvailable, Payload: json.RawMessage(`{"version":"0.12.0"}`), DelayMs: 400}},
		"update=progress": {
			{Channel: bridge.ChUpdateAvailable, Payload: json.RawMessage(`{"version":"0.12.0"}`), DelayMs: 400},
			{Channel: bridge.ChUpdateProgress, Payload: json.RawMessage(`{"percent":42,"phase":"downloading"}`), DelayMs: 900},
		},
	} {
		p, _ := newPreview(t, q)
		if len(p.Pushes) != len(want) || (len(want) > 0 && !reflect.DeepEqual(p.Pushes, want)) {
			t.Errorf("%q: pushes %+v, want %+v", q, p.Pushes, want)
		}
	}
}

func TestListedAnswers(t *testing.T) {
	_, bus := newPreview(t, "lang=de&transport=reality")
	for ch, want := range map[string]string{
		bridge.ChGetLocale:                  `"de"`,
		bridge.ChGetPreferredTransport:      `"reality"`,
		bridge.ChGetAccountNumber:           `{"kind":"number","value":"ABCD-EFGH-JKMN-PQRS"}`,
		bridge.ChGetHubStatus:               `{"methods":{"directIp":true,"reality":true,"shadowsocks":true,"fronted":true,"normal":true},"active":"directIp","detail":null}`,
		bridge.ChGetMultihop:                `{"enabled":false,"entryServerId":null}`,
		bridge.ChGetLastServer:              `{"lastServerId":"us-east-1","lastProfileId":null,"lastEntryServerId":null}`,
		bridge.ChGetWireguardMtu:            `1280`,
		bridge.ChGetCustomDns:               `[]`,
		bridge.ChGetTransportRace:           `true`,
		bridge.ChGetGamingMode:              `false`,
		bridge.ChGetRememberedAccountNumber: `null`,
		bridge.ChListDevices:                `[]`,
		bridge.ChGetIsPackaged:              `false`,
		bridge.ChGetDoh:                     `true`,
		bridge.ChGetSplitTunnel:             `null`,
		bridge.ChGetConfig:                  `{"profiles":[]}`,
		bridge.ChGetLogs:                    `[]`,
		bridge.ChGetAppVersion:              `"0.0.0-preview"`,
		bridge.ChAuthBrowserSignInStart:     `{"ok":true,"pairingCode":"297 264"}`,
		bridge.ChNeedsAccountSetup:          `false`,
		bridge.ChGetSubscription:            `{"status":"active","entitled":true,"renews":true,"expiresAt":"2026-11-06T12:00:00Z"}`,
		bridge.ChOpenExternal:               `null`,
		bridge.ChOpenLogsFolder:             `true`,
		bridge.ChSendDiagnostics:            `{"ok":true,"reportCode":"PREV-IEW0"}`,
	} {
		if got := invoke(t, bus, ch); got != want {
			t.Errorf("%s = %s, want %s", ch, got, want)
		}
	}
	_, bus = newPreview(t, "")
	if got := invoke(t, bus, bridge.ChGetLocale); got != `"en"` {
		t.Errorf("default locale %s", got)
	}
	if got := invoke(t, bus, bridge.ChGetPreferredTransport); got != `"auto"` {
		t.Errorf("default transport %s", got)
	}
}

func TestFallbacks(t *testing.T) {
	_, bus := newPreview(t, "")
	for ch, want := range map[string]string{
		bridge.ChGetAllowLan:            `false`,
		bridge.ChGetPostQuantum:         `false`,
		bridge.ChSplitTunnelGetIcons:    `false`, // getSplitTunnelIcons: the method name decides
		bridge.ChSplitTunnelListApps:    `{"ok":true}`,
		bridge.ChAuthBrowserSignInRetry: `{"ok":true}`,
		bridge.ChCheckForUpdates:        `{"ok":true}`,
		bridge.ChDownloadAppUpdate:      `{"ok":true}`,
		bridge.ChCancelConnect:          `{"ok":true}`,
		bridge.ChConnect:                `{"ok":true}`,
		bridge.ChSetLocale:              `{"ok":true}`,
	} {
		if got := invoke(t, bus, ch); got != want {
			t.Errorf("%s = %s, want %s", ch, got, want)
		}
	}
}

func TestCallLog(t *testing.T) {
	p, bus := newPreview(t, "")
	invoke(t, bus, bridge.ChDownloadAppUpdate)
	invoke(t, bus, bridge.ChOpenExternal, "https://example.com")
	invoke(t, bus, bridge.ChOpenLogsFolder)
	invoke(t, bus, bridge.ChSendDiagnostics, "note")
	invoke(t, bus, bridge.ChRestartDaemon)
	want := []Call{
		{API: "autoUpdater", Method: "downloadUpdate", Args: []json.RawMessage{}},
		{API: "window", Method: "openExternal", Args: []json.RawMessage{json.RawMessage(`"https://example.com"`)}},
		{API: "daemonApi", Method: "restartDaemon", Args: []json.RawMessage{}},
	}
	if got := p.Calls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %+v", got)
	}
}

func TestDaemonDown(t *testing.T) {
	_, bus := newPreview(t, "daemon=down")
	_, err := bus.Invoke(context.Background(), bridge.ChGetStatus)
	var re *bridge.RemoteError
	if !errors.As(err, &re) || err.Error() != "Error invoking remote method 'daemon:getStatus': Error: daemon unavailable" {
		t.Fatalf("err = %v", err)
	}
	if got := invoke(t, bus, bridge.ChNeedsAccountSetup); got != "false" {
		t.Fatalf("needsAccountSetup %s", got)
	}

	_, bus = newPreview(t, "daemon=setup")
	if _, err := bus.Invoke(context.Background(), bridge.ChGetStatus); err == nil {
		t.Fatal("daemon=setup status resolved")
	}
	if got := invoke(t, bus, bridge.ChNeedsAccountSetup); got != "true" {
		t.Fatalf("needsAccountSetup %s", got)
	}
}

func TestParse(t *testing.T) {
	p, err := Parse("?theme=dark&region=ledger&login=browser&platform=win32")
	if err != nil {
		t.Fatal(err)
	}
	if p.Platform != "win32" {
		t.Errorf("platform %q", p.Platform)
	}
	if !reflect.DeepEqual(p.Storage, map[string]string{"pangea-vpn-theme": "dark", "pangea-vpn-region-style": "ledger"}) {
		t.Errorf("storage %v", p.Storage)
	}
	if !reflect.DeepEqual(p.LoadClicks, []LoadClick{{ID: "browserSignInBtn", DelayMs: 300}}) {
		t.Errorf("load clicks %v", p.LoadClicks)
	}

	p, _ = Parse("")
	if p.Platform != "darwin" || len(p.Storage) != 0 || p.LoadClicks != nil {
		t.Errorf("defaults: %+v", p)
	}

	// URLSearchParams decoding: "+" is a space, bad escapes stay literal.
	p, _ = Parse("lang=a+b%20c&x=%zz&state=%E2%9C%93&lang=second")
	if got := p.Query.Get("lang"); got != "a b c" {
		t.Errorf("lang %q", got)
	}
	if got := p.Query.Get("x"); got != "%zz" {
		t.Errorf("x %q", got)
	}
	if got := p.Query.Get("state"); got != "✓" {
		t.Errorf("state %q", got)
	}
}

func TestSetSubAndLatency(t *testing.T) {
	p, bus := newPreview(t, "sub=none")
	if got := invoke(t, bus, bridge.ChGetSubscription); got != "null" {
		t.Fatalf("none = %s", got)
	}
	p.SetSub("expired")
	if got := invoke(t, bus, bridge.ChGetSubscription); got != `{"status":"active","entitled":false,"renews":false,"expiresAt":"2026-10-06T12:00:00Z"}` {
		t.Fatalf("expired = %s", got)
	}
	p.SetSub("bogus")
	if got := invoke(t, bus, bridge.ChGetSubscription); got != "null" {
		t.Fatalf("bogus = %s", got)
	}

	_, bus = newPreview(t, "latency=60")
	start := time.Now()
	invoke(t, bus, bridge.ChGetSubscription)
	if d := time.Since(start); d < 60*time.Millisecond {
		t.Fatalf("latency %v", d)
	}
}

func TestLatencyConversion(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"":         0,
		"abc":      0,
		"-5":       0,
		"Infinity": 0,
		" 25 ":     25 * time.Millisecond,
		"1.9":      1 * time.Millisecond,
		"0x10":     16 * time.Millisecond,
		"1e2":      100 * time.Millisecond,
	} {
		if got := latency(in); got != want {
			t.Errorf("latency(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSplitScenario(t *testing.T) {
	_, bus := newPreview(t, "split=off")
	discord := `C:\\Users\\Preview\\AppData\\Local\\Discord\\Update.exe`
	if got, want := invoke(t, bus, bridge.ChGetSplitTunnel),
		`{"enabled":false,"apps":["`+discord+`"],"cidrs":[],"appsSupported":true,"unavailableReason":"","active":false,"pending":false,"cidrsDropped":false}`; got != want {
		t.Fatalf("getSplitTunnel = %s, want %s", got, want)
	}
	if got := invoke(t, bus, bridge.ChSetSplitTunnelEnabled, true); !strings.HasPrefix(got, `{"config":{"enabled":true,`) {
		t.Errorf("setSplitTunnelEnabled = %s", got)
	}
	firefox := `C:\Program Files\Mozilla Firefox\firefox.exe`
	if got := invoke(t, bus, bridge.ChSetSplitTunnelApp, firefox, true); !strings.Contains(got, `"apps":["`+discord+`","C:\\Program Files\\Mozilla Firefox\\firefox.exe"]`) {
		t.Errorf("setSplitTunnelApp on = %s", got)
	}
	if got := invoke(t, bus, bridge.ChSetSplitTunnelApp, strings.ToUpper(firefox), false); !strings.Contains(got, `"apps":["`+discord+`"]`) {
		t.Errorf("setSplitTunnelApp off = %s", got)
	}
	if got := invoke(t, bus, bridge.ChSetSplitTunnelCidrs, "10.0.0.1/8, 192.168.1.5"); !strings.Contains(got, `"cidrs":["10.0.0.0/8","192.168.1.5/32"]`) {
		t.Errorf("setSplitTunnelCidrs = %s", got)
	}
	if got, want := invoke(t, bus, bridge.ChSetSplitTunnelCidrs, "10.0.0.0/8, nope"),
		`{"invalid":[{"field":"cidrs","index":1,"code":"invalid","value":"nope"}],"ok":false}`; got != want {
		t.Errorf("setSplitTunnelCidrs invalid = %s, want %s", got, want)
	}
	if got := invoke(t, bus, bridge.ChSplitTunnelDescribeApps, []string{strings.ToLower(firefox), `C:\nowhere.exe`}); !strings.HasPrefix(got, `[{"id":"lnk:firefox",`) || strings.Count(got, `"id"`) != 1 {
		t.Errorf("describeSplitTunnelApps = %s", got)
	}
	if got := invoke(t, bus, bridge.ChSplitTunnelGetIcons, []string{"lnk:firefox", "steam:730"}); !strings.HasPrefix(got, `[{"icon":"data:image/png;base64,`) || !strings.HasSuffix(got, `{"icon":null,"key":"steam:730"}]`) {
		t.Errorf("getSplitTunnelIcons = %s", got)
	}
	if got := invoke(t, bus, bridge.ChSplitTunnelBrowseApp); !strings.Contains(got, `"name":"Retro"`) {
		t.Errorf("browseSplitTunnelApp = %s", got)
	}
}
