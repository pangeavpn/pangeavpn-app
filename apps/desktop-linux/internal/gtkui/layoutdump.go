//go:build linux

package gtkui

import (
	"encoding/json"
	"log"
	"os"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// layoutBox is one named widget's border box in the window, the shape
// scripts/parity/compare.mjs reads (the WinUI app's --dump-layout too).
type layoutBox struct {
	Name string  `json:"name"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	W    float64 `json:"w"`
	H    float64 `json:"h"`
}

// named gives a widget the name the parity maps pair with a renderer
// selector (scripts/parity/maps): an element id in PascalCase, or a class
// for repeated elements.
func named[W gtk.Widgetter](w W, name string) W {
	gtk.BaseWidget(w).SetName(name)
	return w
}

// dumpLayout writes the boxes of every drawn, named widget to path, every
// half second while the app runs, so the file matches the window whenever
// the parity script screenshots it.
//
// A widget the flow view drew for an element is also written under the
// element's selectors, "#id" and ".class" for each class, in document
// order, so a parity map can name it as the renderer does (".x[1]" is
// the second element with class x on both sides).
func (s *Shell) dumpLayout(path string) {
	write := func() bool {
		var out []layoutBox
		flowed := map[uintptr]*flowWidget{}
		for _, fw := range s.flow.nodes {
			flowed[coreglib.InternObject(fw.main).Native()] = fw
		}
		var walk func(w *gtk.Widget)
		walk = func(w *gtk.Widget) {
			if !w.IsDrawable() {
				return
			}
			var names []string
			if n := w.Name(); n != "" && !strings.HasPrefix(n, "Gtk") && !strings.HasPrefix(n, "Adw") {
				names = append(names, n)
			}
			if fw := flowed[coreglib.InternObject(w).Native()]; fw != nil {
				if fw.id != "" {
					names = append(names, "#"+fw.id)
				}
				for _, c := range fw.classes {
					names = append(names, "."+c)
				}
			}
			if len(names) > 0 {
				if r, ok := w.ComputeBounds(s.root); ok {
					for _, n := range names {
						out = append(out, layoutBox{Name: n, X: float64(r.X()), Y: float64(r.Y()), W: float64(r.Width()), H: float64(r.Height())})
					}
				}
			}
			for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				walk(gtk.BaseWidget(c))
			}
		}
		walk(gtk.BaseWidget(s.root))
		b, err := json.MarshalIndent(out, "", " ")
		if err == nil {
			err = os.WriteFile(path, b, 0o644)
		}
		if err != nil {
			log.Printf("dump-layout: %v", err)
			return false
		}
		return true
	}
	coreglib.TimeoutAdd(500, write)
}
