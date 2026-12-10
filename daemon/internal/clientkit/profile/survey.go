package profile

// Port of src/shared/surveyTargets.ts.

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// SurveyTarget is one name for the daemon's POST /diagnostics/survey
// (survey.Target on the daemon side). It marshals with the keys the TS object
// literal had, in its order: Path is where the route sends its upgrade (the
// daemon never reports it), and Websocket asks with a real WebSocket key, as
// the VMess routes send (HTTPUpgrade servers 404 one).
type SurveyTarget struct {
	Label      string
	Dial       string
	Port       any
	ServerName string
	Path       string
	Websocket  bool

	// hasPath: the literal carried a path at all (the CDN control has none).
	hasPath bool
	// nameFirst: serverName was written before the route, as the wss targets
	// spread it (`{label, serverName, ...route}`).
	nameFirst bool
}

// MarshalJSON writes the target as JSON.stringify wrote the TS literal.
func (t SurveyTarget) MarshalJSON() ([]byte, error) {
	o := clientkit.NewOrderedJSObject()
	o.Set("label", t.Label)
	if t.nameFirst {
		o.Set("serverName", t.ServerName)
	}
	o.Set("dial", t.Dial)
	o.Set("port", t.Port)
	if !t.nameFirst {
		o.Set("serverName", t.ServerName)
	}
	if t.hasPath {
		o.Set("path", t.Path)
	}
	if t.Websocket {
		o.Set("websocket", true)
	}
	return json.Marshal(o)
}

// SurveyMaxTargets: the daemon refuses more, as each name costs up to three
// TLS handshakes.
const SurveyMaxTargets = 16

// CDNControlName is a neutral site on the same CDN edge. Asked beside our own
// name, it tells a refusal of our name (a category) from a refusal of the CDN
// itself.
const CDNControlName = "www.cloudflare.com"

// SurveyGroup is one server's targets.
type SurveyGroup struct {
	ServerID any            `json:"serverId"`
	Targets  []SurveyTarget `json:"targets"`
}

// ServerSurveyTargets lists every route of one server that a filter could
// single out by name, built from the same blocks the profile is, so the
// survey asks about exactly what the transports dial. server is the hub's
// entry as decoded JSON.
func ServerSurveyTargets(server any, withControl bool) []SurveyTarget {
	out := []SurveyTarget{}
	rawWSS := jsGet(server, "wss")
	if wss, ok := BuildWSSProfile(rawWSS); ok {
		route := SurveyTarget{Dial: wss.RemoteHost, Port: wss.RemotePort, Path: wss.Path, hasPath: true, Websocket: true, nameFirst: true}
		target := route
		target.Label, target.ServerName = "wss", wss.ServerName
		out = append(out, target)
		for i, name := range altServerNames(jsGet(rawWSS, "altServerNames"), wss.ServerName) {
			alt := route
			alt.Label, alt.ServerName = "wss-alt"+clientkit.JSString(float64(i+1)), name
			out = append(out, alt)
		}
	}
	if rawCDN := jsGet(server, "cdn"); clientkit.JSTruthy(rawCDN) {
		var info CDNServerInfo
		decodeBlock(rawCDN, &info)
		cdn := BuildCDNProfile(info)
		if cdn.RemoteHost != "" && cdn.ServerName != "" {
			out = append(out, SurveyTarget{Label: "cdn", Dial: cdn.RemoteHost, Port: float64(cdn.RemotePort), ServerName: cdn.ServerName, Path: cdn.Path, hasPath: true})
			if cdnws, ok := BuildCDNWSProfile(info); ok && cdnws.ServerName != "" {
				out = append(out, SurveyTarget{Label: "cdnws", Dial: cdnws.RemoteHost, Port: float64(cdnws.RemotePort), ServerName: cdnws.ServerName, Path: cdnws.Path, hasPath: true, Websocket: true})
			}
			if withControl {
				out = append(out, SurveyTarget{Label: "cdn-control", Dial: cdn.RemoteHost, Port: 443.0, ServerName: CDNControlName, Websocket: true})
			}
		}
	}
	return out
}

// decodeBlock reads a hub block into its typed form; fields of the wrong
// type stay zero.
func decodeBlock(v any, into any) {
	text, ok := clientkit.StringifyJSON(v)
	if !ok {
		return
	}
	_ = json.Unmarshal([]byte(text), into)
}

// hostnamePattern is HOSTNAME without its length lookahead (checked apart)
// and without /i: the name is lowercased before it is tested.
var hostnamePattern = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func isHostname(host string) bool {
	return len(host) >= 1 && len(host) <= 253 && hostnamePattern.MatchString(host)
}

func altServerNames(names any, primary string) []string {
	list, ok := names.([]any)
	if !ok {
		return nil
	}
	lowerPrimary := clientkit.JSToLowerCase(primary)
	out := []string{}
	for _, name := range list {
		host := ""
		if s, ok := name.(string); ok {
			host = clientkit.JSToLowerCase(clientkit.JSTrim(s))
		}
		if !isHostname(host) || host == lowerPrimary {
			continue
		}
		seen := false
		for _, have := range out {
			if have == host {
				seen = true
				break
			}
		}
		if !seen {
			out = append(out, host)
		}
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// dialledPattern is /^auto-(.+?)(?:-via-(.+))?$/; a JavaScript dot matches
// anything but a line terminator.
var dialledPattern = regexp.MustCompile(`^auto-([^\n\r\x{2028}\x{2029}]+?)(?:-via-([^\n\r\x{2028}\x{2029}]+))?$`)

// DialledServerID is the server the last session dialled
// ("auto-<exit>-via-<entry>" dials the entry). Not ok is the TS null.
func DialledServerID(profileID string) (string, bool) {
	if profileID == "" {
		return "", false
	}
	m := dialledPattern.FindStringSubmatchIndex(profileID)
	if m == nil {
		return "", false
	}
	if m[4] >= 0 {
		return profileID[m[4]:m[5]], true
	}
	return profileID[m[2]:m[3]], true
}

// PlanSurvey takes the last session's server first, then the first other
// server offering wss when that one doesn't, so a report asks about a direct
// name even from a node without one. One CDN control is enough per survey.
// lastProfileID is "" for the TS null.
func PlanSurvey(servers []any, lastProfileID string) []SurveyGroup {
	chosen := []any{}
	last := -1
	// servers.find((server) => server.id === lastId): with no dialled server
	// lastId is null, which a server whose id is null equals.
	lastID, dialled := DialledServerID(lastProfileID)
	for i, server := range servers {
		id := jsGet(server, "id")
		if text, isString := id.(string); (dialled && isString && text == lastID) || (!dialled && id == nil) {
			last = i
			break
		}
	}
	lastHasWSS := false
	if last >= 0 {
		chosen = append(chosen, servers[last])
		_, lastHasWSS = BuildWSSProfile(jsGet(servers[last], "wss"))
	}
	if !lastHasWSS {
		for i, server := range servers {
			if i == last {
				continue
			}
			if _, ok := BuildWSSProfile(jsGet(server, "wss")); ok {
				chosen = append(chosen, server)
				break
			}
		}
	}
	if len(chosen) == 0 && len(servers) > 0 && clientkit.JSTruthy(servers[0]) {
		chosen = append(chosen, servers[0])
	}

	groups := []SurveyGroup{}
	budget := SurveyMaxTargets
	control := true
	for _, server := range chosen {
		targets := ServerSurveyTargets(server, control)
		if len(targets) > budget {
			targets = targets[:budget]
		}
		for _, target := range targets {
			if target.Label == "cdn-control" {
				control = false
				break
			}
		}
		if len(targets) == 0 {
			continue
		}
		budget -= len(targets)
		groups = append(groups, SurveyGroup{ServerID: jsGet(server, "id"), Targets: targets})
	}
	return groups
}

// FormatSurvey is the report's survey section: one block per server, one line
// per name, in plan order. atMs is the Date the survey was taken at.
func FormatSurvey(groups []SurveyGroup, lines []string, atMs float64) (string, error) {
	at, err := clientkit.JSDateISO(atMs)
	if err != nil {
		return "", err
	}
	out := []string{"survey at " + at + ", asked by the daemon from outside any tunnel"}
	i := 0
	for _, group := range groups {
		out = append(out, clientkit.JSString(group.ServerID)+":")
		for range group.Targets {
			line := "<no answer>"
			if i < len(lines) {
				line = lines[i]
			}
			out = append(out, "  "+line)
			i++
		}
	}
	return strings.Join(out, "\n"), nil
}
