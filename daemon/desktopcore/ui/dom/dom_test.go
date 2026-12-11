package dom

import (
	"slices"
	"testing"
)

const page = `<!doctype html><html><head><title>x</title></head><body>
<div id="a" class="row open" data-key="k1"><span>one</span><span>two</span></div>
<label id="lbl"><input id="cb" type="checkbox"> Toggle</label>
<select id="sel"><option value="x">X</option><option value="y" selected>Y</option></select>
<button id="b" disabled>Go</button>
<svg viewBox="0 0 1 1"><path d="M0 0"/></svg>
</body></html>`

func mustParse(t *testing.T) *Document {
	t.Helper()
	d, err := Parse(page)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestSelectorsAndState(t *testing.T) {
	d := mustParse(t)
	if got := len(d.QuerySelectorAll("#a span")); got != 2 {
		t.Fatalf("#a span: %d", got)
	}
	if n := d.QuerySelector(`.row[data-key="k1"] > span:nth-child(2)`); n == nil || n.TextContent() != "two" {
		t.Fatalf("nth-child: %v", n)
	}
	if v := d.GetElementByID("sel").Value(); v != "y" {
		t.Fatalf("select value %q", v)
	}
	d.GetElementByID("sel").SetValue("x")
	if i := d.GetElementByID("sel").SelectedIndex(); i != 0 {
		t.Fatalf("selectedIndex %d", i)
	}
}

func TestClickActivation(t *testing.T) {
	d := mustParse(t)
	cb := d.GetElementByID("cb")
	var log []string
	cb.AddEventListener("input", func(*Event) { log = append(log, "input") })
	cb.AddEventListener("change", func(e *Event) { log = append(log, "change") })
	d.GetElementByID("lbl").Click()
	if !cb.Checked() || !slices.Equal(log, []string{"input", "change"}) {
		t.Fatalf("label click: checked=%v log=%v", cb.Checked(), log)
	}
	clicked := false
	d.GetElementByID("b").AddEventListener("click", func(*Event) { clicked = true })
	d.GetElementByID("b").Click()
	if clicked {
		t.Fatal("disabled button fired click")
	}
}

func TestFlushSendsChangesAndRemovals(t *testing.T) {
	d := mustParse(t)
	snap := d.Snapshot()
	if len(snap.Nodes) == 0 {
		t.Fatal("empty snapshot")
	}
	if p := d.Flush(); len(p.Nodes) != 0 || len(p.Removed) != 0 {
		t.Fatalf("flush after snapshot not empty: %+v", p)
	}
	a := d.GetElementByID("a")
	first := a.Children()[0]
	a.AddClass("busy")
	first.Remove()
	n := d.CreateElement("em")
	n.SetData("key", "new")
	a.AppendChild(n)
	p := d.Flush()
	var keys []string
	for _, nj := range p.Nodes {
		keys = append(keys, nj.Key)
	}
	if !slices.Contains(keys, "#a") || !slices.Contains(keys, `#a/em[data-key=new]`) {
		t.Fatalf("patch keys %v", keys)
	}
	if !slices.Contains(p.Removed, first.NID) {
		t.Fatalf("removed %v lacks %d", p.Removed, first.NID)
	}
}

// The page sets the same markup and the same children on every status poll.
// That is not a change: no node is replaced and no patch goes out.
func TestSettingTheSameChildrenPatchesNothing(t *testing.T) {
	d, err := Parse(`<html><body><h2 id="h"></h2><p id="m"></p><span id="s"></span></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	h := d.GetElementByID("h")
	build := func() []any {
		strong := d.CreateElement("strong")
		strong.SetTextContent("apart")
		return []any{d.CreateTextNode("The world is "), strong, d.CreateTextNode("")}
	}
	h.SetChildren(build()...)
	m := d.GetElementByID("m")
	m.SetInnerHTML(`The world is <strong>apart</strong>`)
	d.Flush()
	first := h.ChildNodes()[0]

	h.SetChildren(build()...)
	m.SetInnerHTML(`The world is <strong>apart</strong>`)
	d.GetElementByID("s").SetTextContent("")
	d.GetElementByID("s").ReplaceChildren()
	if p := d.Flush(); !p.Empty() {
		t.Fatalf("the same children made a patch: %+v", p)
	}
	if h.ChildNodes()[0] != first {
		t.Fatal("the same children replaced the nodes")
	}

	// Different words are a change.
	m.SetInnerHTML(`The world is <strong>together</strong>`)
	if p := d.Flush(); p.Empty() {
		t.Fatal("new markup made no patch")
	}
	// A child that script has given a listener is not what markup makes.
	m.ChildNodes()[1].AddEventListener("click", func(*Event) {})
	m.SetInnerHTML(`The world is <strong>together</strong>`)
	if p := d.Flush(); p.Empty() {
		t.Fatal("markup over a child with a listener made no patch")
	}
}
