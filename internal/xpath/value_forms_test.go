package xpath

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

var formNS = testNSMap{"xs": nsXS, "fn": nsFn, "math": nsMath, "map": nsMap, "array": nsArray, "my": tyNS, "f": "urn:f"}

// formEval evaluates src with $x and $y bound; the result lists type and value of
// every item, or is the error's code.
func formEval(t *testing.T, src string, x, y Object, bc10 bool) string {
	t.Helper()
	p, err := Parse(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	doc, err := xmltree.Parse(`<r a="1"><b>2</b></r>`)
	if err != nil {
		t.Fatal(err)
	}
	r := doc.Children[0]
	v, err := p.Eval(&Context{Node: r, Pos: 1, Size: 1, ArgStack: NewArgStack(), NS: formNS, BC10: bc10, Vars: mapVars{"x": x, "y": y, "empty": Sequence{}, "els": NodeSet(r.Children)}})
	if err != nil {
		return "!" + tyErrCode(err)
	}
	return formText(v)
}

func formText(v Object) string {
	var b strings.Builder
	for _, it := range Items(v) {
		switch v := it.(type) {
		case *xmltree.Node:
			fmt.Fprintf(&b, "node %d %s %s|", v.Kind, v.Local(), v.StringValue())
		case *Atomic:
			fmt.Fprintf(&b, "%v %s|", v.T, v.Lexical())
		case string:
			fmt.Fprintf(&b, "%v %s|", XSstring, v)
		case bool:
			fmt.Fprintf(&b, "%v %v|", XSboolean, v)
		case float64:
			fmt.Fprintf(&b, "%v %s|", XSdouble, NewDouble(v).Lexical())
		case *Map:
			fmt.Fprintf(&b, "map %d|", len(v.Keys()))
		case *Array:
			b.WriteString("array[")
			for _, m := range v.Members() {
				b.WriteString(formText(m) + ";")
			}
			b.WriteString("]|")
		case *Function:
			fmt.Fprintf(&b, "function/%d|", v.Arity)
		default:
			fmt.Fprintf(&b, "%T|", v)
		}
	}
	return b.String()
}

// The expressions a value is put through, in every form it can have.
var formExprs = []string{
	"$x", "($x)", "($x, 1)", "(1, $x)", "($x, $x)", "count($x)", "count(($x, $x))", "exists($x)", "empty($x)", "$x[1]", "$x[2]", "($x, $x)[2]", "$x[last()]", "$x[position() = 1]", "$x[true()]", "$x[. = .]",
	"boolean($x)", "not($x)", "if ($x) then 1 else 2", "$x and true()", "$x or false()", "(1, 2)[$x]", "$els[$x]", "$els[$x]/../b", "some $i in $x satisfies $i", "every $i in $x satisfies $i",
	"string($x)", "string-length($x)", "data($x)", "number($x)", "$x ! .", "$x ! string(.)", "$x ! (. = 1)", "for $i in $x return $i", "for $i in $x return string($i)", "let $i := $x return $i",
	"$x = 1", "$x = 'a'", "$x = $y", "$y = $x", "$x != $y", "$x < $y", "$x = (1 to 40)", "($x, 'b') = 'b'", "$x eq $y", "$x ne $y", "$x lt $y", "$x eq 1", "$x eq 'a'", "$x is $x", "$x << $x", "$x = true()", "$x > 0.5", "$x = ('a','b',$x)", "(1 to 9) = $x",
	"$x + 1", "1 - $x", "$x * $y", "-$x", "+$x", "$x div 2", "$x idiv 1", "$x mod 2", "$x to 3", "1 to $x", "$x || 'z'", "'z' || $x || $x", "'a' || 'b' || $x || 'c'", "concat($x, $y)", "concat('a', $x, 'b')", "string-join($x, ',')", "string-join(($x, $x), '-')",
	"sum($x)", "avg($x)", "min($x)", "max($x)", "sum(($x, $x))", "max(($x, $y))", "min(($x, $y))", "abs($x)", "round($x)", "floor($x)", "ceiling($x)", "round-half-to-even($x)", "round($x, 1)", "round-half-to-even($x, 1)",
	"distinct-values($x)", "distinct-values(($x, $x, 1, 'a'))", "index-of($x, $x)", "index-of((1, 'a', $x), $x)", "deep-equal($x, $x)", "deep-equal($x, $y)", "reverse(($x, 2))", "insert-before((1, 2), 2, $x)", "remove(($x, 3), 2)", "subsequence(($x, 3, 4), 1, 2)", "head($x)", "tail($x)", "tail((1, $x))", "head(($x, 1))",
	"sort($x)", "sort(($x, $x))", "sort(($x, $y))", "fold-left($x, 'f', concat#2)", "for-each($x, string#1)", "filter($x, function($i) { true() })", "apply(string#1, [$x])", "exactly-one($x)", "zero-or-one($x)", "one-or-more($x)", "unordered($x)",
	"upper-case($x)", "contains($x, 'a')", "contains('abc', $x)", "starts-with($x, 'a')", "substring('abcdef', $x)", "substring($x, 1)", "translate($x, 'a', 'b')", "normalize-space($x)", "tokenize($x)", "matches($x, 'a')", "replace($x, 'a', 'b')", "format-number($x, '0.0')", "format-integer($x, '1')", "codepoints-to-string($x)", "string-to-codepoints($x)", "encode-for-uri($x)", "compare($x, 'a')",
	"[$x]", "[$x]?1", "array{$x}", "array:size([$x])", "array:flatten([$x, [$x]])", "array:get([$x], 1)", "array:head([$x])", "array:join(([$x], [1]))", "[1, 2]($x)", "array:get([1, 2], $x)", "array:append([1], $x)", "[1, 2]?($x)", "array:put([1], 1, $x)", "array:for-each([$x], string#1)", "array:sort([$x, $x])", "array:fold-left([$x], 'a', concat#2)",
	"map{$x: 1}", "map{1: $x}?1", "map{'a': 1}($x)", "map{'a': 1, 1: 2, true(): 3}?($x)", "map:get(map{1: $x}, 1)", "map:keys(map:entry($x, 1))", "map:put(map{}, $x, 1)", "map:contains(map{1: 2}, $x)", "map:remove(map{1: 2}, $x)", "map:find([map{'a': 1}], $x)", "map:merge((map{1: 2}, map{1: $x}))?1",
	"$x instance of item()", "$x instance of item()*", "$x instance of empty-sequence()", "$x instance of xs:string", "$x instance of xs:string?", "$x instance of xs:double", "$x instance of xs:boolean", "$x instance of xs:anyAtomicType+", "$x instance of node()", "$x instance of node()*", "$x instance of element()", "$x instance of element(b)*", "$x instance of xs:numeric", "$x instance of function(*)", "$x instance of map(*)", "$x instance of array(*)",
	"($x, $x) instance of item()+", "($els, $x) instance of element()*", "($els, $x) instance of element(b)*", "($els, $x) instance of node()+",
	"$x treat as item()*", "$x treat as xs:string", "$x cast as xs:string", "$x cast as xs:string?", "$x castable as xs:integer", "$x castable as xs:integer?", "$x cast as xs:double", "xs:string($x)", "xs:double($x)", "xs:boolean($x)", "xs:integer($x)", "xs:decimal($x)", "xs:date($x)", "xs:untypedAtomic($x)", "xs:NMTOKENS($x)", "xs:token($x)",
	"$x/..", "$x/b", "$x union $els", "$x | $els", "$x intersect $x", "$x except $els", "$x => string()", "$x => concat('a')", "$x!(.,.)", "$x?*", "$x?a", "$x(1)", "function($p as xs:double) { $p }($x)", "function($p as xs:string?) { $p }($x)", "function($p as xs:anyAtomicType*) { count($p) }($x)", "function($p as item()) { $p }($x)", "(function($p) as xs:double* { $p })($x)", "function($p as xs:boolean) { $p }($x)", "function($p as node()*) { $p }($x)",
	"name($x)", "local-name($x)", "node-name($x)", "root($x)", "path($x)", "generate-id($x) = generate-id($x)", "nilled($x)", "base-uri($x)", "document-uri($x)", "has-children($x)", "innermost($x)", "outermost($x)", "id($x)", "idref($x)", "element-with-id($x)", "lang($x)", "doc($x)", "doc-available($x)", "collection($x)", "unparsed-text($x)", "unparsed-text-available($x)", "unparsed-text-lines($x)", "resolve-uri($x)", "resolve-uri('a', $x)",
	"serialize($x)", "serialize($x, map{'method': 'json'})", "serialize($x, map{'method': 'adaptive'})", "serialize(($x, $x), map{'method': 'adaptive'})", "serialize([$x], map{'method': 'json'})", "serialize(map{'k': $x}, map{'method': 'adaptive'})", "serialize($x, map{'method': 'text'})",
	"error($x)", "trace($x, 'l')", "QName('', $x)", "QName($x, 'a')", "resolve-QName($x, $els[1])", "xs:QName($x)", "local-name-from-QName($x)", "function-lookup($x, 1)", "function-lookup(xs:QName('fn:abs'), $x)", "function-name($x)", "function-arity($x)", "parse-json($x)", "json-to-xml($x)", "xml-to-json($x)", "parse-xml($x)", "math:sqrt($x)", "math:pow($x, 2)", "math:pow(2, $x)", "random-number-generator($x)?number", "year-from-date($x)", "dateTime($x, $y)", "adjust-date-to-timezone($x)", "format-date($x, '[Y]')", "default-collation() = $x", "collation-key($x)", "contains-token($x, 'a')", "analyze-string($x, 'a')", "environment-variable($x)", "generate-id($x) eq ''", "months-from-duration($x)",
}

const bc10Forms = 83 // the operators and conversions at the front of formExprs

type formCase struct {
	name string
	std  Object   // the ordinary form
	alt  []Object // the others a host or a fast path may hand in
}

// XDM 3.1 §2.1: an item is the same as a sequence of just that item, and what
// Go type carries it says nothing. An atomic value, a map, an array or a
// function may also be carried by a text node of a sequence under construction
// (Node.RealItem), and it is still that item, never a node.
func TestFormsOfOneValueAgree(t *testing.T) {
	carrier := func(it Item) *xmltree.Node {
		switch v := it.(type) {
		case *Atomic:
			return xmltree.NewItemText(v.Lexical(), int32(v.T), it, false)
		case string, bool, float64:
			a, _ := toAtomic(it)
			return xmltree.NewItemText(a.Lexical(), int32(a.T), it, false)
		}
		return xmltree.NewCarrier(it)
	}
	doc, err := xmltree.Parse("<b>1</b>")
	if err != nil {
		t.Fatal(err)
	}
	el := doc.Children[0]
	m := NewMap()
	m.Put(NewString("a"), NewInteger(1))
	arr := NewArray([]Object{NewInteger(1)})
	one := func(a *Atomic, raw ...Object) formCase {
		c := formCase{a.T.String() + " " + a.Lexical(), a, []Object{Sequence{a}, NodeSet{carrier(a)}}}
		for _, r := range raw {
			c.alt = append(c.alt, r, Sequence{r}, NodeSet{carrier(r)})
		}
		return c
	}
	cases := []formCase{
		{"empty", Sequence{}, []Object{nil, NodeSet{}, NodeSet(nil), Sequence(nil)}},
		one(NewString("a"), "a"), one(NewString(""), ""), one(NewDouble(1), 1.0), one(NewDouble(0), 0.0), one(NewDouble(math.NaN()), math.NaN()), one(NewDouble(1.25), 1.25),
		one(NewBool(true), true), one(NewBool(false), false), one(NewInteger(1)), one(NewUntyped("1")), one(NewUntyped("a")), one(NewAnyURI("a")),
		{"map", m, []Object{Sequence{m}, NodeSet{carrier(m)}}},
		{"array", arr, []Object{Sequence{arr}, NodeSet{carrier(arr)}}},
		{"node", NodeSet{el}, []Object{el, Sequence{el}, NodeSet{carrier(el)}}},
		{"two", Sequence{NewInteger(1), NewString("a")}, []Object{NodeSet{carrier(NewInteger(1)), carrier(NewString("a"))}, Sequence{NewInteger(1), "a"}}},
	}
	ys := []formCase{one(NewDouble(1), 1.0), one(NewString("a"), "a"), one(NewUntyped("1"))}
	// A carrier is never an operand of these in a transformation: a sequence is
	// unwrapped before it is bound, and a node set built from its nodes is one of
	// nodes. The operators on nodes take a node set as it is.
	nodeOnly := map[string]bool{"$x is $x": true, "$x << $x": true, "$x union $els": true, "$x | $els": true, "$x intersect $x": true, "$x except $els": true,
		"$x/..": true, "$x/b": true, "path($x)": true, "has-children($x)": true, "serialize($x, map{'method': 'json'})": true, "serialize([$x], map{'method': 'json'})": true}
	for _, bc10 := range []bool{false, true} {
		for _, c := range cases {
			for ei, src := range formExprs {
				if strings.HasPrefix(c.name, "xs:double") && strings.HasPrefix(src, "[1, 2]") {
					continue // the key specifier of "?2" is a plain float64
				}
				if bc10 && (ei >= bc10Forms || src == "$x = true()" || c.name == "xs:boolean false") {
					continue // (only operators and conversions differ in 1.0 mode)
				}
				for yi, y := range ys {
					if yi > 0 && !strings.Contains(src, "$y") {
						break
					}
					want := formEval(t, src, c.std, y.std, bc10)
					for i, alt := range c.alt {
						if set, isSet := alt.(NodeSet); nodeOnly[src] && (alt == nil || isSet && len(set) > 0 && set[0].RealItem() != nil) {
							continue
						}
						if got := formEval(t, src, alt, y.alt[i%len(y.alt)], bc10); got != want {
							t.Errorf("%s BC10=%v: $x := %s, form %d (%T): got %.120s, want %.120s", src, bc10, c.name, i, alt, got, want)
						}
					}
				}
			}
		}
	}
}
