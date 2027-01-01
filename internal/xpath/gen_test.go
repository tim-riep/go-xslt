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

// sampled reports whether case i of a long comparison is left out of an
// ordinary run, which takes every third; XPATH_ALL=1 takes them all.
func sampled(i int) bool { return i%3 != 0 && os.Getenv("XPATH_ALL") == "" }

// exprGen writes random expressions of the kinds that are answered from
// something remembered.
type exprGen struct {
	r    *rand.Rand
	vars []string // bound variables: each a node
}

func (g *exprGen) pick(s ...string) string { return s[g.r.Intn(len(s))] }

func (g *exprGen) step(d int) string {
	axis := g.pick("", "", "", "", "preceding-sibling::", "following-sibling::", "preceding::", "following::", "ancestor::", "descendant::", "parent::", "self::", "ancestor-or-self::", "descendant-or-self::")
	test := g.pick("i", "i", "i", "g", "u", "*", "node()", "text()")
	if axis == "" && g.r.Intn(4) == 0 {
		return g.pick("@k", "@n", "@s", "@id", "@*", "..", ".")
	}
	s := axis + test
	for d > 0 && g.r.Intn(3) == 0 {
		s += "[" + g.pred(d-1) + "]"
		d--
	}
	return s
}

func (g *exprGen) path(d int) string {
	s := ""
	switch g.r.Intn(9) {
	case 0:
		s = "/r/"
	case 1:
		s = "//"
	case 2, 3:
		s = "$" + g.vars[g.r.Intn(len(g.vars))] + "/"
	case 4:
		s = "$all/"
	case 5:
		s = "../"
	}
	for i := g.r.Intn(2); i >= 0; i-- {
		s += g.step(d)
		if i > 0 {
			s += g.pick("/", "/", "/", "/", "/", "//")
		}
	}
	return s
}

// lookup is a set of nodes that compare in some way with a variable's.
func (g *exprGen) lookup(d int) string {
	s := g.pick("", "", "$all/", "$c/")
	if s += g.pick("preceding-sibling::i", "following-sibling::i", "preceding::i", "following::i", "../i", "ancestor::i", "i/u"); g.r.Intn(3) == 0 {
		s = g.pick("$all", "//i", "/r/i")
	}
	of := "$" + g.vars[g.r.Intn(len(g.vars))] + "/"
	for i := g.r.Intn(3); i >= 0; i-- {
		key := g.pick("@k", "@s", "@n", "u", "number(@k)", "string(@s)", "concat(@k, @s)", ".")
		test := key + g.pick(" = ", " = ", " = ", " eq ", " != ", " < ", " >= ") + of + g.pick(key, "@k", "@s", "string(@k)")
		if g.r.Intn(6) == 0 {
			test = "not(" + test + ")"
		}
		s += "[" + test + "]"
	}
	return s + g.pick("", "", "[1]", "[last()]", "[2]", "[u]", "["+g.pred(d-1)+"]") + g.pick("", "", "/u", "/following-sibling::i[1]")
}

func (g *exprGen) set(d int) string {
	switch g.r.Intn(16) {
	case 12, 13, 14:
		return g.lookup(d)
	case 0:
		return "$all"
	case 1:
		return "(" + g.path(d) + ")[" + g.pred(d-1) + "]"
	case 2:
		return "$all[" + g.pred(d-1) + "]"
	case 3:
		if g.r.Intn(2) == 0 {
			// Attributes among the nodes that an axis is walked from.
			return "(" + g.set(d-1) + " | " + g.set(d-1) + "/" + g.pick("@*", "@k") + ")/" + g.pick("ancestor::", "descendant::", "descendant-or-self::",
				"ancestor-or-self::", "parent::", "self::", "following::", "preceding::", "following-sibling::", "preceding-sibling::") + g.pick("node()", "node()", "*") + g.pick("", "", "", "[1]", "[@k]")
		}
		return "(" + g.set(d-1) + g.pick(" | ", " intersect ", " except ") + g.set(d-1) + ")"
	case 4:
		return "$" + g.vars[g.r.Intn(len(g.vars))]
	case 5:
		return g.pick("subsequence", "remove") + "(" + g.set(d-1) + ", 2)"
	case 6, 7: // parts of one set, one after the other
		n := "count($" + g.vars[g.r.Intn(len(g.vars))] + g.pick("/preceding-sibling::i)", "/preceding::*)", "/ancestor::*)", "/@k)")
		return g.pick("$all[position() <= "+n+"]", "$all[position() > "+n+"]", "subsequence($all, 1, "+n+")", "//i["+n+"]", "//u["+n+"]", "$c/../i[position() <= "+n+"]", "/r/i[position() > "+n+"]", "/r/*[position() = 2 to "+n+"]") + g.pick("", "/@k", "/u", "/@n", "/..")
	}
	return g.path(d)
}

func (g *exprGen) atom(d int) string {
	switch g.r.Intn(12) {
	case 0:
		return g.pick("'3'", "3", "1.5", "'a'", "''", "0", "xs:date('2024-01-02')")
	case 1:
		return "count(" + g.set(d-1) + ")"
	case 2:
		return "string(" + g.step(0) + "[1])"
	case 3:
		return "number(" + g.pick("@k", "@n", "@s") + ")"
	case 4:
		return "concat(@k, '-', @s)"
	case 5:
		return "generate-id(" + g.pick("", "..", "$c", "(.//i)[1]") + ")"
	case 6:
		return "position()"
	}
	return g.pick("", "", "$"+g.vars[g.r.Intn(len(g.vars))]+"/") + g.pick("@k", "@n", "@s", "@id", "u", "../@k", ".")
}

func (g *exprGen) pred(d int) string {
	if d < 0 {
		return g.pick("1", "last()", "@k", "u", "@k = '3'", "position() < 3")
	}
	switch g.r.Intn(16) {
	case 0:
		return g.pick("1", "2", "last()", "position() < 3", "position() = last() - 1", "position() != last()", "position() != 1", "last() ne position()", "count($c/*) + 1")
	case 1:
		return g.set(d - 1)
	case 2:
		return "not(" + g.pred(d-1) + ")"
	case 3:
		return g.boolean(d-1) + g.pick(" and ", " or ") + g.boolean(d-1)
	case 4:
		return g.pick("starts-with", "contains") + "(@id, " + g.pick("'n1'", "string($c/@k)") + ")"
	}
	return g.boolean(d)
}

func (g *exprGen) boolean(d int) string {
	switch g.r.Intn(12) {
	case 0:
		return g.pick("exists", "empty", "not") + "(" + g.set(d-1) + ")"
	case 1:
		return g.pick(". is $c", ". << $c", "$c << .", "generate-id() = generate-id($c)", "count(. | $c) = 1")
	case 2:
		return "deep-equal(" + g.atom(d-1) + ", " + g.atom(d-1) + ")"
	case 3:
		x := g.bind()
		s := g.pick("some", "every") + " $" + x + " in " + g.set(d-1) + " satisfies " + g.boolean(d-1)
		g.vars = g.vars[:len(g.vars)-1]
		return "(" + s + ")"
	case 4:
		return "not(" + g.boolean(d-1) + ")"
	}
	return g.atom(d) + g.pick(" = ", " = ", " = ", " != ", " < ", " >= ", " eq ", " ne ", " gt ") + g.atom(d)
}

func (g *exprGen) bind() string {
	x := "v" + strconv.Itoa(len(g.vars))
	g.vars = append(g.vars, x)
	return x
}

func (g *exprGen) value(d int) string {
	switch g.r.Intn(26) {
	case 16, 17, 18:
		ax := g.pick("preceding-sibling::", "following-sibling::", "preceding::", "following::") + g.pick("i", "*", "i[u]", "i/u", "i[@k > '3']")
		of := g.pick("/@k", "/@n", "/@s", "", "/number(@n)", "/xs:integer(@k)", "/(@k * 2)", "/concat(@k, @s)", "/xs:decimal(@k)")
		return g.pick("sum", "max", "min", "avg", "distinct-values", "string-join", "count", "sort", "reverse", "data") + "(" + ax + of + ")"
	case 19, 20, 21:
		x := g.bind()
		s := g.pick("some", "every", "for") + " $" + x + " in " + g.lookup(d-1)
		if strings.HasPrefix(s, "for") {
			s += " return "
		} else {
			s += " satisfies "
		}
		s += g.pick("$"+x+"/@k = @k", "$"+x+"/@k != $c/@k", "$"+x+"/@k eq @k", "not($"+x+"/@s = @s)", "$"+x+"/@k = $c/@k and $"+x+"/@s = $c/@s", g.boolean(d-1))
		g.vars = g.vars[:len(g.vars)-1]
		return "(" + s + ")"
	case 22, 23:
		return "$m?*[" + g.pick("?k", "?s", "?n") + g.pick(" = ", " = ", " != ", " < ", " eq ") + g.pick("$c/@k", "number(@k)", "string(@s)", "$c/@s") + "]" + g.pick("", "[1]", "[2]", "[last()]", "[?k = 3]") + "?s"
	case 24:
		return "count($all[" + g.pick(". << $c", ". >> $c", ". is $c") + "]) + " + g.atom(d)
	case 10, 11, 12, 13:
		return g.pick("", "count", "exists", "string-join") + "(" + g.lookup(d) + "/@id)"
	case 14:
		return g.pick("sum", "max", "min") + "(" + g.lookup(d) + "/@n)"
	case 6, 7, 8: // joins: the last sequence can take the test as a predicate
		x := g.bind()
		first := " $" + x + " in " + g.pick("$all", "../i", "//i[@k = '3']", "$c", g.set(d-1)) + ","
		y := g.bind()
		of := func() string {
			key := g.pick("/@k", "/@s", "/@n", "/@id", "/u", "/string(@k)", "/i/@k", "/../i/@k", "")
			switch g.r.Intn(6) {
			case 0, 1:
				return "$" + x + key
			case 2:
				return strings.TrimPrefix(g.pick(key, "/@k", "/@s"), "/")
			case 3:
				return g.pick("string", "number") + "($" + y + g.pick("/@k", "/@s", "/@n") + ")"
			}
			return "$" + y + key
		}
		test := ""
		for i := g.r.Intn(3); i >= 0; i-- {
			l, r := of(), of()
			if l == "" {
				l = "."
			}
			if r == "" {
				r = "."
			}
			one := l + g.pick(" = ", " = ", " = ", " != ", " eq ", " < ", " >= ") + r
			switch g.r.Intn(8) {
			case 0:
				one = "$" + y + g.pick(" is ", " << ", " >> ") + g.pick("$"+x, ".", "$c")
			case 1:
				one = g.pick("exists(", "empty(", "boolean(", "(") + "$" + y + g.pick("/u", "/i", "/@k", "") + ")"
			case 2:
				one = "generate-id($" + y + ") " + g.pick("=", "!=") + " generate-id($" + x + ")"
			}
			if g.r.Intn(5) == 0 {
				one = "not(" + one + ")"
			}
			if test += one; i > 0 {
				test += g.pick(" and ", " and ", " or ")
			}
		}
		if g.r.Intn(3) == 0 {
			first = ""
			test = strings.ReplaceAll(test, "$"+x, "$c")
		}
		in := g.pick("$all", "$all", "../i", "/r/i", "//i[u]", g.set(d-1))
		over := first + " $" + y + " in " + in
		g.vars = g.vars[:len(g.vars)-2]
		switch g.r.Intn(4) {
		case 3:
			return "string-join(for $" + x + " in $c/../i[@k = '3'] return filter(" + in + ", function($" + y + ") { " + test + " })/@id, ' ')"
		case 0:
			return "(some" + over + " satisfies (" + test + "))"
		case 1:
			return "(every" + over + " satisfies (" + test + "))"
		}
		return "string-join(for" + over + " return if (" + test + ") then $" + y + "/@id else (), ' ')"
	case 9: // an operand of a predicate that has a list of its own
		k := g.pick("@k", "@s", "u")
		return "count($all[" + k + g.pick(" = ", " = ", " != ") + "$all[" + g.pick("position() mod 2 = 1", "position() > count($c/preceding-sibling::i)", "last()", "@s = $c/@s", "1") + "]/" + k + "])"
	case 0:
		x := g.bind()
		s := "for $" + x + " in " + g.set(d) + " return " + g.value(d-1)
		g.vars = g.vars[:len(g.vars)-1]
		return "(" + s + ")"
	case 1:
		return g.boolean(d)
	case 2:
		return g.pick("max", "min") + "((0, " + g.set(d) + "/@n))"
	case 3:
		return "index-of(" + g.set(d) + "/@k, " + g.atom(d) + ")"
	case 4:
		return "(" + g.set(d) + ")/" + g.pick("number(@k)", "string(@s)", "xs:integer(@k)", "(@k * 2)", "concat(@k, @s)", "position()")
	case 5:
		x := g.bind()
		s := "let $" + x + " := " + g.set(d) + " return " + g.value(d-1)
		g.vars = g.vars[:len(g.vars)-1]
		return "(" + s + ")"
	}
	f := g.pick("count", "sum", "max", "min", "avg", "distinct-values", "string-join", "exists", "sort", "reverse", "data")
	v := g.set(d)
	switch f {
	case "sum", "avg", "max", "min", "distinct-values", "string-join":
		if g.r.Intn(4) > 0 {
			v = "(" + v + ")" + g.pick("/@n", "/@k", "/@s", "/number(@n)", "/xs:integer(@k)")
		}
	}
	return f + "(" + v + ")"
}

// Random expressions, each evaluated from one node after the other in one
// run, give what each evaluation gives with nothing remembered: values, order
// and types, and an error where there was one. EXPR_GEN=n tries n expressions,
// EXPR_SEED begins elsewhere.
func TestRandomExpressionsMatchPlainEvaluation(t *testing.T) {
	n, seed := 400, int64(1)
	// Once wrong: a lookup inside a predicate of another one.
	fixed := []string{
		"/r/i[@k = $c/@k][empty($all[@k = '3']) or true()]/@id/string()",
		"/r/i[concat(@k, @s) = $c/string(@k)][empty($all[@k = '3']) or true()]/@id/string()",
		"//i[@s = $c/@s][count($all[@k = '3']) >= 0]/u/string()",
		"count($all[@s = $c/@s][exists($all[@k = '3']/@id)]/@id)",
		// Once wrong: an attribute and its element.
		"count(($c | $c/@k | $c/u)/descendant-or-self::node())",
	}
	if v, err := strconv.Atoi(os.Getenv("EXPR_GEN")); err == nil {
		n = v
	}
	if v, err := strconv.Atoi(os.Getenv("EXPR_SEED")); err == nil {
		seed = int64(v)
	}
	oldMin, oldStr := callMemoMin, callMemoMinStr
	callMemoMin, callMemoMinStr = 2, 2
	oldTable := tableMin
	tableMin = 4
	defer func() { callMemoMin, callMemoMinStr, tableMin = oldMin, oldStr, oldTable }()
	r := rand.New(rand.NewSource(seed))
	text := func() string {
		var b strings.Builder
		b.WriteString("<r>")
		for i := 0; i < 60; i++ {
			fmt.Fprintf(&b, `<%s id="n%d" n="%s" k="%d" s="%s">`, "i", i, g1(r, "-0", "0", "1.5", "2", "1e2", "-3"), r.Intn(9), g1(r, "a", "b", "", "é", "10"))
			for range r.Intn(3) {
				fmt.Fprintf(&b, "<u>%d</u>", r.Intn(9))
			}
			if r.Intn(6) == 0 {
				fmt.Fprintf(&b, `<g k="%d"><i id="m%d" n="1" k="%d" s="b"/>t</g>`, r.Intn(9), i, r.Intn(9))
			}
			b.WriteString("</i>")
		}
		b.WriteString("</r>")
		return b.String()
	}
	doc, err := xmltree.Parse(text())
	if err != nil {
		t.Fatal(err)
	}
	trees := []*xmltree.Node{doc, lazyUnnumbered(doc),
		typedTree(t, text(), map[string]AtomType{"k": XSinteger, "s": XSstring, "n": XSdouble, "u": XSinteger})}
	// The value of a typed variable: elements without a parent, held by a collector.
	held, err := xmltree.Parse(text())
	if err != nil {
		t.Fatal(err)
	}
	coll := xmltree.NewItemCollector()
	for _, c := range append(NodeSet(nil), held.Children[0].Children...) {
		coll.Append(c)
	}
	xmltree.AssignOrder(coll)
	coll.FinishCollector()
	trees = append(trees, coll)
	jp, err := Parse("array{for $x in $a return map{'k': xs:integer($x/@k), 's': string($x/@s), 'n': $x/@n}}")
	if err != nil {
		t.Fatal(err)
	}
	js, err := jp.Eval(&Context{Pos: 1, Size: 1, Vars: mapVars{"a": NodeSet(doc.Children[0].Children)}})
	if err != nil {
		t.Fatal(err)
	}
	errs, vals := 0, 0
	for i := 0; i < n; i++ {
		if i > 0 && i%1000 == 0 {
			t.Log(i, "expressions")
		}
		g := &exprGen{r: r, vars: []string{"c"}}
		src := g.value(1 + r.Intn(4)/3)
		if i < 20*len(fixed) {
			src = fixed[i%len(fixed)]
		}
		p, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		// (Whether an expression has a shorter way is decided once: a tree of
		// its own for each.)
		plain, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		root := trees[r.Intn(len(trees))]
		items := NodeSet(root.Children[0].Children)
		if root == coll {
			items = NodeSet(coll.Children)
		}
		stack := NewArgStack()
		for k := 0; k < 20; k++ {
			c, f := items[r.Intn(len(items))], items[r.Intn(len(items))]
			if r.Intn(2) == 0 {
				c = f
			}
			ev := func(p *Parsed, s *ArgStack) string {
				polls := 0
				stop := func() error { // (some would take minutes)
					if polls++; polls > 300 && (p == plain || polls > 30000) {
						return errors.New("too long")
					}
					return nil
				}
				v, err := p.Eval(&Context{Node: f, CtxItem: f, BC10: i%3 == 1, Pos: 1, Size: 1, ArgStack: s, Interrupt: stop, Vars: mapVars{"c": NodeSet{c}, "all": items, "m": js}})
				if err != nil {
					if polls > 300 {
						return "too long"
					}
					return "error"
				}
				var out strings.Builder
				for _, it := range Items(v) {
					if s, ok := it.(string); ok {
						it = NewString(s) // (two forms of one value)
					}
					switch it := it.(type) {
					case *xmltree.Node:
						fmt.Fprintf(&out, "%p|", it)
					case *Atomic:
						fmt.Fprintf(&out, "%v:%s|", it.T, itemString(it))
					default:
						fmt.Fprintf(&out, "%T:%s|", it, itemString(it))
					}
				}
				return out.String()
			}
			disableLazy, disableEqIndex, disableLoopTest = true, true, true
			want := ev(plain, NewArgStack())
			disableLazy, disableEqIndex, disableLoopTest = false, false, false
			if want == "too long" {
				break
			}
			got := ev(p, stack)
			if want == "error" {
				errs++
				if got != want {
					break // (an error a shorter way does not meet need not be raised)
				}
			} else {
				vals++
			}
			if got != want {
				t.Errorf("expression %d, evaluation %d, 1.0 %v: %s\n remembered %.300s\n evaluated  %.300s", i, k, i%3 == 1, src, got, want)
				break
			}
		}
	}
	t.Logf("%d values, %d errors", vals, errs)
}

func g1(r *rand.Rand, s ...string) string { return s[r.Intn(len(s))] }
