//go:build linux

package gtkui

import "github.com/diamondburned/gotk4/pkg/graphene"

// gotk4's graphene Init methods hand back a second wrapper around the
// value, one without the finalizer that frees it. Keep that one, as in
// graphene.RectAlloc().Init(...), and the value is freed when the Go GC
// collects the first: what is left reads freed memory. These keep the
// wrapper that owns the value.

func newRect(x, y, w, h float32) *graphene.Rect {
	r := graphene.RectAlloc()
	r.Init(x, y, w, h)
	return r
}

func newPoint(x, y float32) *graphene.Point {
	p := graphene.NewPointAlloc()
	p.Init(x, y)
	return p
}

func newSize(w, h float32) *graphene.Size {
	s := graphene.NewSizeAlloc()
	s.Init(w, h)
	return s
}
