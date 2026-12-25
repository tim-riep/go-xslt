package xpath

import (
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

func TestPageRangeMatchesEvaluation(t *testing.T) {
	var elems NodeSet
	for _, n := range lazyAllNodes(lazyTrees(t, rand.New(rand.NewSource(8)), 60)[0]) {
		if n.Kind == xmltree.KindElement {
			elems = append(elems, n)
		}
	}
	lefts := []string{"position()", "(position() - 1) idiv $n", "position() idiv 3", "(position() + $m) idiv 2", "position() * 2 - 9", "3 + position()", "2 * position()", "(position() - 7) idiv 3", "((position() - 1) idiv 2) idiv $n", "position() mod 3", "(position() - 1) div 10", "5 - position()", "position() * $m", "position() idiv $m", "position() * 3000000000", "position() - $z", "ceiling(position() div 4)", "position() + position()", "position() + 1.0", "position() + last()"}
	rights := []string{"$n", "0", "$m", "-1", "2.0", "1e0", "$z", "$m + 2", "'1'", "()", "(1, 3)", "last() idiv 2", "position()", "9999999999", "$n * 3 - 1", "@id"}
	ops := []string{"=", "<", "<=", ">", ">=", "!=", "eq", "lt", "le", "gt", "ge", "ne"}
	ranged := 0
	for _, l := range lefts {
		for _, r := range rights {
			for _, op := range ops {
				for _, src := range []string{"$all[" + l + " " + op + " " + r + "]", "$all[" + r + " " + op + " " + l + "][2]", "//*[" + l + " " + op + " " + r + "]", "(1 to 40)[" + l + " " + op + " " + r + "]"} {
					p, err := Parse(src)
					if err != nil {
						t.Fatal(src, err)
					}
					for n := int64(1); n < 4; n++ {
						ev := func() string {
							v, err := p.Eval(&Context{Node: elems[0], CtxItem: elems[0], Pos: 1, Size: 1, ArgStack: NewArgStack(), Vars: mapVars{"all": elems, "n": NewInteger(n), "m": NewInteger(3 - 2*n), "z": NewDouble(float64(n))}})
							return growErr(v, err)
						}
						got := ev()
						disableLazy = true
						want := ev()
						disableLazy = false
						if got != want {
							t.Fatalf("%s, $n = %d: %.300s, evaluated per item %.300s", src, n, got, want)
						}
					}
				}
				if p, _ := Parse("a[" + l + " " + op + " " + r + "]"); p != nil {
					c := p.root.(*PathExpr).Steps[0].Preds[0].(*CompareExpr)
					if _, _, ok := pageRange(c, &Context{Vars: mapVars{"n": NewInteger(2), "m": NewInteger(3), "z": NewDouble(2)}}, 40); ok {
						ranged++
					}
				}
			}
		}
	}
	if ranged < 300 {
		t.Errorf("only %d comparisons answered by a range", ranged)
	}
}
