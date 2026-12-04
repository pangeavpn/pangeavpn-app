// Package i18n is the desktop app's localisation: the renderer catalogue
// (apps/desktop/src/renderer/i18n) and the main-process catalogue
// (apps/desktop/src/main/i18n), with the same lookup, interpolation and
// plural selection, so every native shell shows the strings Electron showed.
//
// catalog.json and main.json are generated from the TS catalogues by
// scripts/export-i18n.mjs; `--check` fails when they are stale.
package i18n

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Locale is one of the supported language codes.
type Locale string

// TextDirection is "ltr" or "rtl".
type TextDirection string

// LocaleMeta describes a locale for the Settings language picker.
type LocaleMeta struct {
	Code Locale `json:"code"`
	// NativeName is the endonym: the language's name in its own script.
	NativeName string        `json:"nativeName"`
	Dir        TextDirection `json:"dir"`
}

// Locales is in the order the Settings language picker lists them.
var Locales = []LocaleMeta{
	{"en", "English", "ltr"},
	{"es", "Español", "ltr"},
	{"fr", "Français", "ltr"},
	{"ru", "Русский", "ltr"},
	{"uk", "Українська", "ltr"},
	{"zh", "中文", "ltr"},
	{"ar", "العربية", "rtl"},
	{"fa", "فارسی", "rtl"},
}

// DefaultLocale is used when neither the user nor the OS names a supported one.
const DefaultLocale Locale = "en"

//go:embed catalog.json
var catalogJSON []byte

//go:embed main.json
var mainJSON []byte

var (
	catalogues     map[Locale]map[string]string
	mainCatalogues map[Locale]map[string]string
)

func init() {
	if err := json.Unmarshal(catalogJSON, &catalogues); err != nil {
		panic("i18n: catalog.json: " + err.Error())
	}
	if err := json.Unmarshal(mainJSON, &mainCatalogues); err != nil {
		panic("i18n: main.json: " + err.Error())
	}
}

// IsLocale reports whether value is a supported locale code.
func IsLocale(value any) bool {
	s, ok := value.(string)
	if !ok {
		return false
	}
	for _, l := range Locales {
		if string(l.Code) == s {
			return true
		}
	}
	return false
}

// Meta returns the locale's metadata, or English's for an unknown code.
func Meta(code Locale) LocaleMeta {
	for _, l := range Locales {
		if l.Code == code {
			return l
		}
	}
	return Locales[0]
}

// MatchLocale maps an OS or browser language tag ("es-419", "zh-Hans-CN") to
// a supported locale, or "" when unsupported. Chinese variants collapse to
// "zh". The main process's matchMainLocale is the same function.
func MatchLocale(tag string) Locale {
	if tag == "" {
		return ""
	}
	primary := strings.SplitN(clientkit.JSToLower(tag), "-", 2)[0]
	if IsLocale(primary) {
		return Locale(primary)
	}
	// A few common aliases.
	switch primary {
	case "fas", "per":
		return "fa"
	case "zho", "chi":
		return "zh"
	case "ukr":
		return "uk"
	}
	return ""
}

// ResolveLocale picks the locale to use. stored is the user's persisted
// choice ("system" or a code); when it does not pin a language, osTag (the
// OS language, where the renderer used navigator.language) decides, then
// English.
func ResolveLocale(stored, osTag string) Locale {
	if l := MatchLocale(stored); l != "" {
		return l
	}
	if l := MatchLocale(osTag); l != "" {
		return l
	}
	return DefaultLocale
}

// Catalog returns the locale's raw renderer catalogue (templates, plural
// markers included). Unknown locales get English.
func Catalog(locale Locale) map[string]string {
	if c, ok := catalogues[locale]; ok {
		return c
	}
	return catalogues[DefaultLocale]
}

// Keys returns every renderer message key.
func Keys() []string {
	keys := make([]string, 0, len(catalogues[DefaultLocale]))
	for k := range catalogues[DefaultLocale] {
		keys = append(keys, k)
	}
	return keys
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// paramString is String(params[key]) for the string or number values t()
// accepts.
func paramString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return clientkit.JSNumberToString(x)
	case int:
		return clientkit.JSNumberToString(float64(x))
	default:
		return clientkit.JSString(v)
	}
}

func interpolate(template string, params map[string]any) string {
	if params == nil {
		return template
	}
	return placeholder.ReplaceAllStringFunc(template, func(match string) string {
		key := match[1 : len(match)-1]
		if v, ok := params[key]; ok {
			return paramString(v)
		}
		return match
	})
}

// pluralPrefix marks catalogue values with CLDR plural forms, e.g.
// "@plural:one={count} server|few={count} servers|other={count} servers",
// selected by the "count" param. Unmarked strings pass through.
const pluralPrefix = "@plural:"

func resolvePlural(template string, locale Locale, params map[string]any) string {
	if !strings.HasPrefix(template, pluralPrefix) {
		return template
	}
	forms := map[string]string{}
	for _, seg := range strings.Split(template[len(pluralPrefix):], "|") {
		// seg.slice(0, i), seg.slice(i + 1) with i = indexOf("="), -1 included.
		i := strings.IndexByte(seg, '=')
		key := jsSlice(seg, 0, i)
		forms[key] = jsSlice(seg, i+1, len(seg))
	}
	count := 0.0
	if params != nil {
		if v, ok := params["count"]; ok && v != nil && v != clientkit.Undefined {
			count = jsToNumber(v)
		}
	}
	if form, ok := forms[string(PluralCategory(locale, count))]; ok {
		return form
	}
	if form, ok := forms["other"]; ok {
		return form
	}
	return template
}

// jsSlice is String#slice over bytes; the separators it cuts at are ASCII.
func jsSlice(s string, start, end int) string {
	n := len(s)
	norm := func(i int) int {
		if i < 0 {
			i += n
			if i < 0 {
				i = 0
			}
		}
		if i > n {
			i = n
		}
		return i
	}
	start, end = norm(start), norm(end)
	if start >= end {
		return ""
	}
	return s[start:end]
}

func jsToNumber(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case string:
		return clientkit.JSNumber(x)
	case bool:
		if x {
			return 1
		}
		return 0
	default:
		return clientkit.JSNumber(clientkit.JSString(v))
	}
}

// T translates key for locale. It falls back to English, then to the key
// itself, as the renderer's t() does.
func T(locale Locale, key string, params map[string]any) string {
	raw, ok := Catalog(locale)[key]
	if !ok {
		raw, ok = catalogues[DefaultLocale][key]
		if !ok {
			raw = key
		}
	}
	return interpolate(resolvePlural(raw, locale, params), params)
}

// ResolveMainLocale is the main process's locale choice: stored is
// "system"/"" (follow the OS) or a code.
func ResolveMainLocale(stored, osLocale string) Locale {
	return ResolveLocale(stored, osLocale)
}

// MainCatalog returns the locale's main-process catalogue (tray, menus,
// notifications, dialogs), or English's.
func MainCatalog(locale Locale) map[string]string {
	if c, ok := mainCatalogues[locale]; ok {
		return c
	}
	return mainCatalogues[DefaultLocale]
}

// MT translates a main-process key. Unlike T it has no plural forms and
// takes string params only, as mt() does.
func MT(locale Locale, key string, params map[string]string) string {
	template, ok := MainCatalog(locale)[key]
	if !ok {
		template = mainCatalogues[DefaultLocale][key]
	}
	if params == nil {
		return template
	}
	return placeholder.ReplaceAllStringFunc(template, func(match string) string {
		if v, ok := params[match[1:len(match)-1]]; ok {
			return v
		}
		return match
	})
}

// MTState translates a daemon state code ("CONNECTED") for the tray and
// notifications, or returns it unchanged.
func MTState(locale Locale, state string) string {
	key := "state." + state
	if v, ok := MainCatalog(locale)[key]; ok {
		return v
	}
	if v, ok := mainCatalogues[DefaultLocale][key]; ok {
		return v
	}
	return state
}
