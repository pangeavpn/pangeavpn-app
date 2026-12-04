// Package hub holds the desktop client's rules for reaching the hub: its
// hostnames, the control-plane proxy credentials and fronted relays it caches,
// the methods it may use, the cached node list and subscription, and the
// signed dead-drop file. Ported line by line from apps/desktop/src/shared,
// whose unchanged tests run against it (apps/desktop/conformance), so every
// function keeps its TypeScript behaviour, including on untrusted input.
// Functions that took `unknown` take `any` holding what encoding/json
// produces (nil, bool, float64, string, []any, map[string]any) or
// clientkit.Undefined.
package hub
