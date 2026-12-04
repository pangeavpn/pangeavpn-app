// Package vectors holds the icons and flags the Electron renderer drew as
// inline SVG, keyed by name, for the native shells to render unchanged.
//
// vectors.json is generated from apps/desktop/src/renderer (index.html,
// index.ts, flags.ts) by scripts/export-vectors.mjs; `--check` fails when it
// is stale. Icons use currentColor and flags' globe uses var(--pill-bg) and
// var(--text-muted): shells substitute the theme's colours before rendering.
package vectors

import (
	_ "embed"
	"encoding/json"
)

//go:embed vectors.json
var raw []byte

// Set is the whole document: icons by name, flags by ISO-3166 alpha-2 code.
type Set struct {
	Icons map[string]string `json:"icons"`
	Flags Flags             `json:"flags"`
}

// Flags are 30x21 marks; Globe is shown for a country with no mark.
type Flags struct {
	ViewBox string            `json:"viewBox"`
	Marks   map[string]string `json:"marks"`
	Globe   string            `json:"globe"`
}

var set Set

func init() {
	if err := json.Unmarshal(raw, &set); err != nil {
		panic("vectors: " + err.Error())
	}
}

// All returns the set.
func All() Set { return set }

// JSON returns the document as stored, for handing straight to a shell.
func JSON() json.RawMessage { return raw }
