package desktopcore

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// The presenter host end to end, on the real clock with the async bridge:
// ui.start in preview mode, patches as events, input through ui.event.
func TestUIHostPreview(t *testing.T) {
	c := New(Options{})
	defer c.Close()

	var start struct {
		OK     bool      `json:"ok"`
		Result dom.Patch `json:"result"`
	}
	raw := c.Call("ui.start", []byte(`{"platform":"win32","preview":"state=CONNECTED","osLocale":"en-US"}`))
	if err := json.Unmarshal(raw, &start); err != nil || !start.OK {
		t.Fatalf("ui.start: %s", raw)
	}
	nidOf := func(p dom.Patch, id string) int64 {
		for _, n := range p.Nodes {
			if n.ID == id {
				return n.NID
			}
		}
		return 0
	}
	menuBtn, menu := nidOf(start.Result, "menuBtn"), nidOf(start.Result, "menuDropdown")
	if menuBtn == 0 || menu == 0 {
		t.Fatal("snapshot lacks #menuBtn/#menuDropdown")
	}

	// waitFor drains events until one patch carries node nid matching ok.
	waitFor := func(what string, nid int64, ok func(dom.NodeJSON) bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			ev := c.NextEvent(200 * time.Millisecond)
			if ev == nil {
				continue
			}
			var e struct {
				Type string    `json:"type"`
				Data dom.Patch `json:"data"`
			}
			if json.Unmarshal(ev, &e) != nil || e.Type != "ui.patch" {
				continue
			}
			for _, n := range e.Data.Nodes {
				if n.NID == nid && ok(n) {
					return
				}
			}
		}
		t.Fatalf("timed out waiting for %s", what)
	}

	// init() runs against the mock: the connected hero headline appears.
	headline := nidOf(start.Result, "heroHeadline")
	waitFor("connected headline", headline, func(n dom.NodeJSON) bool { return true })

	reply := c.Call("ui.event", []byte(`{"type":"click","nid":`+jsonInt(menuBtn)+`}`))
	if !strings.Contains(string(reply), `"ok":true`) {
		t.Fatalf("ui.event: %s", reply)
	}
	waitFor("menu open", menu, func(n dom.NodeJSON) bool { return slices.Contains(n.Classes, "open") })

	if r := c.Call("ui.event", []byte(`{"type":"click","nid":999999}`)); !strings.Contains(string(r), "bad_arguments") {
		t.Fatalf("unknown nid: %s", r)
	}
	if r := c.Call("ui.stop", nil); !strings.Contains(string(r), `"ok":true`) {
		t.Fatalf("ui.stop: %s", r)
	}
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
