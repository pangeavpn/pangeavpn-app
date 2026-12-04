package view

import "math"

// ServerInfo is a VPN node as the main process hands it to the UI
// (ServerInfo in src/renderer/global.d.ts), reduced to the fields the
// presenters read.
type ServerInfo struct {
	ID      string
	Name    string
	Region  string
	Country string
	// Load is the hub's load figure, nil when it sent none. It is kept even
	// when NaN or infinite: the presenters treat those as unknown, as the
	// TypeScript's Number.isFinite checks did.
	Load *float64
	// Multihop is the hub's flag that the node may be offered as a multihop entry.
	Multihop bool
}

// finiteLoad is the load when the hub reported a usable one
// (typeof load === "number" && Number.isFinite(load)).
func (s ServerInfo) finiteLoad() (float64, bool) {
	if s.Load == nil || math.IsNaN(*s.Load) || math.IsInf(*s.Load, 0) {
		return 0, false
	}
	return *s.Load, true
}
