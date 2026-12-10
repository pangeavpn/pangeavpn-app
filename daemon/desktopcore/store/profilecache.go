package store

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// A port of apps/desktop/src/main/profileCache.ts.

// ProfileTTLMS is how long a hub-registered WireGuard peer is reused before
// re-registering.
const ProfileTTLMS = 12 * 60 * 60 * 1000

// MaxCachedProfiles is the upper bound on retained peers, so hopping
// regions can't grow the daemon config without limit.
const MaxCachedProfiles = 6

const managedPrefix = "auto-"

// ProfileRecord is one provisioned peer.
type ProfileRecord struct {
	ServerID      string  `json:"serverId"`
	ProvisionedAt float64 `json:"provisionedAt"`
	// Fingerprint covers the inputs baked into the profile. A change here
	// invalidates the peer even while it is still inside its TTL.
	Fingerprint string `json:"fingerprint"`
}

// ProfileRecords maps profile IDs to records, keeping the order a JS object
// enumerates its keys in (array indices first, then insertion order), since
// recordProvision's cap and the stored JSON both follow it. The zero value
// is empty; functions here never modify their argument.
type ProfileRecords struct {
	order []string
	m     map[string]ProfileRecord
}

// NewProfileRecords builds records from IDs and records in insertion order.
func NewProfileRecords() ProfileRecords { return ProfileRecords{} }

// With returns a copy with id set, as {...records, [id]: record}: an
// existing id keeps its place.
func (r ProfileRecords) With(id string, rec ProfileRecord) ProfileRecords {
	out := ProfileRecords{order: append([]string(nil), r.Keys()...), m: make(map[string]ProfileRecord, len(r.m)+1)}
	for k, v := range r.m {
		out.m[k] = v
	}
	if _, ok := out.m[id]; !ok {
		out.order = append(out.order, id)
	}
	out.m[id] = rec
	return out
}

// Get returns the record for id.
func (r ProfileRecords) Get(id string) (ProfileRecord, bool) {
	rec, ok := r.m[id]
	return rec, ok
}

// Keys is Object.keys(records).
func (r ProfileRecords) Keys() []string { return clientkit.JSPropertyOrder(r.order) }

// Len is the number of records.
func (r ProfileRecords) Len() int { return len(r.order) }

// MarshalJSON writes the records as the TS object would be stringified.
func (r ProfileRecords) MarshalJSON() ([]byte, error) {
	obj := clientkit.NewOrderedJSObject()
	for _, k := range r.Keys() {
		rec := r.m[k]
		o := clientkit.NewOrderedJSObject()
		o.Set("serverId", rec.ServerID)
		o.Set("provisionedAt", rec.ProvisionedAt)
		o.Set("fingerprint", rec.Fingerprint)
		obj.Set(k, o)
	}
	return obj.MarshalJSON()
}

func (r ProfileRecords) filter(keep func(id string, rec ProfileRecord) bool) ProfileRecords {
	var out ProfileRecords
	for _, k := range r.Keys() {
		if keep(k, r.m[k]) {
			out = out.With(k, r.m[k])
		}
	}
	return out
}

// FingerprintInput is what a profile's fingerprint covers. Server is the
// hub's server entry as a JSON value (*clientkit.OrderedJSObject keeps the
// key order the hub sent).
type FingerprintInput struct {
	WireguardMTU float64
	CustomDNS    []string
	HubInTunnel  bool
	Server       any
}

// FingerprintedServer is a hub server entry as the fingerprint sees it:
// without what the hub changes on its own between list refreshes, so a
// refresh alone never discards a reusable peer. `load` is a live figure
// recomputed from node stats on nearly every refresh; the hub rotates ECH
// keys every few minutes and the edge hands back retry configs.
//
// server is a JSON value (*clientkit.OrderedJSObject or a map); anything
// falsy comes back as it is.
func FingerprintedServer(server any) any {
	if !clientkit.JSTruthy(server) {
		return server
	}
	// const { load: _load, ...rest } = server
	rest := spreadObject(server)
	rest.Delete("load")
	cdn, _ := rest.Get("cdn")
	if !clientkit.JSTruthy(cdn) {
		return rest
	}
	// {...rest, cdn: {...rest.cdn, ech: undefined}}: the key stays,
	// JSON.stringify drops it.
	cdnCopy := spreadObject(cdn)
	cdnCopy.Set("ech", clientkit.Undefined)
	rest.Set("cdn", cdnCopy)
	return rest
}

// spreadObject is `{...v}`: v's own properties, in order (none for a value
// that is not an object).
func spreadObject(v any) *clientkit.OrderedJSObject {
	out := clientkit.NewOrderedJSObject()
	switch o := v.(type) {
	case *clientkit.OrderedJSObject:
		if o != nil {
			for _, k := range o.Keys() {
				value, _ := o.Get(k)
				out.Set(k, value)
			}
		}
	case clientkit.JSObject:
		for _, p := range o {
			out.Set(p.Key, p.Value)
		}
	case map[string]any:
		keys := make([]string, 0, len(o))
		for k := range o {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out.Set(k, o[k])
		}
	}
	return out
}

// ProfileFingerprint hashes the provisioning inputs.
func ProfileFingerprint(input FingerprintInput) string {
	payload := clientkit.NewOrderedJSObject()
	payload.Set("mtu", input.WireguardMTU)
	dns := make([]any, len(input.CustomDNS))
	for i, d := range input.CustomDNS {
		dns[i] = d
	}
	payload.Set("dns", dns)
	payload.Set("hubInTunnel", input.HubInTunnel)
	server := input.Server
	if server == clientkit.Undefined {
		server = nil // input.server ?? null
	}
	payload.Set("server", server)
	text, _ := clientkit.StringifyJSON(payload)
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:32]
}

// ParseProfileRecords reads stored records defensively: anything but an
// object reads as none, and malformed or unmanaged entries are dropped.
// stored is a JSON value as clientkit.DecodeOrderedJSON returns it.
func ParseProfileRecords(stored any) ProfileRecords {
	obj, ok := stored.(*clientkit.OrderedJSObject)
	if !ok {
		return ProfileRecords{}
	}
	var records ProfileRecords
	for _, profileID := range obj.Keys() {
		value, _ := obj.Get(profileID)
		rec, ok := parseProfileRecord(value)
		if ok && strings.HasPrefix(profileID, managedPrefix) {
			records = records.With(profileID, rec)
		}
	}
	return records
}

func parseProfileRecord(value any) (ProfileRecord, bool) {
	var get func(string) any
	switch v := value.(type) {
	case *clientkit.OrderedJSObject:
		get = func(k string) any { x, _ := v.Get(k); return x }
	case map[string]any:
		get = func(k string) any { return v[k] }
	case []any:
		get = func(string) any { return nil } // an array has none of these fields
	default:
		return ProfileRecord{}, false
	}
	serverID, ok := get("serverId").(string)
	if !ok || serverID == "" {
		return ProfileRecord{}, false
	}
	provisionedAt, ok := get("provisionedAt").(float64)
	if !ok || math.IsNaN(provisionedAt) || math.IsInf(provisionedAt, 0) {
		return ProfileRecord{}, false
	}
	fingerprint, ok := get("fingerprint").(string)
	if !ok || fingerprint == "" {
		return ProfileRecord{}, false
	}
	return ProfileRecord{ServerID: serverID, ProvisionedAt: provisionedAt, Fingerprint: fingerprint}, true
}

// IsReusable reports whether a cached peer may stand in for a fresh one.
func IsReusable(record *ProfileRecord, fingerprint string, now float64) bool {
	if record == nil {
		return false
	}
	if record.Fingerprint != fingerprint {
		return false
	}
	age := now - record.ProvisionedAt
	// A record stamped in the future is a clock change, not a fresh peer.
	return age >= 0 && age < ProfileTTLMS
}

// IsLatestProvision: the hub keeps one live peer per device identity; only
// the newest provision can still work.
func IsLatestProvision(records ProfileRecords, profileID string) bool {
	candidate, ok := records.Get(profileID)
	if !ok {
		return false
	}
	for _, k := range records.Keys() {
		if !(records.m[k].ProvisionedAt <= candidate.ProvisionedAt) {
			return false
		}
	}
	return true
}

// RecordProvision adds a record, then keeps only the newest MaxCachedProfiles.
func RecordProvision(records ProfileRecords, profileID string, record ProfileRecord) ProfileRecords {
	return retainNewest(records.With(profileID, record))
}

// ForgetProfile drops one record.
func ForgetProfile(records ProfileRecords, profileID string) ProfileRecords {
	return records.filter(func(id string, _ ProfileRecord) bool { return id != profileID })
}

// DropExpired removes only the peers past their TTL.
func DropExpired(records ProfileRecords, now float64) ProfileRecords {
	return records.filter(func(_ string, rec ProfileRecord) bool { return IsReusable(&rec, rec.Fingerprint, now) })
}

// RetainOnly forgets records whose profile the daemon no longer holds.
func RetainOnly(records ProfileRecords, profileIDs []string) ProfileRecords {
	live := map[string]bool{}
	for _, id := range profileIDs {
		live[id] = true
	}
	return records.filter(func(id string, _ ProfileRecord) bool { return live[id] })
}

func retainNewest(records ProfileRecords) ProfileRecords {
	keys := records.Keys()
	if len(keys) <= MaxCachedProfiles {
		return records
	}
	// Array.prototype.sort is stable, and a NaN difference compares equal.
	sort.SliceStable(keys, func(i, j int) bool {
		d := records.m[keys[j]].ProvisionedAt - records.m[keys[i]].ProvisionedAt
		return d < 0
	})
	var out ProfileRecords
	for _, k := range keys[:MaxCachedProfiles] {
		out = out.With(k, records.m[k])
	}
	return out
}

// CommitProfileSet is the profile set to hand the daemon after connect: the
// winner, unmanaged profiles, and still-reusable managed peers; anything
// else is dropped.
func CommitProfileSet[T any](profiles []T, winner T, reusableIDs []string, id func(T) string) []T {
	keep := map[string]bool{}
	for _, r := range reusableIDs {
		keep[r] = true
	}
	out := []T{}
	for _, p := range profiles {
		pid := id(p)
		if pid != id(winner) && (!strings.HasPrefix(pid, managedPrefix) || keep[pid]) {
			out = append(out, p)
		}
	}
	return append(out, winner)
}

// ProfileIDFor: hop profiles carry the entry in their id; a cached
// single-hop peer must never stand in for one. "" means no entry hop.
func ProfileIDFor(serverID, entryServerID string) string {
	if entryServerID != "" {
		return "auto-" + serverID + "-via-" + entryServerID
	}
	return "auto-" + serverID
}

// JS "." matches anything but a line terminator.
var managedProfileID = regexp.MustCompile(`^auto-([^\n\r\x{2028}\x{2029}]+?)(?:-via-[^\n\r\x{2028}\x{2029}]+)?$`)

// ServerIDForProfile is the exit a managed profile was provisioned for; ok
// is false for anything the app did not provision.
func ServerIDForProfile(profileID string) (string, bool) {
	m := managedProfileID.FindStringSubmatch(profileID)
	if m == nil {
		return "", false
	}
	return m[1], true
}
