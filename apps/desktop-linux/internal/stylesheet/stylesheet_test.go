package stylesheet

import (
	"regexp"
	"strings"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
)

// Every @colour the rules use is defined, in both themes.
func TestEveryColourIsDefined(t *testing.T) {
	used := regexp.MustCompile(`@([a-z_]+)`).FindAllStringSubmatch(Rules(), -1)
	for _, light := range []bool{false, true} {
		tk := Tokens(views.Theme{Light: light, Accent: views.DefaultAccent, AccentHover: views.DefaultAccentHover})
		for _, m := range used {
			if m[1] == "keyframes" {
				continue
			}
			if _, ok := tk[m[1]]; !ok {
				t.Errorf("light=%v: @%s is not defined", light, m[1])
			}
		}
	}
}

func TestBracesBalance(t *testing.T) {
	if strings.Count(Rules(), "{") != strings.Count(Rules(), "}") {
		t.Fatal("unbalanced braces")
	}
	// GTK CSS has no var(), calc() or rem: a pasted rule would be dropped.
	for _, bad := range []string{"var(", "calc(", "rem;", "color-mix("} {
		if strings.Contains(Rules(), bad) {
			t.Errorf("rules use %q", bad)
		}
	}
}

func TestThemesAndAccent(t *testing.T) {
	ocean := views.RGB{R: 43, G: 123, B: 195}
	dark := CSS(views.Theme{Accent: ocean, AccentHover: views.DefaultAccentHover})
	light := CSS(views.Theme{Light: true, Accent: ocean, AccentHover: views.DefaultAccentHover})
	for _, want := range []string{"@define-color accent rgb(43,123,195);", "@define-color bg_base rgb(20,19,18);", "@define-color accent_glow rgba(43,123,195,0.15);"} {
		if !strings.Contains(dark, want) {
			t.Errorf("dark lacks %q", want)
		}
	}
	for _, want := range []string{"@define-color bg_base rgb(251,249,242);", "@define-color accent_glow rgba(43,123,195,0.1);", "@define-color brand rgb(132,132,124);"} {
		if !strings.Contains(light, want) {
			t.Errorf("light lacks %q", want)
		}
	}
}

// The current tile's first stop is the renderer's accent / 0.22 as it
// lands on the page: (195, 86, 43) over #fbf9f2 is (238.7, 213.1, 198.2).
func TestTileCurrentIsCompositedOverTheBase(t *testing.T) {
	tk := Tokens(views.Theme{Light: true, Accent: views.DefaultAccent, AccentHover: views.DefaultAccentHover})
	if got := tk["tile_current"].CSS(); got != "rgb(239,213,198)" {
		t.Errorf("light tile_current = %s", got)
	}
	tk = Tokens(views.Theme{Accent: views.DefaultAccent, AccentHover: views.DefaultAccentHover})
	if got := tk["tile_current"].CSS(); got != "rgb(59,34,24)" {
		t.Errorf("dark tile_current = %s", got)
	}
}
