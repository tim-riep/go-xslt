package xpath

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// patGen writes random match patterns (XSLT 3.0 §5.5.2).
type patGen struct{ r *rand.Rand }

func (g *patGen) pick(s ...string) string { return s[g.r.Intn(len(s))] }

func (g *patGen) test() string {
	return g.pick("a", "b", "c", "a", "b", "*", "p:a", "p:*", "*:a", "node()", "text()", "comment()", "processing-instruction()", "element()", "element(a)")
}

func (g *patGen) preds(d, odds int) string {
	s := ""
	for g.r.Intn(odds) == 0 {
		p := g.pick("1", "2", "last()", "last() - 1", "position() > 1", "position() = last()", "position() mod 2 = 0", "@k", "@k = 1", "b", "not(*)", "..",
			"ancestor::a", "following-sibling::*", "preceding-sibling::*[1][self::b]", "count(*) = 1", "self::a", "../@k", "count(../a) > 1", "parent::*[@k]", ". = 't'")
		if d > 0 && g.r.Intn(8) == 0 {
			p = g.rel(d - 1)
		}
		s += "[" + p + "]"
	}
	return s
}

func (g *patGen) step(d int) string {
	switch k := g.r.Intn(16); {
	case k == 0:
		return "descendant::" + g.test() + g.preds(d, 3)
	case k == 1:
		return "descendant-or-self::" + g.test() + g.preds(d, 3)
	case k == 2:
		return "self::" + g.test() + g.preds(d, 3)
	case k == 3:
		return "child::" + g.test() + g.preds(d, 3)
	case k == 4 && d > 0:
		return "(" + g.union(d-1) + ")" + g.preds(d, 3)
	case k == 5:
		return "attribute::" + g.pick("k", "*", "p:k", "node()", "attribute()") + g.preds(d, 4)
	case k == 6:
		return "@" + g.pick("k", "*", "*:k", "node()") + g.preds(d, 4)
	}
	return g.test() + g.preds(d, 3)
}

func (g *patGen) rel(d int) string {
	s := g.step(d)
	for g.r.Intn(2) == 0 {
		s += g.pick("/", "/", "//") + g.step(d)
	}
	return s
}

func (g *patGen) path(d int) string {
	switch g.r.Intn(14) {
	case 0:
		return "(/)"
	case 1:
		return "/" + g.rel(d)
	case 2:
		return "//" + g.rel(d)
	case 3:
		return g.pick("$v", "$w", "root()") + g.preds(d, 3) + g.pick("", "/"+g.rel(d), "//"+g.rel(d))
	case 4:
		return g.pick("document-node()", "document-node(element(r))") + g.pick("", "/"+g.rel(d))
	}
	return g.rel(d)
}

func (g *patGen) union(d int) string {
	s := g.path(d)
	switch g.r.Intn(12) {
	case 0:
		s += " except " + g.path(d)
	case 1:
		s += " intersect " + g.path(d)
	}
	if g.r.Intn(6) == 0 {
		s += g.pick(" | ", " union ") + g.union(d)
	}
	return s
}

func (g *patGen) tree(d int) string {
	var b strings.Builder
	text := false
	for i := g.r.Intn(5); i > 0; i-- {
		switch k := g.r.Intn(10); {
		case k < 6 && d > 0:
			n := g.pick("a", "b", "c", "p:a", "p:b")
			b.WriteString("<" + n)
			for _, a := range []string{"k", "p:k"} {
				if g.r.Intn(3) == 0 {
					fmt.Fprintf(&b, ` %s="%d"`, a, 1+g.r.Intn(2))
				}
			}
			b.WriteString(">" + g.tree(d-1) + "</" + n + ">")
			text = false
		case k == 6:
			b.WriteString("<!--c-->")
			text = false
		case k == 7:
			b.WriteString("<?q x?>")
			text = false
		case !text:
			b.WriteString("t")
			text = true
		}
	}
	return b.String()
}

// patRef evaluates the equivalent expression of a pattern as §5.5.3 defines it,
// step by step over the syntax tree; only predicates are left to the evaluator.
type patRef struct {
	t    *testing.T
	ctx  Context
	top  *xmltree.Node // of the tree the pattern is matched in
	fail error
}

func (p *patRef) eval(e Expr, at *xmltree.Node) NodeSet {
	switch e := e.(type) {
	case *UnionExpr:
		return append(append(NodeSet{}, p.eval(e.L, at)...), p.eval(e.R, at)...).normalize()
	case *IntersectExceptExpr:
		in := map[*xmltree.Node]bool{}
		for _, n := range p.eval(e.R, at) {
			in[n] = true
		}
		var out NodeSet
		for _, n := range p.eval(e.L, at) {
			if in[n] == (e.Op == "intersect") {
				out = append(out, n)
			}
		}
		return out
	case *SequenceExpr:
		if len(e.Items) != 1 {
			p.t.Fatalf("a sequence of %d in a pattern", len(e.Items))
		}
		return p.eval(e.Items[0], at)
	case *FilterExpr:
		return p.filter(p.eval(e.Primary, at), e.Preds)
	case *VarRef, *FuncCall:
		c := p.ctx
		c.Node, c.CtxItem, c.Pos, c.Size = at, at, 1, 1
		v, err := evalExpr(e, &c)
		if err != nil {
			p.t.Fatal(err)
		}
		ns, _ := ToNodeSet(v)
		return ns
	case *PathExpr:
		cur := NodeSet{at}
		if e.Start != nil {
			cur = p.eval(e.Start, at)
		} else if e.Absolute {
			if cur = (NodeSet{p.top}); p.top.Kind != xmltree.KindDocument {
				p.fail = errors.New("err:XPDY0050")
				return nil
			}
		}
		for i, st := range e.Steps {
			first := i == 0 && !e.Absolute && e.Start == nil
			var next NodeSet
			for _, n := range cur {
				if st.Postfix != nil {
					next = append(next, p.eval(st.Postfix, n)...)
				} else {
					next = append(next, p.step(st, n, first)...)
				}
			}
			cur = next.normalize()
		}
		return cur
	}
	p.t.Fatalf("a %T in a pattern", e)
	return nil
}

func (p *patRef) step(st *Step, n *xmltree.Node, first bool) NodeSet {
	axis := st.Axis
	if axis == "child" && !st.AxisExplicit && st.Test.Kind == testDocument && first {
		axis = "self"
	}
	var out NodeSet
	if first && n.Parent == nil && (axis == "child" && n.Kind != xmltree.KindAttribute && n.Kind != xmltree.KindDocument || axis == "attribute" && n.Kind == xmltree.KindAttribute) {
		out = p.filter(p.named(st, axis, NodeSet{n}), st.Preds)
	}
	var on NodeSet
	switch axis {
	case "self":
		on = NodeSet{n}
	case "child":
		on = n.Children
	case "attribute":
		on = n.Attrs
	case "descendant-or-self", "descendant":
		var walk func(m *xmltree.Node)
		walk = func(m *xmltree.Node) {
			if m != n || axis == "descendant-or-self" {
				on = append(on, m)
			}
			for _, c := range m.Children {
				walk(c)
			}
		}
		walk(n)
	default:
		p.t.Fatalf("axis %s in a pattern", axis)
	}
	return append(out, p.filter(p.named(st, axis, on), st.Preds)...)
}

func (p *patRef) named(st *Step, axis string, on NodeSet) (out NodeSet) {
	for _, n := range on {
		ok, err := matchTest(&st.Test, axis, n, &p.ctx)
		if err != nil {
			p.t.Fatal(err)
		}
		if ok {
			out = append(out, n)
		}
	}
	return out
}

func (p *patRef) filter(ns NodeSet, preds []Expr) NodeSet {
	for _, pred := range preds {
		var kept NodeSet
		for i, n := range ns {
			c := p.ctx
			c.Node, c.CtxItem, c.Pos, c.Size = n, n, i+1, len(ns)
			v, err := evalExpr(pred, &c)
			if err != nil {
				p.fail = err
				return nil
			}
			if num, ok := asPositionalInt(v); ok && num == i+1 || !ok && ToBool(v) {
				kept = append(kept, n)
			}
		}
		ns = kept
	}
	return ns
}

type patVars map[string]Object

func (v patVars) ResolveVar(_, local string) (Object, bool) { o, ok := v[local]; return o, ok }

// TestPatternsMatchTheirDefinition compares Match with the definition of
// matching, "the result of evaluating the expression root(.)//(EE) … includes the
// node" (§5.5.3), for random patterns over random trees with and without a
// document node.
func TestPatternsMatchTheirDefinition(t *testing.T) {
	cases, seed := 1200, int64(65)
	if n, err := strconv.Atoi(os.Getenv("PATTERN_GEN")); err == nil {
		cases = n
	}
	if n, err := strconv.ParseInt(os.Getenv("PATTERN_SEED"), 10, 64); err == nil {
		seed = n
	}
	ns := mapNS{"p": "urn:p"}
	bad := 0
	for i := 0; i < cases && bad < 12; i++ {
		g := &patGen{rand.New(rand.NewSource(seed*1000003 + int64(i)))}
		src := `<r xmlns:p="urn:p">` + g.tree(3) + `</r>`
		doc, err := xmltree.Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		top := doc
		if g.r.Intn(4) == 0 {
			top = doc.Children[0]
			top.Parent = nil
		}
		var all, tree NodeSet
		var walk func(n *xmltree.Node)
		walk = func(n *xmltree.Node) {
			tree = append(tree, n)
			all = append(append(all, n), n.Attrs...)
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(top)
		vars := patVars{"v": NodeSet{}, "w": NodeSet{tree[g.r.Intn(len(tree))]}}
		var some NodeSet
		for _, n := range all {
			if g.r.Intn(4) == 0 {
				some = append(some, n)
			}
		}
		vars["v"] = some
		text := g.union(2)
		pat, err := ParsePattern(text)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		ex, err := parseExprPattern(text, nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		ref := &patRef{t: t, ctx: Context{RootlessTree: true, Vars: vars, NS: ns}, top: top}
		want := map[*xmltree.Node]bool{}
		for _, n := range tree {
			for _, m := range ref.eval(ex, n) {
				want[m] = true
			}
		}
		if ref.fail != nil {
			continue // an error is no match, of a node or of an alternative
		}
		for _, stack := range []*ArgStack{nil, {}} {
			for _, n := range all {
				ok, err := pat.Match(n, &Context{Vars: vars, NS: ns, Node: n, CtxItem: n, Pos: 1, Size: 1, ArgStack: stack})
				if err != nil {
					break // no match, as the caller takes it
				}
				if ok != want[n] {
					t.Errorf("case %d: %s matches the %v %q (with memos: %v): %v, by definition %v, in\n%s", i, text, n.Kind, n.Local(), stack != nil, ok, want[n], src)
					bad++
					break
				}
			}
		}
	}
}
