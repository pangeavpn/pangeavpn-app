package view

// Port of src/renderer/serverPick.ts.
//
// Random server selection for connects with no server picked. Biased toward lightly loaded nodes
// so a first-timer avoids a congested one, but still random so clients don't herd onto one node.
// Unlike the TypeScript's, it draws only from the servers near this device.

import (
	"math"
	"math/rand/v2"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/geo"
)

// PreferredMaxLoad: servers at or below this load are preferred.
const PreferredMaxLoad = 75

// isLightlyLoaded reads only ID and Load, the fields the pick depends on.
func isLightlyLoaded(server ServerInfo) bool {
	load, ok := server.finiteLoad()
	return ok && load <= PreferredMaxLoad
}

// PickRandomServer is a uniform pick from the lightly loaded servers near
// zone, falling back to all of them when every server is congested or
// unreported. An unknown zone has every server near. It returns a pointer
// into servers, or nil for an empty list. random is in [0,1) like
// Math.random; nil uses math/rand.
func PickRandomServer(servers []ServerInfo, zone geo.Zone, random func() float64) *ServerInfo {
	if random == nil {
		random = rand.Float64
	}
	if len(servers) == 0 {
		return nil
	}
	var light []*ServerInfo
	for i := range servers {
		if isLightlyLoaded(servers[i]) {
			light = append(light, &servers[i])
		}
	}
	pool := light
	if len(light) == 0 {
		pool = make([]*ServerInfo, len(servers))
		for i := range servers {
			pool[i] = &servers[i]
		}
	}
	pool = geo.Nearest(pool, zone, func(s *ServerInfo) (geo.Point, bool) { return geo.ServerPlace(s.Name, s.Country) })
	// Clamp: Math.random() is [0,1), but an injected source at exactly 1 would
	// index past the end and hand the connect path an undefined server.
	index := math.Min(float64(len(pool)-1), math.Max(0, math.Floor(random()*float64(len(pool)))))
	// A NaN roll survives the clamp, as in JavaScript, where pool[NaN] is
	// undefined: no server.
	if math.IsNaN(index) {
		return nil
	}
	return pool[int(index)]
}

// ResolveSelection is the in-session pick if still listed, else the last
// connected server if still listed, else "" — self-healing, so a
// not-yet-loaded id gets another chance. lastServerID is "" when there is none.
func ResolveSelection(visible []ServerInfo, previousValue string, lastServerID string) string {
	listed := func(id string) bool {
		for _, s := range visible {
			if s.ID == id {
				return true
			}
		}
		return false
	}
	if previousValue != "" && listed(previousValue) {
		return previousValue
	}
	if lastServerID != "" && listed(lastServerID) {
		return lastServerID
	}
	return ""
}
