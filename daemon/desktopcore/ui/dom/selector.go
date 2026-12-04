package dom

import (
	"fmt"
	"strconv"
	"strings"
)

// The selector subset index.ts and the parity scenarios use: selector lists
// (a, b), descendant and child combinators, and compounds of tag, #id,
// .class, [attr], [attr="v"], :not(compound) and :nth-child(n).

type selector struct {
	// parts[0] is the leftmost compound; combs[i] joins parts[i] and parts[i+1].
	parts []compound
	combs []byte // ' ' descendant, '>' child
}

type compound struct {
	tag      string
	id       string
	classes  []string
	attrs    []attrTest
	nots     []compound
	nthChild int
}

type attrTest struct {
	name  string
	value string
	exact bool
}

var selectorCache = map[string][]selector{}

func parseSelectorList(src string) ([]selector, error) {
	if s, ok := selectorCache[src]; ok {
		return s, nil
	}
	var out []selector
	for _, part := range splitTop(src, ',') {
		sel, err := parseComplex(strings.TrimSpace(part))
		if err != nil {
			return nil, err
		}
		out = append(out, sel)
	}
	selectorCache[src] = out
	return out, nil
}

// splitTop splits on sep outside brackets, parentheses and quotes.
func splitTop(s string, sep byte) []string {
	var out []string
	depth := 0
	quote := byte(0)
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[' || c == '(':
			depth++
		case c == ']' || c == ')':
			depth--
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func parseComplex(src string) (selector, error) {
	var sel selector
	i := 0
	pendingComb := byte(0)
	for i < len(src) {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\n' {
			if len(sel.parts) > 0 && pendingComb == 0 {
				pendingComb = ' '
			}
			i++
			continue
		}
		if c == '>' {
			pendingComb = '>'
			i++
			continue
		}
		comp, n, err := parseCompound(src[i:])
		if err != nil {
			return sel, fmt.Errorf("selector %q: %w", src, err)
		}
		if len(sel.parts) > 0 {
			if pendingComb == 0 {
				pendingComb = ' '
			}
			sel.combs = append(sel.combs, pendingComb)
		}
		pendingComb = 0
		sel.parts = append(sel.parts, comp)
		i += n
	}
	if len(sel.parts) == 0 {
		return sel, fmt.Errorf("empty selector %q", src)
	}
	return sel, nil
}

func isIdent(c byte) bool {
	return c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func readIdent(s string) (string, int) {
	i := 0
	for i < len(s) && isIdent(s[i]) {
		i++
	}
	return s[:i], i
}

func parseCompound(s string) (compound, int, error) {
	var c compound
	i := 0
	if i < len(s) && s[i] == '*' {
		i++
	} else if id, n := readIdent(s); n > 0 {
		c.tag = strings.ToLower(id)
		i += n
	}
	for i < len(s) {
		switch s[i] {
		case '#':
			id, n := readIdent(s[i+1:])
			c.id = id
			i += 1 + n
		case '.':
			cls, n := readIdent(s[i+1:])
			c.classes = append(c.classes, cls)
			i += 1 + n
		case '[':
			end := strings.IndexByte(s[i:], ']')
			if end < 0 {
				return c, 0, fmt.Errorf("unclosed [")
			}
			body := s[i+1 : i+end]
			var t attrTest
			if name, value, ok := strings.Cut(body, "="); ok {
				t = attrTest{name: strings.TrimSpace(name), value: strings.Trim(strings.TrimSpace(value), `"'`), exact: true}
			} else {
				t = attrTest{name: strings.TrimSpace(body)}
			}
			c.attrs = append(c.attrs, t)
			i += end + 1
		case ':':
			rest := s[i+1:]
			name, n := readIdent(rest)
			if n >= len(rest) || rest[n] != '(' {
				return c, 0, fmt.Errorf("unsupported pseudo-class :%s", name)
			}
			depth, j := 0, n
			for ; j < len(rest); j++ {
				if rest[j] == '(' {
					depth++
				} else if rest[j] == ')' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			arg := rest[n+1 : j]
			switch name {
			case "not":
				inner, _, err := parseCompound(arg)
				if err != nil {
					return c, 0, err
				}
				c.nots = append(c.nots, inner)
			case "nth-child":
				k, err := strconv.Atoi(strings.TrimSpace(arg))
				if err != nil {
					return c, 0, fmt.Errorf("unsupported :nth-child(%s)", arg)
				}
				c.nthChild = k
			default:
				return c, 0, fmt.Errorf("unsupported pseudo-class :%s", name)
			}
			i += 1 + j + 1
		default:
			return c, i, nil
		}
	}
	return c, i, nil
}

func (c *compound) matches(n *Node) bool {
	if n.Kind != ElementNode {
		return false
	}
	if c.tag != "" && !strings.EqualFold(n.Tag, c.tag) {
		return false
	}
	if c.id != "" && n.Attr("id") != c.id {
		return false
	}
	for _, cls := range c.classes {
		if !n.HasClass(cls) {
			return false
		}
	}
	for _, t := range c.attrs {
		v, ok := n.GetAttribute(t.name)
		if !ok || t.exact && v != t.value {
			return false
		}
	}
	for i := range c.nots {
		if c.nots[i].matches(n) {
			return false
		}
	}
	if c.nthChild > 0 {
		p := n.parent
		if p == nil {
			return false
		}
		idx := 0
		for _, sib := range p.children {
			if sib.Kind == ElementNode {
				idx++
			}
			if sib == n {
				break
			}
		}
		if idx != c.nthChild {
			return false
		}
	}
	return true
}

// matches tests sel right to left, with scope bounding the ancestor search.
func (s *selector) matches(n *Node, scope *Node) bool {
	return s.matchFrom(len(s.parts)-1, n, scope)
}

func (s *selector) matchFrom(i int, n *Node, scope *Node) bool {
	if !s.parts[i].matches(n) {
		return false
	}
	if i == 0 {
		return true
	}
	switch s.combs[i-1] {
	case '>':
		p := n.parent
		return p != nil && s.matchFrom(i-1, p, scope)
	default:
		for p := n.parent; p != nil; p = p.parent {
			if s.matchFrom(i-1, p, scope) {
				return true
			}
		}
		return false
	}
}

func mustSelectors(sel string) []selector {
	list, err := parseSelectorList(sel)
	if err != nil {
		panic(err)
	}
	return list
}

// Matches is element.matches(sel).
func (n *Node) Matches(sel string) bool {
	for _, s := range mustSelectors(sel) {
		if s.matches(n, n.doc.Root) {
			return true
		}
	}
	return false
}

// QuerySelectorAll is querySelectorAll on n's descendants, in tree order.
func (n *Node) QuerySelectorAll(sel string) []*Node {
	list := mustSelectors(sel)
	var out []*Node
	for _, c := range n.children {
		c.walk(func(x *Node) bool {
			for i := range list {
				if list[i].matches(x, n.doc.Root) {
					out = append(out, x)
					break
				}
			}
			return true
		})
	}
	return out
}

// QuerySelector is querySelector on n's descendants.
func (n *Node) QuerySelector(sel string) *Node {
	list := mustSelectors(sel)
	var found *Node
	for _, c := range n.children {
		c.walk(func(x *Node) bool {
			if found != nil {
				return false
			}
			for i := range list {
				if list[i].matches(x, n.doc.Root) {
					found = x
					return false
				}
			}
			return true
		})
		if found != nil {
			break
		}
	}
	return found
}

// Closest is element.closest(sel).
func (n *Node) Closest(sel string) *Node {
	for x := n; x != nil && x.Kind == ElementNode; x = x.parent {
		if x.Matches(sel) {
			return x
		}
	}
	return nil
}
