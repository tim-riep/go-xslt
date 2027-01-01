package xpath

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Paths and filters that pick nodes by a compared value, for one reference
// after the other, against the ordinary evaluation.
func TestLookupsMatchWalk(t *testing.T) {
	keys := []string{"@t", "@id", "a", "text()", "string(@t)", "number(@t)", "@t + 1", "name()", "local-name()", ".", "b/@t", "xs:integer(@t)", "string-length(@id)", "count(*)", "(@t, @id)", "@zz", "xs:date('2020-01-01')", "(@t = '1')", "upper-case(@id)", "concat(@t, '-', @id)", "xs:date(concat('2020-01-0', 1 + count(a)))", "xs:dayTimeDuration(concat('PT', string-length(@id), 'S'))", "xs:dateTime(concat('2020-01-01T0', count(a), ':00:00Z'))"}
	others := []string{"$x", "$x/@t", "string($x/@t)", "number($x/@t)", "$n", "$n + 1", "$many", "$nums", "$mixed", "()", "'1'", "1", "1.0", "1e0", "xs:float(1)", "xs:date('2020-01-02')", "xs:date(concat('2020-01-0', 1 + count($x/a)))", "xs:dayTimeDuration('PT1S')", "xs:dateTime('2020-01-01T02:00:00+01:00')", "xs:date('2020-01-01')", "$x/a", "name($x)", "true()", "$x/@t/number()", "xs:untypedAtomic('2')", "xs:decimal('0.1')", "$x/@*"}
	forms := []string{"//*[%s = %s]", "//a[%s = %s]/@id", "$all[%s = %s]", "$all[%s eq %s]", "/*/*[%s = %s]", "//b[%s eq %s]", "//*[%s = %s][1]", "//*[%s = %s and @t]", "//*[%s = %s][@id][*]/..", "$all[%s = %s][last()]", "$all[%s = %s and position() < 9]", "/*/*[%s = %s and last() > 9 and position() > 4]", "$y/preceding-sibling::*[%s = %s and position() < 3]", "//*[%s = %s and position() = 1]", "$y/../*[%s = %s]", "$y/../a[%s = %s][2]", "count($y/../../*/*[%s = %s])", "$y/ancestor::r/a[%s = %s]/@id", "$y/ancestor::*[1]/*[%s = %s]", "$all[%s > %s]", "//*[%s <= %s and @id]", "//*[%s != %s][2]", "$all[@id > 3 and %s lt %s and %[1]s != '2']", "$y/following-sibling::*[%s ge %s]", "$y/preceding-sibling::*[%s < %s][1]", "$all[starts-with(%s, %s)]", "//a[contains(%s, %s) and @t != $x/@t]", "$all[ends-with(%s, string(%s))]", "$all[%s > %s and position() < 9]", "$y/../*[%s ne %s][last()]", "$y/ancestor-or-self::*//a[%s = %s][last()]", "//a[%s = %s][1][@t]", "//*[%s = %s][last()][1]/@id", "$y/preceding-sibling::*[%s = %s]", "$y/following-sibling::a[%s = %s]/@t", "$y/preceding-sibling::*[%s = %s][1]", "$y/preceding::*[%s = %s][2]", "$y/following::a[%s = %s]", "count($y/preceding-sibling::*[%s = %s])", "exists(//a[%s = %s])", "(//*[%s = %s])[1]", "not($y/following-sibling::*[%s = %s])", "$y/*[%s = %s]", "/descendant::*[%s = %s][2]", "//*[%s = %s][position() < 3]",
		"//*[@id][%s = %s]", "//*[a][not(b)][%s = %s and @t][2]", "$all[a][%s = %s]", "/*/*[@t = '1' or a][%s = %s][last()]", "//*[2][%s = %s]", "$y/../*[a][%s = %s]/@id", "//*[@id][. = %s][@id = %s]",
		"//*[%[1]s = %[2]s and @id > 5 or %[1]s = $x/@id]", "$all[@t = '3' and a = 1 or %s = %s and @t][2]", "/*/*[@id = $n or %s eq %s and position() < 40]", "$y/preceding-sibling::*[%s = %s and a or @t = $x/@t][1]", "count($all[%s = %s and a or @t = '2' and not(a)])",
		"$all[position() < $n + 5 and %s = %s]", "/*/*[%s = %s and position() > $n]/@id", "//*/*[position() <= $n + 1 and %s = %s]", "count($all[position() = 3 to $n + 7][%s eq %s][@id])", "$y/../*[position() > 1 and %s = %s and @t and position() < 30][1]", "/*/*[position() < 40 and (%s = %s or @id = $n)][last()]", "$y/../a[position() < $n + 9][%s = %s]/@t"}
	r := rand.New(rand.NewSource(9))
	flat := "<r>"
	for i := 0; i < 90; i++ {
		flat += fmt.Sprintf(`<%s t="%s" id="%d">%d<a>%d</a></%[1]s>`, []string{"a", "b"}[r.Intn(2)], []string{"1", "2", "01", " 1", "x", "3", "1.0", "NaN", ""}[r.Intn(9)], r.Intn(20), r.Intn(4), r.Intn(3))
	}
	doc, err := xmltree.Parse(flat + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	nested := lazyTrees(t, r, 120)[0]
	typed := []*xmltree.Node{
		typedTree(t, flat+"</r>", map[string]AtomType{"t": XSinteger, "id": XSinteger}), // @t of some only
		typedTree(t, regexp.MustCompile(`t="(x|1.0|NaN|)"`).ReplaceAllString(flat, `t="7"`)+"</r>", map[string]AtomType{"t": XSinteger, "id": XSstring, "a": XSdecimal}),
		typedTree(t, regexp.MustCompile(`t="(x|)"`).ReplaceAllString(flat, `t="7"`)+"</r>", map[string]AtomType{"t": XSdouble, "id": XSfloat, "b": XSstring}),
	}
	compared := 0
	for _, root := range append(typed, doc, lazyUnnumbered(doc), nested) {
		nodes := lazyAllNodes(root)
		var elems NodeSet
		for _, n := range nodes {
			if n.Kind == xmltree.KindElement {
				elems = append(elems, n)
			}
		}
		keys := keys
		for _, f := range append(forms, "node", "token") {
			if f == "node" { // the node itself: the two %s make a predicate
				f, keys = "%[1]s%[2]s", nil
				for _, in := range []string{"//*[%s]", "$all[%s]", "//*[@id][%s]/@t", "$y/../*[%s]", "$y/preceding-sibling::*[%s and @t]", "$y/following-sibling::*[%s][1]", "/*/*[%s][last()]", "//a[%s and position() = 1]", "$all[%s][@t = '1']", "$y/preceding::*[@id and %s]", "//*[@t = '1' and %s]", "count(//*[%s]/a)"} {
					for _, p := range []string{". is $x", "$x is .", ". is $x/a[1]", ". is $many", "generate-id() = generate-id($x)", "generate-id($x/a) = generate-id(.)", "generate-id(.) eq generate-id($x/..)", "count(. | $x) = 1", "count($x/a | .) = 1", "count(.|$x) = 2", ". is ()", "generate-id(@t) = generate-id($x/@t)", "generate-id() != generate-id($x)", ". is $n", ". << $x", "$x << .", ". >> $x", ". << $x/a", ". >> $y and . << $x", "$y << . and . << $x and @t", "empty($x/@zz) or . << $x", "not($x/a) or . << $x/a[1]", ". << $many", ". << $x/@t", "$n = 1 or . is $x", ". << $n", "generate-id(a) = generate-id($x)", "generate-id(..) = generate-id($x/..)", "a[1] is $x/a[1]", "$x is a", ".. is $x/..", "generate-id(@t) = generate-id($x/@zz)", "generate-id(preceding-sibling::*[1]) = generate-id($x)", ". << $x/.. or . is $x"} {
						keys = append(keys, fmt.Sprintf(in, p))
					}
				}
			} else if f == "token" {
				f, keys = "%[1]s%[2]s", nil
				for _, in := range []string{"//*[%s]", "$all[%s]/@id", "$y/../a[%s][2]", "//*[@t = '1' and %s]", "//*[%s and @t = '1']", "$y/preceding-sibling::*[%s]"} {
					for _, p := range []string{"contains-token(@t, $x/@t)", "contains-token(@id, string($n))", "contains-token(@t, '')", "contains-token(@t, ' 1 ')", "contains-token(@t, ())", "contains-token(@*, '1')", "contains-token(@t, $x/@zz)", "contains-token(., $x/@id)"} {
						keys = append(keys, fmt.Sprintf(in, p))
					}
				}
			}
			for _, k := range keys {
				for oi := 0; oi < 4; oi++ {
					if sampled(oi + 1) {
						continue
					}
					o := others[r.Intn(len(others))]
					if f == "%[1]s%[2]s" {
						o = ""
					}
					src := fmt.Sprintf(f, k, o)
					if r.Intn(3) == 0 {
						src = fmt.Sprintf(f, o, k)
					}
					p, err := Parse(src)
					if err != nil {
						t.Fatalf("%s: %v", src, err)
					}
					stack, bc := NewArgStack(), r.Intn(3) == 0
					for i := 0; i < 12; i++ {
						vars := mapVars{"x": NodeSet{elems[r.Intn(len(elems))]}, "y": NodeSet{elems[r.Intn(len(elems))]}, "all": elems, "n": NewInteger(int64(r.Intn(4))),
							"many": elems[:3:3], "nums": Sequence{NewInteger(1), NewDouble(2.5), 3.0}, "mixed": Sequence{NewInteger(1), "x", NewUntyped("01")}}
						ev := func(s *ArgStack) string {
							v, err := p.Eval(&Context{Node: elems[0], CtxItem: elems[0], BC10: bc, Pos: 1, Size: 1, ArgStack: s, Vars: vars})
							return growErr(v, err)
						}
						got := ev(stack)
						disableLazy, disableEqIndex = true, true
						want := ev(NewArgStack())
						disableLazy, disableEqIndex = false, false
						if got != want && strings.HasPrefix(want, "err:") && stopsEarly.MatchString(src) {
							continue // the walk ended before the node with the error
						}
						if got != want {
							t.Fatalf("%s, evaluation %d: looked up %.300s, walked %.300s", src, i, got, want)
						}
						compared++
					}
				}
			}
		}
	}
	t.Log(compared, "compared")
}

// typedTree parses src and annotates the attributes and elements of the names
// in types whose values the type has.
func typedTree(t *testing.T, src string, types map[string]AtomType) *xmltree.Node {
	t.Helper()
	doc, err := xmltree.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range lazyAllNodes(doc) {
		for _, x := range append([]*xmltree.Node{n}, n.Attrs...) {
			if ty, ok := types[x.Local()]; ok {
				if _, err := CastTo(NewUntyped(x.StringValue()), ty); err == nil {
					x.SetTypeAnno(int32(ty))
				}
			}
		}
	}
	return doc
}

// The same over the maps of an array and over values.
func TestItemLookupsMatchWalk(t *testing.T) {
	keys := []string{"?k", "?n", "string(?n)", ".", "?n + 1", "?m?k", "?l?1", "?*", "count(?l?*)", "@t", "position()"}
	others := []string{"$s", "$i", "$u", "1", "'1'", "()", "$many", "$i + 1", "string($i)", "1.5", "xs:float(1)", "true()"}
	forms := []string{"$a?*[%s = %s]", "$a?*[%s eq %s]", "$q[%s = %s]", "$a?*[%s = %s][1]", "$a?*[%s = %s and ?k]?k", "$a?*[%s = %s and position() < 40]", "$a?*[%s = %s][last()]", "$m?*[%s = %s]", "$w[%s = %s]", "$a?*[%s > %s]", "$a?*[?n lt 3 and %s != %s]", "$w[%s >= %s]", "$a?*[contains(%s, %s)]", "$q[%s ne %s][2]", "count($a?*)[%s = %s]"}
	r := rand.New(rand.NewSource(5))
	entry := func(clean bool) Object {
		m := NewMap()
		m.Put(NewString("k"), []Object{NewString("1"), "x", NewUntyped("2"), Sequence{NewString("1"), NewString("3")}, Sequence{}}[r.Intn(5)])
		ns := []Object{NewInteger(1), NewInteger(2), 1.0, NewDouble(nan), NewUntyped("1"), NewString("1")}
		if clean {
			ns = ns[:4]
		}
		m.Put(NewString("n"), ns[r.Intn(len(ns))])
		in := NewMap()
		in.Put(NewString("k"), NewInteger(int64(r.Intn(3))))
		m.Put(NewString("m"), in)
		m.Put(NewString("l"), NewArray([]Object{NewInteger(int64(r.Intn(3))), "x"}[:1+r.Intn(2)]))
		return m
	}
	compared := 0
	for round := 0; round < 40; round++ {
		var members []Object
		var q Sequence
		words := Sequence{}
		big := NewMap()
		for i := 0; i < 50; i++ {
			e := entry(round%2 == 0)
			members = append(members, e)
			q = append(q, e)
			big.Put(NewInteger(int64(i)), e)
			words = append(words, []Item{"1", "x", NewString("2"), NewUntyped("1")}[r.Intn(4)])
		}
		if round%5 == 4 {
			members[7] = NewInteger(1)
		}
		vars := []mapVars{}
		for i := 0; i < 4; i++ {
			vars = append(vars, mapVars{"a": NewArray(members), "q": q, "m": big, "w": words, "s": []Object{"1", "x", "2"}[i%3], "i": NewInteger(int64(i)), "u": NewUntyped("1"), "many": Sequence{"1", NewString("3")}})
			vars[i]["a"] = vars[0]["a"]
		}
		for _, f := range forms {
			for _, k := range keys {
				o := others[r.Intn(len(others))]
				src := fmt.Sprintf(f, k, o)
				p, err := Parse(src)
				if err != nil {
					t.Fatalf("%s: %v", src, err)
				}
				stack, bc := NewArgStack(), r.Intn(3) == 0
				for i := 0; i < 8; i++ {
					ev := func(s *ArgStack) string {
						v, err := p.Eval(&Context{Pos: 1, BC10: bc, Size: 1, ArgStack: s, Vars: vars[i%4], NS: memoNS{}})
						if err != nil {
							return err.Error()
						}
						out := ""
						for _, it := range Items(v) {
							out += fmt.Sprintf("%T%[1]v ", it)
						}
						return out
					}
					got := ev(stack)
					disableLazy, disableLoopTest, disableEqIndex = true, true, true
					want := ev(NewArgStack())
					disableLazy, disableLoopTest, disableEqIndex = false, false, false
					if strings.HasPrefix(want, "err:") && stopsEarly.MatchString(src) {
						continue // the search ended before the item with the error, or began at the other end
					}
					if got != want {
						t.Fatalf("%s, evaluation %d: looked up %.300s, walked %.300s", src, i, got, want)
					}
					if !strings.HasPrefix(want, "err:") {
						compared++
					}
				}
			}
		}
	}
	t.Log(compared, "compared")
}

// stopsEarly matches an expression that need not look at every candidate.
var stopsEarly = regexp.MustCompile(`\]\)?\[(1|2|last\(\)|position.*)\]|^(exists|not)`)
