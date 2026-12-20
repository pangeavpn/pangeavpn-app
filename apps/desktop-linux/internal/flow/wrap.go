package flow

// WrapPlan is display: flex; flex-wrap: wrap as styles.css uses it (the
// multihop chips, the chips layout's regions): items at their natural
// width, left to right, onto a new line when the next would overflow,
// each line placed by justify-content. An item with flex-basis: 100%
// (FullLine) takes a line of its own, the line's whole width.
type WrapPlan struct {
	Gap, RowGap int
	// Justify is justify-content: Stretch (flex-start), Start, Center, End.
	Justify Align
}

// WrapItem is an item's natural width (its flex-basis), whether it takes
// a line alone and whether it grows (flex-grow: 1) into what its line
// leaves free.
type WrapItem struct {
	Width    int
	FullLine bool
	Grow     bool
}

// WrapSlot is where an item goes: its line, x and width.
type WrapSlot struct{ X, Line, W int }

// Lines places the items in a row width wide (width < 0: unbounded, one
// line but for the full-line items).
func (w WrapPlan) Lines(width int, items []WrapItem) []WrapSlot {
	out := make([]WrapSlot, len(items))
	x, ln := 0, 0
	alone := false // the line holds a full-line item
	for i, it := range items {
		nat := it.Width
		if width >= 0 {
			nat = min(nat, width)
		}
		if it.FullLine && width >= 0 {
			nat = width
		}
		switch {
		case i > 0 && (alone || it.FullLine):
			x, ln = 0, ln+1
		case x > 0 && width >= 0 && x+w.Gap+nat > width:
			x, ln = 0, ln+1
		case x > 0:
			x += w.Gap
		}
		alone = it.FullLine
		out[i] = WrapSlot{X: x, Line: ln, W: nat}
		x += nat
	}
	if width < 0 {
		return out
	}
	// flex-grow: what a line leaves free goes to its growing items, in
	// equal shares, and the items after each move along.
	for i := 0; i < len(out); {
		j := i
		grow := 0
		for j < len(out) && out[j].Line == out[i].Line {
			if items[j].Grow {
				grow++
			}
			j++
		}
		if free := width - (out[j-1].X + out[j-1].W); grow > 0 && free > 0 {
			shift, n := 0, 0
			for k := i; k < j; k++ {
				out[k].X += shift
				if items[k].Grow {
					// The last takes the remainder.
					extra := free / grow
					if n++; n == grow {
						extra = free - free/grow*(grow-1)
					}
					out[k].W += extra
					shift += extra
				}
			}
		}
		i = j
	}
	if w.Justify != Center && w.Justify != End {
		return out
	}
	// justify-content: what a line leaves free goes before its items
	// (End) or either side of them (Center).
	for i := 0; i < len(out); {
		j := i
		for j < len(out) && out[j].Line == out[i].Line {
			j++
		}
		free := width - (out[j-1].X + out[j-1].W)
		if w.Justify == Center {
			free /= 2
		}
		for k := i; k < j; k++ {
			out[k].X += max(free, 0)
		}
		i = j
	}
	return out
}
