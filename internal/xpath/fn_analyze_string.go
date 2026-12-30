package xpath

import (
	"fmt"
	"strconv"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

func init() {
	coreFuncs["analyze-string"] = fnAnalyzeString
}

// The names of the analyze-string result tree and the type the
// fn:analyze-string-result schema (F&O 3.1 §5.6.5) gives its elements, shared
// by all such trees. The elements are declared with anonymous complex types, so
// none is xs:untyped; the closest named type for them is xs:anyType.
var (
	asResult   = asName("analyze-string-result")
	asMatch    = asName("match")
	asNonMatch = asName("non-match")
	asGroup    = asName("group")
	asNr       = &xmltree.Name{Local: "nr"}
	asAnyType  = &xmltree.SchemaTypeName{Namespace: nsXS, Local: "anyType", Complex: true, Content: xmltree.ContentMixed}
)

// asName builds a name in the fn namespace.
func asName(local string) *xmltree.Name {
	return &xmltree.Name{Space: jsXFNS, Local: local, Prefix: "fn"}
}

// asBuilder makes the nodes of one result tree out of a few slabs.
type asBuilder struct{ xmltree.TreeAlloc }

// size makes room for the tree of the matches locs of a text of n bytes. For a
// match with groups it is an estimate: what is over is allocated by itself.
func (b *asBuilder) size(locs [][]int, n int) {
	nodes, kids, exts, pos := 2, 1+len(locs), 1+len(locs), 0
	gap := func(to int) {
		if to > pos {
			nodes, kids, exts = nodes+2, kids+2, exts+1
		}
	}
	for _, loc := range locs {
		gap(loc[0])
		pos = loc[1]
		nodes, kids = nodes+2, kids+1
		for g := 2; g < len(loc); g += 2 {
			if loc[g] >= 0 {
				nodes, kids, exts = nodes+2, kids+2, exts+2
			}
		}
	}
	gap(n)
	b.Reset(nodes, kids, exts)
}

// element adds a typed element of the given name to parent, with room for n
// children.
func (b *asBuilder) element(parent *xmltree.Node, name *xmltree.Name, n int) *xmltree.Node {
	el := b.Node()
	el.Kind, el.NameRef, el.Children = xmltree.KindElement, name, b.Ptrs(n)
	b.Ext(el)
	el.SetSchemaType(asAnyType)
	parent.Append(el)
	return el
}

func (b *asBuilder) text(parent *xmltree.Node, s string) {
	t := b.Node()
	t.Kind, t.Value = xmltree.KindText, s
	parent.Append(t)
}

// fnAnalyzeString implements fn:analyze-string($input, $pattern[, $flags]): an
// fn:analyze-string-result element whose fn:match / fn:non-match children
// partition $input in order, each match carrying its participating capturing
// groups as (nested) fn:group elements with an nr attribute. An empty $input
// yields an empty result element (analyzeString-002a/022/023).
func fnAnalyzeString(c *Context, a []Object) (Object, error) {
	input := ""
	if !jsIsEmpty(arg(a, 0)) {
		input = ToString(arg(a, 0))
	}
	flags := ""
	if len(a) > 2 {
		flags = ToString(arg(a, 2))
	}
	re, matchesEmpty, err := compileRegexEmpty(c, ToString(arg(a, 1)), flags)
	if err != nil {
		return nil, err
	}
	if matchesEmpty {
		return nil, fmt.Errorf("err:FORX0003: the pattern matches a zero-length string")
	}
	parents := asGroupParents(ToString(arg(a, 1)), flags)
	locs, err := re.FindAll(input)
	if err != nil {
		return nil, err
	}
	var b asBuilder
	b.size(locs, len(input))
	doc := b.Node()
	doc.Kind, doc.Children = xmltree.KindDocument, b.Ptrs(1)
	top := len(locs)
	pos := 0
	for _, loc := range locs {
		if loc[0] > pos {
			top++
		}
		pos = loc[1]
	}
	if pos < len(input) {
		top++
	}
	root := b.element(doc, asResult, top)
	pos = 0
	for _, loc := range locs {
		if loc[0] > pos {
			b.text(b.element(root, asNonMatch, 1), input[pos:loc[0]])
		}
		kids := 0
		if len(loc) == 2 {
			kids = 1
		}
		g := 1
		b.groups(b.element(root, asMatch, kids), input, loc, parents, &g, 0, loc[0], loc[1])
		pos = loc[1]
	}
	if pos < len(input) {
		b.text(b.element(root, asNonMatch, 1), input[pos:])
	}
	// The nodes are told apart, and put in document order, by their numbers
	// (generate-id, <<, union).
	doc.SetEphemeral(true)
	xmltree.AssignOrder(doc)
	return NodeSet{root}, nil
}

// groups fills parent (capturing group cur, 0 for the match itself) with
// input[from:to], wrapping every capturing group nested directly in cur that
// took part in the match in an fn:group element. *g is the next group number
// to consider; groups are numbered by opening parenthesis, so the groups
// nested in cur follow it directly and the first one that is not ends cur. A
// group whose capture lies outside the span (an earlier iteration of a
// repeated outer group) is skipped. Nesting comes from the pattern
// (parents), not from the positions: (a)(b?) and (a(b?)) capture the same
// spans of "a", but only in the second is the empty group 2 inside group 1.
func (b *asBuilder) groups(parent *xmltree.Node, input string, loc, parents []int, g *int, cur, from, to int) {
	pos := from
	n := len(loc) / 2
	for *g < n && asWithin(parents, *g, cur) {
		gs, ge := loc[2**g], loc[2**g+1]
		if gs < 0 || gs < pos || ge > to {
			*g++
			continue
		}
		if gs > pos {
			b.text(parent, input[pos:gs])
		}
		grp := b.element(parent, asGroup, 0)
		nr := b.Node()
		nr.Kind, nr.NameRef, nr.Value, nr.Parent = xmltree.KindAttribute, asNr, strconv.Itoa(*g), grp
		b.Ext(nr)
		nr.SetTypeAnno(int32(XSpositiveInteger)) // as in the schema
		grp.Attrs = append(b.Ptrs(1), nr)
		self := *g
		*g++
		b.groups(grp, input, loc, parents, g, self, gs, ge)
		pos = ge
	}
	if to > pos {
		b.text(parent, input[pos:to])
	}
}

// asWithin reports whether capturing group g lies inside group cur (0: the
// whole match, which contains every group).
func asWithin(parents []int, g, cur int) bool {
	for g > 0 {
		if g == cur {
			return true
		}
		if g >= len(parents) {
			return false
		}
		g = parents[g]
	}
	return cur == 0
}

// asGroupParents returns, for every capturing group of an XPath regex, the
// number of the capturing group it is nested in (0 for none), read off the
// pattern's parentheses: an escaped character and a character class (which
// may nest through subtraction, [a-z-[aeiou]]) hold none, and (?:...) is a
// group that captures nothing. With the q flag nothing is a group.
func asGroupParents(pattern, flags string) []int {
	parents := []int{0}
	for _, f := range flags {
		if f == 'q' {
			return parents
		}
	}
	var open []int // enclosing groups, innermost last; 0 = non-capturing
	class := 0
	rs := []rune(pattern)
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; {
		case r == '\\':
			i++
		case r == '[':
			class++
		case r == ']' && class > 0:
			class--
		case class > 0:
		case r == '(':
			if i+2 < len(rs) && rs[i+1] == '?' && rs[i+2] == ':' {
				open = append(open, 0)
				i += 2
				continue
			}
			enclosing := 0
			for j := len(open) - 1; j >= 0; j-- {
				if open[j] != 0 {
					enclosing = open[j]
					break
				}
			}
			parents = append(parents, enclosing)
			open = append(open, len(parents)-1)
		case r == ')' && len(open) > 0:
			open = open[:len(open)-1]
		}
	}
	return parents
}
