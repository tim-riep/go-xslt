package xpath

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Arithmetic that is read without an atom gives what the operators give one by one, a
// let binding for each result.
func TestNumberExpressionsMatchSteps(t *testing.T) {
	ns := mapNS{"xs": nsXS, "map": nsMap, "array": nsArray}
	r := rand.New(rand.NewSource(81))
	leaves := []string{"1", "2", "0", "-1", "7", "100", "3000", "9223372036854775807", "-9223372036854775808", "(-9223372036854775807 - 1)", "4611686018427387904",
		"2.5", "0.1", "-1.25", "0.0", "922337203685477580.7", "0.000000000000000001", "xs:decimal('9007199254740993.5')", "(1 div 3)", "1e0", "xs:short(5)", "xs:unsignedByte(200)", "()", "'a'", "xs:untypedAtomic('4')", "xs:date('2020-01-02')", "xs:dayTimeDuration('P1D')", "$i", "$d", "(1, 2)", "9223372036854775808", "true()", "xs:float(3)", "last()", "position()",
		"@a", "child::b", "child::c", "child::*", "@none", "$n", "$n/c", "1.5e0", "xs:double('NaN')", "-0e0", "1e308", "string(child::b)", "child::comment()"}
	doc, err := xmltree.Parse(`<r a="12"><b>2.5</b><c>x</c><!--3--></r>`)
	if err != nil {
		t.Fatal(err)
	}
	node := doc.Children[0]
	ops := []string{"+", "-", "*", "idiv", "mod", "div"}
	// expression returns one form with nested operators and one with their results bound.
	var tree func(depth int) (nested, bound string)
	vars := 0
	tree = func(depth int) (string, string) {
		if depth == 0 || r.Intn(4) == 0 {
			l := leaves[r.Intn(len(leaves))]
			if r.Intn(3) == 0 {
				l = leaves[r.Intn(9)]
			}
			return l, l
		}
		a, x := tree(depth - 1)
		b, y := tree(depth - 1)
		op := ops[r.Intn(len(ops))]
		vars++
		v := fmt.Sprintf("$v%d", vars)
		return "(" + a + " " + op + " " + b + ")", fmt.Sprintf("(for %[1]sl in [%[2]s], %[1]sr in [%[3]s] return %[1]sl?1 %[4]s %[1]sr?1)", v, x, y, op)
	}
	run := func(e string, stack *ArgStack) string {
		p, err := Parse(e)
		if err != nil {
			t.Fatalf("%s: %v", e, err)
		}
		v, err := p.Eval(&Context{NS: ns, Pos: 2, Size: 5, ArgStack: stack, Node: node})
		if err != nil {
			msg := err.Error()
			if i := strings.Index(msg, "err:"); i >= 0 {
				return msg[i : i+12]
			}
			return msg
		}
		return singleShow(v)
	}
	stack := &ArgStack{}
	same := func(short, long string) {
		t.Helper()
		pre := "for $i in 6 to 6, $d in 10, $n in b return "
		if g, w := run(pre+short, stack), run(pre+long, nil); g != w {
			t.Errorf("%s = %s, step by step %s\n (%s)", short, g, w, long)
		}
	}
	comps := []string{"=", "!=", "<", "<=", ">", ">=", "eq", "ne", "lt", "le", "gt", "ge"}
	for range 2500 {
		a, x := tree(3)
		same(a, x)
		b, y := tree(2)
		op := comps[r.Intn(len(comps))]
		same(a+" "+op+" "+b, "for $p in ["+x+"], $q in ["+y+"] return $p?1 "+op+" $q?1")
	}
	for range 1500 {
		a, x := tree(2)
		same("array{1 to 20}("+a+")", "for $p in ["+x+"] return array{1 to 20}($p?1)")
		same("map{1: 'a', 6: 'b', 100: 'c', '4': 'd'}("+a+")", "for $p in ["+x+"] return map{1: 'a', 6: 'b', 100: 'c', '4': 'd'}($p?1)")
		if !strings.Contains(a, "::") && !strings.Contains(a, "@") && !strings.Contains(a, "n()") && !strings.Contains(a, "t()") { // (of another focus)
			same("(11 to 40)["+a+"]", "for $p in ["+x+"] return (11 to 40)[let $z := $p?1 return $z]")
		}
		b, y := tree(1)
		if strings.Count(a+b, "00") > 0 {
			continue // (long ranges)
		}
		same("count(("+a+" to "+b+")[. < 50])", "for $p in ["+x+"], $q in ["+y+"] return count((let $z := $p?1 return $z to (let $z := $q?1 return $z))[. < 50])")
	}
}
