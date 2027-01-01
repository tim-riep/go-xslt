package xpath

import (
	"errors"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// interruptExprs hold loops in every place an expression can stand in.
var interruptExprs = []string{
	`r/a[@k = '1']/@k`,
	`count(//*[@k])`,
	`for $i in 1 to 4 return $i * 2`,
	`for $i in 1 to 3, $j in 1 to $i return $i + $j`,
	`some $i in 1 to 4 satisfies $i = 3`,
	`every $i in 1 to 4, $j in (1, 2) satisfies $i > $j - 9`,
	`(1 to 5) ! (. + 1)`,
	`(1 to 5)[. mod 2 = 1]`,
	`(1 to 5)[position() lt last()]`,
	`//a[position() = last()]`,
	`//a[last()][@k]`,
	`//a[@k][1]`,
	`(//a)[@k][2]`,
	`(//a)[1][for $x in 1 return $x = 1]`,
	`//a[some $x in @k satisfies $x = 2]`,
	`//a[every $x in (1, 2) satisfies $x > 0][1]`,
	`//a[some $x in @k satisfies $x = 2]/text()`,
	`//a[1][some $x in (1, 2) satisfies $x = 2]/..`,
	`//*[not(some $x in * satisfies name($x) = 'a')]/ancestor::*`,
	`//a/(for $x in 1 to 2 return .)`,
	`//a/(for $x in 1 to 2 return .)/text()`,
	`//a/string-join((1 to 3) ! string(.))`,
	`(for $x in 1 to 2 return /)//a`,
	`(for $x in 1 to 2 return $x)[1]`,
	`(for $x in 1 to 2 return $x)[. = 1][1]`,
	`let $x := (for $i in 1 to 2 return $i) return ($x, $x)`,
	`if (some $i in 1 to 2 satisfies $i = 2) then (1 to 2) ! . else 0`,
	`(1, for $i in 1 to 2 return $i, 3)`,
	`((1 to 40) ! ., for $i in 1 to 45 return $i, (1 to 3) ! .)`,
	`((1 to 40) ! ., //a, (1 to 45) ! .)`,
	`[(1 to 2) ! ., 3]`,
	`array{(1 to 2) ! .}`,
	`map{'a': (1 to 2) ! ., (for $i in 1 return $i): 2}`,
	`map{'a': 1}?((for $i in 'a' return $i))`,
	`[5, 6]((for $i in 1 return $i))`,
	`(for $i in 1 return [5, 6])?1`,
	`sum((1 to 3) ! .) + avg((1 to 3) ! .)`,
	`-(for $i in 1 return $i)`,
	`(for $i in 1 return $i) = (for $i in 1 return $i)`,
	`(for $i in 1 return $i) eq (for $i in 1 return $i)`,
	`(for $i in 1 return $i) to (for $i in 3 return $i)`,
	`'a' || (for $i in 1 return $i) || (for $i in 1 return $i)`,
	`(for $i in 1 return //a) | (for $i in 1 return //b)`,
	`(for $i in 1 return //a) intersect (for $i in 1 return //a)`,
	`(//a)[1] is (for $i in 1 return (//a)[1])`,
	`(for $i in 1 return '1') cast as xs:integer`,
	`(for $i in 1 return '1') castable as xs:integer`,
	`(for $i in 1 return '1') instance of xs:string`,
	`(for $i in 1 return '1') treat as xs:string`,
	`(for $i in true() return $i) and (for $i in true() return $i)`,
	`(for $i in false() return $i) or (for $i in true() return $i)`,
	`concat((for $i in 1 return $i), (for $i in 1 return $i))`,
	`contains('abc', (for $i in 'b' return $i))`,
	`substring('abcdef', (for $i in 2 return $i), (for $i in 2 return $i))`,
	`replace('abc', 'b', (for $i in 'x' return $i))`,
	`function($a) { (1 to 3) ! ($a + .) }(2)`,
	`(for $i in 1 return function($a) { $a })(for $j in 1 to 2 return $j)`,
	`concat('a', ?, (for $i in 'c' return $i))('b')`,
	`for-each(1 to 3, function($a) { $a + 1 })`,
	`filter(1 to 3, function($a) { $a > 1 })`,
	`fold-left(1 to 3, 0, function($a, $b) { $a + $b })`,
	`fold-right(1 to 3, 0, function($a, $b) { $a + $b })`,
	`for-each-pair(1 to 3, 1 to 3, function($a, $b) { $a * $b })`,
	`sort((3, 1, 2), (), function($a) { -$a })`,
	`apply(function($a) { $a }, [1])`,
	`array:for-each([1, 2], function($a) { $a + 1 })`,
	`array:filter([1, 2], function($a) { $a > 1 })`,
	`array:fold-left([1, 2], 0, function($a, $b) { $a + $b })`,
	`array:fold-right([1, 2], 0, function($a, $b) { $a + $b })`,
	`array:for-each-pair([1, 2], [1, 2], function($a, $b) { $a + $b })`,
	`array:sort([3, 1, 2], (), function($a) { -$a })`,
	`map:for-each(map{1: 2}, function($k, $v) { $k + $v })`,
	`(1 to 3) => sum() => (function($a) { $a })()`,
	`//a[contains(., (for $i in 'x' return $i))]`,
	`//a[(for $i in 'x' return $i) = .]`,
	`//a[@k = (for $i in 1 to 2 return $i)]/@k`,
	`(1 to 200)[. = (for $i in 1 to 20 return $i)][. > 3][last()]`,
	`//a[@k > (for $i in 1 return $i)][@k]`,
	`(//a, //a)[(for $i in 1 return @k) = 2]`,
	`(//a/@k ! xs:integer(.))[. = (for $i in 1 return $i)]`,
	`//a[for $i in 1 return @k][1]`,
	`//a[1][for $i in 1 return @k]`,
	`//a[for $i in 1 return 1]`,
	`(//a)[for $i in 1 return 1]`,
	`((//a)[1], 2)[for $i in 1 return 1]`,
	`//a[(for $i in 1 return @k) = '1'][last()]`,
	`//a/preceding-sibling::*[for $i in 1 return @k][1]`,
	`//a/following-sibling::*[for $i in 1 return @k][last()]`,
	`//a/ancestor::*[for $i in 1 return *][1]`,
	`//text()[for $i in 1 return .][2]`,
	`/descendant::a[for $i in 1 return @k][2]`,
	`/descendant-or-self::*[for $i in 1 return @k][2]/@k`,
	`//a[position() = (for $i in 1 return $i)]`,
	`//a[position() le (for $i in 1 return $i)]`,
	`//a[position() = 1 to (for $i in 1 return $i)]`,
	`subsequence(1 to 9, (for $i in 1 return $i), (for $i in 3 return $i))`,
}

var errStopped = errors.New("stopped by the host")

// TestInterruptStopsEverywhere: once the host's Interrupt hook asks to stop,
// at whatever poll that is, the evaluation ends with the hook's error, or it
// had no loop left to run and gives its ordinary result. Nothing swallows the
// error or takes it for a value.
func TestInterruptStopsEverywhere(t *testing.T) {
	doc, err := xmltree.Parse(specDoc)
	if err != nil {
		t.Fatal(err)
	}
	run := func(src string, stopAt int) (string, int) {
		p, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		polls := 0
		ctx := &Context{Node: doc, Pos: 1, Size: 1, NS: formNS, ArgStack: NewArgStack(), Interrupt: func() error {
			if polls++; stopAt > 0 && polls >= stopAt {
				return errStopped
			}
			return nil
		}}
		v, err := p.Eval(ctx)
		if err != nil {
			return "!" + err.Error(), polls
		}
		return formText(v), polls
	}
	exprs := interruptExprs
	for _, e := range operandExprs {
		for _, op := range []string{"(for $z in 1 return $z)", "(for $z in (/) return $z/r)"} {
			exprs = append(exprs[:len(exprs):len(exprs)], operandMark.ReplaceAllLiteralString(e, op))
		}
	}
	stopped := 0
	for i, src := range exprs {
		want, polls := run(src, 0)
		if i < len(interruptExprs) && strings.HasPrefix(want, "!") {
			t.Errorf("%s: %s", src, want)
			continue
		}
		for n := 1; n <= polls; n++ {
			got, _ := run(src, n)
			if strings.Contains(got, errStopped.Error()) {
				stopped++
			} else if got != want {
				t.Errorf("%s, stopped at poll %d of %d\n\tgot  %q\n\twant the hook's error or %q", src, n, polls, got, want)
			}
		}
		if got, _ := run(src, 1); polls > 0 && !strings.Contains(got, errStopped.Error()) {
			t.Errorf("%s: stopped at once, but it gave %q", src, got)
		}
	}
	if stopped < len(interruptExprs) {
		t.Errorf("only %d evaluations were stopped", stopped)
	}
}

// TestEvaluationDepthLimit: an evaluation at the bound of nested evaluations
// ends with an error in every form an evaluation can start in, never with a
// value and never deeper.
func TestEvaluationDepthLimit(t *testing.T) {
	doc, err := xmltree.Parse(specDoc)
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		`1`, `.`, `a`, `a/@k`, `a | b`, `/r/a`, `count(a)`, `count(a/@k)`, `string(a[1])`, `a = 'x'`,
		`a/@k = 1`, `*[a]`, `(a, @k)`, `(a/text(), @k)`, `a[1]`, `not(a)`, `$x`, `a ! 1`, `[a]`,
	} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, depth := range []int{maxEvalDepth, maxEvalDepth + 1} {
			ctx := &Context{Node: doc.Children[0], Pos: 1, Size: 1, ArgStack: NewArgStack(), evalDepth: depth}
			if v, err := p.Eval(ctx); depth > maxEvalDepth && (err == nil || !strings.Contains(err.Error(), "nesting too deep")) {
				t.Errorf("%s at depth %d: %v, %v", src, depth, v, err)
			}
			if ctx.evalDepth != depth {
				t.Errorf("%s: the depth is %d afterwards, was %d", src, ctx.evalDepth, depth)
			}
			for name, ev := range map[string]func() error{
				"EvalNodes":     func() error { _, _, _, err := p.EvalNodes(ctx); return err },
				"EvalNodesInto": func() error { _, _, _, _, err := p.EvalNodesInto(ctx, nil, false); return err },
			} {
				if err := ev(); depth > maxEvalDepth && src != "." && (err == nil || !strings.Contains(err.Error(), "nesting too deep")) {
					t.Errorf("%s(%s) at depth %d: %v", name, src, depth, err)
				}
				if ctx.evalDepth != depth {
					t.Errorf("%s(%s): the depth is %d afterwards, was %d", name, src, ctx.evalDepth, depth)
				}
			}
		}
	}
}
