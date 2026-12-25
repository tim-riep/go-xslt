package xpath

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Calls and loops over the same long sequence again, and what is computed
// from the nodes a lookup picked, against the ordinary evaluation.
func TestRememberedCallsMatchEvaluation(t *testing.T) {
	min, minStr := callMemoMin, callMemoMinStr
	callMemoMin, callMemoMinStr = 2, 4
	defer func() { callMemoMin, callMemoMinStr = min, minStr }()
	seqs := []string{"//a/@id", "//*/@t", "$all", "$all/@id", "$all[@t = $x/@t]", "$all[@t = $x/@t]/@id", "//*[@t = $x/@t]/@id", "/*/*[@t = $x/@t]/number(@id)", "//*[@t = $x/@t and @id = $y/@id]", "//*[@t = $x/@t][@id = $y/@id]/@t", "//*[@t = $x/@t][@id = $y/@id][1]/@id",
		"$all[@t = $x/@t and @id = $y/@id and a]/@id", "$all[@t = $x/@t][@id = $y/@id][last()]", "$all[@id eq $n and @t eq $s]", "//*[@id = $n][@t = $s]/..", "$x/../*/@t", "$x/../a/number(@id)", "$nums", "$many", "()", "$strs", "$x/a", "../@id",
		"$all/@id/number()", "(1 to 5)", "$all[@t = $x/@t]/a/text()", "$all[@id = $n]/a[1]", "$y/preceding-sibling::*[@t = $x/@t][@id = $y/@id]/@id", "$mixed", "$all[@t = ($s, '2')][@id = $n]", "/*/*[@t = $x/@t][@id = $n][2]", "($x/.. | $y)/*[@t = $x/@t][@id = $n][1]",
		"$all/../*/@id", "$x/../*[@t = $s]/@id", "$x/../a[a]", "(../*/@id)[$n]", "(../*)[@t = $s]", "($x/../a)[$n]", "(a/text())[$n]", "(1 to $n + 40)", "(3 to 50)[$n]", "($n to 40)[. = $n + 1]", "map:keys($map)"}
	calls := []string{"%s", "sum(%s)", "sum(%s, 0)", "avg(%s)", "max(%s)", "min(%s)", "distinct-values(%s)", "string-join(%s, ',')", "string-join(%s)", "sort(%s)", "reverse(%s)", "data(%s)", "count(distinct-values(%s))",
		"for $v in %s return string($v)", "for $v in %s return concat($v, $s)", "for $v in %s, $w in 1 to 2 return ($v, $w, $n)", "for $v in %s, $w in $v return string($w)", "some $v in %s satisfies string($v) = $s", "every $v in %s satisfies $v/@id", "%s ! string(.)", "%s ! concat(., $s)", "%s ! (., position(), last())",
		"for $v in %s return . is $v", "%s ! $x/@t", "sum(for $v in %s return number($v) * $n)", "sum(%s ! string-length())", "for $v in %s return let $s := 1 return ($s, $v)", "for $v in %s return $all[@id = $v]/@t", "exists(%s)", "count(%s)", "some $v in %s, $s in $v satisfies $s = '1'",
		"for $v in %s return $v/@t[. = $s]", "%s ! @t[. = $s]", "normalize-space(string(%s))", "tokenize($long, ' ')[$n]", "string-to-codepoints($long)[$n]", "upper-case($long)", "string-join(%s, $s)", "for $v in %s return position()", "%s ! name()", "index-of(%s, $n)", "index-of(%s, $s)", "index-of(%s, $x/@t)", "index-of(%s, xs:untypedAtomic($s))", "index-of(%s, 2.5)", "index-of(%s, $many)"}
	r := rand.New(rand.NewSource(4))
	flat := "<r>"
	for i := 0; i < 40; i++ {
		flat += fmt.Sprintf(`<%s t="%s" id="%d">%d<a>%d</a></%[1]s>`, []string{"a", "b"}[r.Intn(2)], []string{"1", "2", "x"}[r.Intn(3)], r.Intn(5), r.Intn(4), r.Intn(3))
	}
	flat += "</r>"
	doc, err := xmltree.Parse(flat)
	if err != nil {
		t.Fatal(err)
	}
	trees := []*xmltree.Node{doc, lazyTrees(t, r, 60)[0], typedTree(t, strings.ReplaceAll(flat, `t="x"`, `t="7"`), map[string]AtomType{"t": XSinteger, "id": XSdecimal})}
	compared, kept := 0, 0
	for _, root := range trees {
		var elems NodeSet
		for _, n := range lazyAllNodes(root) {
			if n.Kind == xmltree.KindElement {
				elems = append(elems, n)
			}
		}
		many := elems[:3:3]
		nums, mixed, strs := Sequence{NewInteger(1), NewDouble(2.5), 3.0}, Sequence{NewInteger(1), "x", NewUntyped("01")}, Sequence{"b", "a", "b"}
		keyed := NewMap()
		for i := range 40 {
			keyed.Put(NewInteger(int64(i%37)), "v")
		}
		long := strings.Repeat("ab  cd ", 5)
		for _, sq := range seqs {
			for _, call := range calls {
				src := call
				if strings.Contains(call, "%s") {
					src = fmt.Sprintf(call, sq)
				}
				p, err := Parse(src)
				if err != nil {
					t.Fatalf("%s: %v", src, err)
				}
				stack := NewArgStack()
				for i := 0; i < 9; i++ {
					at := elems[r.Intn(len(elems))]
					vars := mapVars{"x": NodeSet{elems[r.Intn(len(elems))]}, "y": NodeSet{elems[r.Intn(len(elems))]}, "all": elems, "n": NewInteger(int64(r.Intn(4))), "s": []string{"1", "2", "x"}[r.Intn(3)],
						"many": many, "nums": nums, "mixed": mixed, "strs": strs, "long": long, "map": keyed}
					ev := func(s *ArgStack) string {
						v, err := p.Eval(&Context{Node: at, CtxItem: at, Pos: 1, Size: 1, ArgStack: s, Vars: vars})
						return growErr(v, err)
					}
					got := ev(stack)
					disableLazy, disableEqIndex = true, true
					want := ev(NewArgStack())
					disableLazy, disableEqIndex = false, false
					if got != want && !(strings.HasPrefix(want, "err:") && strings.Contains(src, "[1]")) {
						t.Fatalf("%s, evaluation %d: remembered %.300s, evaluated %.300s", src, i, got, want)
					}
					compared++
				}
				for _, m := range stack.calls {
					if m.kept {
						kept++
					}
				}
			}
		}
	}
	t.Log(compared, "compared,", kept, "results kept")
}

// Integer ranges, parts and extensions of one another in any order: each is
// what counting gives, and none changes one handed out before.
func TestRememberedRanges(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	s := NewArgStack()
	type given struct {
		lo  int64
		seq Sequence
	}
	var all []given
	for range 3000 {
		lo, n := int64(r.Intn(4)*r.Intn(60)-20), 1+r.Intn(300)
		if r.Intn(3) == 0 {
			lo = 1
		}
		all = append(all, given{lo, s.rangeOf(lo, n)})
		if len(all[len(all)-1].seq) != n || cap(all[len(all)-1].seq) != n {
			t.Fatalf("%d from %d: length %d, capacity %d", n, lo, len(all[len(all)-1].seq), cap(all[len(all)-1].seq))
		}
	}
	for _, g := range all {
		for i, it := range g.seq {
			if v, ok := it.(*Atomic).intFast(); !ok || v != g.lo+int64(i) {
				t.Fatalf("range from %d: item %d is %v", g.lo, i, it)
			}
		}
	}
}
