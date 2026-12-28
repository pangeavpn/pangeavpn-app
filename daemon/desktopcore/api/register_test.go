package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// A register that went out may have been acted on, whatever stopped the second try at it. An error that says the
// hub was never reached would have the caller go on with a key the hub has dropped.
func TestRegisterThatWentOutIsUnanswered(t *testing.T) {
	const scenario = `{"name":"lost register","rules":[
		{"kind":"https","target":"203.0.113.9","probe":true,"replies":[{"status":200,"body":[]},{"error":"blocked"}]},
		{"kind":"https","target":"203.0.113.9","reply":{"error":"socket hang up"}}
	],"steps":[
		["setLicenseKey","KEY"],
		["setHubMethods",{"directIp":true,"reality":false,"shadowsocks":false,"fronted":false,"normal":false}],
		["setCachedHubIp","203.0.113.9"],
		["setCachedServers",[` + edgeServerA + `]],
		["listDevices"],
		["provision","a",""]
	]}`
	var sc diffScenario
	if err := json.Unmarshal([]byte(scenario), &sc); err != nil {
		t.Fatal(err)
	}
	events, played := replayScenario(t, sc)
	sent := 0
	for _, ev := range events {
		if strings.Contains(evString(ev, "inner"), `"/api/register"`) {
			sent++
		}
		var index int
		if ev["step"] == nil || json.Unmarshal(ev["step"], &index) != nil || played[index][0] != "provision" {
			continue
		}
		var failure struct{ Name, Message string }
		_ = json.Unmarshal(ev["error"], &failure)
		if failure.Name != "HubRequestUnansweredError" {
			t.Errorf("%+v", failure)
		}
	}
	if sent != 1 {
		t.Errorf("%d registers went out, want 1", sent)
	}
	if t.Failed() {
		for _, ev := range events {
			raw, _ := json.Marshal(ev)
			t.Logf("%s", raw)
		}
	}
}
