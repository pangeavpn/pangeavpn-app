package a11y

import (
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// Announcement is what a live region gained: text a screen reader speaks
// without the focus moving. Assertive is aria-live="assertive" (and
// role="alert"), which interrupts; the rest wait their turn.
type Announcement struct {
	Text      string
	Assertive bool
}

// Live follows the document's live regions (aria-live, and the roles that
// imply it: status, log, alert) from one patch to the next and reports the
// text each gained, as a browser does for the default aria-relevant
// ("additions text"): an element whose text is new or changed is announced,
// one that emptied or left is not, nor is one drawn again with the words it
// had. The zero value is ready to use.
type Live struct {
	// regions is each region's content when last seen: its text-bearing
	// elements by nid.
	regions map[int64]map[int64]string
	primed  bool
}

type politeness int8

const (
	off politeness = iota
	polite
	assertive
)

func politenessOf(n *uitree.Node) politeness {
	switch n.Attr("aria-live") {
	case "polite":
		return polite
	case "assertive":
		return assertive
	case "off":
		return off
	}
	for _, name := range strings.Fields(strings.ToLower(n.Attr("role"))) {
		switch name {
		case "alert":
			return assertive
		case "status", "log":
			return polite
		}
	}
	return off
}

// unrendered reports an element assistive technology does not see: not
// rendered, or aria-hidden.
func unrendered(n *uitree.Node) bool {
	return n.Hidden || n.CSS("display") == "none" || n.Attr("aria-hidden") == "true"
}

type segment struct {
	nid  int64
	text string
}

// segments are a region's text-bearing elements in document order: each
// element with text of its own, whole, and each labelled one (an icon with
// an aria-label) as its label. A live region inside is its own.
func segments(region *uitree.Node) []segment {
	var out []segment
	var visit func(n *uitree.Node)
	visit = func(n *uitree.Node) {
		for _, c := range n.Children() {
			if c.IsText() {
				continue
			}
			switch c.Tag {
			case "input", "select", "textarea", "svg":
				continue
			}
			if unrendered(c) || politenessOf(c) != off {
				continue
			}
			if l := uitree.CollapseSpace(c.Attr("aria-label")); l != "" {
				out = append(out, segment{c.NID, l})
				continue
			}
			if !own(&out, c) {
				visit(c)
			}
		}
	}
	if !own(&out, region) {
		visit(region)
	}
	return out
}

// own adds n as a segment when it has text of its own (a text node child
// that is not blank), and reports whether it did.
func own(out *[]segment, n *uitree.Node) bool {
	for _, c := range n.Children() {
		if c.IsText() && strings.TrimSpace(c.Text) != "" {
			if t := text(n, true); t != "" {
				*out = append(*out, segment{n.NID, t})
			}
			return true
		}
	}
	return false
}

// Update takes the document after a snapshot (replaced) or a patch and
// returns what to announce, in document order. A snapshot announces
// nothing: it is the page as loaded. Nor does a region that came into view
// because something around it did (a dialog opening): only its own content
// changing, or the region itself being revealed, speaks.
func (l *Live) Update(d *uitree.Document, replaced bool) []Announcement {
	next := map[int64]map[int64]string{}
	var out []Announcement
	quiet := replaced || !l.primed
	var walk func(n *uitree.Node, covered bool)
	walk = func(n *uitree.Node, covered bool) {
		hidden := unrendered(n)
		if p := politenessOf(n); p != off {
			cur := map[int64]string{}
			var changed []string
			if !hidden {
				prev := l.regions[n.NID]
				segs := segments(n)
				// Text the region already held under an element that is gone:
				// the same words drawn again (innerHTML set anew) are not news.
				gone := map[string]int{}
				for _, t := range prev {
					gone[t]++
				}
				for _, s := range segs {
					cur[s.nid] = s.text
					if prev[s.nid] == s.text {
						gone[s.text]--
					}
				}
				for _, s := range segs {
					switch {
					case prev[s.nid] == s.text:
					case gone[s.text] > 0:
						gone[s.text]--
					default:
						changed = append(changed, s.text)
					}
				}
			}
			// A hidden region is remembered empty, so what it holds when it
			// is revealed is new; one under something hidden is remembered
			// as it is, so opening what covers it says nothing.
			next[n.NID] = cur
			if len(changed) > 0 && !covered && !quiet {
				out = append(out, Announcement{Text: strings.Join(changed, " "), Assertive: p == assertive})
			}
		}
		for _, c := range n.Elements() {
			walk(c, covered || hidden)
		}
	}
	if d != nil {
		if root := d.Root(); root != nil {
			walk(root, false)
		}
	}
	l.regions, l.primed = next, true
	return out
}
