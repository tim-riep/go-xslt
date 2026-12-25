package xpath

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What a run remembers between evaluations — a long string's character
// offsets, a parent's selected children, sibling positions for fn:path — and
// the one-pass forms of innermost, outermost and the ancestor axis, against
// the ordinary evaluation.
func TestRememberedPartsMatchWalk(t *testing.T) {
	r := rand.New(rand.NewSource(25))
	text := func(n int, alphabet ...string) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(alphabet[r.Intn(len(alphabet))])
		}
		return b.String()
	}
	strs := []string{text(700, "a", "b"), text(700, "a", "é", "€", "😀"), text(300, "é"), text(400, "a", "\xff", "é"), text(255, "a"), text(256, "😀"), text(500, "a") + "é"}
	forms := []string{
		"substring($s, $n)", "substring($s, $n, 1)", "substring($s, $n, $m)", "string-length($s)", "substring($s, $n + 0.5, 2.5)",
		"substring($s, number('x'))", "substring($s, $n, number('INF'))", "substring($s, number('-INF'), $n)",
		"string-length(substring($s, $n))", "substring(substring($s, $n), 2, $m)", "substring(substring($s, $n, 400), $m, 3)",
		"for $i in 1 to 5 return substring($s, $n + $i, 1)",
		"$x/*[$n]", "$x/a[$n]/@id", "$x/node()[$n]", "$x/*[position() > $n]", "$x/a[$n to $m]", "$x/*[position() = $n][@t]", "/r/a[$n]", "$x/(a|b)[$n]",
		"path($x)", "$x/*/path()", "$x/node()/path()", "//@*/path()", "//*[@t]/path()",
		"innermost($all)", "outermost($all)", "innermost(//*[@t])", "outermost(//*[@t])", "innermost((//@*, //a))", "outermost((//@*, //a))",
		"innermost((//a, $x/namespace::*))/string()", "outermost(($x/namespace::*, //b))/name()", "outermost(//b/node())", "innermost(//a/ancestor-or-self::*)", "outermost(reverse(//a))",
		"//*/ancestor::*", "//*/ancestor-or-self::*", "//a/ancestor::b/@id", "//@*/ancestor::*", "//@*/ancestor-or-self::node()", "//node()/ancestor::node()",
		"$all/ancestor::a", "(//b | $x/@*)/ancestor-or-self::a", "count(//a[@t]/ancestor::*)", "//*/parent::*", "//@*/parent::a", "exists(//a/ancestor::b)",
		"$all[$n = 3]", "$all[$x/@t = '1']", "$all[$x/@t]", "$all[$n + 1]", "$all[string($x/@t)]", "$all[($n, $m) = 4]/@id", "//*[$x/@t = '1']/@id", "$all[$x]", "$all[$x/@t = '1' and @t]", "$all[number($x/@t)]", "$all[$n eq 2][3]",
		"$all/@id = //a/@t", "$all/@id != //a/@id", "$all/@id < //a/@t", "//@id = $ints", "//@id >= $ints", "$ints = //@t", "$ints != $ints", "$ints > $all/@id/number()",
	}
	flat := `<r xmlns:p="u">`
	for i := 0; i < 150; i++ {
		flat += fmt.Sprintf(`<%s t="%s" id="%d">x<a/><!--c--><?p q?></%[1]s>`, []string{"a", "b", "p:a"}[r.Intn(3)], []string{"1", "2", "x"}[r.Intn(3)], i)
	}
	doc, err := xmltree.Parse(flat + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	ints := make(Sequence, 200)
	for i := range ints {
		ints[i] = NewInteger(int64(i + 100))
	}
	roots := append([]*xmltree.Node{doc, lazyUnnumbered(doc)}, lazyTrees(t, r, 120)[:3]...)
	compared := 0
	for _, root := range roots {
		var elems NodeSet
		for _, n := range lazyAllNodes(root) {
			if n.Kind == xmltree.KindElement {
				elems = append(elems, n)
			}
		}
		for _, src := range forms {
			p, err := Parse(src)
			if err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			stack := NewArgStack()
			s := strs[r.Intn(len(strs))]
			for i := 0; i < 30; i++ {
				if r.Intn(8) == 0 {
					s = strs[r.Intn(len(strs))]
				}
				x := elems[0]
				if r.Intn(5) == 0 {
					x = elems[r.Intn(len(elems))]
				}
				vars := mapVars{"x": NodeSet{x}, "all": elems, "s": NewString(s), "ints": ints,
					"n": NewInteger(int64(r.Intn(300) - 5)), "m": NewInteger(int64(r.Intn(100)))}
				ev := func(st *ArgStack) string {
					v, err := p.Eval(&Context{Node: elems[0], CtxItem: elems[0], Pos: 1, Size: 1, ArgStack: st, Vars: vars})
					return growErr(v, err)
				}
				got := ev(stack)
				disableLazy, disableEqIndex = true, true
				want := ev(NewArgStack())
				disableLazy, disableEqIndex = false, false
				if got != want {
					t.Fatalf("%s, evaluation %d: remembered %.300s, walked %.300s", src, i, got, want)
				}
				compared++
			}
		}
	}
	t.Log(compared, "compared")
}

// A value is known to match only as the very value, or a part of the one,
// that did.
func TestMatchMemo(t *testing.T) {
	st := ParseDeclaredType("xs:integer*")
	long := make(Sequence, 100)
	for i := range long {
		long[i] = NewInteger(int64(i))
	}
	var m MatchMemo
	if m.Holds(st, long) {
		t.Fatal("nothing was recorded")
	}
	m.Record(long)
	other := append(Sequence(nil), long...)
	for _, c := range []struct {
		st   string
		v    Object
		want bool
	}{{"xs:integer*", long, true}, {"xs:integer+", long[10:90], true}, {"xs:integer?", long, false}, {"xs:integer", long, false}, {"xs:integer*", other, false}, {"xs:integer*", append(long[:100:100], NewString("x")), false}, {"empty-sequence()", long, false}, {"xs:integer*", long[:3], false}} {
		if got := m.Holds(ParseDeclaredType(c.st), c.v); got != c.want {
			t.Errorf("%s, %d items: %v, want %v", c.st, len(c.v.(Sequence)), got, c.want)
		}
	}
	mm := NewMapSized(600)
	for i := 0; i < 600; i++ {
		mm.Put(NewInteger(int64(i)), NewString("v"))
	}
	m.Record(mm)
	mst := ParseDeclaredType("map(xs:integer, xs:string)")
	if !m.Holds(mst, mm) || m.Holds(mst, mm.With(NewString("k"), NewString("v"))) {
		t.Error("map: only the recorded one is known")
	}
}

// A primary key of ab is that of a and that of b, for the languages
// primaryKeys admits, wherever two ASCII characters meet.
func TestPrimaryKeysAdd(t *testing.T) {
	uris := []string{collUCA, collUCA + "?strength=primary", collUCA + "?strength=identical;caseFirst=upper"}
	for l := range plainLangs {
		uris = append(uris, collUCA+"?lang="+l)
	}
	ends := []string{"", "é", "e\u0301", "ß", "\u0301", "zz", "日"}
	r := rand.New(rand.NewSource(1))
	for _, uri := range uris {
		key := primaryKeys(uri)
		if key == nil {
			t.Fatal(uri)
		}
		k := func(s string) string { return string(key(s)) }
		for a := 0; a < 128; a++ {
			for b := 0; b < 128; b++ {
				x, y := ends[r.Intn(len(ends))]+string(rune(a)), string(rune(b))+ends[r.Intn(len(ends))]
				if b%8 == 0 {
					y = string(rune(b)) + string(rune(r.Intn(128)))
				}
				if k(x+y) != k(x)+k(y) {
					t.Fatalf("%s: %q + %q", uri, x, y)
				}
			}
		}
	}
	for _, uri := range []string{collUCA + "?numeric=yes", collUCA + "?alternate=blanked", collUCA + "?lang=cs", collUCA + "?lang=hu", collHTMLCase} {
		if primaryKeys(uri) != nil {
			t.Errorf("%s: admitted", uri)
		}
	}
}

func TestCollatedSubstringsMatchScan(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	alphabet := []string{"a", "A", "b", "e", "é", "e\u0301", "\u0301", "ß", "s", "ss", "-", " ", "1", "10", "\x01", "ch", "日", "\u00ad", "æ", "ae"}
	text := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(alphabet[r.Intn(len(alphabet))])
		}
		return b.String()
	}
	uris := []string{collUCA, collUCA + "?strength=primary", collUCA + "?strength=secondary", collUCA + "?lang=de", collUCA + "?lang=fr;backwards=yes", collUCA + "?strength=primary;caseLevel=yes",
		collUCA + "?strength=identical", collUCA + "?numeric=yes", collUCA + "?alternate=shifted", collUCA + "?lang=cs", collUCA + "?strength=quaternary;caseFirst=upper"}
	hits := 0
	for i := 0; i < 6000; i++ {
		uri := uris[r.Intn(len(uris))]
		cmp, err := resolveCollator(uri)
		if err != nil {
			t.Fatal(err)
		}
		m := &strMatcher{cmp: cmp, uri: uri, numeric: strings.Contains(uri, "numeric=yes")}
		s, sub := text(20+r.Intn(20)), text(1+r.Intn(4))
		if r.Intn(3) == 0 {
			sub = s[:min(len(s), 1+r.Intn(5))]
		}
		do := func() string {
			a, b, ok := m.find(s, sub)
			return fmt.Sprint(a, b, ok, m.hasPrefix(s, sub), m.hasSuffix(s, sub))
		}
		got := do()
		disableLazy = true
		want := do()
		disableLazy = false
		if got != want {
			t.Fatalf("%s: %q in %q: %s, scanned %s", uri, sub, s, got, want)
		}
		if !strings.HasPrefix(want, "0 0 false") {
			hits++
		}
	}
	t.Log(hits, "found")
}

// Maps made by putting and removing entries, all kept, against lists.
func TestMapWithoutMatchesList(t *testing.T) {
	type entry struct{ k, v int }
	type version struct {
		m    *Map
		want []entry
	}
	r := rand.New(rand.NewSource(4))
	keyOf := func(k int) Item {
		if k%3 == 0 {
			return NewString(fmt.Sprint(k))
		}
		return NewInteger(int64(k))
	}
	for round := 0; round < 60; round++ {
		all := []version{{m: NewMap()}}
		for i := 0; i < 250; i++ {
			from := all[len(all)-1]
			if r.Intn(4) == 0 {
				from = all[r.Intn(len(all))]
			}
			want := append([]entry(nil), from.want...)
			var m *Map
			if len(want) == 0 || r.Intn(5) < 2+round%3 {
				e := entry{r.Intn(80), i}
				m = from.m.With(keyOf(e.k), NewInteger(int64(e.v)))
				at := -1
				for j := range want {
					if want[j].k == e.k {
						at = j
					}
				}
				if at >= 0 {
					want[at] = e
				} else {
					want = append(want, e)
				}
			} else {
				var ks []mkey
				for n := 1 + r.Intn(3)/2; n > 0; n-- {
					k := r.Intn(80)
					switch r.Intn(4) {
					case 0:
						k = want[0].k
					case 1:
						k = want[len(want)-1].k
					case 2:
						k = want[r.Intn(len(want))].k
					}
					ks = append(ks, mapKey(keyOf(k)))
				}
				m = from.m.Without(ks)
				var rest []entry
				for _, e := range want {
					keep := true
					for _, k := range ks {
						keep = keep && k != mapKey(keyOf(e.k))
					}
					if keep {
						rest = append(rest, e)
					}
				}
				want = rest
			}
			all = append(all, version{m, want})
		}
		for vi, v := range all {
			var got []entry
			v.m.Range(func(k Item, val Object) bool {
				var n int
				fmt.Sscan(itemString(k), &n)
				got = append(got, entry{n, int(ToNumber(val))})
				return true
			})
			if fmt.Sprint(got) != fmt.Sprint(v.want) || v.m.Size() != len(v.want) {
				t.Fatalf("version %d: %v, want %v", vi, got, v.want)
			}
			for _, e := range v.want {
				if !v.m.Contains(keyOf(e.k)) {
					t.Fatalf("version %d: no key %d", vi, e.k)
				}
			}
		}
	}
}
