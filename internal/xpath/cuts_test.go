package xpath

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What is computed from the parts of one sequence, one part after the other
// (cutMemo, nodeCut), and what //x[$i] selects through the nodes that have
// children (holderMemo) is what evaluating each part gives.
func TestPartsOfASequenceMatchEvaluation(t *testing.T) {
	old := callMemoMin
	callMemoMin = 2
	defer func() { callMemoMin = old }()

	parts := []string{"%s[position() <= $q]", "%s[position() < $q]", "%s[position() >= $q]", "%s[position() > $q]", "%s[$q]", "%s[position() = 3 to $q]", "subsequence(%s, 1, $q)", "subsequence(%s, $q)", "subsequence(%s, $q, 3)", "tail(subsequence(%s, 1, $q))"}
	var exprs []string
	for _, p := range parts {
		for _, v := range []string{"$ints", "$decs", "$dbls", "$flts", "$mixed", "$strs", "$durs", "$bad"} {
			for _, f := range []string{"sum", "avg", "min", "max", "count", "string-join", "distinct-values"} {
				exprs = append(exprs, f+"("+fmt.Sprintf(p, v)+")")
			}
		}
		for _, v := range []string{"$as", "$all", "$back", "$twice", "$attrs"} {
			for _, st := range []string{"", "/@n", "/@k", "/text()", "/*", "/a", "//a", "/..", "/a[1]", "/@n/number()", "/a[last()]/@k", "/following-sibling::a[1]", "/."} {
				for _, f := range []string{"sum", "avg", "max", "count", "string-join", "exists"} {
					exprs = append(exprs, f+"("+fmt.Sprintf(p, v)+st+")")
				}
				exprs = append(exprs, fmt.Sprintf(p, v)+st+" = '3'", "("+fmt.Sprintf(p, v)+st+")[1]")
			}
		}
	}
	for _, p := range []string{"//a[$q]", "//*[$q]", "//node()[$q]", "//text()[$q]", "$one//a[$q]", "$one//a[$q]/@k", "$as//a[$q]", "$one//a[position() < $q][@k]", "$one//comment()[$q]", "$one//zz[$q]", "$one/a//b[$q]", "$attrs//a[$q]", "$one//a[$q]//a[1]", "$one//a[@k = $q]"} {
		exprs = append(exprs, p, "count("+p+")", "exists("+p+")", "("+p+")[1]")
	}
	for _, p := range []string{"preceding::*", "preceding::*/@k", "preceding::a/@k", "preceding::*[@n]", "preceding::node()", "following::*/@n"} {
		exprs = append(exprs, "for $n in //node() return count($n/"+p+")", "//node() ! count("+p+")", "//node() ! exists("+p+")", "//node() ! string-join("+p+")", "for $n in //a return //* ! count($n/"+p+")")
	}
	r := rand.New(rand.NewSource(61))
	for round := 0; round < 2; round++ {
		trees := lazyTrees(t, r, 40)
		flat := "<r>"
		for i := 0; i < 14; i++ {
			flat += fmt.Sprintf(`<a n="%d" k="%s">%d</a>`, r.Intn(9), []string{"1", "3", "x", "2.5"}[r.Intn(4)], i)
		}
		doc, err := xmltree.Parse(flat + "</r>")
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, doc, lazyUnnumbered(doc), typedTree(t, flat+"</r>", map[string]AtomType{"n": XSinteger}))
		for ti, root := range trees {
			vars := qVars{}
			for name, x := range map[string]string{
				"ints": "(1 to 12) ! (. * 3 mod 7)", "decs": "(1 to 12) ! (. div 4)", "dbls": "(1 to 12) ! (1e0 div .)", "flts": "(1 to 12) ! xs:float(. div 3)",
				"mixed": "(1, 2.5, 3e0, xs:unsignedByte(4), 5, 6, 7, 8, 9, 10)", "strs": "(1 to 12) ! ('x' || . mod 5)", "durs": "(1 to 12) ! (. * xs:dayTimeDuration('PT1.5S'))", "bad": "(1, 2, 3, 'x', 5, 6, 7, 8, 9)",
				"as": "//a", "all": "//node()", "back": "reverse(//a)", "twice": "(//a, //a)", "attrs": "//@*", "one": "(//*)[1]",
			} {
				p, err := Parse(x)
				if err != nil {
					t.Fatal(err)
				}
				if vars[name], err = p.Eval(&Context{Node: root, Pos: 1, Size: 1}); err != nil {
					t.Fatal(name, err)
				}
			}
			for ei, x := range exprs {
				if sampled(ei + ti + round) {
					continue
				}
				loop := func(s *ArgStack) string {
					p, err := Parse(x)
					if err != nil {
						t.Fatal(x, err)
					}
					out := ""
					for i := 0; i < 26; i++ {
						q := i%13 + 1
						if i%5 == 4 {
							q = 14 - q // (not only one after the other)
						}
						vars["q"] = NewInteger(int64(q))
						v, err := p.Eval(&Context{Node: root, Pos: 1, Size: 1, Vars: vars, ArgStack: s})
						out += growErr(v, err) + "\n"
					}
					return out
				}
				got := loop(NewArgStack())
				disableLazy, disableEqIndex = true, true
				want := loop(NewArgStack())
				disableLazy, disableEqIndex = false, false
				if got != want {
					t.Fatalf("tree %d, %s:\n%s\nwant\n%s\n%.200s", ti, x, got, want, root.StringValue())
				}
			}
		}
	}
}

type qVars map[string]Object

func (v qVars) ResolveVar(_, local string) (Object, bool) {
	o, ok := v[local]
	return o, ok
}
