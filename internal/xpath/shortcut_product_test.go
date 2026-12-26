package xpath

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// productBases are sequences and productTests predicates of every kind a
// shortcut looks at, with operands that fail among them; every test is asked
// of every sequence.
var productBases = []string{
	`//i`, `(//i)`, `/r/i`, `//i/@k`, `//i/text()`, `//i/..`, `//i[@k]`, `//i/following-sibling::i`, `(//i)[7]/preceding-sibling::i`,
	`//i/ancestor-or-self::*`, `(//i, 1)`, `(//i[position() lt 3], /, //comment())`, `(1 to 60)`, `(1 to 60) ! string(.)`, `('10', 'a10', '')`,
	`((1 to 40) ! map{'k': ., 'n': 'a' || .}, map{})`, `((1 to 40) ! [., 'x'])`, `(xs:date('2020-01-01'), xs:date('2021-01-01'))`,
	`(1.5, 2e0, xs:float(3), 4)`, `(//i ! xs:untypedAtomic(@k))`, `(abs#1, 1)`, `()`, `(true(), false())`,
}

var productTests = []string{
	`@k = 7`, `@k = '7'`, `7 = @k`, `@k eq '7'`, `@k eq 7`, `@k != 7`, `@k < 7`, `@k >= '7'`, `@k = (7, 8, 9)`, `@k = ()`, `not(@k = 7)`,
	`. = 7`, `. eq 7`, `. = '7'`, `. != 7`, `. > 7`, `7 >= .`, `. = (1 to 40)`, `. = (1 to 40) ! string(.)`, `. = xs:date('2020-01-01')`, `. = true()`,
	`. = 1.5`, `. = 3e0`, `. = xs:float(3)`, `. lt xs:double('INF')`, `. = xs:double('NaN')`, `. = abs#1`, `. = //i[@k = 3]`, `. is (//i)[3]`,
	`. << (//i)[5]`, `. >> (//i)[5]`, `(//i)[5] << .`, `. is ()`, `. is 1`, `. << 1`, `. intersect //i[position() lt 4]`, `. intersect 1`, `. intersect error()`, `. except //i`,
	`count(. | //i[position() lt 4]) = 3`, `generate-id(.) = generate-id((//i)[2])`, `generate-id() = //i[3]/generate-id()`, `generate-id(.) = 'x'`,
	`error()`, `. = error()`, `@k = error()`, `error() = @k`, `@k = 7 and error()`, `@k = 7 or error()`, `error() and @k = 7`, `true() or error()`, `not(error())`,
	`xs:integer(@k) = 7`, `xs:integer(.) = 7`, `xs:integer(.) mod 2 = 1`, `number(@k) = 7`, `number() = 7`, `string(.) = '7'`, `string(@k) eq '7'`, `string() eq (1, 2)`, `string-length(.) = 2`,
	`contains(., '1')`, `contains(@k, '1')`, `starts-with(@k, '1')`, `ends-with(@k, '1')`, `contains(@k, ())`, `contains(@k, ('1', '2'))`, `contains('123', @k)`, `contains(@k, 1)`, `contains(@k, error())`,
	`contains(@k, '1', 'http://www.w3.org/2005/xpath-functions/collation/codepoint')`, `contains(@k, '1', 'urn:none')`, `matches(@k, '^1')`, `matches(@k, '(')`,
	`exists(@k)`, `empty(@k)`, `exists(@k/..)`, `exists(*)`, `exists(error())`, `empty(.)`, `boolean(@k)`, `boolean((1, 2))`, `not(@none)`, `@k`, `*`, `..`, `.`, `self::i`, `self::*[@k = 7]`,
	`1`, `last()`, `last() - 1`, `position() = 3`, `position() = (1, 3)`, `position() = 1 to 3`, `position() < 3`, `3 > position()`, `position() ne last()`, `position() mod 2 = 0`, `position() = last() - 1`,
	`position() = @k`, `position() = 'a'`, `position() eq 1.5`, `position() le 2.5`, `position() = 3e0`, `position() = ()`, `position() eq ()`, `position() = error()`, `position() gt xs:double('NaN')`, `position() to 3`,
	`2 to 3`, `(1, 2)`, `1.5`, `xs:double('NaN')`, `xs:integer('1')`, `xs:untypedAtomic('1')`, `'a'`, `''`, `()`, `xs:date('2020-01-01')`, `abs#1`, `map{}`,
	`?k = 7`, `?k eq 7`, `?k = '7'`, `?n = 'a7'`, `?n eq 'a7'`, `?k = (7, 8)`, `?k > 38`, `?none = 1`, `?1 = 7`, `?2 = 'x'`, `?3 = 7`, `?* = 7`, `?(error()) = 1`, `.('k') = 7`, `.(1) = 7`,
	`name() = 'i'`, `name(.) eq 'i'`, `local-name() = 'i'`, `node-name() = xs:QName('i')`, `node-name(.) eq QName('', 'i')`, `namespace-uri() = ''`, `name(..) = 'r'`,
	`every $x in @k satisfies $x = 7`, `some $x in @k satisfies $x = 7`, `some $x in //i satisfies $x is .`, `if (@k = 7) then true() else false()`, `if (@k = 7) then 1 else error()`,
	`@k = //i[2]/@k`, `@k = //i/@k`, `@k = //i[@k < 5]/@k`, `not(@k != 7)`, `@k = 7 and position() = 1`, `@k = 7 or @k = 9`, `@k = 7 or @k = 9 or @k = 11 or . = 3`, `@d = '2020-01-07'`, `xs:date(@d) = xs:date('2020-01-07')`, `xs:date(@d) > xs:date('2020-01-07')`,
	`@k = 7][1`, `@k = 7][last()`, `1][@k = 1`, `3][. = 3`, `@k > 7][2`, `@k > 7][position() lt 3`, `position() > 2][1`, `position() > 2][@k = 5`, `last()][@k`, `@k = 7][error()`, `1][error()`, `. = (1 to 9)][. = (2 to 4)`,
	`position() > 2 * 1.5`, `position() idiv 0 = 1`, `(position() - 1) idiv 20 = 2`, `(position() - 1) idiv 0 = 2`, `(position() - 1) idiv -2 = 2`, `position() * 999999999999999999999 = 1`, `position() * 4611686018427387904 > 1`, `position() + 1 = 1e0`, `5 - position() = 1`, `position() mod 20 = 0`, `position() + @k = 4`,
	`@k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1`, `(@k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1 and @k = 1) or . = 2`, `exists(*/@k)`, `string(.) eq ()`, `error() eq 1`, `string(.) = (1, abs#1)`, `. = (1, abs#1)`,
	`preceding-sibling::i[1]/@k = 6`, `following-sibling::i[1]/@k = 8`, `following-sibling::i[error()]`, `count(preceding-sibling::i) = 3`, `count(../i) = 60`, `sum(../i/@k) = 1830`, `ancestor::r`, `descendant::text() = '7'`,
	`text() = '7'`, `text()[1] = '7'`, `child::node() = 7`, `(text(), @k) = '7'`, `@*[. = 7]`, `@*[1] = 7`, `data(@k) = 7`, `data() = 7`, `data(.) eq '7'`,
}

// TestShortcutsMatchPlainEvaluation: a path or a filter evaluated the shorter
// ways (indexes, prepared loops, remembered sets) gives what evaluating it as
// written gives, whatever the items and the predicates are, the second and the
// third time too, when a set is recognized. Where it stops earlier it may not
// meet an error of an item nobody asked for (XPath 3.1 §2.3.4), but it never
// raises an error of its own and never gives another value.
func TestShortcutsMatchPlainEvaluation(t *testing.T) {
	doc := productDoc(t)
	for _, base := range productBases {
		for _, test := range productTests {
			for _, form := range []string{`count(B[T])`, `B[T]`, `exists(B[T])`, `for $n in 1 to 3 return (B[T])[1]`, `for $n in 1 to 3 return count(B[T])`} {
				comparePlain(t, doc, strings.NewReplacer("B", base, "T", test).Replace(form), true)
			}
		}
	}
}

// comparePlain evaluates src with every shortcut and with none. lazyErrors
// says that the plain evaluation may meet an error the shorter one does not.
func comparePlain(t *testing.T, doc *xmltree.Node, src string, lazyErrors bool) {
	t.Helper()
	eval := func(plain bool) string {
		p, err := Parse(src)
		if err != nil {
			return "!" + tyErrCode(err)
		}
		disableLazy, disableEqIndex, disableLoopTest = plain, plain, plain
		defer func() { disableLazy, disableEqIndex, disableLoopTest = false, false, false }()
		ctx := &Context{Node: doc, Pos: 1, Size: 1, NS: formNS, ArgStack: NewArgStack()}
		if v, err := p.Eval(ctx); err != nil {
			return "!" + tyErrCode(err)
		} else {
			return formText(v)
		}
	}
	plain, short := eval(true), eval(false)
	if plain != short && !(lazyErrors && strings.HasPrefix(plain, "!") && !strings.HasPrefix(short, "!")) {
		t.Errorf("%s\n\tplain   %.200q\n\tshorter %.200q", src, plain, short)
	}
}

// longOperands are sequences long enough for a comparison to index them, of
// every family of values and with a stranger among them; shortOperands is what
// they are compared with.
var longOperands = []string{
	`(1 to 80)`, `(2 to 80, 1.5)`, `(2 to 80, 1.5e0)`, `(2 to 80, xs:double('NaN'))`, `(2 to 80, xs:float(1.5))`, `(2 to 80, 9007199254740993)`, `(2 to 80, 99999999999999999999)`, `(2 to 80, 0.1)`, `(2 to 80, 'a')`, `(2 to 80, xs:untypedAtomic('1'))`,
	`((1 to 80) ! number(.))`, `(((1 to 80) ! number(.)), 81)`, `(((1 to 80) ! number(.)), 'a')`, `((1 to 80) ! string(.))`, `((1 to 80) ! string(.), 7)`, `((1 to 80) ! string(.), true())`, `((1 to 80) ! concat('k', .))`, `((1 to 80) ! concat('k', .), 1.5e0)`,
	`((1 to 80) ! xs:untypedAtomic(.))`, `((1 to 80) ! xs:untypedAtomic('a' || .))`, `((1 to 80) ! xs:anyURI('u' || .))`, `((1 to 80) ! xs:untypedAtomic(.), xs:string('7'))`,
	`((1 to 80) ! (xs:date('2020-01-01') + . * xs:dayTimeDuration('P1D')))`, `((1 to 80) ! (xs:dateTime('2020-01-01T00:00:00Z') + . * xs:dayTimeDuration('P1D')))`, `((1 to 80) ! xs:untypedAtomic(string(xs:date('2020-01-01') + . * xs:dayTimeDuration('P1D'))))`,
	`((1 to 80) ! xs:time('10:00:00'))`, `((1 to 80) ! xs:gYear('2020'))`, `((1 to 80) ! (xs:date('2020-01-01')), 1)`, `((1 to 80) ! xs:dayTimeDuration('PT1S'))`, `((1 to 80) ! true())`, `((1 to 80) ! xs:hexBinary('0A'))`, `((1 to 80) ! QName('u', 'a'))`,
	`((1 to 80) ! [.])`, `((1 to 80) ! abs#1)`, `(//i/@k)`, `(//i/@d)`, `(//i)`, `(//i, 7)`, `(//i/@k, //i/@d)`, `((1 to 80) ! xs:NMTOKEN('a'))`,
}

var shortOperands = []string{
	`7`, `-1`, `81`, `1.5`, `0.1`, `1.5e0`, `xs:float(1.5)`, `xs:double('NaN')`, `xs:double('INF')`, `9007199254740993`, `99999999999999999999`, `9007199254740992e0`, `'7'`, `'k7'`, `''`, `xs:untypedAtomic('7')`, `xs:untypedAtomic('b')`, `xs:anyURI('u7')`,
	`xs:date('2020-01-08')`, `xs:date('2019-01-01Z')`, `xs:dateTime('2020-01-08T00:00:00')`, `xs:dateTime('2020-01-08T00:00:00Z')`, `xs:time('10:00:00')`, `xs:gYear('2020')`, `xs:gYear('1999')`, `xs:dayTimeDuration('PT1S')`, `xs:yearMonthDuration('P1Y')`, `true()`, `false()`, `xs:hexBinary('0A')`, `QName('u', 'a')`,
	`()`, `(7, 'a')`, `('a', 'k7')`, `(500, 7)`, `abs#1`, `[7]`, `map{}`, `(//i)[7]`, `(//i)[7]/@d`, `(//i)[position() lt 3]`, `error()`,
}

// TestLongComparisonsMatchPlainEvaluation compares every long sequence with
// every short one, on both sides and by every operator, the second time too:
// the index gives what the pairs give, an error included.
func TestLongComparisonsMatchPlainEvaluation(t *testing.T) {
	doc := productDoc(t)
	for _, long := range longOperands {
		for _, short := range shortOperands {
			for _, op := range []string{"=", "!=", "<", "<=", ">", ">="} {
				comparePlain(t, doc, fmt.Sprintf(`let $l := %s, $s := %s return for $n in 1 to 3 return $l %s $s`, long, short, op), true)
				comparePlain(t, doc, fmt.Sprintf(`let $l := %s return for $n in 1 to 3 return %s %s $l`, long, short, op), true)
			}
		}
	}
}

// TestRepeatedLoopsMatchPlainEvaluation: a loop met again with the same
// sequence is remembered with the values of its free variables, whatever their
// kind; one that changed must not be taken for the same.
func TestRepeatedLoopsMatchPlainEvaluation(t *testing.T) {
	doc := productDoc(t)
	for _, vals := range []string{
		`1, 1, 2`, `1e0, 1e0, -0e0, 0e0`, `'a', 'a', 'b'`, `true(), true(), false()`, `(), (), 1`, `/, /, /r`, `(//i)[1], (//i)[1], (//i)[2]`, `[1], [1]`, `map{1: 2}, map{1: 2}, map{1: 3}`, `abs#1, abs#1`, `xs:double('NaN'), xs:double('NaN')`,
	} {
		for _, loop := range []string{
			`sum(for $i in $s return if (deep-equal($v, 1)) then 1 else 2)`,
			`count(for $i in $s return $v)`,
			`string-join(for $i in $s return string(count($v)))`,
			`exists(for $i in $s return if ($v instance of node()) then $i else ())`,
			`some $i in $s satisfies $v instance of xs:string`,
			`count($s ! ($v))`,
			`count($s[not($v instance of map(*))])`,
			`sum(for $i in $s return number($v))`,
			`count(for $i in $s return $v = 1)`,
		} {
			for _, seq := range []string{`(1 to 50)`, `//i`, `(//i, 1)`} {
				comparePlain(t, doc, fmt.Sprintf(`let $s := %s return for $v in (%s) return %s`, seq, vals, loop), true)
				comparePlain(t, doc, fmt.Sprintf(`let $s := %s, $w := (%s) return for $n in 1 to 4, $v in $w[$n] return %s`, seq, vals, loop), true)
				comparePlain(t, doc, fmt.Sprintf(`let $s := %s, $v := (%s) return for $n in 1 to 4 return %s`, seq, vals, loop), true)
			}
		}
	}
}

// productDoc is a flat document of sixty elements.
func productDoc(t *testing.T) *xmltree.Node {
	t.Helper()
	var b strings.Builder
	b.WriteString(`<r>`)
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, `<i k="%d" d="2020-01-%02d">%d</i>`, i, i%28+1, i)
	}
	b.WriteString(`<!--c--></r>`)
	doc, err := xmltree.Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	return doc
}
