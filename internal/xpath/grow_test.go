package xpath

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// growShow writes out every item of a value, nodes by address.
func growShow(v Object) string {
	if a, ok := v.(*Array); ok {
		return fmt.Sprintf("[%d]%v", a.Size(), growShow(FromItems(flatMembers(a))))
	}
	if s, ok := v.(string); ok {
		v = NewString(s) // (two forms of one value)
	}
	out := fmt.Sprintf("%T:", v)
	for _, it := range Items(v) {
		if n, ok := it.(*xmltree.Node); ok {
			out += fmt.Sprintf("%p ", n)
			continue
		}
		out += itemString(it) + " "
	}
	return out
}

func flatMembers(a *Array) (out []Item) {
	for _, m := range a.Members() {
		out = append(out, Items(m)...)
		out = append(out, "|")
	}
	return out
}

// Random chains of the operations that lengthen or shorten a sequence, a
// string or an array, each from any value made before (so one value is often
// lengthened twice), in one run and by plain copying: every result is the
// same, and no value made earlier changes.
func TestGrowingValuesMatchCopies(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	ops := []string{
		"($a, $x)", "($x, $a)", "($a, $x, $x)", "($x, $a, $x)", "($a, $b)", "($a, ())", "insert-before($a, 1, $x)", "insert-before($a, count($a) + 1, $x)", "insert-before($a, 3, $x)",
		"tail($a)", "remove($a, 1)", "remove($a, count($a))", "remove($a, 2)", "subsequence($a, 2)", "subsequence($a, 1, count($a) - 1)", "head($a)", "reverse($a)", "$a[position() > 1]", "map{1: $a}?1", "(tail($a), $x)", "$a[position() ne last()]", "map:merge((map{1: $a}, map{1: $x}), map{'duplicates': 'combine'})?1", "map{'k': ($a, $x)}('k')", "$a[. instance of node()] | $b[. instance of node()]", "($a[. instance of node()]) | $n",
	}
	strs := []string{"$s || $x", "concat($s, $x)", "$s || $s", "concat($s, '', $x)", "$x || $s", "$s || ''", "substring($s, 1, string-length($s) - 1)", "string-join(($s, $x))"}
	arrs := []string{"array:append($r, $x)", "array:tail($r)", "array:insert-before($r, array:size($r) + 1, $a)", "array:insert-before($r, 1, $x)", "array:subarray($r, 2)", "array:subarray($r, 1, array:size($r) - 1)", "array:join(($r, [$x, 1]))", "array:join(($r, $r))", "array:remove($r, 1)", "array:remove($r, array:size($r))", "array:subarray($r, 3, 4)", "array:subarray($r, 1, array:size($r) idiv 2)"}
	parsed := map[string]*Parsed{}
	eval := func(src string, vars lazyVars, s *ArgStack) (Object, error) {
		p := parsed[src]
		if p == nil {
			var err error
			if p, err = Parse(src); err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			parsed[src] = p
		}
		return p.Eval(&Context{Pos: 1, Size: 1, Vars: vars, ArgStack: s})
	}
	for round := 0; round < 8; round++ {
		doc, err := xmltree.Parse(lazyRandomXML(r, 200))
		if err != nil {
			t.Fatal(err)
		}
		all := lazyAllNodes(doc)
		stack := NewArgStack()
		type made struct {
			v    Object
			want string
		}
		var ints, text []Item
		for i := 0; i < 40; i++ {
			ints = append(ints, NewInteger(int64(i)))
			text = append(text, "s", all[i])
		}
		var members []Object
		for _, it := range ints {
			members = append(members, it)
		}
		pools := [][]made{{{v: Sequence(ints)}, {v: all[:50:50]}, {v: Sequence(text)}, {v: Sequence{}}}, {{v: NewString(string(make([]byte, 300)))}}, {{v: NewArray([]Object{"a", "b", "c"})}, {v: NewArray(members)}}}
		for _, pool := range pools {
			for i := range pool {
				pool[i].want = growShow(pool[i].v)
			}
		}
		for step := 0; step < 400; step++ {
			k := r.Intn(3)
			pick := func(k int) Object {
				p := pools[k]
				if r.Intn(4) > 0 {
					return p[max(0, len(p)-1-r.Intn(3))].v // mostly a recent one
				}
				return p[r.Intn(len(p))].v
			}
			var x Object = NewInteger(int64(step))
			if r.Intn(2) == 0 {
				x = NodeSet{all[r.Intn(len(all))]}
			}
			vars := lazyVars{"a": pick(0), "b": pick(0), "x": x, "s": pick(1), "r": pick(2), "n": NodeSet{all[min(len(all)-1, step)]}}
			src := [][]string{ops, strs, arrs}[k][r.Intn([]int{len(ops), len(strs), len(arrs)}[k])]
			got, gerr := eval(src, vars, stack)
			disableLazy = true
			want, werr := eval(src, vars, nil)
			disableLazy = false
			if gerr != nil || werr != nil {
				if fmt.Sprint(gerr) != fmt.Sprint(werr) {
					t.Fatalf("%s: %v, copied %v", src, gerr, werr)
				}
				continue
			}
			g, w := growShow(got), growShow(want)
			if g != w {
				t.Fatalf("round %d step %d: %s: got %.300s, copied %.300s", round, step, src, g, w)
			}
			if itemCount(got) < 5000 && len(g) < 200000 && !(k == 0 && itemCount(got) == 0) {
				pools[k] = append(pools[k], made{got, w})
			}
		}
		for _, pool := range pools {
			for i, m := range pool {
				if now := growShow(m.v); now != m.want {
					t.Fatalf("round %d: value %d changed after it was made: %.300s, was %.300s", round, i, now, m.want)
				}
			}
		}
	}
}
