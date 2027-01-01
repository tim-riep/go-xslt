package xpath

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// Every general comparison of a long operand of every family with single
// values and short sequences, through the index a run builds on the second
// evaluation and item by item: same answer, same error.
func TestEqIndexMatchesGeneral(t *testing.T) {
	var b strings.Builder
	b.WriteString("<r>")
	for i := 0; i < 90; i++ {
		fmt.Fprintf(&b, `<i n="%d" s="k%d" d="2024-01-%02d" m="%s" tn="%[1]d" ts="k%[2]d" td="2024-01-%02[3]d" tf="%[1]d.5"/>`, i%70, i, i%28+1, []string{"1", "x", ""}[i%3])
	}
	b.WriteString("<!--7--></r>")
	doc := typedTree(t, b.String(), map[string]AtomType{"tn": XSinteger, "ts": XSstring, "td": XSdate, "tf": XSfloat})
	long := map[string]string{
		"ints": "1 to 80 ! (. * 3)", "bigints": "(1 to 80, 9007199254740993, -9007199254740993)",
		"hugeint": "(1 to 80, 99999999999999999999)", "decs": "(1 to 80) ! (. div 4)", "dbls": "(1 to 80) ! xs:double(. div 7)",
		"nan": "(1 to 80, xs:double('NaN'))", "allnan": "(1 to 80) ! xs:double('NaN')", "same": "(1 to 80) ! 7", "inf": "(1 to 80, xs:double('INF'), xs:double('-INF'), -0e0)",
		"mixnum": "(1 to 80, 1.5, 2e0, 9007199254740993)", "flt": "(1 to 80, xs:float('1.1'))",
		"strs": "(1 to 80) ! string(.)", "samestr": "(1 to 80) ! 'b'", "uris": "(1 to 80) ! xs:anyURI(string(.))", "mixstr": "((1 to 80) ! string(.), xs:untypedAtomic('3'))",
		"unt": "(1 to 80) ! xs:untypedAtomic(string(.))", "untbad": "((1 to 80) ! xs:untypedAtomic(string(.)), xs:untypedAtomic('z'))", "untnan": "((1 to 80) ! xs:untypedAtomic(string(.)), xs:untypedAtomic('NaN'))",
		"dates": "(1 to 80) ! (xs:date('2024-01-01') + xs:dayTimeDuration('P1D') * .)", "datetz": "((1 to 80) ! xs:date('2024-01-05'), xs:date('2024-01-05Z'), xs:date('2024-01-06+14:00'))",
		"dts": "(1 to 80) ! (xs:dateTime('2024-01-01T00:00:00.5') + xs:dayTimeDuration('PT1H') * .)", "greg": "(1 to 80) ! xs:gYear(string(1950 + .))",
		"bools": "(1 to 80) ! (. mod 2 = 0)", "durs": "(1 to 80) ! xs:dayTimeDuration('P1D')", "mixed": "(1 to 80, 'a')", "qn": "(1 to 80) ! xs:QName('a')",
		"attrs": "//@n", "attrss": "//@s", "attrsd": "//@d", "attrsm": "//@m", "elems": "//i", "comm": "(//i, //comment())", "all": "//node()",
		"tn": "//@tn", "ts": "//@ts", "td": "//@td", "tf": "//@tf", "tnun": "//(@tn, @n)", "tntf": "//(@tn, @tf)",
	}
	small := []string{"7", "3", "0", "500", "-1", "7.0", "1.5", "0.25", "7e0", "1e400", "-0e0", "xs:double('NaN')", "xs:double('INF')", "xs:float('7')", "xs:float('1.1')",
		"9007199254740993", "9007199254740992", "9007199254740992e0", "9007199254740993.0", "-9007199254740993", "9223372036854775807", "99999999999999999999", "9007199254740994",
		"'7'", "'b'", "''", "'k5'", "'zz'", "xs:untypedAtomic('7')", "xs:untypedAtomic(' 7.0 ')", "xs:untypedAtomic('q')", "xs:untypedAtomic('2024-01-05')", "xs:untypedAtomic('')", "xs:untypedAtomic('NaN')", "xs:anyURI('7')", "xs:NCName('b')",
		"xs:date('2024-01-05')", "xs:date('2024-01-05Z')", "xs:date('2030-01-05')", "xs:date('1999-01-05')", "xs:dateTime('2024-01-01T05:00:00.5')", "xs:time('01:00:00')", "xs:gYear('1960')", "xs:gMonth('--01')",
		"true()", "xs:dayTimeDuration('P1D')", "xs:QName('a')", "()", "(7, 'b')", "('b', '7')", "(500, 7.5)", "(xs:untypedAtomic('7'), 8)", "//i[8]/@n", "//i[8]/@s", "//i[position() < 4]/@d", "//i[1]", "//i[8]/@tn", "//i[8]/@ts", "//i[8]/@td", "//i[8]/@tf", "//i[8]/(@n, @tn)", "//i[position() < 4]/@tn", "//comment()", "//none",
		"xs:hexBinary('00')", "[7, 8]", "map{}"}
	ops := []string{"=", "!=", "<", "<=", ">", ">="}
	taken := 0
	for name, l := range long {
		for _, s := range small {
			for _, op := range ops {
				for _, expr := range []string{"%[2]s %[3]s $l", "$l %[3]s %[2]s"} {
					src := fmt.Sprintf("let $l := (%[1]s) return for $k in 1 to 3 return "+expr, l, s, op)
					p, err := Parse(src)
					if err != nil {
						t.Fatalf("%s: %v", src, err)
					}
					var used bool
					run := func(off, bc bool) string {
						disableEqIndex = off
						defer func() { disableEqIndex = false }()
						ctx := &Context{Node: doc, Pos: 1, Size: 1, NS: nil, BC10: bc, ArgStack: NewArgStack()}
						v, err := p.Eval(ctx)
						for _, c := range ctx.ArgStack.eqs {
							used = used || c.idx != nil
						}
						return lazyShow(v, err)
					}
					with := run(false, false)
					if used {
						taken++
					}
					if without := run(true, false); with != without {
						t.Errorf("%s: %s: index %q, ordinary %q", name, src, with, without)
					}
					if with, without := run(false, true), run(true, true); with != without {
						t.Errorf("%s: %s: 1.0 behavior, index %q, ordinary %q", name, src, with, without)
					}
				}
			}
		}
	}
	if taken < 5000 {
		t.Errorf("the index was built for %d comparisons only", taken)
	}
}

// Two long operands, and paths compared with paths, over random trees.
func TestPathMemoMatchesWalk(t *testing.T) {
	defer func(n int) { memoChildrenMin = n }(memoChildrenMin)
	memoChildrenMin = 2
	r := rand.New(rand.NewSource(24))
	exprs := []string{
		"count(//a[@t = //b/@t])", "count(//a[@id = //b/@id])", "count(//*[@t != //b/@t])", "count(//*[@t < //c/@t])", "count(//a[not(@t = //b/@t)])",
		"for $x in //a return count(//b)", "for $x in //a return //b[@t = '1'][1]/@id/string()", "for $x in //a return exists(//b[@t = '2'])",
		"for $x in //a return (//b[2], count(//b))", "for $x in //a return ((//b)[1]/@id/string(), //b/@id/string())", "for $x in //a return //b[last()]/@id/string()",
		"let $d := (/) return for $x in 1 to 4 return $d//b/@id/string()", "let $s := //a return for $x in 1 to 4 return $s/@id/string()",
		"let $s := //a return for $x in 1 to 4 return $s/b[1]/@id/string()", "let $s := //a return for $x in 1 to 4 return count($s/..)",
		"for $x in //a, $y in $x/b return count($x//b)", "for $x in 1 to 4 return //b[@t = $x ! string()]/@id/string()", "for $x in 1 to 4 return //b[position() = $x]/@id/string()",
		"for $x in 1 to 3 return count(//b union //a)", "for $x in 1 to 3 return (//b, //a)/@id/string()", "for $x in 1 to 3 return reverse(//b)/@id/string()", "for $x in 1 to 3 return root()//b/@id/string()",
		"for $x in 1 to 3 return //zz:b", "count(//*[number(@t) = //c/number(@t)])", "count(//*[number(@t) < //c/number(@t)])", "count(//*[@t = //c/string(@t)])",
		"for $x in 1 to 3 return //b/xs:integer(@t)", "for $x in 1 to 3 return //b[xs:integer(@t) = 1]/@id/string()", "for $x in 1 to 3 return //b/(@id, @t)", "for $x in 1 to 3 return //b/xs:date(@t)",
		"for $x in 1 to 3 return //b/concat(@id, $x)", "for $x in 1 to 3 return //b/(@id/string(), 1.5e0, name(..))", "for $x in 1 to 3 return //b/position()", "for $x in 1 to 3 return //b/last()", "count(//*[xs:integer(@t) >= //b/xs:integer(@t)])",
		"count(//a[@t = //b[@t = //c/@t]/@t])", "for $x in //a return $x/count(//b[. is current-none()])",
	}
	for _, up := range []string{"..", "../..", "ancestor::*", "ancestor::a", "parent::a", "parent::zz:b", "ancestor-or-self::node()", "ancestor::r/.."} {
		for _, down := range []string{"*", "a", "b[@t = '1']", "a[2]", "a[last()]/@id", "*/b", "/a", "@id", "b/string(@t)", "a[position() = $x]", "text()", "a[b][1]"} {
			exprs = append(exprs, "for $x in //* return $x/"+up+"/"+down+"/string()", "count(//*[count("+up+"/"+down+") > 1])", "count(//*["+up+"/"+down+"])")
		}
	}
	for round := 0; round < 12; round++ {
		for ti, root := range lazyTrees(t, r, 40+round*20) {
			for ei, src := range exprs {
				if sampled(ei + ti + round) {
					continue
				}
				p, err := Parse(src)
				if err != nil {
					t.Fatalf("%s: %v", src, err)
				}
				run := func() string {
					v, err := p.Eval(&Context{Node: root, Pos: 1, Size: 1, NS: memoNS{}, ArgStack: NewArgStack()})
					return lazyShow(v, err)
				}
				if with, without := lazyBoth(run); with != without {
					t.Errorf("tree %d/%d: %s: remembered %.200q, walked %.200q", round, ti, src, with, without)
				}
			}
		}
	}
}

type memoNS struct{}

func (memoNS) ResolveNS(p string) (string, bool) { return nsXS, p == "xs" }
