// Command uidump prints the presenter's element tree for a preview query, as
// an indented outline (tag#id.classes [attrs] "text"), for building and
// checking native views against what the presenter sends.
//
//	go run ./cmd/uidump 'state=CONNECTED' [subtree-id] [settle-ms] [click-id,…]
//
// Clicks go to the elements in turn, 500ms apart, before the settle wait.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: uidump <preview-query> [subtree-id] [settle-ms]")
		os.Exit(2)
	}
	settle := 1500
	if len(os.Args) > 3 {
		settle, _ = strconv.Atoi(os.Args[3])
	}
	c := desktopcore.New(desktopcore.Options{DaemonURL: "http://127.0.0.1:1"})
	defer c.Close()
	args, _ := json.Marshal(map[string]any{"platform": platform(), "preview": os.Args[1], "osLocale": "en-US"})
	var start struct {
		OK     bool            `json:"ok"`
		Result dom.Patch       `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(c.Call("ui.start", args), &start); err != nil || !start.OK {
		fmt.Fprintf(os.Stderr, "ui.start failed: %s\n", start.Error)
		os.Exit(1)
	}
	if len(os.Args) > 4 {
		ids := map[string]int64{}
		for _, n := range start.Result.Nodes {
			if n.ID != "" {
				ids[n.ID] = n.NID
			}
		}
		for _, id := range strings.Split(os.Args[4], ",") {
			time.Sleep(500 * time.Millisecond)
			nid, ok := ids[id]
			if !ok {
				// Built after start: look it up in a fresh snapshot.
				var s struct {
					Result dom.Patch `json:"result"`
				}
				_ = json.Unmarshal(c.Call("ui.snapshot", nil), &s)
				for _, n := range s.Result.Nodes {
					if n.ID == id {
						nid = n.NID
					}
				}
			}
			ev, _ := json.Marshal(map[string]any{"type": "click", "nid": nid})
			fmt.Fprintf(os.Stderr, "click %s (nid %d): %s\n", id, nid, c.Call("ui.event", ev))
		}
	}
	time.Sleep(time.Duration(settle) * time.Millisecond)
	var snap struct {
		Result dom.Patch `json:"result"`
	}
	if err := json.Unmarshal(c.Call("ui.snapshot", nil), &snap); err != nil {
		panic(err)
	}
	nodes := map[int64]dom.NodeJSON{}
	root := snap.Result.Root
	for _, n := range snap.Result.Nodes {
		nodes[n.NID] = n
		if len(os.Args) > 2 && n.ID == os.Args[2] {
			root = n.NID
		}
	}
	var walk func(int64, int)
	walk = func(nid int64, depth int) {
		n := nodes[nid]
		pad := strings.Repeat("  ", depth)
		if n.Tag == "#text" {
			if t := strings.TrimSpace(n.Text); t != "" {
				fmt.Printf("%s%q\n", pad, t)
			}
			return
		}
		var b strings.Builder
		b.WriteString(n.Tag)
		if n.ID != "" {
			b.WriteString("#" + n.ID)
		}
		for _, c := range n.Classes {
			b.WriteString("." + c)
		}
		var keys []string
		for k := range n.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.HasPrefix(k, "data-i18n") || k == "aria-label" || k == "title" && n.Tag != "button" {
				continue
			}
			fmt.Fprintf(&b, " [%s=%q]", k, n.Attrs[k])
		}
		if len(n.Style) > 0 {
			fmt.Fprintf(&b, " style=%v", n.Style)
		}
		if n.Hidden {
			b.WriteString(" HIDDEN")
		}
		if n.Disabled {
			b.WriteString(" DISABLED")
		}
		if n.Value != nil {
			fmt.Fprintf(&b, " value=%q", *n.Value)
		}
		if n.Checked != nil {
			fmt.Fprintf(&b, " checked=%v", *n.Checked)
		}
		if n.SVG != nil {
			b.WriteString(" <svg…>")
		}
		fmt.Println(pad + b.String())
		for _, c := range n.Children {
			walk(c, depth+1)
		}
	}
	walk(root, 0)
}

// platform is ui.start's platform: UIDUMP_PLATFORM, or win32.
func platform() string {
	if p := os.Getenv("UIDUMP_PLATFORM"); p != "" {
		return p
	}
	return "win32"
}
