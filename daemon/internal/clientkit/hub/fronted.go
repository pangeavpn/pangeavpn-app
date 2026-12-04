package hub

// Port of src/shared/frontedEndpoints.ts.
//
// Hostnames of edge workers that relay the secure envelope to the hub. Only
// the host is stored — the relay always answers on 443 at /v2/secure.

import (
	"regexp"
	"slices"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// defaultFrontedEndpoints are the shipped relays. Without them an install
// that has never reached the hub has no relay at all; the hub's list
// replaces them once one arrives.
var defaultFrontedEndpoints = []string{
	"cdn.pangeavpn.it",
	"pangea-relay-org.purple-field-fb05.workers.dev",
	"pangea-relay-alt.purple-field-fb05.workers.dev",
}

// DefaultFrontedEndpoints returns a copy of the shipped relays (TS:
// DEFAULT_FRONTED_ENDPOINTS, a readonly array).
func DefaultFrontedEndpoints() []string {
	return slices.Clone(defaultFrontedEndpoints)
}

const maxHostnameLength = 253

var (
	frontedLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// All-numeric labels also match frontedLabel, so a dotted-quad IP would
	// otherwise pass as four valid labels; reject it explicitly.
	frontedIPv4Like = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)
)

// NormalizeFrontedEndpoint returns a public DNS name, lowercased, or ok false
// (TS: null). Rejects anything without a dot so a hostile LAN's search domain
// cannot pass a bare label off as the relay.
func NormalizeFrontedEndpoint(value any) (host string, ok bool) {
	s, isString := value.(string)
	if !isString {
		return "", false
	}
	host = clientkit.JSToLowerCase(clientkit.JSTrim(s))
	if n := clientkit.JSStringLength(host); n == 0 || n > maxHostnameLength {
		return "", false
	}
	if frontedIPv4Like.MatchString(host) {
		return "", false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return "", false
	}
	for _, label := range labels {
		if !frontedLabel.MatchString(label) {
			return "", false
		}
	}
	return host, true
}

// IsFrontedEndpoint reports whether value normalizes to a relay host.
func IsFrontedEndpoint(value any) bool {
	_, ok := NormalizeFrontedEndpoint(value)
	return ok
}

// RestoreFrontedEndpoints validates and deduplicates, order preserved.
func RestoreFrontedEndpoints(stored any) []string {
	if !clientkit.JSTruthy(stored) {
		return []string{}
	}
	out := []string{}
	for _, candidate := range jsListOrSingle(stored) {
		host, ok := NormalizeFrontedEndpoint(candidate)
		if ok && host != "" && !slices.Contains(out, host) {
			out = append(out, host)
		}
	}
	return out
}

// SeedFrontedEndpoints is the stored list, or the shipped relays when nothing
// usable is stored.
func SeedFrontedEndpoints(stored any) []string {
	restored := RestoreFrontedEndpoints(stored)
	if len(restored) > 0 {
		return restored
	}
	return DefaultFrontedEndpoints()
}

// MergeFrontedEndpoints returns every relay the hub named, or ok false (TS:
// null) when nothing changed or the advertisement is empty/invalid — never
// treated as an instruction to discard what still works.
func MergeFrontedEndpoints(current []string, advertised any) (next []string, ok bool) {
	next = RestoreFrontedEndpoints(advertised)
	if len(next) == 0 {
		return nil, false
	}

	// Keep the relay that last worked in front when the hub still lists it, so a
	// refresh does not undo PromoteFrontedEndpoint.
	if len(current) > 0 && current[0] != "" {
		leader := current[0]
		if at := indexOf(next, leader); at > 0 {
			next = moveToFront(next, at)
		}
	}

	if slices.Equal(next, current) {
		return nil, false
	}
	return next, true
}

// PromoteFrontedEndpoint moves the relay that just worked to the front, so the
// next start skips the dead ones. ok false (TS: null) when there is nothing to move.
func PromoteFrontedEndpoint(list []string, index int) (next []string, ok bool) {
	if index <= 0 || index >= len(list) {
		return nil, false
	}
	return moveToFront(list, index), true
}

// jsListOrSingle is `Array.isArray(v) ? v : [v]` for a decoded JS value,
// accepting Go string slices from Go callers.
func jsListOrSingle(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case []string:
		out := make([]any, len(t))
		for i, s := range t {
			out[i] = s
		}
		return out
	}
	return []any{v}
}

// moveToFront is `next.unshift(next.splice(at, 1)[0])` on a copy.
func moveToFront[C any](list []C, at int) []C {
	out := make([]C, 0, len(list))
	out = append(out, list[at])
	out = append(out, list[:at]...)
	return append(out, list[at+1:]...)
}
