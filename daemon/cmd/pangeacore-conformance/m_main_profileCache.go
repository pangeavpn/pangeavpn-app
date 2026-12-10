package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/profileCache.ts -> daemon/desktopcore/store/profilecache.go
//
// Records are JS objects whose key order the tests read back (Object.keys),
// so these are ops over the raw arguments decoded in order, called through
// goCallSync, rather than pure functions over unordered maps.

func registerOrdered(name string, fn func(a []any) (any, error)) {
	registerOp(name, func(_ context.Context, _ *Session, raw json.RawMessage) (any, error) {
		v, err := decodeOrdered(raw)
		if err != nil {
			return nil, err
		}
		args, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("%s: arguments must be an array", name)
		}
		return fn(args)
	})
}

func orderedField(v any, key string) any {
	if o, ok := v.(*clientkit.OrderedJSObject); ok {
		if x, ok := o.Get(key); ok {
			return x
		}
	}
	return clientkit.Undefined
}

// profileRecordsArg rebuilds ProfileRecords from a TS records object.
func profileRecordsArg(v any) store.ProfileRecords {
	var records store.ProfileRecords
	o, _ := v.(*clientkit.OrderedJSObject)
	for _, k := range o.Keys() {
		records = records.With(k, profileRecordArg(orderedField(o, k)))
	}
	return records
}

func profileRecordArg(v any) store.ProfileRecord {
	s, _ := orderedField(v, "serverId").(string)
	at, _ := orderedField(v, "provisionedAt").(float64)
	fp, _ := orderedField(v, "fingerprint").(string)
	return store.ProfileRecord{ServerID: s, ProvisionedAt: at, Fingerprint: fp}
}

func stringsArg(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, _ := e.(string)
		out = append(out, s)
	}
	return out
}

func init() {
	registerPure("main/profileCache.constants", func([]any) (any, error) {
		return map[string]any{
			"PROFILE_TTL_MS":      float64(store.ProfileTTLMS),
			"MAX_CACHED_PROFILES": float64(store.MaxCachedProfiles),
		}, nil
	})
	registerOrdered("main/profileCache.profileFingerprint", func(a []any) (any, error) {
		in := arg(a, 0)
		mtu, _ := orderedField(in, "wireguardMtu").(float64)
		hub, _ := orderedField(in, "hubInTunnel").(bool)
		return store.ProfileFingerprint(store.FingerprintInput{
			WireguardMTU: mtu,
			CustomDNS:    stringsArg(orderedField(in, "customDns")),
			HubInTunnel:  hub,
			Server:       orderedField(in, "server"),
		}), nil
	})
	registerOrdered("main/profileCache.fingerprintedServer", func(a []any) (any, error) {
		return store.FingerprintedServer(arg(a, 0)), nil
	})
	registerOrdered("main/profileCache.parseProfileRecords", func(a []any) (any, error) {
		return store.ParseProfileRecords(arg(a, 0)), nil
	})
	registerOrdered("main/profileCache.isReusable", func(a []any) (any, error) {
		var rec *store.ProfileRecord
		if r := arg(a, 0); r != clientkit.Undefined && r != nil {
			v := profileRecordArg(r)
			rec = &v
		}
		fp, _ := arg(a, 1).(string)
		now, _ := arg(a, 2).(float64)
		return store.IsReusable(rec, fp, now), nil
	})
	registerOrdered("main/profileCache.isLatestProvision", func(a []any) (any, error) {
		id, _ := arg(a, 1).(string)
		return store.IsLatestProvision(profileRecordsArg(arg(a, 0)), id), nil
	})
	registerOrdered("main/profileCache.recordProvision", func(a []any) (any, error) {
		id, _ := arg(a, 1).(string)
		return store.RecordProvision(profileRecordsArg(arg(a, 0)), id, profileRecordArg(arg(a, 2))), nil
	})
	registerOrdered("main/profileCache.forgetProfile", func(a []any) (any, error) {
		id, _ := arg(a, 1).(string)
		return store.ForgetProfile(profileRecordsArg(arg(a, 0)), id), nil
	})
	registerOrdered("main/profileCache.dropExpired", func(a []any) (any, error) {
		now, _ := arg(a, 1).(float64)
		return store.DropExpired(profileRecordsArg(arg(a, 0)), now), nil
	})
	registerOrdered("main/profileCache.retainOnly", func(a []any) (any, error) {
		return store.RetainOnly(profileRecordsArg(arg(a, 0)), stringsArg(arg(a, 1))), nil
	})
	// Returns indices into profiles (len(profiles) for the winner), so the
	// caller gets its own objects back, as the TS filter does.
	registerOrdered("main/profileCache.commitProfileSet", func(a []any) (any, error) {
		profiles, _ := arg(a, 0).([]any)
		idx := make([]int, len(profiles))
		for i := range profiles {
			idx[i] = i
		}
		all := append(append([]any{}, profiles...), arg(a, 1))
		id := func(i int) string { s, _ := orderedField(all[i], "id").(string); return s }
		kept := store.CommitProfileSet(idx, len(profiles), stringsArg(arg(a, 2)), id)
		out := make([]any, len(kept))
		for i, k := range kept {
			out[i] = float64(k)
		}
		return out, nil
	})
	registerPure("main/profileCache.profileIdFor", func(a []any) (any, error) {
		entry, _ := arg(a, 1).(string)
		return store.ProfileIDFor(str(a, 0), entry), nil
	})
	registerPure("main/profileCache.serverIdForProfile", func(a []any) (any, error) {
		if id, ok := store.ServerIDForProfile(str(a, 0)); ok {
			return id, nil
		}
		return nil, nil
	})
}
