package xpath

import (
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What is computed from the parts of one sequence, one part after the other
// (cutMemo, nodeCut), and what //x[$i] selects through the nodes that have
// children (holderMemo) is what evaluating each part gives.
func TestPartsOfASequenceMatchEvaluation(t *testing.T) {
	old := callMemoMin
	callMemoMin = 2
	oldTable := tableMin
	tableMin = 3
	defer func() { callMemoMin, tableMin = old, oldTable }()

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
	for _, p := range []string{"%s[position() <= $q]", "%s[position() < $q]", "%s[position() >= $q]", "%s[position() = 3 to $q]", "%s[position() > 2 and position() < $q]"} {
		for _, v := range []string{"$one/*/a", "$as/../a", "/r/*", "//a/node()", "$as[2]/../*"} {
			for _, st := range []string{"", "/@n", "/@k", "/*", "//a", "/..", "/@n/number()", "/a[last()]/@k", "/following-sibling::a[1]"} {
				e := fmt.Sprintf(p, v) + st
				exprs = append(exprs, "sum("+e+")", "max("+e+")", "count("+e+")", "string-join("+e+")", e+" = '3'", "("+e+")[1]")
			}
		}
	}
	for _, p := range []string{"preceding::*", "preceding::*/@k", "preceding::a/@k", "preceding::*[@n]", "preceding::node()", "following::*/@n", "preceding::*[@k = $q]", "preceding::*[@n < $q]", "preceding::*[@k = $n/@k]/@n", "preceding::*[. >> $as[$q]]", "preceding::*[@k = $n/@k][1]", "preceding::node()[@n <= $n/@n]"} {
		exprs = append(exprs, "for $n in //node() return count($n/"+p+")", strings.ReplaceAll("//node() ! count("+p+")", "$n", "."), "for $n in //node() return exists($n/"+p+")", "for $n in //node() return string-join($n/"+p+")", "for $n in //a return //* ! count($n/"+p+")")
	}
	for _, op := range []string{"<", "<=", ">", ">=", "=", "!="} {
		for _, test := range []string{"@k " + op + " $q", "@n " + op + " $q mod 5", "@m " + op + " $q", "@m " + op + " string($q)", "$q " + op + " @k", "@k " + op + " string($q)", "@n " + op + " $strs[$q]", "@n " + op + " $dbls[$q]", "@n " + op + " (1 to $q)[7]", "number(@k) " + op + " $q", "@k " + op + " $q and @n", "string(@k) " + op + " string($q)", "b " + op + " $q", "@n " + op + " (if ($q = 4) then xs:double('NaN') else $q)", "@n = $q mod 3 and @k " + op + " $q", "@k = '3' and @n = $q mod 4"} {
			for _, p := range []string{"//a[%s]", "$as[%s]", "$one//*[%s]", "//a[%s]/@k", "//a[@n][%s]", "//a[%s][1]"} {
				p = fmt.Sprintf(p, test)
				exprs = append(exprs, "count("+p+")", "exists("+p+")", "not("+p+")", "string-join("+p+")", "count("+p+") + sum("+p+"/@n)")
			}
		}
	}
	r := rand.New(rand.NewSource(61))
	for round := 0; round < 2 && (round == 0 || os.Getenv("XPATH_ALL") != ""); round++ {
		trees := lazyTrees(t, r, 40)
		flat := "<r>"
		for i := 0; i < 40; i++ {
			if i%4 == 0 {
				flat += fmt.Sprintf(`<a m="%s"/>`, []string{"0", "3", "NaN", "7", "12"}[r.Intn(5)])
			}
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
				if sampled(ei+ti+round) || (ei/3+ti)%5 != 0 && os.Getenv("XPATH_ALL") == "" {
					continue
				}
				loop := func(s *ArgStack) (out []string) {
					p, err := Parse(x)
					if err != nil {
						t.Fatal(x, err)
					}
					for i := 0; i < 26; i++ {
						q := i%13 + 1
						if i%5 == 4 {
							q = 14 - q // (not only one after the other)
						}
						vars["q"] = NewInteger(int64(q))
						v, err := p.Eval(&Context{Node: root, Pos: 1, Size: 1, Vars: vars, ArgStack: s})
						out = append(out, growErr(v, err))
					}
					return out
				}
				got := loop(NewArgStack())
				disableLazy, disableEqIndex = true, true
				want := loop(NewArgStack())
				disableLazy, disableEqIndex = false, false
				for i := range want {
					// (An error of a node that needs no look is not raised.)
					if got[i] != want[i] && !(strings.HasPrefix(want[i], "err:") && strings.Contains(x, " and ")) {
						t.Fatalf("tree %d, %s, %d: %s, want %s\n%.200s", ti, x, i, got[i], want[i], root.StringValue())
					}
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

// Counting the candidates with a value less or greater than another by the
// order of the values, and two conditions by the lists of both.
func TestCountsByOrder(t *testing.T) {
	src := "<r>"
	for i := 0; i < 90; i++ {
		src += fmt.Sprintf(`<a g="%d" k="%d" z="%02d"%s/>`, i%3, i/2, i/3, []string{"", ` m="NaN"`, ` m="3"`, ` m="0"`, ` m="12"`, "", ` m="-1"`}[i%7])
	}
	doc, err := xmltree.Parse(src + strings.Repeat(`<a k="2" m="3"><a k="4"/><b/>`, 20) + strings.Repeat(`<a k="2" m="7"/></a>`, 20) + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	var exprs []string
	for _, p := range []string{"preceding::a[@k = $n/@k]", "preceding::*[@m >= $n/@k]", "preceding::*[@k = $q]", "following::*[@k = $n/@k]"} {
		exprs = append(exprs, "for $n in //a return count($n/"+p+")", "for $n in //a return exists($n/"+p+")", "for $n in //a[last()] return $n/"+p+"/@k/string()")
	}
	for _, op := range []string{"<", "<=", ">", ">=", "=", "!="} {
		for _, q := range []string{"$q", "string($q)", "()", "number('x')"} {
			for _, f := range []string{"count(%s)", "exists(%s)", "empty(%s)", "%s/@k/string()"} {
				exprs = append(exprs, fmt.Sprintf(f, "//a[@m "+op+" "+q+"]"), fmt.Sprintf(f, "//a[@k "+op+" "+q+"]"))
			}
		}
	}
	exprs = append(exprs, "//a[@g = $q mod 3 and @k = $q]/@k/string()", "//a[@g = $q mod 3 and @m = $q]/@k/string()", "//a[@k = $q and @g = '1']/@k/string()", "//a[@m = $q][@g = ('1', '2')]/@k/string()")
	for _, test := range []string{"@k <= $q", "@k < $q", "$q < @k", "@k >= $q", "@z > '0' || $q", "@z <= string($q)", "@k >= $q and @k < $q + 3", "@k >= $q and @g = '1'", "@g = '1' and @k > $q", "@m > $q", "@k > number('x')", "@k != $q", "not(@k = $q)", "position() mod 3 = $q", "position() mod $q = 0", "$q = position() mod 5", "position() mod 4 eq 1", "position() mod 1000 = $q", "position() = ($q, 5, $q, 2, 700)", "(9, $q) = position()", "position() = (1 to 9)[. mod 2 = 1]", "position() = (3, 'x')", "position() = (2, 3.0, 4.5)", "@k >= $q or @m = $q", "@k = $q or @m = $q", "@k = $q or $q = @m or @z = '03'", "@k eq string($q) or @m = (3, 0)", "@k = $q or @m eq $q", "@k = $q or error()", "@m = 'x' or @g = $q", "@m = $q or @k = $q and @g = '1'"} {
		for _, then := range []string{"", "[1]", "[last()]", "[2]", "[$q]", "[$q + 1]", "[position() < 3]", "[position() = last()]", "[@m][1]", "[@m][last()]", "[@m = 3][last()]", "[last()][1]", "[last() - 1]", "[()]", "[position() != last()]", "[position() ne 1]", "[position() != $q]", "[position() != 0.5]", "[last() != position()]", "[0]"} {
			exprs = append(exprs, "$flat["+test+"]"+then+"/@z/string()", "/r/a[@g]["+test+"]"+then+"/@z/string()", "count($flat["+test+"]"+then+")", "a["+test+"]"+then+"/@z/string()", "$flat[40]/preceding-sibling::a["+test+"]"+then+"/@z/string()")
		}
	}
	for _, then := range []string{"", "[1]", "[last()]", "[2]", "[$q]"} {
		exprs = append(exprs, "$ints[. <= $q]"+then, "$ints[. > $q]"+then, "$ints[. mod 5 = $q]"+then, "$ints[position() mod 5 = $q]"+then, "$ints[position() = (7, $q, 1)]"+then, "$ints[. >= $q and . < 7]"+then, "$ints[. = $q or . = 7]"+then, "$ints[. = $q or . = 7.0 or . = 'x']"+then, "$words[. > string($q)]"+then, "sum($ints[. <= $q]"+then+")", "max($words[. < string($q)]"+then+")", "sum($flat[@k <= $q]"+then+"/@k)", "string-join($flat[@k > $q]"+then+"/@z)")
	}
	flat := NodeSet(doc.Children[0].Children[:90])
	var ints, words Sequence
	for i := 0; i < 70; i++ {
		ints, words = append(ints, NewInteger(int64(i/2))), append(words, NewString(fmt.Sprintf("%02d", i/2)))
	}
	for _, x := range exprs {
		p, err := Parse(x)
		if err != nil {
			t.Fatal(err)
		}
		s := NewArgStack()
		for i := 0; i < 30; i++ {
			if strings.HasPrefix(x, "for") && i > 3 {
				break
			}
			ctx := func(s *ArgStack) *Context {
				return &Context{Node: doc.Children[0], Pos: 1, Size: 1, ArgStack: s, Vars: qVars{"q": NewInteger(int64(i%15 - 1)), "flat": flat, "ints": ints, "words": words}}
			}
			got := growErr(p.Eval(ctx(s)))
			disableLazy, disableEqIndex = true, true
			plain, _ := Parse(x)
			want := growErr(plain.Eval(ctx(NewArgStack())))
			disableLazy, disableEqIndex = false, false
			if strings.HasPrefix(want, "err:") && strings.Contains(x, "][") {
				continue
			}
			if got != want && emptyForm.Replace(got) != emptyForm.Replace(want) {
				t.Fatalf("%s, %d: %s, want %s", x, i, got, want)
			}
		}
	}
}

// emptyForm makes the forms of the empty sequence alike.
var emptyForm = strings.NewReplacer("xpath.NodeSet:", "", "xpath.Sequence:", "")
