package flow

import (
	"fmt"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// selector is a complex selector as styles.css writes them: compounds
// joined by combinators, the last one the subject, which may end in a
// pseudo-element.
//
//	.a .b        descendant
//	.a > .b      child
//	.a + .b      next sibling
//	.b::before   the subject's ::before (or ::after)
//
// A compound is a tag (or *), an #id, .classes, attributes ([name],
// [name="value"]), :root, :empty, :disabled, :not(compound) and
// :has(compound), the last true when a descendant matches.
type selector struct {
	parts []compound
	// comb[i] joins parts[i] to parts[i+1]: ' ', '>' or '+'.
	comb []byte
	spec int
	// pseudo is "before" or "after" for a pseudo-element's rule.
	pseudo string
}

type compound struct {
	tag      string
	id       string
	classes  []string
	attrs    []attrSel
	root     bool // :root
	empty    bool // :empty
	disabled bool // :disabled
	not      []compound
	has      []compound
}

// attrSel is [name] (any) or [name="value"].
type attrSel struct {
	name, value string
	any         bool
}

func parseSelector(s string) (selector, error) {
	var sel selector
	comb := byte(' ')
	for _, f := range strings.Fields(s) {
		if f == ">" || f == "+" {
			comb = f[0]
			continue
		}
		if sel.pseudo != "" {
			return sel, fmt.Errorf("a pseudo-element ends the selector")
		}
		c, pseudo, err := parseCompound(f)
		if err != nil {
			return sel, err
		}
		if len(sel.parts) > 0 {
			sel.comb = append(sel.comb, comb)
		}
		comb = ' '
		sel.parts = append(sel.parts, c)
		sel.spec += c.specificity()
		sel.pseudo = pseudo
	}
	if len(sel.parts) == 0 {
		return sel, fmt.Errorf("empty selector")
	}
	return sel, nil
}

// parseCompound reads one compound, and the pseudo-element it ends in.
func parseCompound(s string) (compound, string, error) {
	var c compound
	for s != "" {
		switch {
		case strings.HasPrefix(s, "::"):
			p := s[2:]
			if p != "before" && p != "after" {
				return c, "", fmt.Errorf("unsupported pseudo-element %q", s)
			}
			return c, p, nil
		case strings.HasPrefix(s, ":not("), strings.HasPrefix(s, ":has("):
			inner, rest, err := parens(s[4:])
			if err != nil {
				return c, "", err
			}
			x, pseudo, err := parseCompound(inner)
			if err != nil || pseudo != "" {
				return c, "", fmt.Errorf("in %q: %v", s, err)
			}
			if s[1] == 'n' {
				c.not = append(c.not, x)
			} else {
				c.has = append(c.has, x)
			}
			s = rest
			continue
		case s[0] == '[':
			end := strings.IndexByte(s, ']')
			if end < 0 {
				return c, "", fmt.Errorf("unclosed [ in %q", s)
			}
			a := attrSel{any: true}
			body := s[1:end]
			if name, v, ok := strings.Cut(body, "="); ok {
				a = attrSel{name: name, value: strings.Trim(v, `"'`)}
			} else {
				a.name = body
			}
			c.attrs = append(c.attrs, a)
			s = s[end+1:]
			continue
		}
		i := 1
		for i < len(s) && !strings.ContainsRune(".#:[", rune(s[i])) {
			i++
		}
		tok := s[:i]
		switch tok[0] {
		case '.':
			c.classes = append(c.classes, tok[1:])
		case '#':
			c.id = tok[1:]
		case ':':
			switch tok {
			case ":root":
				c.root = true
			case ":empty":
				c.empty = true
			case ":disabled":
				c.disabled = true
			default:
				return c, "", fmt.Errorf("unsupported %q", tok)
			}
		default:
			c.tag = tok
		}
		s = s[i:]
	}
	return c, "", nil
}

// parens splits "(inner)rest" at the parenthesis that closes the first.
func parens(s string) (inner, rest string, err error) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[1:i], s[i+1:], nil
			}
		}
	}
	return "", "", fmt.Errorf("unclosed ( in %q", s)
}

// specificity is CSS's: 100 an id, 10 a class, attribute or pseudo-class,
// 1 a tag; :not() and :has() count as their argument.
func (c compound) specificity() int {
	n := 10 * (len(c.classes) + len(c.attrs))
	if c.id != "" {
		n += 100
	}
	if c.tag != "" && c.tag != "*" {
		n++
	}
	for _, b := range []bool{c.root, c.empty, c.disabled} {
		if b {
			n += 10
		}
	}
	for _, x := range c.not {
		n += x.specificity()
	}
	for _, x := range c.has {
		n += x.specificity()
	}
	return n
}

func (c compound) match(n *uitree.Node) bool {
	if n == nil || n.IsText() {
		return false
	}
	if c.tag != "" && c.tag != "*" && n.Tag != c.tag {
		return false
	}
	if c.id != "" && n.ID != c.id {
		return false
	}
	if c.root && n.Parent() != nil {
		return false
	}
	if c.disabled && !n.Disabled {
		return false
	}
	if c.empty && len(n.Children()) > 0 {
		return false
	}
	for _, cl := range c.classes {
		if !n.Has(cl) {
			return false
		}
	}
	for _, a := range c.attrs {
		if !a.match(n) {
			return false
		}
	}
	for _, x := range c.not {
		if x.match(n) {
			return false
		}
	}
	for _, x := range c.has {
		if n.Find(x.match) == nil {
			return false
		}
	}
	return true
}

func (a attrSel) match(n *uitree.Node) bool {
	if a.name == "hidden" {
		// The presenter keeps hidden as a field as well as an attribute.
		on := n.Hidden || n.HasAttr("hidden")
		return on && (a.any || n.Attr("hidden") == a.value)
	}
	if a.any {
		return n.HasAttr(a.name)
	}
	return n.HasAttr(a.name) && n.Attr(a.name) == a.value
}

func (s selector) match(n *uitree.Node) bool { return s.matchAt(len(s.parts)-1, n) }

// matchAt matches parts[:i+1] with parts[i] on n, trying every ancestor a
// descendant combinator could mean.
func (s selector) matchAt(i int, n *uitree.Node) bool {
	if !s.parts[i].match(n) {
		return false
	}
	if i == 0 {
		return true
	}
	switch s.comb[i-1] {
	case '>':
		return s.matchAt(i-1, n.Parent())
	case '+':
		return s.matchAt(i-1, prevElement(n))
	}
	for x := n.Parent(); x != nil; x = x.Parent() {
		if s.matchAt(i-1, x) {
			return true
		}
	}
	return false
}

// prevElement is the element just before n among its parent's children.
func prevElement(n *uitree.Node) *uitree.Node {
	p := n.Parent()
	if p == nil {
		return nil
	}
	var prev *uitree.Node
	for _, c := range p.Elements() {
		if c.NID == n.NID {
			return prev
		}
		prev = c
	}
	return nil
}
