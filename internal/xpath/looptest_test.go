package xpath

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Predicates prepared for a loop, against evaluating them for every item.
func TestLoopTestsMatchEvaluation(t *testing.T) {
	r := rand.New(rand.NewSource(28))
	keys := []string{"@t", "a", ".", "name()", "local-name()", "number(@t)", "number(a)", "number()", "?k", "?n", "number(?n)", "count(. | $some)", "count($some | .)",
		"concat(@t, '1')", "@t + 1", "count(a)", "string(@t)", "@zz", "@id", "text()", "?*", "xs:date('2020-01-01')", "string-length(@t)", "(@t, @id)", "position()"}
	others := []string{"$x", "$x/@t", "number($x/@t)", "string($x/@t)", "$n", "$n + 1", "max($some/@id)", "$some/@t", "tokenize('1 2 x', ' ')", "count($some)", "()", "'1'", "1", "'a'", "''",
		"name($x)", "$d", "xs:float(1)", "xs:decimal('1.5')", "xs:date('2020-01-01')", "$mixed", "$map?k", "distinct-values($some/@t)", "true()", "(1 to 3)", "$many", "xs:untypedAtomic('2')", "$x/@*", "(if ($n > 1) then '1' else 2)"}
	ops := []string{"=", "!=", "<", "<=", ">", ">=", "eq", "ne", "lt", "le", "gt", "ge"}
	var leaf func() string
	leaf = func() string {
		k, o := keys[r.Intn(len(keys))], others[r.Intn(len(others))]
		switch r.Intn(12) {
		case 0:
			return fmt.Sprintf("%s(%s, %s)", []string{"contains", "starts-with", "ends-with"}[r.Intn(3)], k, o)
		case 1:
			return fmt.Sprintf("%s(%s, %s)", []string{"contains", "starts-with", "ends-with"}[r.Intn(3)], o, k)
		case 2:
			return []string{"@zz", "@t", "a", "exists(@t)", "empty(a)", ". intersect $some", "exists(. intersect $some)", "empty(. intersect $some)", "not(@t)", "boolean(a)", "@t[. = '1']", "exists(?k)", ". is $x", "$x is .", ". is $some", ". is $x/@t", "$x/a[1] is .", ". is ()", "$zz is .", "self::node() is $x"}[r.Intn(20)]
		case 3:
			return fmt.Sprintf("%s %s %s", o, ops[r.Intn(len(ops))], k)
		}
		return fmt.Sprintf("%s %s %s", k, ops[r.Intn(len(ops))], o)
	}
	var pred func(depth int) string
	pred = func(depth int) string {
		if depth > 0 {
			switch r.Intn(5) {
			case 0:
				return "(" + pred(depth-1) + " and " + pred(depth-1) + ")"
			case 1:
				return "(" + pred(depth-1) + " or " + pred(depth-1) + ")"
			case 2:
				return "not(" + pred(depth-1) + ")"
			}
		}
		return leaf()
	}
	src := "<r>"
	for i := 0; i < 40; i++ {
		src += fmt.Sprintf(`<%s t="%s" id="%d">%s<a>%s</a>%s</%[1]s>`, []string{"a", "b"}[r.Intn(2)], []string{"1", "2", "01", "x", "1.5", "NaN", ""}[r.Intn(7)], i, []string{"", "1"}[r.Intn(2)], []string{"1", "x", "3"}[r.Intn(3)], []string{"", "<a>2</a>", "<!--1-->"}[r.Intn(3)])
	}
	doc, err := xmltree.Parse(src + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	numbers := strings.NewReplacer(`t="x"`, `t="7"`, `t="NaN"`, `t="3"`, `t=""`, `t="4"`).Replace(src)
	clean, err := xmltree.Parse(numbers + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	typed := typedTree(t, numbers+"</r>", map[string]AtomType{"t": XSdecimal, "id": XSinteger, "a": XSstring})
	maps := make(Sequence, 0, 40)
	for i := 0; i < 40; i++ {
		m := NewMap()
		if i%7 != 0 {
			m.Put(NewString("k"), []Object{NewString("1"), NewString("x"), "1", NewUntyped("2"), Sequence{NewString("1"), NewString("2")}}[r.Intn(5)])
		}
		m.Put(NewString("n"), []Object{NewInteger(int64(i % 4)), NewDouble(1.5), float64(2), NewDouble(nan)}[r.Intn(4)])
		maps = append(maps, m)
	}
	carrier := &xmltree.Node{Kind: xmltree.KindText}
	carrier.SetRealItem(NewInteger(2))
	atoms := Sequence{NewInteger(1), NewString("1"), NewUntyped("1"), "x", 2.0, NewDouble(nan), true, lazyDecimal(t, "1.5"), NewUntyped("x"), carrier}
	forms := []string{"$all[%s]", "/r/*[%s]", "$maps[%s]", "$atoms[%s]", "/r/b[%s][2]", "exists(/r/a[%s])", "$ints[%s]", "$some/following-sibling::*[%s]", "$words[%s]", "$words[not(%s)]"}
	compared := map[string]int{}
	for i := 0; i < 60000; i++ {
		root := []*xmltree.Node{doc, clean, typed}[r.Intn(3)]
		elems := NodeSet(root.Children[0].Children)
		m := NewMap()
		m.Put(NewString("k"), NewString("1"))
		at := r.Intn(30)
		vars := mapVars{"all": elems, "x": NodeSet{elems[r.Intn(len(elems))]}, "some": elems[at : at+r.Intn(9)], "n": NewInteger(int64(r.Intn(4))), "d": NewDouble(1.5), "map": m,
			"mixed": Sequence{NewInteger(1), "x", NewUntyped("01")}, "maps": maps, "atoms": atoms, "ints": Sequence{NewInteger(1), NewInteger(2), NewInteger(9007199254740993), NewInteger(3), 1.0},
			"words": Sequence{"1", "x", NewString("a"), NewUntyped("2"), NewString("")}, "many": Sequence{"1", "2", "3", "4", "5", "6", "7", "x", "y"}}
		form := forms[r.Intn(len(forms))]
		src := fmt.Sprintf(form, pred(2))
		p, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		bc := i%3 == 0
		ev := func() string {
			v, err := p.Eval(&Context{Node: root, CtxItem: root, BC10: bc, Pos: 1, Size: 1, ArgStack: NewArgStack(), Vars: vars, NS: memoNS{}})
			return growErr(v, err)
		}
		got := ev()
		disableLoopTest, disableLazy, disableEqIndex = true, true, true
		want := ev()
		disableLoopTest, disableLazy, disableEqIndex = false, false, false
		if got != want && strings.HasPrefix(want, "err:") && regexp.MustCompile(`^exists|\[2\]$`).MatchString(src) {
			continue // the walk ended before the node with the error
		}
		if got != want {
			t.Fatalf("%s (1.0 %v): prepared %.300s, evaluated %.300s", src, bc, got, want)
		}
		if !strings.HasPrefix(want, "err:") {
			compared[form]++
		}
	}
	t.Log(compared)
}
