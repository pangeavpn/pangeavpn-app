package profile

import (
	"encoding/json"
	"testing"
)

func surveyServers(t *testing.T, text string) []any {
	t.Helper()
	var servers []any
	if err := json.Unmarshal([]byte(text), &servers); err != nil {
		t.Fatal(err)
	}
	return servers
}

// The TS tests cover the plan for well-formed lists. These pin what the TS
// does at its edges, found by running both on random input.
func TestPlanSurveyEdges(t *testing.T) {
	cdn := `{"remoteHost":"edge.cdn.example","uuid":"v"}`
	wss := `{"remoteHost":"198.51.100.20","serverName":"syd1.node.example","uuid":"v"}`

	// servers.find((server) => server.id === lastId): with no dialled server
	// lastId is null, and a server whose id is null is the one found. It has
	// nothing to ask about and no other server offers wss, so the plan is
	// empty; the first server is only a fallback when nothing was chosen.
	servers := surveyServers(t, `[{"id":"a","cdn":`+cdn+`},{"id":null}]`)
	if plan := PlanSurvey(servers, ""); len(plan) != 0 {
		t.Errorf("a null id is the server a null lastId finds: %+v", plan)
	}

	// "auto-" names no server, so the first one is asked about.
	servers = surveyServers(t, `[{"id":"a","cdn":`+cdn+`},{"id":"b","cdn":`+cdn+`}]`)
	plan := PlanSurvey(servers, "auto-")
	if len(plan) != 1 || plan[0].ServerID != "a" {
		t.Errorf("the first server stands in: %+v", plan)
	}

	// A hop dials its entry; the entry has no wss, so the first server that
	// does is asked too, and only the first group carries the CDN control.
	servers = surveyServers(t, `[{"id":"exit","cdn":`+cdn+`},{"id":"entry","cdn":`+cdn+`},{"id":"direct","wss":`+wss+`,"cdn":`+cdn+`}]`)
	plan = PlanSurvey(servers, "auto-exit-via-entry")
	if len(plan) != 2 || plan[0].ServerID != "entry" || plan[1].ServerID != "direct" {
		t.Fatalf("entry then the direct server: %+v", plan)
	}
	controls := 0
	for _, group := range plan {
		for _, target := range group.Targets {
			if target.Label == "cdn-control" {
				controls++
			}
		}
	}
	if controls != 1 {
		t.Errorf("%d CDN controls, want one", controls)
	}
}

func TestDialledServerIDEdges(t *testing.T) {
	for in, want := range map[string]string{
		"auto-a":             "a",
		"auto-a-via-b":       "b",
		"auto-a-via-b-via-c": "b-via-c",
		"auto-a-via-":        "a-via-",
	} {
		if got, ok := DialledServerID(in); !ok || got != want {
			t.Errorf("DialledServerID(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "auto-", "manual", "auto-a\nb", "Auto-a"} {
		if got, ok := DialledServerID(in); ok {
			t.Errorf("DialledServerID(%q) = %q, want none", in, got)
		}
	}
}
