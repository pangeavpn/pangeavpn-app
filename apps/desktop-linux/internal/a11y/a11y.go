// Package a11y reads what the presenter's element tree says to assistive
// technology: the role, aria-* attributes and labels index.html and index.ts
// maintain (translated by the presenter's i18n pass), as the renderer's
// accessibility tree had them. The GTK shell sets what it reads here on the
// widget it draws for the element and holds no accessible text of its own.
//
// It has no GTK dependency, so it builds and tests anywhere.
package a11y

import (
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// Role is a WAI-ARIA role name. RoleDefault leaves the widget's own role.
type Role string

const (
	RoleDefault Role = ""
	// RolePresentation is role="presentation" or "none", and every element
	// with aria-hidden="true": it and what is under it are not presented.
	RolePresentation Role = "presentation"
	// RoleToggleButton is a button with aria-pressed, which ARIA still calls
	// a button and accessibility APIs call a toggle button.
	RoleToggleButton Role = "togglebutton"

	RoleAlert       Role = "alert"
	RoleAlertDialog Role = "alertdialog"
	RoleButton      Role = "button"
	RoleCheckbox    Role = "checkbox"
	RoleComboBox    Role = "combobox"
	RoleDialog      Role = "dialog"
	RoleGroup       Role = "group"
	RoleHeading     Role = "heading"
	RoleImg         Role = "img"
	RoleLink        Role = "link"
	RoleNavigation  Role = "navigation"
	RoleRadio       Role = "radio"
	RoleRadioGroup  Role = "radiogroup"
	RoleRegion      Role = "region"
	RoleStatus      Role = "status"
)

// roles are the role attribute's values a shell can honour: the concrete
// ARIA roles, under their own names.
var roles = map[string]Role{
	"alert": RoleAlert, "alertdialog": RoleAlertDialog, "article": "article",
	"button": RoleButton, "checkbox": RoleCheckbox, "combobox": RoleComboBox,
	"dialog": RoleDialog, "form": "form", "group": RoleGroup,
	"heading": RoleHeading, "img": RoleImg, "link": RoleLink, "list": "list",
	"listbox": "listbox", "listitem": "listitem", "log": "log", "main": "main",
	"menu": "menu", "menuitem": "menuitem", "menuitemcheckbox": "menuitemcheckbox",
	"menuitemradio": "menuitemradio", "navigation": RoleNavigation,
	"none": RolePresentation, "note": "note", "option": "option",
	"presentation": RolePresentation, "radio": RoleRadio,
	"radiogroup": RoleRadioGroup, "region": RoleRegion, "search": "search",
	"searchbox": "searchbox", "separator": "separator", "status": RoleStatus,
	"switch": "switch", "tab": "tab", "tablist": "tablist",
	"tabpanel": "tabpanel", "textbox": "textbox", "timer": "timer",
	"toolbar": "toolbar", "tooltip": "tooltip",
}

// nameFromContent are the roles ARIA names from their text content.
var nameFromContent = map[Role]bool{
	RoleButton: true, RoleToggleButton: true, RoleCheckbox: true,
	RoleHeading: true, RoleLink: true, RoleRadio: true, "menuitem": true,
	"menuitemcheckbox": true, "menuitemradio": true, "option": true,
	"switch": true, "tab": true, "tooltip": true,
}

// Tri is an ARIA state that may be absent: aria-pressed, aria-checked,
// aria-expanded, aria-selected.
type Tri int8

const (
	Unset Tri = iota
	False
	True
	Mixed
)

// Props is one element as assistive technology is to see it. It is
// comparable, so a shell can tell whether anything changed.
type Props struct {
	Role Role
	// Level is a heading's level (h1 to h6, or aria-level).
	Level int
	// Label is the accessible name the shell must set: aria-labelledby's
	// text, aria-label, or a form control's <label>. Empty leaves the name
	// to the widget's own content.
	Label string
	// Description is aria-describedby's text. Empty leaves it to the
	// widget (its tooltip, the element's title).
	Description string

	Pressed, Checked, Expanded, Selected Tri
	Busy, Invalid                        bool
	// HasPopup is aria-haspopup; Modal is aria-modal.
	HasPopup, Modal bool
}

// Reader reads elements of one document. It caches the document's
// <label for> elements for a revision; the zero value is ready to use.
type Reader struct {
	d      *uitree.Document
	rev    int64
	labels map[string][]*uitree.Node
}

// Of reads n, an element of d. A nil or text node has no properties.
func (r *Reader) Of(d *uitree.Document, n *uitree.Node) Props {
	if d == nil || n == nil || n.IsText() {
		return Props{}
	}
	if r.d != d || r.rev != d.Rev() {
		r.d, r.rev, r.labels = d, d.Rev(), nil
	}
	p := Props{Role: roleOf(n)}
	if p.Role == RolePresentation {
		// Nothing else of it is presented.
		return p
	}
	if p.Role == RoleHeading {
		p.Level = headingLevel(n)
	}
	p.Label = r.label(n, p.Role)
	if p.Role == RoleComboBox && p.Label == "" && n.Tag == "select" {
		// A combo box is named by its author only. With no label, the
		// widget's own role keeps the chosen option as its name.
		p.Role = RoleDefault
	}
	if p.Role == RoleDefault && p.Label != "" {
		// A container the author named (<div aria-label>): the renderer
		// exposed the name, and a nameless generic box cannot carry one.
		switch n.Tag {
		case "section":
			p.Role = RoleRegion
		case "div", "ul", "ol", "form", "fieldset", "aside", "header", "footer":
			p.Role = RoleGroup
		}
	}
	if ids := n.Attr("aria-describedby"); ids != "" {
		p.Description = r.refText(ids)
	}
	p.Pressed = tri(n, "aria-pressed", true)
	p.Expanded = tri(n, "aria-expanded", false)
	p.Selected = tri(n, "aria-selected", false)
	if n.Checked != nil {
		// A checkbox's or radio's own state.
		p.Checked = False
		if *n.Checked {
			p.Checked = True
		}
	} else {
		p.Checked = tri(n, "aria-checked", true)
	}
	p.Busy = n.Attr("aria-busy") == "true"
	if v, ok := n.Attrs["aria-invalid"]; ok && v != "" && v != "false" {
		p.Invalid = true
	}
	if v, ok := n.Attrs["aria-haspopup"]; ok && v != "" && v != "false" {
		p.HasPopup = true
	}
	p.Modal = n.Attr("aria-modal") == "true"
	return p
}

func tri(n *uitree.Node, attr string, mixed bool) Tri {
	switch n.Attr(attr) {
	case "true":
		return True
	case "false":
		return False
	case "mixed":
		if mixed {
			return Mixed
		}
	}
	return Unset
}

// explicitRole is the first role the role attribute names that is one.
func explicitRole(n *uitree.Node) (Role, bool) {
	for _, name := range strings.Fields(strings.ToLower(n.Attr("role"))) {
		if r, ok := roles[name]; ok {
			return r, true
		}
	}
	return RoleDefault, false
}

// roleOf is the element's role: aria-hidden first, then the role
// attribute, then what HTML gives the tag where a native widget would not
// say so itself. What an image holds is the image's (ARIA's "children
// presentational"): a native button's content is its own widget's already,
// a <span role="img"> is a box of other widgets.
func roleOf(n *uitree.Node) Role {
	if n.Attr("aria-hidden") == "true" {
		return RolePresentation
	}
	for a := n.Parent(); a != nil; a = a.Parent() {
		if r, _ := explicitRole(a); r == RoleImg {
			return RolePresentation
		}
	}
	if r, ok := explicitRole(n); ok {
		if r == RoleButton && n.HasAttr("aria-pressed") {
			return RoleToggleButton
		}
		return r
	}
	switch n.Tag {
	case "button":
		if n.HasAttr("aria-pressed") {
			return RoleToggleButton
		}
	case "input":
		switch n.Attr("type") {
		case "checkbox":
			return RoleCheckbox
		case "radio":
			return RoleRadio
		}
	case "select":
		return RoleComboBox
	case "a":
		if n.HasAttr("href") {
			return RoleLink
		}
	case "nav":
		return RoleNavigation
	case "h1", "h2", "h3", "h4", "h5", "h6":
		return RoleHeading
	}
	return RoleDefault
}

func headingLevel(n *uitree.Node) int {
	if v := n.Attr("aria-level"); len(v) == 1 && v[0] >= '1' && v[0] <= '9' {
		return int(v[0] - '0')
	}
	if len(n.Tag) == 2 && n.Tag[0] == 'h' && n.Tag[1] >= '1' && n.Tag[1] <= '6' {
		return int(n.Tag[1] - '0')
	}
	// ARIA's default for a heading with no level.
	return 2
}

// label is the name the shell has to set, by the accessible name
// computation's order: aria-labelledby, aria-label, a form control's
// <label>. A role named from its content keeps the widget's own content
// as its name unless that would differ from what the renderer exposed.
func (r *Reader) label(n *uitree.Node, role Role) string {
	if ids := n.Attr("aria-labelledby"); ids != "" {
		if s := r.refText(ids); s != "" {
			return s
		}
	}
	if l := uitree.CollapseSpace(n.Attr("aria-label")); l != "" {
		return l
	}
	switch n.Tag {
	case "input", "select", "textarea":
		return r.controlLabel(n)
	}
	if nameFromContent[role] || (role == RoleDefault && n.Tag == "button") {
		// The widget's content says what the element shows; assistive
		// technology was told less (aria-hidden glyphs) or more (a labelled
		// icon). A toggle button is not named from its content natively.
		if name := text(n, true); role == RoleToggleButton || name != text(n, false) {
			return name
		}
	}
	return ""
}

// refText is the text of the elements an id list refers to (aria-labelledby,
// aria-describedby), in the list's order. A referenced element counts even
// when it is hidden itself, as the name computation has it.
func (r *Reader) refText(ids string) string {
	var parts []string
	for _, id := range strings.Fields(ids) {
		ref := r.d.Get(id)
		if ref == nil {
			continue
		}
		s := uitree.CollapseSpace(ref.Attr("aria-label"))
		if s == "" {
			s = text(ref, true)
		}
		if s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

// controlLabel is a form control's HTML label: every <label for> naming
// it, else the <label> it sits in.
func (r *Reader) controlLabel(n *uitree.Node) string {
	if n.ID != "" {
		if r.labels == nil {
			r.labels = map[string][]*uitree.Node{}
			if root := r.d.Root(); root != nil {
				for _, l := range root.FindAll(func(x *uitree.Node) bool { return x.Tag == "label" && x.HasAttr("for") }) {
					r.labels[l.Attr("for")] = append(r.labels[l.Attr("for")], l)
				}
			}
		}
		var parts []string
		for _, l := range r.labels[n.ID] {
			if s := text(l, true); s != "" {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Tag == "label" {
			return text(p, true)
		}
	}
	return ""
}

// phrasing are the tags that run on within a word or sentence; any other
// element's text stands apart from its siblings', as a box of its own does.
var phrasing = map[string]bool{
	"strong": true, "b": true, "em": true, "i": true, "a": true, "code": true,
	"kbd": true, "small": true, "u": true, "s": true, "sub": true, "sup": true,
}

// text is an element's text, whitespace collapsed, without what is not
// rendered (hidden, display: none) or is a form control. For assistive
// technology (at) it also leaves out aria-hidden content, and an element
// with an aria-label stands as its label.
func text(n *uitree.Node, at bool) string {
	var b strings.Builder
	appendText(&b, n, at)
	return uitree.CollapseSpace(b.String())
}

func appendText(b *strings.Builder, n *uitree.Node, at bool) {
	for _, c := range n.Children() {
		if c.IsText() {
			b.WriteString(c.Text)
			continue
		}
		if c.Hidden || c.CSS("display") == "none" {
			continue
		}
		switch c.Tag {
		case "input", "select", "textarea", "svg":
			continue
		case "br":
			b.WriteByte(' ')
			continue
		}
		if at && c.Attr("aria-hidden") == "true" {
			continue
		}
		apart := !phrasing[c.Tag]
		if apart {
			b.WriteByte(' ')
		}
		if l := uitree.CollapseSpace(c.Attr("aria-label")); at && l != "" {
			b.WriteString(l)
		} else {
			appendText(b, c, at)
		}
		if apart {
			b.WriteByte(' ')
		}
	}
}

// Away reports an element the page takes away from assistive technology,
// with all under it, while it may still be drawn: [hidden], inert (an
// overlay is over it: a full-screen one, or the recovery screen) or
// aria-hidden="true". Chromium left such a subtree out of the page's
// accessibility tree; a shell does the same for the layer that draws it.
func Away(n *uitree.Node) bool {
	return n != nil && (n.Hidden || n.HasAttr("inert") || n.Attr("aria-hidden") == "true")
}

// Find resolves the element a hand-built widget draws: "id", ".class" (the
// first element with the class, in document order), or either followed by
// a space and a tag or ".class" for the first such element under it
// ("menuBtn svg", "loginChooser .login-or").
func Find(d *uitree.Document, sel string) *uitree.Node {
	if d == nil {
		return nil
	}
	head, rest, nested := strings.Cut(sel, " ")
	var n *uitree.Node
	if cls, ok := strings.CutPrefix(head, "."); ok {
		if root := d.Root(); root != nil {
			n = root.FindClass(cls)
		}
	} else {
		n = d.Get(head)
	}
	if n == nil || !nested {
		return n
	}
	if cls, ok := strings.CutPrefix(rest, "."); ok {
		return n.FindClass(cls)
	}
	return n.FindTag(rest)
}
