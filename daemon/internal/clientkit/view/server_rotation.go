package view

// Port of src/renderer/serverRotation.ts.
//
// "Switch to another server": walks a retry order while remembering where this
// cycle has been, so repeat presses never land on the same server twice.

import "slices"

// RotationPlan is where a "switch server" press tries next.
type RotationPlan struct {
	// Plan is the servers to try in order: the fresh ones, then this cycle's
	// visited as a fallback.
	Plan []string `json:"plan"`
	// Visited is the list to carry forward: cleared when every alternative has
	// had its turn.
	Visited []string `json:"visited"`
}

func filterStrings(list []string, keep func(string) bool) []string {
	out := []string{}
	for _, s := range list {
		if keep(s) {
			out = append(out, s)
		}
	}
	return out
}

// PlanRotation plans a press. order is the retry order from regions.go:
// current server first, siblings, then later regions.
func PlanRotation(order []string, currentID string, visited []string) RotationPlan {
	alternatives := filterStrings(order, func(id string) bool { return id != currentID })
	stillListed := filterStrings(visited, func(id string) bool { return slices.Contains(alternatives, id) })
	fresh := filterStrings(alternatives, func(id string) bool { return !slices.Contains(stillListed, id) })
	if len(fresh) == 0 {
		return RotationPlan{Plan: alternatives, Visited: []string{}}
	}
	fallback := filterStrings(alternatives, func(id string) bool { return slices.Contains(stillListed, id) })
	return RotationPlan{Plan: append(fresh, fallback...), Visited: stillListed}
}

// RecordRotation is the visited list after a press: the server left, every
// attempt that failed, and the one that connected (or all on failure).
// landedID is "" when none connected.
func RecordRotation(visited []string, currentID string, plan []string, landedID string) []string {
	landedAt := -1
	if landedID != "" {
		landedAt = slices.Index(plan, landedID)
	}
	attempted := plan
	if landedAt >= 0 {
		attempted = plan[:landedAt+1]
	}
	out := []string{}
	for _, id := range slices.Concat(visited, []string{currentID}, attempted) {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}
