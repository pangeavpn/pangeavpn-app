package mobile

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/geo"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// toPublicServers strips every credential. runnable reports whether this
// build can start kind for the profile; the hub must also have advertised it.
func toPublicServers(servers []serverInfo, runnable func(profile *state.Profile, kind string) bool) []publicServer {
	out := make([]publicServer, 0, len(servers))
	for i := range servers {
		s := &servers[i]
		profile := buildProfile(s)
		offers := func(advertised bool, kind string) bool { return advertised && runnable(profile, kind) }
		public := publicServer{
			ID:          s.ID,
			Name:        s.Name,
			Region:      s.Region,
			Country:     s.Country,
			Load:        s.Load,
			Multihop:    s.Multihop,
			Cloak:       offers(true, "cloak"),
			Reality:     offers(s.Reality != nil, "reality"),
			Hysteria2:   offers(s.Hysteria2 != nil, "hysteria2"),
			Shadowsocks: offers(s.Shadowsocks != nil, "shadowsocks"),
			AnyTLS:      offers(s.AnyTLS != nil, "anytls"),
			TUIC:        offers(s.TUIC != nil, "tuic"),
			CDN:         offers(s.CDN != nil, "cdn"),
			CDNWS:       offers(s.CDN != nil && s.CDN.VMess != nil && s.CDN.VMess.UUID != "", "cdnws"),
			Naive:       offers(s.Naive != nil, "naive"),
			Snowflake:   offers(s.Snowflake != nil, "snowflake"),
		}
		if place, ok := geo.ServerPlace(s.Name, s.Country); ok {
			public.Lat, public.Lon = &place.Lat, &place.Lon
		}
		out = append(out, public)
	}
	return out
}
