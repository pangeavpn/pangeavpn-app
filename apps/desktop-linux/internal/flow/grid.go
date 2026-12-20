package flow

import (
	"strconv"
	"strings"
)

// GridPlan is the part of CSS grid layout styles.css uses (the drawer's
// hero card, the poster's columns of cards): explicit columns (auto, fr,
// px, or repeat(auto-fill, minmax(Npx, 1fr))), auto rows, items placed
// by line numbers or auto-placed row by row (sparse), spans, gaps, and
// align-items. GTK has no such layout; the shell's layout manager
// measures its children and asks Arrange where they go.
type GridPlan struct {
	// Tracks is Layout.Tracks.
	Tracks         string
	ColGap, RowGap int
	// Align is align-items (Stretch, Start, Center, End).
	Align Align
}

// GridItem is one item as the arrangement needs it.
type GridItem struct {
	// Col and Row are Layout.GridCol and GridRow ("" auto).
	Col, Row string
	// Width is its max-content width; Height its height at a width.
	Width  int
	Height func(width int) int
	// FixedW and FixedH: it has a width (height) of its own, so it sits
	// at the start of its area (centred with Center) rather than
	// stretching across it.
	FixedW, FixedH bool
	// Align is align-self (0: the grid's align-items).
	Align Align
}

// GridCell is an item's box in the grid.
type GridCell struct{ X, Y, W, H int }

type track struct {
	px   int
	fr   float64
	auto bool
}

// tracks reads Tracks: the explicit tracks, or for "fill N" the minimum
// of each auto-filled column.
func (g GridPlan) tracks() (ts []track, fill int) {
	f := strings.Fields(g.Tracks)
	if len(f) == 2 && f[0] == "fill" {
		n, _ := strconv.Atoi(strings.TrimSuffix(f[1], "px"))
		return nil, max(n, 1)
	}
	for _, s := range f {
		switch {
		case s == "auto":
			ts = append(ts, track{auto: true})
		case strings.HasSuffix(s, "fr"):
			v, _ := strconv.ParseFloat(strings.TrimSuffix(s, "fr"), 64)
			ts = append(ts, track{fr: v})
		default:
			v, _ := strconv.Atoi(strings.TrimSuffix(s, "px"))
			ts = append(ts, track{px: v})
		}
	}
	if len(ts) == 0 {
		ts = []track{{fr: 1}}
	}
	return ts, 0
}

// columns is the track list for a width.
func (g GridPlan) columns(width int) []track {
	ts, fill := g.tracks()
	if fill == 0 {
		return ts
	}
	n := max(1, (width+g.ColGap)/(fill+g.ColGap))
	ts = make([]track, n)
	for i := range ts {
		ts[i] = track{fr: 1}
	}
	return ts
}

// line reads a placement: "" auto; "2" line 2, one track; "1 / 3"; "1 / -1"
// to the last line. It gives the 0-based start and the span; start -1 is
// auto.
func line(s string, n int) (start, span int) {
	s = strings.TrimSpace(s)
	if s == "" {
		return -1, 1
	}
	a, b, ok := strings.Cut(s, "/")
	from, _ := strconv.Atoi(strings.TrimSpace(a))
	if from < 0 {
		from = n + 2 + from
	}
	start = max(from-1, 0)
	if !ok {
		return start, 1
	}
	to, _ := strconv.Atoi(strings.TrimSpace(b))
	if to < 0 {
		to = n + 2 + to
	}
	return start, max(to-1-start, 1)
}

type placed struct{ col, cspan, row, rspan int }

// place runs CSS grid's placement for n columns: items locked to both
// lines, then to a row, then the rest in order with a cursor that only
// moves forward (grid-auto-flow: row).
func place(items []GridItem, n int) []placed {
	out := make([]placed, len(items))
	var used [][]bool
	free := func(r, c, rs, cs int) bool {
		if c+cs > n {
			return false
		}
		for y := r; y < r+rs; y++ {
			for x := c; x < c+cs; x++ {
				if y < len(used) && used[y][x] {
					return false
				}
			}
		}
		return true
	}
	take := func(i int, p placed) {
		for len(used) < p.row+p.rspan {
			used = append(used, make([]bool, n))
		}
		for y := p.row; y < p.row+p.rspan; y++ {
			for x := p.col; x < p.col+p.cspan; x++ {
				used[y][x] = true
			}
		}
		out[i] = p
	}
	type want struct{ c, cs, r, rs int }
	ws := make([]want, len(items))
	for i, it := range items {
		c, cs := line(it.Col, n)
		r, rs := line(it.Row, 0)
		ws[i] = want{c, min(cs, n), r, rs}
		if c >= 0 {
			ws[i].c = min(c, n-1)
			ws[i].cs = max(1, min(cs, n-ws[i].c))
		}
	}
	done := make([]bool, len(items))
	for i, w := range ws {
		if w.c >= 0 && w.r >= 0 {
			take(i, placed{w.c, w.cs, w.r, w.rs})
			done[i] = true
		}
	}
	for i, w := range ws {
		if done[i] || w.r < 0 {
			continue
		}
		c := 0
		for !free(w.r, c, w.rs, w.cs) && c < n {
			c++
		}
		take(i, placed{min(c, n-w.cs), w.cs, w.r, w.rs})
		done[i] = true
	}
	r, c := 0, 0
	for i, w := range ws {
		if done[i] {
			continue
		}
		if w.c >= 0 {
			if c > w.c {
				r++
			}
			c = w.c
			for !free(r, c, w.rs, w.cs) {
				r++
			}
		} else {
			for !free(r, c, w.rs, w.cs) {
				if c++; c+w.cs > n {
					r, c = r+1, 0
				}
			}
		}
		take(i, placed{c, w.cs, r, w.rs})
		c += w.cs
	}
	return out
}

// Width is the grid's max-content width.
func (g GridPlan) Width(items []GridItem) int {
	ts, fill := g.tracks()
	if fill > 0 {
		w := fill
		for _, it := range items {
			w = max(w, it.Width)
		}
		return w
	}
	ps := place(items, len(ts))
	total := g.ColGap * (len(ts) - 1)
	for i, t := range ts {
		w := t.px
		if t.px == 0 {
			for j, p := range ps {
				if p.col == i && p.cspan == 1 {
					w = max(w, items[j].Width)
				}
			}
		}
		total += w
	}
	return total
}

// Arrange places the items in a grid width wide: each item's box, and the
// grid's height.
func (g GridPlan) Arrange(width int, items []GridItem) ([]GridCell, int) {
	ts := g.columns(width)
	n := len(ts)
	ps := place(items, n)

	// Columns: px as given, auto at the widest item alone in it, and the
	// fr tracks share what is left.
	cols := make([]int, n)
	used := g.ColGap * (n - 1)
	var frs float64
	for i, t := range ts {
		switch {
		case t.fr > 0:
			frs += t.fr
			continue
		case t.auto:
			for j, p := range ps {
				if p.col == i && p.cspan == 1 {
					cols[i] = max(cols[i], items[j].Width)
				}
			}
		default:
			cols[i] = t.px
		}
		used += cols[i]
	}
	if frs > 0 {
		left := max(width-used, 0)
		given := 0
		var acc float64
		for i, t := range ts {
			if t.fr == 0 {
				continue
			}
			acc += t.fr
			// Whole pixels, the remainder kept on the last share.
			end := int(float64(left)*acc/frs + 0.5)
			cols[i] = end - given
			given = end
		}
	}
	xs := make([]int, n+1)
	for i := range n {
		xs[i+1] = xs[i] + cols[i] + g.ColGap
	}
	spanW := func(p placed) int {
		return xs[p.col+p.cspan] - xs[p.col] - g.ColGap
	}
	itemW := func(j int) int {
		w := spanW(ps[j])
		if items[j].FixedW {
			w = min(items[j].Width, w)
		}
		return w
	}

	// Rows: auto, as tall as the tallest item in just that row; an item
	// across rows that needs more shares the difference among them.
	rowsN := 0
	for _, p := range ps {
		rowsN = max(rowsN, p.row+p.rspan)
	}
	rows := make([]int, rowsN)
	hs := make([]int, len(items))
	for j, it := range items {
		if it.Height != nil {
			hs[j] = it.Height(itemW(j))
		}
		if p := ps[j]; p.rspan == 1 {
			rows[p.row] = max(rows[p.row], hs[j])
		}
	}
	for j, p := range ps {
		if p.rspan < 2 {
			continue
		}
		have := g.RowGap * (p.rspan - 1)
		for r := p.row; r < p.row+p.rspan; r++ {
			have += rows[r]
		}
		if extra := hs[j] - have; extra > 0 {
			for k := range p.rspan {
				rows[p.row+k] += extra/p.rspan + b2i(k < extra%p.rspan)
			}
		}
	}
	ys := make([]int, rowsN+1)
	for i := range rowsN {
		ys[i+1] = ys[i] + rows[i] + g.RowGap
	}
	height := 0
	if rowsN > 0 {
		height = ys[rowsN] - g.RowGap
	}

	cells := make([]GridCell, len(items))
	for j, p := range ps {
		areaH := ys[p.row+p.rspan] - ys[p.row] - g.RowGap
		c := GridCell{X: xs[p.col], Y: ys[p.row], W: itemW(j), H: areaH}
		a := items[j].Align
		if a == 0 {
			a = g.Align
		}
		if a != Stretch && a != Fill || items[j].FixedH {
			c.H = min(hs[j], areaH)
			switch a {
			case Center:
				c.Y += (areaH - c.H) / 2
			case End:
				c.Y += areaH - c.H
			}
		}
		cells[j] = c
	}
	return cells, height
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
