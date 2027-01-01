package xpath

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Paths over the siblings and nodes before and after each node, and what is
// computed from them, in document order, backwards and in no order, against
// the ordinary evaluation.
func TestAxisRunsMatchWalk(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	var exprs []string
	for _, ax := range []string{"preceding-sibling", "following-sibling", "preceding", "following"} {
		for _, st := range []string{"a", "*", "node()", "text()", "zz", "a[@t = '1']", "*[not(@t)]", "b[a]", "*[@t][starts-with(@t, '2')]", "*[position() < 4]", "a[@t = 1]", "a/b", "*/@t", "*/text()", "a//b", "b/a[1]/@id", "*/*[last()]/@t", "*[@t]/..", "node()/self::b"} {
			p := ax + "::" + st
			exprs = append(exprs, "count("+p+")", p, "exists("+p+")", "("+p+")[1]")
		}
		exprs = append(exprs, "sum("+ax+"::*/@t)", "avg("+ax+"::*/@t)", "sum("+ax+"::*/@id)", "sum("+ax+"::text())", "max("+ax+"::*/@t)",
			"@t = "+ax+"::*/@t", "not(@t = "+ax+"::*/@t)", "@t != "+ax+"::*/@t", "@t < "+ax+"::*/@t", ax+"::*/@t = @t", "'1' = "+ax+"::*/@t", "2 = "+ax+"::*/@t", "(@t, @id) = "+ax+"::*/@t", "text() = "+ax+"::text()", "string(.) = "+ax+"::*")
	}
	parsed := make([]*Parsed, len(exprs))
	for i, src := range exprs {
		p, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		parsed[i] = p
	}
	for round := 0; round < 2; round++ {
		trees := lazyTrees(t, r, 60)
		flat := "<r>"
		for i := 0; i < 150; i++ {
			flat += fmt.Sprintf(`<%s t="%d" id="n%d">x%d</%[1]s>y`, []string{"a", "b"}[r.Intn(2)], r.Intn(30), i, r.Intn(50))
		}
		doc, err := xmltree.Parse(flat + "</r>")
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, doc, lazyUnnumbered(doc),
			typedTree(t, flat+"</r>", map[string]AtomType{"t": XSinteger, "id": XSstring}),
			typedTree(t, flat+"</r>", map[string]AtomType{"t": XSdouble, "id": XSncname, "a": XSstring}),
			typedTree(t, flat+"</r>", map[string]AtomType{"t": XSfloat}))
		for ti, root := range trees {
			nodes := lazyAllNodes(root)
			for order := 0; order < 3; order++ {
				ns := append(NodeSet{}, nodes...)
				switch order {
				case 1:
					for i, j := 0, len(ns)-1; i < j; i, j = i+1, j-1 {
						ns[i], ns[j] = ns[j], ns[i]
					}
				case 2:
					r.Shuffle(len(ns), func(i, j int) { ns[i], ns[j] = ns[j], ns[i] })
				}
				if at := len(ns) / 3; len(ns) > 60 {
					ns = ns[at : at+30]
				}
				stack := NewArgStack()
				for ei, p := range parsed {
					if sampled(ei + ti + order + round) {
						continue
					}
					for _, n := range ns {
						ev := func(s *ArgStack) string {
							v, err := p.Eval(&Context{Node: n, CtxItem: n, Pos: 1, Size: 1, ArgStack: s})
							return growErr(v, err)
						}
						got := ev(stack)
						disableLazy, disableEqIndex = true, true
						want := ev(NewArgStack())
						disableLazy, disableEqIndex = false, false
						if got != want {
							t.Fatalf("round %d tree %d order %d: %s: from the list %.300s, walked %.300s", round, ti, order, exprs[ei], got, want)
						}
					}
				}
			}
		}
	}
}

func growErr(v Object, err error) string {
	if err != nil {
		return err.Error()
	}
	return growShow(v)
}

// The same from several nodes at once, as from a group of siblings.
func TestAxisRunsOfSeveralNodes(t *testing.T) {
	src := "<r>"
	for i := range 60 {
		src += fmt.Sprintf(`<%s t="%d"><b t="%d"/><a/></%[1]s>`, []string{"a", "b"}[i*7%5%2], i%9, i%4)
	}
	doc, err := xmltree.Parse(src + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	stack := NewArgStack()
	for _, ax := range []string{"preceding-sibling", "following-sibling", "preceding", "following"} {
		for _, from := range []string{"/r/*[@t = $n]", "/r/a[@t > $n]", "(/r, /r/*[$n])", "/r/*/*[@t = $n]", "(/r/*[$n], /r/*[$n]/b)", "(/r/*[$n + 5], /r/*[$n])"} {
			for _, st := range []string{"a", "*[not(@t = '3')]", "*/@t", "node()"} {
				p, err := Parse("(" + from + ")/" + ax + "::" + st)
				if err != nil {
					t.Fatal(err)
				}
				for round := range 2 {
					for n := range 9 {
						ev := func(s *ArgStack) string {
							v, err := p.Eval(&Context{Node: doc, CtxItem: doc, Pos: 1, Size: 1, ArgStack: s, Vars: mapVars{"n": NewInteger(int64(n))}})
							return growErr(v, err)
						}
						got := ev(stack)
						disableLazy, disableEqIndex = true, true
						want := ev(NewArgStack())
						disableLazy, disableEqIndex = false, false
						if got != want {
							t.Fatalf("round %d, $n = %d: (%s)/%s::%s: from the list %.300s, walked %.300s", round, n, from, ax, st, got, want)
						}
					}
				}
			}
		}
	}
}
