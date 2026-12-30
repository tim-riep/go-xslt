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
	if len(n.body) == 0 || len(n.sorts) > 0 { // (a sort key may fail, and all of them decide how they compare)
		return nil
	}
	if len(n.body) > 1 {
		return n.joinedEither()
	}
	var test *xpath.Parsed
	var el *xmltree.Node
	out := &forEach{el: n.el}
	switch v := n.body[0].(type) {
	case *ifInstr:
		test, el, out.body, out.shape = v.test, v.el, v.body, v.shape
	case *chooseInstr:
		if len(v.whens) != 1 || len(v.otherwise) != 0 {
			return n.joinedEither()
		}
		w := &v.whens[0]
		test, el, out.body, out.shape = w.test, w.el, w.body, w.shape
	default:
		return nil
	}
	if !n.plainTest(test, el) || readsPosition(n.el) {
		return nil
	}
	if out.sel = xpath.WithTest(n.sel, test); out.sel == nil {
		return nil
	}
	out.itself = isContextItem(out.body)
	return out
}

// plainTest reports whether test, written on el in the body of n, is evaluated for an item as
// a predicate of the select would be.
func (n *forEach) plainTest(test *xpath.Parsed, el *xmltree.Node) bool {
	return test != nil && len(el.Attrs) == 1 && len(el.NSDecls()) == 0 &&
		(el.Parent == n.el || len(el.Parent.Attrs) == 0 && len(el.Parent.NSDecls()) == 0) &&
		!reReadsCurrent().MatchString(test.Text())
}

// joinedEither is joined for a body of several conditions, or one with several branches, that
// makes nothing where none of them holds: the loop over the items for which one of the tests
// may hold, its body as it is.
func (n *forEach) joinedEither() *forEach {
	var tests []*xpath.Parsed
	for _, in := range n.body {
		switch v := in.(type) {
		case *ifInstr:
			if !n.plainTest(v.test, v.el) {
				return nil
			}
			tests = append(tests, v.test)
		case *chooseInstr:
			if len(v.otherwise) != 0 {
				return nil
			}
			for i := range v.whens {
				if w := &v.whens[i]; !n.plainTest(w.test, w.el) {
					return nil
				}
				tests = append(tests, v.whens[i].test)
			}
		default:
			return nil
		}
	}
	sel := xpath.WithEither(n.sel, tests)
	if sel == nil || readsPosition(n.el) {
		return nil
	}
	return &forEach{el: n.el, sel: sel, body: n.body, shape: n.shape}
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
