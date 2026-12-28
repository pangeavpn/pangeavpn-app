package api

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	edgeServerA = `{"id":"a","name":"A","region":"r","country":"NL","cloak":{"remoteHost":"45.1.2.3","uid":"u","publicKey":"p"},` +
		`"cdn":{"remoteHost":"a.cdn.example","uuid":"cu","path":"/ws","vmess":{"uuid":"vu","path":"/vm"}}}`
	edgeServerB = `{"id":"b","name":"B","region":"r","country":"NL","cloak":{"remoteHost":"45.1.2.4","uid":"u","publicKey":"p"},` +
		`"cdn":{"remoteHost":"b.cdn.example","uuid":"cu","serverName":"front.b.example"}}`
	// The hub named the edge itself, so nobody needs to look it up.
	edgeServerC = `{"id":"c","name":"C","region":"r","country":"NL","cloak":{"remoteHost":"45.1.2.5","uid":"u","publicKey":"p"},` +
		`"cdn":{"remoteHost":"c.cdn.example","remoteIp":"104.16.3.3","uuid":"cu"}}`

	edgeRegister = `{"kind":"https","target":"203.0.113.9","route":"/api/register","reply":{"status":200,"body":` +
		`{"serverPubkey":"k","assignedIP":"10.0.0.2","dns":"9.9.9.9"%s}}}`
	edgeProbe = `{"kind":"https","target":"203.0.113.9","probe":true,"reply":{"status":200,"body":[]}}`
	edgeDown  = `{"kind":"doh","reply":{"error":"blocked"}}`
)

func edgeAnswer(ips ...string) string {
	replies := make([]string, len(ips))
	for i, ip := range ips {
		replies[i] = fmt.Sprintf(`{"json":{"Status":0,"Answer":[{"name":"x","type":1,"data":%q}]}}`, ip)
	}
	return `{"kind":"doh","target":"1.1.1.1","replies":[` + strings.Join(replies, ",") + `]}`
}

// edgeRun is what a run of Provision asked for and handed on.
type edgeRun struct {
	asked    []string // names looked up over DoH
	kept     []string // what the hook was given to store
	profiles []edgeProfile
}

type edgeProfile struct {
	CDN, CDNWS struct{ RemoteHost, ServerName string }
	Tectonic   struct {
		CDN struct{ Host, Edge string }
	}
	Cloak struct{ RemoteHost string }
}

// provisionEdges plays steps on a client that reaches the hub by address and
// knows servers a, b and c.
func provisionEdges(t *testing.T, registerExtra string, rules []string, steps ...string) edgeRun {
	t.Helper()
	rules = append([]string{edgeProbe, fmt.Sprintf(edgeRegister, registerExtra)}, rules...)
	steps = append([]string{
		`["setLicenseKey","KEY"]`,
		`["setCachedHubIp","203.0.113.9"]`,
		`["setCachedServers",[` + edgeServerA + `,` + edgeServerB + `,` + edgeServerC + `]]`,
	}, steps...)
	var scenario diffScenario
	text := `{"name":"edges","rules":[` + strings.Join(rules, ",") + `],"steps":[` + strings.Join(steps, ",") + `]}`
	if err := json.Unmarshal([]byte(text), &scenario); err != nil {
		t.Fatal(err)
	}
	events, played := replayScenario(t, scenario)
	var run edgeRun
	for _, ev := range events {
		switch {
		case evString(ev, "net") == "doh":
			_, query, _ := strings.Cut(evString(ev, "path"), "name=")
			name, _, _ := strings.Cut(query, "&")
			run.asked = append(run.asked, name)
		case evString(ev, "hook") == "cdnEdges":
			run.kept = append(run.kept, evString(ev, "value"))
		case ev["step"] != nil:
			var index int
			_ = json.Unmarshal(ev["step"], &index)
			if ev["error"] != nil {
				t.Fatalf("step %v: %s", played[index], ev["error"])
			}
			if name := played[index][0]; name == "provision" || name == "provisionCancelled" {
				var p edgeProfile
				if err := json.Unmarshal([]byte(evString(ev, "json")), &p); err != nil {
					t.Fatal(err)
				}
				run.profiles = append(run.profiles, p)
			}
		}
	}
	return run
}

func wantStrings(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: got %q, want %q", what, got, want)
	}
}

// The daemon would ask the network's own resolver for a name, before the
// lock is up. It gets the address, and the name only to say to the edge.
func TestProvision_HandsOverTheEdgeAddress(t *testing.T) {
	run := provisionEdges(t, "", []string{edgeAnswer("104.16.1.1", "104.16.2.2")},
		`["provision","a",""]`, `["provision","b",""]`, `["provision","c",""]`)

	// The other servers' names go along with the first, for a fallback to one
	// of them happens under a lock no lookup gets through.
	wantStrings(t, "asked", run.asked, "a.cdn.example", "b.cdn.example")
	a, b, c := run.profiles[0], run.profiles[1], run.profiles[2]
	if a.CDN.RemoteHost != "104.16.1.1" || a.CDN.ServerName != "a.cdn.example" ||
		a.CDNWS.RemoteHost != "104.16.1.1" || a.CDNWS.ServerName != "a.cdn.example" {
		t.Errorf("server a: %+v", a)
	}
	if b.CDN.RemoteHost != "104.16.2.2" || b.CDN.ServerName != "front.b.example" {
		t.Errorf("server b: %+v", b)
	}
	if c.CDN.RemoteHost != "104.16.3.3" || c.CDN.ServerName != "c.cdn.example" {
		t.Errorf("server c: %+v", c)
	}
	if last := run.kept[len(run.kept)-1]; last !=
		`{"a.cdn.example":{"ip":"104.16.1.1","at":1700000000000},"b.cdn.example":{"ip":"104.16.2.2","at":1700000000000}}` {
		t.Errorf("kept %s", last)
	}
}

func TestProvision_HandsOverTheTectonicEdgeAddress(t *testing.T) {
	run := provisionEdges(t, `,"tectonic":{"node":"45.1.2.3:443","key_id":"k","device_key":"d","cdn":{"host":"t.cdn.example","path":"/t","edge":"edge.example:8443"}}`,
		[]string{edgeAnswer("104.16.3.4")}, `["provision","c",""]`)
	if !slices.Contains(run.asked, "edge.example") {
		t.Errorf("asked %q", run.asked)
	}
	if got := run.profiles[0].Tectonic.CDN; got.Edge != "104.16.3.4:8443" || got.Host != "t.cdn.example" {
		t.Errorf("tectonic: %+v", got)
	}
}

// Behind a lock, or on a network that blocks DoH, the last good address stands in.
func TestProvision_UsesTheLastGoodEdge(t *testing.T) {
	run := provisionEdges(t, "", []string{edgeDown},
		`["setCachedCdnEdges",{"a.cdn.example":{"ip":"104.16.1.1","at":1600000000000}}]`, `["provision","a",""]`)
	if len(run.asked) == 0 {
		t.Error("an old address was not looked up again")
	}
	if got := run.profiles[0].CDN; got.RemoteHost != "104.16.1.1" || got.ServerName != "a.cdn.example" {
		t.Errorf("cdn: %+v", got)
	}
	if len(run.kept) != 0 {
		t.Errorf("kept %q after a failed lookup", run.kept)
	}
}

// With no address at all the profile is what it was before, and soon.
func TestProvision_NoEdgeStopsNothing(t *testing.T) {
	start := time.Now()
	run := provisionEdges(t, "", []string{edgeDown}, `["provision","a",""]`)
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s", took)
	}
	if got := run.profiles[0]; got.CDN.RemoteHost != "a.cdn.example" || got.Cloak.RemoteHost != "45.1.2.3" {
		t.Errorf("profile: %+v", got)
	}
	if slices.Contains(run.asked, "b.cdn.example") {
		t.Error("asked for the next server's name on a network that did not answer the first")
	}
}

func TestProvision_LooksUpNoEdgeWithoutNeed(t *testing.T) {
	fresh := `["setCachedCdnEdges",{"a.cdn.example":{"ip":"104.16.1.1","at":1699999900000},"b.cdn.example":{"ip":"104.16.2.2","at":1699999900000}}]`
	for name, tc := range map[string]struct {
		steps []string
		want  string
	}{
		"DoH is off":       {[]string{`["setDohEnabled",false]`, `["provision","a",""]`}, "a.cdn.example"},
		"moments ago":      {[]string{fresh, `["provision","a",""]`}, "104.16.1.1"},
		"after a sign-out": {[]string{fresh, `["clearCache"]`, `["setDohEnabled",false]`, `["setLicenseKey","KEY"]`, `["setCachedServers",[` + edgeServerA + `]]`, `["provision","a",""]`}, "a.cdn.example"},
	} {
		t.Run(name, func(t *testing.T) {
			run := provisionEdges(t, "", []string{edgeAnswer("104.16.9.9")}, tc.steps...)
			wantStrings(t, "asked", run.asked)
			if got := run.profiles[0].CDN.RemoteHost; got != tc.want {
				t.Errorf("dials %s, want %s", got, tc.want)
			}
		})
	}
}

// An address from an answer or from the settings file gets a permit, so it
// has to be one on the internet.
func TestProvision_RefusesAnEdgeOnTheLAN(t *testing.T) {
	run := provisionEdges(t, "", []string{edgeAnswer("192.168.1.1")},
		`["setCachedCdnEdges",{"a.cdn.example":{"ip":"10.0.0.1","at":1600000000000},"b.cdn.example":7}]`, `["provision","a",""]`)
	if got := run.profiles[0].CDN.RemoteHost; got != "a.cdn.example" {
		t.Errorf("dials %s", got)
	}
	if len(run.kept) != 0 {
		t.Errorf("kept %q", run.kept)
	}
}
