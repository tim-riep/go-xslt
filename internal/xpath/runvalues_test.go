package xpath

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What is kept for the parts of a run (runvalues.go, and the lookups and
// quantified expressions over one) is what evaluating each part gives, type
// and error included, for plain and typed values, NaN, negative zero and
// values that are no numbers.
func TestRunValuesMatchEvaluation(t *testing.T) {
	oldMin, oldStr := callMemoMin, callMemoMinStr
	callMemoMin, callMemoMinStr = 2, 2
	defer func() { callMemoMin, callMemoMinStr = oldMin, oldStr }()
	var exprs []string
	for _, axis := range []string{"preceding-sibling::i", "following-sibling::i", "preceding::i", "following::i"} {
		for _, of := range []string{"/@n", "/@s", "/number(@n)", "/xs:integer(@k)", "/xs:decimal(@k)", "/xs:float(@k)", "/(@k * 2)", "/(@k, 7)", "/string(@s)", "/xs:double(@n)", "/@e", "/u", "/(if (@k = '3') then xs:double(@k) else xs:integer(@k))", "/(if (@k = '3') then () else xs:integer(@k))"} {
			for _, f := range []string{"sum(%s)", "max(%s)", "min(%s)", "avg(%s)", "string-join(%s, '; ')", "string-join(%s)", "distinct-values(%s)", "count(%s)", "(%s)[1]", "(%s)[last()]"} {
				exprs = append(exprs, fmt.Sprintf(f, axis+of))
			}
		}
		exprs = append(exprs,
			"every $x in "+axis+" satisfies $x/@k != current-date()",
			"every $x in "+axis+" satisfies $x/@k ne @k",
			"every $x in "+axis+" satisfies not($x/@k = @s)",
			"every $x in "+axis+" satisfies $x/@k != @k",
			"every $x in "+axis+" satisfies $x/u != u",
			"not("+axis+"/u[. = '3'])",
			"for $c in . return count("+axis+"/u[. = $c/u])",
			"for $c in . return "+axis+"/u[. = $c/u][1]/string()",
			"for $c in . return "+axis+"[not(@k = $c/@k)][1]/@id/string()",
			"for $c in . return "+axis+"[not(@k != $c/@k)]/@id/string()",
			"for $c in . return "+axis+"[@k = $c/@k][@s = $c/@s]/@id/string()",
			"max((0, "+axis+"/@n))",
			"min(("+axis+"/xs:integer(@k), 1.5))",
			"max(('b', "+axis+"/string(@s), 'a'))",
			"every $x in "+axis+"[u] satisfies $x/@k != $x/u",
			"some $x in "+axis+"[2] satisfies $x/@k = 3")
		for _, test := range []string{"@k = $c/@k", "$c/@k eq @k", "u = $c/@k", "u = $c/u", "not(@k != $c/@k)", "@k != $c/@k", "@k > $c/@k", "@k <= $c/@k and @n", "@s = $c/@s and @k = $c/@k", "@zz = $c/@k", "@k = ($c/@k, 3)"} {
			for _, then := range []string{"", "[1]", "[1.0]", "[last()]", "[2]", "[u]", "[u][1]", "[1][u]", "[position() < 3]"} {
				exprs = append(exprs, "for $c in . return "+axis+"["+test+"]"+then+"/@id/string()", "for $c in . return exists("+axis+"["+test+"]"+then+")", "for $c in . return count("+axis+"["+test+"]"+then+")")
			}
		}
	}
	exprs = append(exprs,
		"sort(../i, (), function($i) {$i/@s})/@id/string()",
		"sort(../i, (), function($i) {number($i/@k)})/@id/string()",
		"for $c in . return sort(../i, (), function($i) {$i/@k = $c/@k})/@id/string()")
	r := rand.New(rand.NewSource(33))
	text := func(odd bool) string {
		s := "<r>"
		for i := 0; i < 40; i++ {
			n := []string{"-0", "0", "1.5", "2", "1e2", "-3"}[r.Intn(6)]
			if odd && r.Intn(12) == 0 {
				n = []string{"NaN", "INF", "x"}[r.Intn(3)]
			}
			s += fmt.Sprintf(`<i id="n%d" n="%s" k="%d" s="%s">`, i, n, r.Intn(9), []string{"a", "b", "", "é", "10"}[r.Intn(5)])
			for range r.Intn(3) {
				s += fmt.Sprintf("<u>%d</u>", r.Intn(9))
			}
			s += "</i>"
		}
		return s + "</r>"
	}
	doc, err := xmltree.Parse(text(false))
	if err != nil {
		t.Fatal(err)
	}
	doc2, err := xmltree.Parse(text(true))
	if err != nil {
		t.Fatal(err)
	}
	trees := []*xmltree.Node{doc, doc2, lazyUnnumbered(doc),
		typedTree(t, text(false), map[string]AtomType{"k": XSinteger, "s": XSstring}),
		typedTree(t, text(false), map[string]AtomType{"n": XSdouble, "k": XSdecimal, "u": XSinteger})}
	used := 0
	for ei, src := range exprs {
		p, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		for ti, root := range trees {
			if sampled(ei + ti) {
				continue
			}
			items := root.Children[0].Children
			stack := NewArgStack()
			for step := 0; step < len(items); step++ {
				n := items[step]
				ev := func(s *ArgStack) string {
					v, err := p.Eval(&Context{Node: n, CtxItem: n, Pos: 1, Size: 1, ArgStack: s})
					if err != nil {
						return "error " + err.Error()
					}
					out := ""
					for _, it := range Items(v) {
						if a, isAtom := it.(*Atomic); isAtom {
							out += fmt.Sprint(a.T) + ":"
						}
						out += itemString(it) + "|"
					}
					return out
				}
				got := ev(stack)
				disableLazy, disableEqIndex = true, true
				want := ev(NewArgStack())
				disableLazy, disableEqIndex = false, false
				if got != want {
					t.Fatalf("tree %d item %d: %s: from the run %.300s, evaluated %.300s", ti, step, src, got, want)
				}
			}
			if stack.runs != nil {
				for i := range stack.runs.ents {
					e := &stack.runs.ents[i]
					used += len(e.vals) + len(e.folds) + len(e.upTo) + len(e.ends)
				}
			}
		}
	}
	if used == 0 {
		t.Fatal("no run kept a value")
	}
}

// Filters over a few sets in turns, more than are remembered and in any
// order: each gives what it gives evaluated on its own.
func TestLookupSetsInTurns(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	src := "<r>"
	for i := 0; i < 2000; i++ {
		src += fmt.Sprintf(`<i k="%d"/>`, r.Intn(50))
	}
	doc, err := xmltree.Parse(src + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	all := NodeSet(doc.Children[0].Children)
	var parsed []*Parsed
	for _, e := range []string{"count($s[@k = $c/@k])", "count($s[@k > $c/@k])", "string-join($s[@k > $c/@k][1]/@k)", "count($s[. << $c])"} {
		p, err := Parse(e)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, p)
	}
	stack := NewArgStack()
	for i := 0; i < 3000; i++ {
		at := r.Intn(4+i/100) * 40
		set, c := all[at:at+30+r.Intn(3)*5], all[r.Intn(len(all))]
		if i%3 == 0 {
			set = append(NodeSet(nil), set...)
		}
		for _, p := range parsed {
			ev := func(s *ArgStack) string {
				v, err := p.Eval(&Context{Node: c, CtxItem: c, Pos: 1, Size: 1, ArgStack: s, Vars: mapVars{"s": set, "c": NodeSet{c}}})
				return growErr(v, err)
			}
			got := ev(stack)
			disableLazy = true
			want := ev(NewArgStack())
			disableLazy = false
			if got != want {
				t.Fatalf("round %d: %s, want %s", i, got, want)
			}
		}
	}
	if len(stack.lookupSets) == 0 {
		t.Fatal("no set was remembered beside another")
	}
}
