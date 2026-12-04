// Package stylesheet builds the GTK stylesheet for a theme: styles.css's
// design tokens (:root and body[data-theme="light"]) as @define-color, the
// accent from <html>'s --accent-rgb, then the translated rules in
// style.css. It also holds the colours the shell paints by hand (the drift
// map, the brand mark), so cairo and CSS share one table.
//
// It has no GTK dependency, so it builds and tests anywhere.
package stylesheet

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
)

// style.css is the base (tokens' users, the shell, the main and sign-in
// screens); each screen the flow view draws has its own sheet after it,
// in name order.
//
//go:embed *.css
var sheets embed.FS

var rules = func() string {
	names, _ := fs.Glob(sheets, "*.css")
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == "style.css") != (names[j] == "style.css") {
			return names[i] == "style.css"
		}
		return names[i] < names[j]
	})
	var b strings.Builder
	for _, n := range names {
		data, _ := sheets.ReadFile(n)
		fmt.Fprintf(&b, "/* %s */\n%s\n", n, data)
	}
	return b.String()
}()

// RGBA is a colour with alpha, components in 0..1.
type RGBA struct{ R, G, B, A float64 }

func hex(s string) RGBA {
	c, _ := views.ParseHex(s)
	return rgb(c)
}

func rgb(c views.RGB) RGBA {
	return RGBA{float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255, 1}
}

// WithAlpha is the colour at alpha a.
func (c RGBA) WithAlpha(a float64) RGBA { c.A = a; return c }

// CSS is the colour as GTK CSS.
func (c RGBA) CSS() string {
	r, g, b := int(c.R*255+0.5), int(c.G*255+0.5), int(c.B*255+0.5)
	if c.A >= 1 {
		return fmt.Sprintf("rgb(%d,%d,%d)", r, g, b)
	}
	return fmt.Sprintf("rgba(%d,%d,%d,%s)", r, g, b, trim(c.A))
}

func trim(f float64) string {
	s := fmt.Sprintf("%.3f", f)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" {
		return "0"
	}
	return s
}

// Tokens are the theme's colours by GTK name (styles.css's custom
// properties with - as _).
func Tokens(t views.Theme) map[string]RGBA {
	accent := rgb(t.Accent)
	tk := map[string]RGBA{
		// :root, the dark theme
		"bg_base": hex("#141312"), "bg_surface": hex("#1e1c1c"), "bg_elevated": hex("#272424"),
		"border": hex("#332f2f"), "border_subtle": hex("#272424"),
		"text_primary": hex("#fbf9f2"), "text_secondary": hex("#aea299"), "text_muted": hex("#84847c"),
		"accent": accent, "accent_hover": rgb(t.AccentHover),
		"accent_glow": accent.WithAlpha(0.15), "accent_selection": accent.WithAlpha(0.4),
		"accent_text": hex("#fbf9f2"),
		"success":     hex("#10b981"), "success_glow": hex("#10b981").WithAlpha(0.15),
		"warning": hex("#f59e0b"), "warning_glow": hex("#f59e0b").WithAlpha(0.15),
		"danger": hex("#f43f5e"), "danger_hover": hex("#e11d48"),
		"field_bg": hex("#181616"), "field_border": hex("#332f2f"),
		"pill_bg": hex("#272424"), "pill_text": hex("#aea299"), "pill_dot_off": hex("#5a5654"), "pill_dot_on": hex("#10b981"),
		"logs_bg": hex("#100f0e"), "logs_text": hex("#ccc8c0"),
		"btn_ghost_bg": hex("#272424"), "btn_ghost_text": hex("#fbf9f2"), "btn_ghost_hover": hex("#332f2f"),
		"spinner_track": hex("#fbf9f2").WithAlpha(0.12), "spinner_active": hex("#aea299"),
		"shadow_a": hex("#000000").WithAlpha(0.12), "shadow_b": hex("#000000").WithAlpha(0.24),
		// .region-flag's hairline ring; the brand mark (the accent in dark).
		"flag_ring": hex("#ffffff").WithAlpha(0.1), "brand": accent,
	}
	if t.Light {
		for k, v := range map[string]RGBA{
			"bg_base": hex("#fbf9f2"), "bg_surface": hex("#ffffff"), "bg_elevated": hex("#ffffff"),
			"border": hex("#ddd8cf"), "border_subtle": hex("#eee9e0"),
			"text_primary": hex("#1e1c1c"), "text_secondary": hex("#5f5b53"), "text_muted": hex("#6d685f"),
			"accent_glow":  accent.WithAlpha(0.10),
			"success_glow": hex("#10b981").WithAlpha(0.08), "warning_glow": hex("#f59e0b").WithAlpha(0.08),
			"field_bg": hex("#fbf9f2"), "field_border": hex("#ddd8cf"),
			"pill_bg": hex("#f0ece4"), "pill_text": hex("#84847c"), "pill_dot_off": hex("#ccc8c0"),
			"logs_bg": hex("#1e1c1c"), "logs_text": hex("#ddd8cf"),
			"btn_ghost_bg": hex("#f0ece4"), "btn_ghost_text": hex("#1e1c1c"), "btn_ghost_hover": hex("#ddd8cf"),
			"spinner_track": hex("#1e1c1c").WithAlpha(0.12), "spinner_active": hex("#84847c"),
			"shadow_a": hex("#000000").WithAlpha(0.04), "shadow_b": hex("#1a1a1a").WithAlpha(0.06),
			"flag_ring": hex("#000000").WithAlpha(0.12),
			// body[data-theme="light"] .brand-logo: the grey Linux mark.
			"brand": hex("#84847c"),
		} {
			tk[k] = v
		}
	}
	// The current tile's gradient starts at accent / 0.22 over the page;
	// composited here so GTK interpolates between opaque stops.
	tk["tile_current"] = Over(accent.WithAlpha(0.22), tk["bg_base"])
	return tk
}

// Over is c composited over an opaque background.
func Over(c, bg RGBA) RGBA {
	mix := func(f, b float64) float64 { return f*c.A + b*(1-c.A) }
	return RGBA{mix(c.R, bg.R), mix(c.G, bg.G), mix(c.B, bg.B), 1}
}

// CSS is the whole stylesheet for a theme.
func CSS(t views.Theme) string {
	tk := Tokens(t)
	names := make([]string, 0, len(tk))
	for k := range tk {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, k := range names {
		fmt.Fprintf(&b, "@define-color %s %s;\n", k, tk[k].CSS())
	}
	b.WriteString(rules)
	return b.String()
}

// Rules is the static part of the sheet.
func Rules() string { return rules }
