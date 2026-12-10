package daemonclient

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/survey"
)

func surveyedServer(t *testing.T) any {
	t.Helper()
	var server any
	err := json.Unmarshal([]byte(`{
		"id": "au-sydney-1",
		"wss": {"remoteHost": "198.51.100.20", "remotePort": 8443, "serverName": "syd1.node.example",
			"path": "/secret", "uuid": "v", "altServerNames": ["host-1.provider.example"]},
		"cdn": {"remoteHost": "edge.cdn.example", "remoteIp": "203.0.113.5", "uuid": "vless", "path": "/vl",
			"serverName": "sync.cdn.example", "vmess": {"uuid": "vmess", "path": "/vm"}}
	}`), &server)
	if err != nil {
		t.Fatal(err)
	}
	return server
}

// The daemon decodes a survey strictly (no unknown fields, an integer port)
// and validates every target. What the client sends for a real server must
// be a request it takes.
func TestSurveySendsWhatTheDaemonAccepts(t *testing.T) {
	targets := profile.ServerSurveyTargets(surveyedServer(t), true)
	if len(targets) != 5 {
		t.Fatalf("expected wss, its alternate, cdn, cdnws and the control, got %d targets", len(targets))
	}
	c, seen := daemonStub(t, func(r seenRequest) (int, string) {
		if r.url == "/user-roots" {
			return 200, `{"ok":true}`
		}
		return 200, `{"ok":true,"lines":["one","two",3]}`
	})
	lines, err := c.Survey(context.Background(), targets)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(lines, "|"); got != "one|two|3" {
		t.Fatalf("lines: %q", got)
	}
	if len(*seen) != 2 || (*seen)[0].url != "/user-roots" || (*seen)[1].url != "/diagnostics/survey" || (*seen)[1].method != "POST" {
		t.Fatalf("the user's roots go first, then the survey: %+v", *seen)
	}

	// internal/api's handler, as it reads the body.
	var payload struct {
		Targets []survey.Target `json:"targets"`
	}
	decoder := json.NewDecoder(bytes.NewReader([]byte((*seen)[1].body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		t.Fatalf("the daemon would refuse the body: %v\n%s", err, (*seen)[1].body)
	}
	if len(payload.Targets) != len(targets) || len(payload.Targets) > survey.MaxTargets {
		t.Fatalf("%d targets arrived", len(payload.Targets))
	}
	for _, target := range payload.Targets {
		if err := target.Validate(); err != nil {
			t.Errorf("the daemon would refuse %+v: %v", target, err)
		}
	}
	wss := payload.Targets[0]
	if wss.Label != "wss" || wss.Dial != "198.51.100.20" || wss.Port != 8443 || wss.ServerName != "syd1.node.example" || wss.Path != "/secret" || !wss.WebSocket {
		t.Errorf("wss target: %+v", wss)
	}
	control := payload.Targets[4]
	if control.Label != "cdn-control" || control.ServerName != profile.CDNControlName || control.Path != "" {
		t.Errorf("control target: %+v", control)
	}
}

// An older daemon has no survey, and one that answers without lines has none
// to give: the first is an error the caller reports, the second no lines.
func TestSurveyRepliesWithoutLines(t *testing.T) {
	targets := profile.ServerSurveyTargets(surveyedServer(t), false)
	c, _ := daemonStub(t, func(r seenRequest) (int, string) {
		if r.url == "/user-roots" {
			return 404, `not found`
		}
		return 404, `not found`
	})
	if _, err := c.Survey(context.Background(), targets); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("an older daemon: %v", err)
	}
	for _, body := range []string{`{"ok":true}`, `{"ok":true,"lines":null}`, `{"ok":true,"lines":"nope"}`, `{"ok":true,"lines":{}}`} {
		c, _ := daemonStub(t, func(seenRequest) (int, string) { return 200, body })
		lines, err := c.Survey(context.Background(), targets)
		if err != nil || lines == nil || len(lines) != 0 {
			t.Errorf("%s: %v %v", body, lines, err)
		}
	}
}
