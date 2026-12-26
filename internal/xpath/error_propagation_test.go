package xpath

import (
	"regexp"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// operandExprs holds every operand and argument position of the language, E
// standing for the operand.
var operandExprs = []string{
	"(E)", "E, 1", "1, E", "(1, E)[1] = 2", "E + 1", "1 - E", "-E", "+E", "1 * E", "E div 2", "E to 3", "1 to E", "E || 'a'", "'a' || E", "'a' || 'b' || E",
	"E = 1", "1 = E", "E eq 1", "1 eq E", "1 < E", "E is /", "(/) is E", "E << /", "E and true()", "true() and E", "false() or E", "E or false()", "not(E)", "boolean(E)",
	"if (E) then 1 else 2", "if (true()) then E else 2", "if (false()) then 1 else E", "for $i in E return 1", "for $i in (1, 2) return E", "for $i in 1, $j in E return 1", "let $a := E return $a", "let $a := 1, $b := E return ($a, $b)",
	"some $i in E satisfies true()", "some $i in (1, 2) satisfies E", "every $i in E satisfies true()", "every $i in (1, 2) satisfies E", "every $i in 1, $j in E satisfies false()",
	"E | /r", "/r | E", "/r union E", "E intersect /r", "/r intersect E", "/r except E", "E except /r",
	"E ! 1", "1 ! E", "(1, 2) ! E", "E => string()", "'a' => concat(E)", "'a' => concat(E, 'b')", "'a' => (E)()", "'a' => (concat#2)(E)",
	"E[1]", "(1, 2, 3)[E]", "(1, 2, 3)[E = 1]", "(1, 2, 3)[. = E]", "(/r, 1)[E]", "/r[E]", "/r/b[E]", "//b[E]", "//b[E][1]", "/r/b[@k = E]", "/r/b[1][E]", "/r/b[position() = E]", "/r/b[position() < E]", "/r/b[last() - E]", "/r/b[E to 3]", "/r/*[E]/@k", "/r/b[not(E)]", "/r/b[E and @k]", "/r/b[contains(@k, E)]", "/r/b[string(@k) = E]", "/r/b/preceding-sibling::*[E]", "/r/descendant::b[E]", "/r/descendant::*[E]", "/r/following::*[E], /r/b[2]/ancestor::*[E]", "/r/b[2]/following-sibling::b[E][1]", "exists(/r/b[E])", "count(//b[E])",
	"E/b", "/r/E", "/r/(E)", "/r/b/(E)", "/r/string(E)", "/r/b/(@k, E)", "(/r/b)/(E)/c", "/r/b/(E)/c", "(/r, /r/b)/(E)/@k", "(E)/..", "/r/b/concat(@k, E)", "/r/(b | E)", "(E, /r)/b", "(/r, E)/b",
	"[E]", "[1, E]", "array{E}", "map{E: 1}", "map{1: E}", "map{1: 2, 3: E}", "[1]?(E)", "[1](E)", "map{1: 2}(E)", "map{1: 2}?(E)", "(E)?1", "(E)?*", "(E)(1)", "(E)()", "(1, 2)[E]",
	"function($x) { E }(1)", "function($x) { $x }(E)", "function($x, $y) { $x }(1, E)", "concat#2('a', E)", "concat('a', ?)(E)", "concat(E, ?)('a')", "abs(E)", "abs(?)(E)", "concat('a', E)", "concat('a', 'b', E)", "string-join(('a', E))", "string-join(('a', 'b'), E)",
	"E cast as xs:string", "E castable as xs:string", "E instance of xs:string", "E treat as item()", "xs:string(E)", "xs:integer(E)", "xs:NMTOKENS(E)", "xs:QName(E)", "xs:numeric(E)", "string(E)", "data(E)", "number(E)", "count(E)", "exists(E)", "empty(E)", "string-length(E)",
	"index-of(E, 1)", "index-of((1, 2), E)", "distinct-values((1, E))", "sum((1, E))", "sum((), E)", "max((1, E))", "min((1, E))", "avg((1, E))", "subsequence(E, 1)", "subsequence((1, 2), E)", "subsequence((1, 2), 1, E)", "remove((1, 2), E)", "insert-before((1, 2), E, 3)", "insert-before((1, 2), 1, E)", "deep-equal(1, E)", "deep-equal(E, 1)",
	"for-each((1, 2), function($x) { E })", "for-each(E, abs#1)", "filter((1, 2), function($x) { E })", "fold-left((1, 2), 0, function($a, $b) { E })", "fold-right((1, 2), 0, function($a, $b) { E })", "for-each-pair((1, 2), (3, 4), function($a, $b) { E })", "sort((2, 1), (), function($x) { E })", "apply(abs#1, [E])", "apply(E, [1])",
	"array:for-each([1], function($x) { E })", "array:filter([1], function($x) { E })", "array:fold-left([1], 0, function($a, $b) { E })", "array:fold-right([1], 0, function($a, $b) { E })", "array:for-each-pair([1], [2], function($a, $b) { E })", "array:sort([2, 1], (), function($x) { E })", "array:join(([1], E))", "array:append([1], E)", "array:put([1], 1, E)", "array:insert-before([1], 1, E)", "array:remove([1], E)", "array:subarray([1], E)", "array:subarray([1], 1, E)", "array:get([1], E)", "array:head(E)", "array:tail(E)", "array:size(E)", "array:reverse(E)", "array:flatten(E)",
	"map:for-each(map{1: 2}, function($k, $v) { E })", "map:put(map{}, 1, E)", "map:put(map{}, E, 1)", "map:put(E, 1, 1)", "map:get(map{}, E)", "map:contains(map{}, E)", "map:remove(map{}, E)", "map:entry(E, 1)", "map:entry(1, E)", "map:merge(E)", "map:merge((map{}, E))", "map:merge(map{}, E)", "map:keys(E)", "map:size(E)", "map:find(map{}, E)",
	"starts-with('a', E)", "starts-with(E, 'a')", "ends-with('a', E)", "contains('a', E)", "contains(E, 'a')", "substring-before('a', E)", "substring-after(E, 'a')", "substring('abc', E)", "substring('abc', 1, E)", "translate('a', E, 'b')", "translate('a', 'a', E)", "matches('a', E)", "matches('a', 'a', E)", "replace('a', E, 'b')", "replace('a', 'a', E)", "replace('a', 'a', 'b', E)", "tokenize('a', E)", "tokenize('a', 'a', E)", "analyze-string('a', E)", "analyze-string('a', 'a', E)", "compare('a', E)", "compare('a', 'b', E)", "codepoint-equal('a', E)", "normalize-unicode('a', E)", "contains-token('a', E)", "starts-with('a', 'b', E)", "ends-with('a', 'b', E)", "contains('a', 'b', E)", "substring-before('a', 'b', E)", "substring-after('a', 'b', E)",
	"round(E)", "round(1.5, E)", "round-half-to-even(1.5, E)", "format-number(1, E)", "format-number(1, '0', E)", "format-integer(1, E)", "format-integer(1, '1', E)", "math:pow(1, E)", "math:pow(E, 1)", "math:atan2(1, E)", "math:sqrt(E)",
	"dateTime(xs:date('2024-01-01'), E)", "adjust-date-to-timezone(xs:date('2024-01-01'), E)", "adjust-time-to-timezone(E, ())", "format-date(xs:date('2024-01-01'), E)", "format-date(xs:date('2024-01-01'), '[Y]', E, (), ())", "format-date(xs:date('2024-01-01'), '[Y]', (), E, ())", "format-date(xs:date('2024-01-01'), '[Y]', (), (), E)", "year-from-date(E)",
	"QName(E, 'a')", "QName('', E)", "resolve-QName(E, /r)", "resolve-QName('a', E)", "namespace-uri-for-prefix(E, /r)", "node-name(E)", "path(E)", "root(E)", "id(E)", "id('a', E)", "lang('a', E)", "name(E)", "generate-id(E)", "generate-id(E) = generate-id(/)", "generate-id(/) eq generate-id(E)", "has-children(E)", "nilled(E)", "base-uri(E)",
	"doc(E)", "doc-available(E)", "collection(E)", "unparsed-text(E)", "unparsed-text('a', E)", "unparsed-text-lines(E)", "unparsed-text-lines('a', E)", "unparsed-text-available(E)", "unparsed-text-available('a', E)", "resolve-uri(E)", "resolve-uri('a', E)", "encode-for-uri(E)", "environment-variable(E)",
	"serialize(E)", "serialize(1, E)", "serialize(1, map{'method': E})", "parse-json(E)", "parse-json('1', E)", "parse-json('1', map{'liberal': E})", "json-to-xml(E)", "json-to-xml('1', E)", "xml-to-json(E)", "xml-to-json((), E)", "parse-xml(E)", "transform(E)", "function-lookup(E, 1)", "function-lookup(xs:QName('fn:abs'), E)", "function-name(E)", "trace(E, 'a')", "error(E)", "error((), E)", "random-number-generator(E)", "sort((1, 2), E)", "collation-key('a', E)",
}

var operandMark = regexp.MustCompile(`\bE\b`)

// XPath 3.1 §2.3.4: an error raised by an operand that is evaluated is the
// expression's error, with the operand's code. E stands for the failing operand,
// in three forms: a call of fn:error, a cast that fails, and a path whose step
// fails.
func TestOperandErrorsAreReported(t *testing.T) {
	fails := map[string]string{"error(xs:QName('fn:FOTT0001'))": "FOTT0001", "xs:date('x')": "FORG0001", "($d/r/b/error(xs:QName('fn:FOTT0002')))": "FOTT0002"}
	doc, err := xmltree.Parse(`<r><b k="1"><c/></b><b k="2"/><b/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range operandExprs {
		for op, code := range fails {
			src := operandMark.ReplaceAllLiteralString(e, op)
			p, err := Parse(src)
			if err != nil {
				t.Errorf("%s: %v", src, err)
				continue
			}
			for _, lazy := range []bool{true, false} {
				disableLazy, disableEqIndex, disableLoopTest = !lazy, !lazy, !lazy
				v, err := p.Eval(&Context{Node: doc, Pos: 1, Size: 1, NS: formNS, ArgStack: NewArgStack(), Resolver: rsTextOnly{}, Vars: mapVars{"d": NodeSet{doc}}})
				disableLazy, disableEqIndex, disableLoopTest = false, false, false
				if err == nil {
					t.Errorf("%s: %.80s, want the error %s", src, formText(v), code)
				} else if got := tyErrCode(err); got != code {
					t.Errorf("%s: %v, want %s", src, err, code)
				}
			}
		}
	}
}
