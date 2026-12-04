package vectors

import (
	"strings"
	"testing"
)

func TestTheShellsFindWhatTheyDraw(t *testing.T) {
	s := All()
	for _, name := range []string{"themeToggle", "settings", "menu", "postQuantum", "split", "regionMore", "multihop", "serverRotate", "check", "subpaneBack"} {
		svg, ok := s.Icons[name]
		if !ok || !strings.HasPrefix(svg, "<svg") || !strings.HasSuffix(svg, "</svg>") {
			t.Errorf("icon %q = %.60q", name, svg)
		}
	}
	for _, cc := range []string{"US", "GB", "NL", "DE", "JP"} {
		if s.Flags.Marks[cc] == "" {
			t.Errorf("flag %s missing", cc)
		}
	}
	if !strings.Contains(s.Flags.Globe, "var(--pill-bg)") || s.Flags.ViewBox != "0 0 30 21" {
		t.Errorf("globe/viewBox: %q %q", s.Flags.Globe, s.Flags.ViewBox)
	}
}
