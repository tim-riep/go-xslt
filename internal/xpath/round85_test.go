package xpath

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The shorter ways of round 85 against the plain ones (disableLazy).

func TestNamedCollationsMatchPlain(t *testing.T) {
	al := []rune("aAbBcäÄéÉßsS xX1290-.,ñœ\u0301\u00adøö")
	uris := []string{"lang=de;strength=primary", "lang=en;strength=secondary", "lang=fr", "strength=primary", "lang=de;strength=identical", "lang=sv", "lang=de;numeric=yes", "lang=en;caseFirst=upper", "lang=de;alternate=shifted;strength=primary", "lang=en;fallback=no;strength=9"}
	r := rand.New(rand.NewSource(7))
	mk := func(n int) string {
		s := make([]rune, r.Intn(n+1))
		for i := range s {
			s[i] = al[r.Intn(len(al))]
		}
		return string(s)
	}
	st := &ArgStack{}
	n := 0
	for i := 0; i < 2500; i++ {
		a, b := mk(24), mk(3)
		if r.Intn(2) == 0 && len(a) > 4 {
			ra := []rune(a)
			k := r.Intn(len(ra))
			b = string(ra[k:min(len(ra), k+1+r.Intn(4))])
		}
		u := NewString(collUCA + "?" + uris[r.Intn(len(uris))])
		for _, f := range []string{"contains", "starts-with", "ends-with", "substring-before", "substring-after", "compare", "contains-token", "collation-key"} {
			args := []Object{NewString(a), NewString(b), u}
			if f == "collation-key" {
				args = []Object{NewString(a), u}
			}
			disableLazy = true
			x, e1 := coreFuncs[f](&Context{}, args)
			disableLazy = false
			y, e2 := coreFuncs[f](&Context{ArgStack: st}, args)
			if ToString(x) != ToString(y) || fmt.Sprint(e1) != fmt.Sprint(e2) {
				t.Fatalf("%s(%q,%q,%s): %v %v / %v %v", f, a, b, ToString(u), ToString(x), e1, ToString(y), e2)
			}
			n++
		}
	}
	if n == 0 {
		t.Error("nothing was compared")
	}
}

func splitLines(s string) []Item {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	items := make([]Item, 0, len(lines))
	for _, line := range lines {
		items = append(items, NewString(line))
	}
	return items
}

func TestLineItemsMatchSplitting(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 60000; i++ {
		b := make([]byte, 1+r.Intn(9))
		for k := range b {
			b[k] = "a\r\n\n"[r.Intn(4)]
		}
		x, y := splitLines(string(b)), lineItems(string(b))
		if len(x) != len(y) || cap(y) != len(y) {
			t.Fatalf("%q %d %d cap %d", b, len(x), len(y), cap(y))
		}
		for k := range x {
			if x[k].(*Atomic).Lexical() != y[k].(*Atomic).Lexical() {
				t.Fatalf("%q", b)
			}
		}
	}
}

func runTree(r *rand.Rand, n int) *xmltree.Node {
	var b strings.Builder
	b.WriteString("<r>")
	var rec func(d int)
	rec = func(d int) {
		for i := 0; i < n; i++ {
			nm := []string{"o", "o", "o", "x"}[r.Intn(4)]
			fmt.Fprintf(&b, `<%s c="%d" d="%d">`, nm, r.Intn(4), r.Intn(9))
			for k := r.Intn(3); k > 0; k-- {
				fmt.Fprintf(&b, "<q>%d</q>", r.Intn(20))
			}
			if d < 1 && r.Intn(40) == 0 {
				rec(d + 1)
			}
			if r.Intn(5) == 0 {
				b.WriteString("t")
			}
			fmt.Fprintf(&b, "</%s>", nm)
		}
	}
	rec(0)
	b.WriteString("</r>")
	d, _ := xmltree.Parse(b.String())
	return d
}

func TestRunsAndTheirNodeMatchPlain(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	pick := func(s ...string) string { return s[r.Intn(len(s))] }
	hits := 0
	for round := 0; round < 150; round++ {
		tree := runTree(r, 40+r.Intn(60))
		var nodes []*xmltree.Node
		var walk func(n *xmltree.Node)
		walk = func(n *xmltree.Node) {
			for _, c := range n.Children {
				if c.Kind == xmltree.KindElement && c.Local() != "q" {
					nodes = append(nodes, c)
				}
				walk(c)
			}
		}
		walk(tree)
		if r.Intn(3) == 0 {
			r.Shuffle(len(nodes), func(i, j int) { nodes[i], nodes[j] = nodes[j], nodes[i] })
		}
		ax := pick("preceding-sibling", "following-sibling", "preceding", "following")
		test := pick("o", "*", "node()", "x") + pick("", "", "[@c = 1]", "[q]")
		self := pick(".", ".", "self::o", "self::*", "@c", "q", "..", "(. | q)", "following-sibling::*[1]", "preceding-sibling::*[1]", "o")
		tail := pick("", "", "/q", "/@c", "/@d", "/q[1]")
		var set string
		switch r.Intn(3) {
		case 0:
			set = fmt.Sprintf("(%s::%s | %s)%s", ax, test, self, tail)
		case 1:
			set = fmt.Sprintf("(%s | %s::%s)%s", self, ax, test, tail)
		default:
			t2 := pick("q", "@c", "q | @c")
			set = fmt.Sprintf("(%s::%s/%s | %s)", ax, test, pick("q", "@c", "@d"), t2)
		}
		m := pick("", "", "", " ! number(.)", "/number(@c)", " ! (@c, @d)", " ! (@c * 2)", "/string(@d)", " ! position()", " ! last()", " ! name()", "/(@c + 1)", " ! xs:integer(@c)", " ! ()", " ! (if (@c = 1) then . else 'a')")
		e := fmt.Sprintf(pick("%s", "%s", "count(%s)", "sum(%s ! number())", "max(%s ! number(.))", "string-join(%s, ',')", "distinct-values(%s)", "%s[2]", "%s[last()]", "exists(%s)", "for $x in %s return name($x)", "count((%s)[@c = 1])", "reverse(%s)"), set+m)
		p, err := Parse(e)
		if err != nil {
			t.Fatal(e, err)
		}
		q, _ := Parse(e)
		st := &ArgStack{}
		for _, n := range nodes {
			disableLazy = true
			x, e1 := q.Eval(&Context{Node: n, Pos: 1, Size: 1, ArgStack: &ArgStack{}})
			disableLazy = false
			y, e2 := p.Eval(&Context{Node: n, Pos: 1, Size: 1, ArgStack: st})
			if (e1 == nil) != (e2 == nil) {
				t.Fatalf("%s: %v / %v", e, e1, e2)
			}
			if e1 != nil {
				continue
			}
			a, b := Items(x), Items(y)
			ok := len(a) == len(b)
			for i := 0; ok && i < len(a); i++ {
				an, isN := a[i].(*xmltree.Node)
				bn, isM := b[i].(*xmltree.Node)
				ok = isN == isM && an == bn && ToString(a[i]) == ToString(b[i])
			}
			if !ok {
				t.Fatalf("%s: %d/%d items", e, len(a), len(b))
			}
			hits += len(a)
		}
	}
	if hits == 0 {
		t.Error("nothing was compared")
	}
}

func TestSortedKeysMatchPlain(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	strs := []string{"", "a", "B", "b", "Ä", "ab", "aB", "10", "9", "é", "e"}
	mk := func(k int) Item {
		switch k {
		case 0:
			return NewString(strs[r.Intn(len(strs))])
		case 1:
			return NewUntyped(strs[r.Intn(len(strs))])
		case 2:
			return NewInteger(int64(r.Intn(9) - 4))
		case 3:
			d, _ := NewDecimalFromString(fmt.Sprintf("%d.%d", r.Intn(4)-2, r.Intn(30)))
			return d
		case 4:
			return NewDouble([]float64{0, negZero, 1.5, ToNumber(NewString("x")), ToNumber(NewString("INF")), -3}[r.Intn(6)])
		case 5:
			return NewInteger(maxExactInt + int64(r.Intn(4)))
		case 6:
			return NewBool(r.Intn(2) == 0)
		}
		return nil
	}
	uris := []string{"", collCodepoint, collUCA + "?lang=de", collUCA + "?strength=primary", collUCA + "?numeric=yes;lang=en", collUCA + "?caseFirst=upper", collHTMLCase}
	st := &ArgStack{}
	for i := 0; i < 12000; i++ {
		n, w := r.Intn(14), 1+r.Intn(3)
		kinds := make([]int, w)
		for j := range kinds {
			kinds[j] = r.Intn(7)
		}
		odd := r.Intn(4) == 0
		keys := map[int]Object{}
		var in []Item
		for j := 0; j < n; j++ {
			in = append(in, NewInteger(int64(j)))
			var k Sequence
			for _, kd := range kinds {
				if odd && r.Intn(5) == 0 {
					kd = r.Intn(7)
				}
				k = append(k, mk(kd))
			}
			if odd && r.Intn(9) == 0 {
				k = k[:len(k)-1]
			}
			keys[j] = k
		}
		fn := &Function{Arity: 1, Call: func(a []Object) (Object, error) { return keys[int(ToNumber(a[0]))], nil }}
		var u Object = Sequence{}
		if s := uris[r.Intn(len(uris))]; s != "" {
			u = NewString(s)
		}
		args := []Object{Sequence(in), u, fn}
		disableLazy = true
		x, e1 := coreFuncs["sort"](&Context{}, args)
		disableLazy = false
		y, e2 := coreFuncs["sort"](&Context{ArgStack: st}, args)
		sx, sy := "", ""
		for _, it := range Items(x) {
			sx += ToString(it) + " "
		}
		for _, it := range Items(y) {
			sy += ToString(it) + " "
		}
		if (e1 == nil) != (e2 == nil) || sx != sy {
			t.Fatalf("%v %v: %v %v / %v %v", kinds, ToString(u), sx, e1, sy, e2)
		}
	}
}
