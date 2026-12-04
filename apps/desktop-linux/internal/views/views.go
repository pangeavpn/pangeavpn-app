// Package views reads screen state off the presenter's element tree:
// every field is one element of index.html as index.ts left it, so a native
// view shows what the renderer would, with no rules of its own. Where
// styles.css transforms text (text-transform: uppercase), the view state
// carries the transformed text, since GTK CSS cannot.
//
// It has no GTK dependency, so it builds and tests anywhere.
package views

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// Theme is what index.ts set on <html> and <body>: the theme, the accent
// (applyAccent writes --accent-rgb and --accent-hover), the text direction,
// the language and the region style.
type Theme struct {
	Light       bool
	Accent      RGB
	AccentHover RGB
	RTL         bool
	Lang        string
	RegionStyle string
}

// RGB is a colour.
type RGB struct{ R, G, B uint8 }

// DefaultAccent is terra, styles.css's :root --accent-rgb / --accent-hover.
var (
	DefaultAccent      = RGB{195, 86, 43}
	DefaultAccentHover = RGB{0xa8, 0x4a, 0x25}
)

// ThemeOf reads the theme off <html>.
func ThemeOf(d *uitree.Document) Theme {
	t := Theme{Accent: DefaultAccent, AccentHover: DefaultAccentHover, Lang: "en", RegionStyle: "tiles"}
	html := d.Root()
	if html == nil {
		return t
	}
	t.Light = html.Attr("data-theme") == "light"
	if b := d.Body(); b != nil && b.HasAttr("data-theme") {
		t.Light = b.Attr("data-theme") == "light"
	}
	if c, ok := ParseRGBTriple(html.CSS("--accent-rgb")); ok {
		t.Accent = c
	}
	if c, ok := ParseHex(html.CSS("--accent-hover")); ok {
		t.AccentHover = c
	}
	t.RTL = html.Attr("dir") == "rtl"
	if l := html.Attr("lang"); l != "" {
		t.Lang = l
	}
	if s := html.Attr("data-region-style"); s != "" {
		t.RegionStyle = s
	}
	return t
}

// ParseRGBTriple reads "195 86 43", the form accentThemes.ts writes.
func ParseRGBTriple(s string) (RGB, bool) {
	f := strings.Fields(strings.ReplaceAll(s, ",", " "))
	if len(f) != 3 {
		return RGB{}, false
	}
	var c [3]uint8
	for i, p := range f {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return RGB{}, false
		}
		c[i] = uint8(n)
	}
	return RGB{c[0], c[1], c[2]}, true
}

// ParseHex reads "#a84a25" or "#abc".
func ParseHex(s string) (RGB, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return RGB{}, false
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return RGB{}, false
	}
	return RGB{uint8(n >> 16), uint8(n >> 8), uint8(n)}, true
}

// Hex is the colour as "#rrggbb".
func (c RGB) Hex() string {
	const digits = "0123456789abcdef"
	b := []byte{'#', 0, 0, 0, 0, 0, 0}
	for i, v := range []uint8{c.R, c.G, c.B} {
		b[1+2*i] = digits[v>>4]
		b[2+2*i] = digits[v&15]
	}
	return string(b)
}

// Button is a <button> as the view needs it.
type Button struct {
	Label   string
	Title   string
	Shown   bool
	Enabled bool
	// Pressed is aria-pressed="true"; Expanded is aria-expanded="true".
	Pressed  bool
	Expanded bool
}

// Run is a piece of inline text; Strong is a <strong> (or <b>) run.
type Run struct {
	Text   string
	Strong bool
}

// Plain joins runs into their text.
func Plain(runs []Run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

// reader reads elements by id, tolerating any of them missing.
type reader struct{ d *uitree.Document }

func (r reader) node(id string) *uitree.Node { return r.d.Get(id) }

// text is the element's text with HTML's whitespace collapsing.
func (r reader) text(id string) string {
	if n := r.d.Get(id); n != nil {
		return n.TrimmedText()
	}
	return ""
}

// shown reports the element present and not hidden itself.
func (r reader) shown(id string) bool {
	n := r.d.Get(id)
	return n != nil && !n.Hidden && n.CSS("display") != "none"
}

func (r reader) button(id string) Button { return ButtonOf(r.d.Get(id)) }

// ButtonOf reads a button element.
func ButtonOf(n *uitree.Node) Button {
	if n == nil {
		return Button{}
	}
	return Button{
		Label:    n.TrimmedText(),
		Title:    n.Attr("title"),
		Shown:    !n.Hidden && n.CSS("display") != "none",
		Enabled:  !n.Disabled,
		Pressed:  n.Attr("aria-pressed") == "true",
		Expanded: n.Attr("aria-expanded") == "true",
	}
}

// Runs reads inline content: text nodes and <strong>/<b> children, with
// HTML's whitespace collapsing across the runs and the ends trimmed.
func Runs(n *uitree.Node) []Run {
	if n == nil {
		return nil
	}
	var raw []Run
	var walk func(x *uitree.Node, strong bool)
	walk = func(x *uitree.Node, strong bool) {
		for _, c := range x.Children() {
			switch {
			case c.IsText():
				raw = append(raw, Run{Text: c.Text, Strong: strong})
			case c.Tag == "br":
				raw = append(raw, Run{Text: "\n", Strong: strong})
			default:
				walk(c, strong || c.Tag == "strong" || c.Tag == "b")
			}
		}
	}
	walk(n, false)
	// Collapse whitespace across run boundaries: a space after a space
	// (even in the next run) disappears.
	var out []Run
	prevSpace := true // leading whitespace is dropped
	for _, r := range raw {
		var b strings.Builder
		for _, ch := range r.Text {
			if ch == '\n' && r.Text == "\n" {
				b.WriteRune('\n')
				prevSpace = true
				continue
			}
			if unicode.IsSpace(ch) {
				if !prevSpace {
					b.WriteRune(' ')
				}
				prevSpace = true
				continue
			}
			b.WriteRune(ch)
			prevSpace = false
		}
		if b.Len() > 0 {
			if len(out) > 0 && out[len(out)-1].Strong == r.Strong {
				out[len(out)-1].Text += b.String()
			} else {
				out = append(out, Run{Text: b.String(), Strong: r.Strong})
			}
		}
	}
	// Trailing whitespace is dropped.
	for len(out) > 0 {
		last := &out[len(out)-1]
		last.Text = strings.TrimRight(last.Text, " ")
		if last.Text != "" {
			break
		}
		out = out[:len(out)-1]
	}
	return out
}

// Upper is CSS text-transform: uppercase.
func Upper(s string) string { return strings.ToUpper(s) }
