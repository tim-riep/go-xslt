package xpath

import (
	"fmt"
	"os"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestSingleOperationsMatchPlain evaluates every combination of the short
// ways single operations have (round 34: "." as an operand and an argument,
// a literal operand's atom, one item on either side of a comparison, ||,
// short ranges, a function item's reused frame) on a context with an
// ArgStack and on one without, where none of them applies, and compares
// value or error.
func TestSingleOperationsMatchPlain(t *testing.T) {
	doc, err := xmltree.Parse(`<r a="1" b="x"><i k="2">12</i><i k="b">x</i><i/><j>3.5</j>t<!--c--></r>`)
	if err != nil {
		t.Fatal(err)
	}
	operands := []string{
		".", "@k", "@a", "i", "i[1]", "j", "nosuch", "()", "1", "2.0", "12", "3.5e0", "'x'", "'12'", "''", "(1, 2)", "('x', 'y')",
		"true()", "[1]", "[1, 2]", "[]", "xs:date('2024-01-01')", "xs:untypedAtomic('x')", "xs:anyURI('x')", "string(.)", "name()", "map{}", "concat#2",
	}
	var exprs []string
	for _, a := range operands {
		for _, b := range operands {
			for _, op := range []string{"=", "!=", "<", "eq", "ne", "lt", "||", "to"} {
				exprs = append(exprs, a+" "+op+" "+b)
			}
		}
		for _, f := range []string{"string", "string-length", "upper-case", "xs:string", "xs:integer", "xs:decimal", "number", "data", "abs", "normalize-space", "name", "string-join", "count", "contains", "concat"} {
			extra := ""
			if f == "contains" || f == "concat" {
				extra = ", '1'"
			}
			exprs = append(exprs, fmt.Sprintf("%s(%s%s)", f, a, extra), fmt.Sprintf("%s ! %s(.%s)", a, f, extra),
				fmt.Sprintf("for-each(%s, function($x) { %s($x%s) })", a, f, extra))
		}
		exprs = append(exprs,
			fmt.Sprintf("(%s) ! (. = 'x')", a), fmt.Sprintf("(%s) ! (. eq 'x')", a), fmt.Sprintf("(%s) ! (. || 'y')", a), fmt.Sprintf("(%s) ! (. = 12)", a),
			fmt.Sprintf("fold-left((%s, 1), 0, function($x, $y) { $x || $y })", a), fmt.Sprintf("fold-right((%s, 1), (), function($x, $y) { ($x, $y) })", a),
			fmt.Sprintf("for-each-pair((%s, 1), (1, %s), function($x as item(), $y) { [$x, $y] })", a, a),
			fmt.Sprintf("filter((%s, 1), function($x) { string($x) = '1' })", a), fmt.Sprintf("sort((%s, 1), (), function($x) { string($x) })", a))
	}
	exprs = append(exprs,
		// A function item made by a call keeps that call's bindings.
		"for-each(1 to 5, function($x) { function() { $x } }) ! .()",
		"let $f := function($a, $b) { function($c) { $a * 100 + $b * 10 + $c } }, $g := $f(1, 2), $h := $f(3, 4) return ($g(5), $h(6), $g(7))",
		"let $f := function($n, $self) { if ($n = 0) then 0 else $n + $self($n - 1, $self) } return ($f(10, $f), $f(3, $f))",
		"let $f := function($a, $b, $c, $d) { ($d, $c, $b, $a) } return ($f(1, 2, 3, 4), $f(5, 6, 7, 8))",
		"for-each(1 to 3, function($x) { try-nothing($x) })", "for-each((1, 0, 2), function($x) { 1 idiv $x })",
		"for-each(1 to 3, function($x) { for-each(1 to $x, function($y) { $x * $y }) })",
		"for-each(1 to 3, function($x as xs:string) { $x })", "for-each(i, function($x as xs:string) as xs:integer { string-length($x) })",
		"sort(1 to 5, (), function($x) { -$x })", "array:for-each([1, 2], function($x) { $x + 1 })", "map:for-each(map{1: 2}, function($k, $v) { $k + $v })",
		"array:for-each([1, 2, 3], function($x) { function() { $x } })?* ! .()", "array:filter([1, 2, 3], function($x) { $x gt 1 })", "array:filter([1, 2], function($x) { 'x' })",
		"array:fold-left([1, 2, 3], 0, function($a, $b) { $a * 10 + $b })", "array:fold-right([1, 2, 3], (), function($a, $b) { ($a, $b) })", "array:fold-left([1, 2, 3], [], function($a, $b) { array:append($a, function() { $b }) })?* ! .()",
		"array:for-each-pair([1, 2, 3], [4, 5], function($a, $b) { [$a, $b] })", "array:sort([3, 1, 2], (), function($x) { -$x })", "array:for-each([(), (1, 2)], concat(?, 'x'))", "map:for-each(map{1: 2, 3: 4}, function($k, $v) { function() { $k * $v } }) ! .()",
		"5 to 3", "-2 to 2", "1 to 40", "9223372036854775806 to 9223372036854775807", "9223372036854775807 to 9223372036854775808", "-9223372036854775808 to 9223372036854775807",
		"xs:byte(1) to 3", "sum(1 to 31)", "sum(1 to 33)", "(1 to 4)[3]",
	)
	ns := mapNS{"xs": nsXS, "map": nsMap, "array": nsArray}
	root := doc.Children[0]
	run := func(p *Parsed, node *xmltree.Node, stack *ArgStack) string {
		v, err := p.Eval(&Context{Node: node, Pos: 1, Size: 1, NS: ns, ArgStack: stack})
		if err != nil {
			return "error: " + err.Error()
		}
		return singleShow(v)
	}
	stack := new(ArgStack)
	var dump *os.File // the values, to compare two versions of the engine
	if name := os.Getenv("SINGLE_DUMP"); name != "" {
		if dump, err = os.Create(name); err != nil {
			t.Fatal(err)
		}
		defer dump.Close()
	}
	for _, e := range exprs {
		p, err := Parse(e)
		if err != nil {
			t.Errorf("%s: %v", e, err)
			continue
		}
		for _, node := range []*xmltree.Node{root, root.Children[0], root.Children[1], root.Children[2], root.Attrs[0]} {
			want := run(p, node, nil)
			if dump != nil {
				fmt.Fprintf(dump, "%s | %s | %s\n", e, node.Name.Local, want)
			}
			for i := 0; i < 2; i++ {
				if got := run(p, node, stack); got != want {
					t.Fatalf("%s on %s: %s, without a stack %s", e, node.Name.Local, got, want)
				}
			}
		}
	}
	t.Logf("%d expressions", len(exprs))
}

// singleShow writes out a value with the types of its items.
func singleShow(v Object) string {
	out := ""
	for _, it := range Items(v) {
		switch x := it.(type) {
		case *xmltree.Node:
			out += fmt.Sprintf("node %d %q, ", x.Order(), x.StringValue())
		case *Atomic:
			out += fmt.Sprintf("%v %q, ", x.T, x.Lexical())
		case *Array:
			out += "["
			for _, m := range x.Members() {
				out += singleShow(m) + "; "
			}
			out += "], "
		case *Map:
			out += fmt.Sprintf("map of %d, ", x.Size())
		case *Function:
			out += fmt.Sprintf("function %s#%d, ", x.Name, x.Arity)
		default:
			out += fmt.Sprintf("%T %v, ", it, it)
		}
	}
	return "(" + out + ")"
}
