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

// WrapItem is an item's natural width and whether it takes a line alone.
type WrapItem struct {
	Width    int
	FullLine bool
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
	if width < 0 || (w.Justify != Center && w.Justify != End) {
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
