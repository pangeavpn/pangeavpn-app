package view

import (
	"reflect"
	"slices"
	"testing"
)

// applyChildOps makes PlaceChildren's DOM calls on a plain list, recording
// which nodes were detached on the way (removed or re-inserted, not moved).
func applyChildOps(children []string, ops []ChildOp[string]) (out []string, detached []string) {
	out = slices.Clone(children)
	for _, op := range ops {
		if at := slices.Index(out, op.Node); at >= 0 {
			out = slices.Delete(out, at, at+1)
			if op.Kind != ChildMove {
				detached = append(detached, op.Node)
			}
		}
		if op.Kind == ChildRemove {
			continue
		}
		at := len(out)
		if !op.AtEnd {
			at = slices.Index(out, op.Before)
		}
		out = slices.Insert(out, at, op.Node)
	}
	return out, detached
}

// The front end applies these calls to its own widgets; a row that stays
// must only ever be moved, so it keeps keyboard focus.
func TestPlaceChildrenMovesRowsThatStay(t *testing.T) {
	cases := []struct {
		current, nodes, detached []string
	}{
		{[]string{"title", "a", "b", "loading"}, []string{"title", "a", "b", "c", "d"}, []string{"loading"}},
		{[]string{"title", "a", "b", "c", "d"}, []string{"title", "d", "b", "a"}, []string{"c"}},
		{[]string{}, []string{"a", "b"}, nil},
		{[]string{"a", "b"}, []string{}, []string{"a", "b"}},
		{[]string{"a", "b", "c"}, []string{"c", "b", "a"}, nil},
	}
	for _, c := range cases {
		got, detached := applyChildOps(c.current, PlaceChildren(c.current, c.nodes))
		if !slices.Equal(got, c.nodes) || !reflect.DeepEqual(detached, c.detached) {
			t.Errorf("PlaceChildren(%v, %v) gives %v, detaching %v", c.current, c.nodes, got, detached)
		}
	}
}
