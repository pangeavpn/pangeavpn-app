package clientkit

import (
	"cmp"
	"hash/maphash"
	"sync/atomic"
)

// A node reports its own load, so the lightest one is only a hint: a hostile
// node saying 0 would otherwise draw every automatic choice to itself.

// lightLoad is the percentage under which nodes count as equally good.
const lightLoad = 50

var loadSpread atomic.Pointer[maphash.Seed]

// SpreadLightLoad makes this process order lightly loaded nodes its own way, so
// that clients divide between them. Unset, the lightest comes first.
func SpreadLightLoad() {
	seed := maphash.MakeSeed()
	loadSpread.Store(&seed)
}

// LightestFirst undoes SpreadLightLoad, for a preview: two of them must look the same.
func LightestFirst() { loadSpread.Store(nil) }

// CompareLoad orders two nodes for an automatic choice. The order holds for the
// life of the process, so repeated picks agree.
func CompareLoad(aID string, a float64, bID string, b float64) int {
	if seed := loadSpread.Load(); seed != nil && a < lightLoad && b < lightLoad {
		return cmp.Compare(maphash.String(*seed, aID), maphash.String(*seed, bID))
	}
	return cmp.Compare(a, b)
}
