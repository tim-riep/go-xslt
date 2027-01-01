package xpath

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Quantified expressions answered in another form, string values, looked-up
// members and relative paths remembered, against the ordinary evaluation.
func TestAlternativeFormsMatchEvaluation(t *testing.T) {
	min, minStr := callMemoMin, callMemoMinStr
	callMemoMin, callMemoMinStr = 2, 4
	defer func() { callMemoMin, callMemoMinStr = min, minStr }()
	seqs := []string{"//a", "//*", "$all", "$x", "$x/../a", "$all/@id", "//*[@t = $s]", "()", "$nums", "$strs", "$mixed", "(1 to 5)", "../a", "$all/@id/number()", "$json?*", "*"}
	tests := []string{"$y = $s", "$n = $y", "$y/@id = $n", "$y/@id != $x/@id", "$x/@t = $y/@t", "$y/@id &lt; $n", "@t = $y/@t", "$y/@t = 'x' and $y/@id = $n", "$y/@id = $n or $y/@t = $x/@t", "$y/@id eq $n", "$y eq $s",
		"$y/@id = $y/a", "$y/a[. = $n] = $n", "$y/a[1] = 2", "$y/a[. = $y/@id] = 2", "$y/@id = $n and not($y/@t = 'x')", "$y/@id = $n and @t = $y/@t", "$y = .", "$y is $x", "string($y) = $s", "$y/string(@t) = $s", "$y/@t = ($s, '2') and $y/a &gt;= $n", "$y = true()", "$y/@id = @id and $y/@t != @t", "number($y/@id) > number(@id)", "concat($y/@t, @t) = concat(../@t, $y/@id)", "$y/@id = ../*/@id and $y/a = a", "$y/@id = . and $y/@t = $s", "$y/@id = @id and $y/@t = ../*[$n]/@t"}
	other := []string{"$x/following-sibling::b[1]/preceding-sibling::a", "following-sibling::*[1]/following-sibling::a[@id = 1]/@t", "$x/following-sibling::*[position() < 3]/preceding-sibling::*", "../a[$n]/preceding-sibling::*", "$x/../*[@id = $n][1]/following-sibling::*[1]", "count(a/following::*)", "$x/preceding-sibling::*[last()]/following::a[2]", "*[1]/preceding::*",
		"$all intersect $x", "$x/../* except $x", "$x/following-sibling::* intersect ../*[$n + 2]/preceding-sibling::*", "$all except $x/a", "($all except $x/..)/@id", "$all intersect //a", "//a except //b/a", "$x except $all", "@* except @id", "count(//*/@* intersect $x/@*)", "* except a", "($x, $x) intersect $all", "($all[3], $all[1]) except $x", "count(namespace::* except namespace::xml)", "count($x/namespace::* intersect $x/namespace::*)", "$all intersect ()", "() except $all",
		"string(/)", "string-length(string(/*))", "sum(/*/*[1])", "max($x/..)", "distinct-values($x/..) instance of xs:untypedAtomic", "index-of(/*, string(/*))", "sort(/*) instance of xs:string", "compare(/*, $s)", "string-join(/*, $s)", "contains(/*, concat($s, $n))", "substring(string($x/..), $n, 3)", "substring-before(/, $s)", "string($x)", "concat(string(..), string($x), string(..), string(/))", "tokenize(string(/), $s)[$n]", "xs:string($x/..)",
		"count($json?*?k)", "$json?*?k[$n]", "max($json?*?v)", "$json?*?none", "$list?k", "for $i in 1 to 4 return count(a)", "for $i in 1 to 4 return (a[$i], a/text())", "for $i in 1 to 4 return string-join(../*/@id)", "for $i in 1 to 3, $j in 1 to 3 return (../*[@id = $j]/@t, ../a[$i])",
		"some $i in 1 to 4 satisfies count(../a[@id = $i]) = 2", "every $i in 1 to 4 satisfies exists(../*/@id[. = $i])", "$x/root()//a[@id = $n]/@t", "$x/root()/*/*/@id", "$x/a/root()/*/a[$n]", "root($x)//a[@t = $s]/@id", "(a | *)/root()//a/@id"}
	for _, list := range []string{"$all", "$x", "$nums", "$mixed", "$none"} {
		for _, node := range []string{"$x", "$all[$n]", "$x/@id", "$x/a", ".", "$n", "$x/text()", "$all[@id = $i]", "$x/namespace::xml", "()"} {
			loop := "let $none := (), $twice := ($all, $x, $all[3]) return for $i in 1 to count(" + list + ") return "
			other = append(other, loop+"$i["+list+"[$i] is "+node+"]", loop+"if ("+node+" is "+list+"[$i]) then $i else ()", strings.ReplaceAll(loop+"$i["+list+"[$i] is "+node+"]", list, "$twice"), loop+"$i[$all[$i] is "+node+"]")
		}
	}
	var srcs []string
	for _, sq := range seqs {
		for _, test := range tests {
			srcs = append(srcs, "some $y in "+sq+" satisfies "+strings.NewReplacer("&lt;", "<", "&gt;", ">").Replace(test))
		}
	}
	for _, sq := range seqs {
		for i, test := range append(tests, "$z/@id = $y/@id and $y/@t != $z/@t") {
			if sampled(i) {
				continue
			}
			test = strings.NewReplacer("&lt;", "<", "&gt;", ">").Replace(test)
			srcs = append(srcs, "for $z in ../* , $y in "+sq+" return if ("+test+") then ($y, $z/@id) else ()",
				"some $z in ../*, $y in "+sq+" satisfies ("+test+")", "every $y in "+sq+" satisfies ("+test+" or $y/@t = '1' or $y/@id != $x/@id)")
		}
	}
	for _, sq := range append(seqs, "$json?*", "reverse($all)", "($x, $x, $all[4])") {
		for i, test := range append(tests, "$y?k = $n", "$y?k = $n and $y?v > $x/@id", "not($y?k = $json?*?k[3])", "$y?v > $n or $y?k = 2", "$y?($n) = 1", "$y?k eq 2", "$y = $n or (1, 2)", "$y/@id", "exists($y/a)", "$y/a", "()", "$n") {
			test = strings.NewReplacer("&lt;", "<", "&gt;", ">").Replace(test)
			if srcs = append(srcs, "filter("+sq+", function($y) { "+test+" })"); !sampled(i) {
				srcs = append(srcs, "for-each(../*, function($x) { count(filter("+sq+", function($y) { "+test+" })) })", "some $y in $json?* satisfies "+test, "filter("+sq+", function($y as node()) as xs:boolean { "+test+" })")
			}
		}
	}
	srcs = append(srcs, "some $y in //a, $z in $y/a satisfies $z = $n", "every $y in //a satisfies $y/@id = $n", "some $y in //a satisfies (some $y in $all satisfies $y/@id = $n)", "some $y in $all satisfies (for $y in 1 return $y) = $y/@id")
	srcs = append(srcs, other...)
	r := rand.New(rand.NewSource(5))
	flat := "<r>"
	for i := 0; i < 40; i++ {
		flat += fmt.Sprintf(`<%s t="%s" id="%d">%d<a>%d</a></%[1]s>`, []string{"a", "b"}[r.Intn(2)], []string{"1", "2", "x"}[r.Intn(3)], r.Intn(5), r.Intn(4), r.Intn(3))
	}
	flat += "</r>"
	doc, err := xmltree.Parse(flat)
	if err != nil {
		t.Fatal(err)
	}
	var members []Object
	for i := range 40 {
		m := NewMap()
		m.Put(NewString("k"), NewInteger(int64(i%7)))
		m.Put(NewString("v"), NewDouble(float64(i%11)))
		members = append(members, m)
	}
	json := NewArray(members)
	trees := []*xmltree.Node{doc, lazyTrees(t, r, 60)[0], typedTree(t, strings.ReplaceAll(flat, `t="x"`, `t="7"`), map[string]AtomType{"t": XSinteger, "id": XSdecimal})}
	compared, rewritten := 0, 0
	for _, root := range trees {
		var elems NodeSet
		for _, n := range lazyAllNodes(root) {
			if n.Kind == xmltree.KindElement {
				elems = append(elems, n)
			}
		}
		nums, mixed, strs := Sequence{NewInteger(1), NewDouble(2.5), 3.0}, Sequence{NewInteger(1), "x", NewUntyped("01")}, Sequence{"b", "a", "x"}
		for _, src := range srcs {
			p, err := Parse(src)
			if err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			stack := NewArgStack()
			at := elems[r.Intn(len(elems))]
			for i := 0; i < 12; i++ {
				if i%3 == 0 {
					at = elems[r.Intn(len(elems))]
				}
				vars := mapVars{"x": NodeSet{elems[1+r.Intn(len(elems)-1)]}, "all": elems, "n": NewInteger(int64(r.Intn(4))), "s": []string{"1", "2", "x"}[r.Intn(3)],
					"nums": nums, "mixed": mixed, "strs": strs, "json": json, "list": FromItems(Items(members[0]))}
				ev := func(s *ArgStack) string {
					v, err := p.Eval(&Context{Node: at, CtxItem: at, Pos: 1, Size: 1, ArgStack: s, Vars: vars})
					if err == nil {
						v = FromItems(Items(v)) // (a set of nodes and a list of them are two forms of one value)
					}
					return growErr(v, err)
				}
				got := ev(stack)
				disableLazy, disableEqIndex = true, true
				want := ev(NewArgStack())
				disableLazy, disableEqIndex = false, false
				if got != want && !strings.HasPrefix(want, "err:") {
					t.Fatalf("%s, evaluation %d: %.300s, evaluated as written %.300s", src, i, got, want)
				}
				if want != got && strings.HasPrefix(want, "err:") && strings.HasPrefix(got, "err:") && want[:12] != got[:12] {
					t.Fatalf("%s, evaluation %d: %.300s, evaluated as written %.300s", src, i, got, want)
				}
				compared++
			}
			if q, ok := p.root.(*QuantExpr); ok {
				if f := q.form.Load(); f != nil && f.e != nil {
					rewritten++
				}
			}
		}
	}
	t.Log(compared, "compared,", rewritten, "expressions in another form")
}

// map:merge with a large first or last map, against entry by entry.
func TestMapMergeSharesLargeMaps(t *testing.T) {
	r := rand.New(rand.NewSource(6))
	show := func(m *Map) string {
		var b strings.Builder
		m.Range(func(k Item, v Object) bool {
			fmt.Fprintf(&b, "%T%s=%v;", k, itemString(k), ToString(v))
			return true
		})
		return b.String()
	}
	merge := mapFuncs["merge"]
	for _, dup := range []string{"use-first", "use-last", "use-any", "combine", "reject"} {
		opt := NewMap()
		opt.Put(NewString("duplicates"), NewString(dup))
		big := NewMap()
		for i := range 50 {
			big.Put(NewInteger(int64(i)), NewInteger(int64(1000+i)))
		}
		for range 300 {
			small := NewMap()
			for range r.Intn(5) {
				k := int64(r.Intn(80))
				if r.Intn(2) == 0 {
					small.Put(NewDouble(float64(k)), NewInteger(int64(r.Intn(9))))
				} else {
					small.Put(NewInteger(k), NewInteger(int64(r.Intn(9))))
				}
			}
			for _, args := range []Sequence{{big, small}, {small, big}, {big, small, small}, {big}} {
				before := show(big) + show(small)
				run := func() string {
					v, err := merge(nil, []Object{args, opt})
					if err != nil {
						return err.Error()
					}
					s := show(v.(*Map))
					if v.(*Map).Size() < 200 && dup != "combine" { // and what is put next goes behind it
						n := v.(*Map).With(NewString("z"), NewInteger(1))
						s += show(n) + show(v.(*Map))
					}
					return s
				}
				got := run()
				disableLazy = true
				want := run()
				disableLazy = false
				if got != want {
					t.Fatalf("%s %s and %s:\n%s\n%s", dup, show(big), show(small), got, want)
				}
				if show(big)+show(small) != before {
					t.Fatal("an argument changed")
				}
			}
			if r.Intn(4) == 0 {
				v, _ := merge(nil, []Object{Sequence{big, small}, opt})
				if m, ok := v.(*Map); ok && dup != "combine" {
					big = m
				}
			}
		}
	}
}
