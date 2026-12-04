package i18n

import (
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// testdata/t.json is the renderer's own t() output: for every locale, every
// key with a placeholder or plural form, called through
// apps/desktop/src/renderer/i18n/index.ts under Node with counts that hit
// each CLDR category (and a string count, and none). Regenerate it when the
// catalogues change; scripts/export-i18n.mjs --check catches a stale JSON.
func TestTMatchesTheRenderer(t *testing.T) {
	raw, err := os.ReadFile("testdata/t.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Locale Locale
		Key    string
		Params map[string]any
		Want   string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 100 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		if got := T(c.Locale, c.Key, c.Params); got != c.Want {
			t.Errorf("T(%s, %s, %v) = %q, want %q", c.Locale, c.Key, c.Params, got, c.Want)
		}
	}
}

// Intl.PluralRules(locale).select(n) in Node, for
// 0 1 2 3 4 5 10 11 12 14 15 21 22 25 100 101 102 103 111 112 1e6 2e6 1.5 0.5 2.5.
func TestPluralCategoryMatchesIntl(t *testing.T) {
	inputs := []float64{0, 1, 2, 3, 4, 5, 10, 11, 12, 14, 15, 21, 22, 25, 100, 101, 102, 103, 111, 112, 1000000, 2000000, 1.5, 0.5, 2.5}
	want := map[Locale]string{
		"en": "other one other other other other other other other other other other other other other other other other other other other other other other other",
		"es": "other one other other other other other other other other other other other other other other other other other other many many other other other",
		"fr": "one one other other other other other other other other other other other other other other other other other other many many one one other",
		"ru": "many one few few few many many many many many many one few many many one few few many many many many other other other",
		"uk": "many one few few few many many many many many many one few many many one few few many many many many other other other",
		"zh": "other other other other other other other other other other other other other other other other other other other other other other other other other",
		"ar": "zero one two few few few few many many many many many many many other other other few many many other other other other other",
		"fa": "one one other other other other other other other other other other other other other other other other other other other other other one other",
	}
	for locale, line := range want {
		expected := strings.Fields(line)
		for i, n := range inputs {
			if got := PluralCategory(locale, n); string(got) != expected[i] {
				t.Errorf("PluralCategory(%s, %v) = %s, want %s", locale, n, got, expected[i])
			}
		}
	}
}

var placeholderName = regexp.MustCompile(`\{(\w+)\}`)

func placeholders(s string) []string {
	set := map[string]bool{}
	for _, m := range placeholderName.FindAllStringSubmatch(s, -1) {
		set[m[1]] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The checks apps/desktop/scripts/verify-i18n.mjs makes, on the catalogues
// the native shells actually load.
func TestCataloguesAreComplete(t *testing.T) {
	check := func(name string, cats map[Locale]map[string]string) {
		en := cats[DefaultLocale]
		if len(en) == 0 {
			t.Fatalf("%s: no English catalogue", name)
		}
		for _, l := range Locales {
			cat, ok := cats[l.Code]
			if !ok {
				t.Errorf("%s: missing locale %s", name, l.Code)
				continue
			}
			for k := range en {
				if _, ok := cat[k]; !ok {
					t.Errorf("%s/%s: missing key %q", name, l.Code, k)
				}
			}
			for k, v := range cat {
				if strings.TrimSpace(v) == "" {
					t.Errorf("%s/%s: empty value for %q", name, l.Code, k)
				}
				enV, ok := en[k]
				if !ok {
					t.Errorf("%s/%s: extra key %q", name, l.Code, k)
					continue
				}
				if a, b := strings.Join(placeholders(enV), ","), strings.Join(placeholders(v), ","); a != b {
					t.Errorf("%s/%s: placeholder mismatch for %q: en{%s} vs {%s}", name, l.Code, k, a, b)
				}
			}
		}
	}
	check("renderer", catalogues)
	check("main", mainCatalogues)
}

func TestMatchAndResolveLocale(t *testing.T) {
	for _, c := range []struct {
		tag  string
		want Locale
	}{
		{"es-419", "es"}, {"zh-Hans-CN", "zh"}, {"ZH-TW", "zh"}, {"fas", "fa"}, {"per", "fa"},
		{"chi", "zh"}, {"zho", "zh"}, {"ukr", "uk"}, {"de-DE", ""}, {"", ""}, {"system", ""},
	} {
		if got := MatchLocale(c.tag); got != c.want {
			t.Errorf("MatchLocale(%q) = %q, want %q", c.tag, got, c.want)
		}
	}
	if got := ResolveLocale("system", "fr-CA"); got != "fr" {
		t.Errorf("system + fr-CA = %q", got)
	}
	if got := ResolveLocale("ar", "fr-CA"); got != "ar" {
		t.Errorf("ar + fr-CA = %q", got)
	}
	if got := ResolveLocale("", "de"); got != DefaultLocale {
		t.Errorf("unsupported OS = %q", got)
	}
	if Meta("fa").Dir != "rtl" || Meta("xx").Code != "en" {
		t.Error("Meta")
	}
}

func TestMainCatalogue(t *testing.T) {
	if got := MT("en", "tray.status", map[string]string{"state": "Connected"}); got != "Status: Connected" {
		t.Errorf("MT = %q", got)
	}
	if got := MT("en", "tray.status", map[string]string{}); got != "Status: {state}" {
		t.Errorf("MT without the param = %q", got)
	}
	if got := MTState("en", "CONNECTED"); got != MainCatalog("en")["state.CONNECTED"] {
		t.Errorf("MTState = %q", got)
	}
	if got := MTState("ru", "KILL_SWITCH_MAYBE"); got != "KILL_SWITCH_MAYBE" {
		t.Errorf("unknown state = %q", got)
	}
}
