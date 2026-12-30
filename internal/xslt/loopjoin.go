package xslt

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/lazyre"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// <xsl:for-each select="S"><xsl:if test="T">…</xsl:if></xsl:for-each>, a join as many
// stylesheets write it, does what a loop over S[T] does, and that one the indexes of
// internal/xpath answer (lookup.go) or a prepared predicate (looptest.go).

// disableLoopJoin turns this off, for the test that compares the two.
var disableLoopJoin bool

// loopJoinMin is the number of items from which on a loop is run in the other form the next
// time.
var loopJoinMin = 32

// What could tell the two apart: the position of an item or the number of them, asked for by
// an expression below the loop or by a construct that hands the focus on.
var (
	reReadsPosition = lazyre.New(`(position|last)\s*[(#]|function-lookup|\(:`)
	reReadsCurrent  = lazyre.New(`current\s*[(#]`)
)

func asksPosition(s string) bool {
	return (strings.Contains(s, "last") || strings.Contains(s, "position") || strings.Contains(s, "(:") || strings.Contains(s, "function-lookup")) &&
		reReadsPosition().MatchString(s)
}

// joined returns the loop over S[T] for n, nil where there is none.
func (n *forEach) joined() *forEach {
	if len(n.body) != 1 || len(n.sorts) > 0 { // (a sort key may fail, and all of them decide how they compare)
		return nil
	}
	var test *xpath.Parsed
	var el *xmltree.Node
	out := &forEach{el: n.el}
	switch v := n.body[0].(type) {
	case *ifInstr:
		test, el, out.body, out.shape = v.test, v.el, v.body, v.shape
	case *chooseInstr:
		if len(v.whens) != 1 || len(v.otherwise) != 0 {
			return nil
		}
		w := &v.whens[0]
		test, el, out.body, out.shape = w.test, w.el, w.body, w.shape
	default:
		return nil
	}
	if test == nil || len(el.Attrs) != 1 || len(el.NSDecls()) != 0 || el.Parent != n.el && (len(el.Parent.Attrs) != 0 || len(el.Parent.NSDecls()) != 0) ||
		reReadsCurrent().MatchString(test.Text()) || readsPosition(n.el) {
		return nil
	}
	if out.sel = xpath.WithTest(n.sel, test); out.sel == nil {
		return nil
	}
	out.itself = isContextItem(out.body)
	return out
}

// readsPosition reports whether anything below the loop el may ask for the position of an item.
func readsPosition(el *xmltree.Node) bool {
	for _, c := range el.Children {
		if c.Kind == xmltree.KindText {
			if strings.Contains(c.Value, "{") && asksPosition(c.Value) {
				return true
			}
			continue
		}
		if c.Kind != xmltree.KindElement {
			continue
		}
		if c.Space() == NS {
			switch c.Local() {
			case "call-template", "next-match", "apply-imports", "evaluate":
				return true
			}
		}
		for _, a := range c.Attrs {
			if a.Local() == "use-attribute-sets" || asksPosition(a.Value) {
				return true
			}
		}
		if readsPosition(c) {
			return true
		}
	}
	return false
}
