package xpath

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestLexerColon pins which ':' belongs to a name (XPath 3.1 A.2, the longest
// match consistent with the EBNF, and the Note at 3.11.1.1 Map Constructors):
// only one directly followed by an NCName, or by the '*' of "prefix:*".
func TestLexerColon(t *testing.T) {
	for src, want := range map[string]string{
		`$q:1`:                 `$ q : 1`,
		`$q:$r`:                `$ q : $ r`,
		`$q :1`:                `$ q : 1`,
		`$q: r`:                `$ q : r`,
		`$q:"s"`:               `$ q : s`,
		`$q:-1`:                `$ q : - 1`,
		`$q:.5`:                `$ q : .5`,
		`$q:(1)`:               `$ q : ( 1 )`,
		`$q:=1`:                `$ q := 1`,
		`$p:q:=1`:              `$ p:q := 1`,
		`a:b`:                  `a:b`,
		`a:é`:                  `a:é`,
		`a:b:c`:                `a:b : c`,
		`a:b:c:d`:              `a:b : c:d`,
		`a::b:c`:               `a :: b:c`,
		`a:*`:                  `a: *`,
		`a:*:c`:                `a: * : c`,
		`a:*:b:c`:              `a: * : b:c`,
		`a: *`:                 `a : *`,
		`$a:*`:                 `$ a : *`,
		`$a:*:c`:               `$ a : * : c`,
		`*:b`:                  `* : b`,
		`*:b:c`:                `* : b : c`,
		`*:b:c:d`:              `* : b : c:d`,
		`* :b:c`:               `* : b:c`,
		`*: b`:                 `* : b`,
		`?a:b`:                 `? a : b`,
		`?a:$b`:                `? a : $ b`,
		`?*:b:c`:               `? * : b:c`,
		`Q{u}a:1`:              `Q{u}a : 1`,
		`Q{u}a:b:c`:            `Q{u}a : b:c`,
		`Q{u}*:b:c`:            `Q{u} * : b:c`,
		`1 to 2:div`:           `1 to 2 : div`,
		`. div a:div`:          `. div a:div`,
		`. div *:div div *:b`:  `. div * : div div * : b`,
		`x as xs:integer*:b:c`: `x as xs:integer * : b:c`,
	} {
		tp, err := lex(src)
		if err != nil {
			t.Errorf("lex(%q): %v", src, err)
			continue
		}
		var got []string
		for _, tok := range (*tp)[:len(*tp)-1] {
			got = append(got, tok.text)
		}
		releaseTokens(tp)
		if s := strings.Join(got, " "); s != want {
			t.Errorf("lex(%q) = %s, want %s", src, s, want)
		}
	}
}

// TestMapEntryColon evaluates map constructors whose ':' touches the key or
// the value, the three ambiguous forms of the specification's Note included.
func TestMapEntryColon(t *testing.T) {
	tree, err := xmltree.Parse(`<r xmlns:a="urn:a"><a>A</a><b>B</b><c>C</c><a:b>AB</a:b></r>`)
	if err != nil {
		t.Fatal(err)
	}
	root := tree.Children[0]
	eval := func(expr string) (string, error) {
		p, err := Parse(expr)
		if err != nil {
			return "", err
		}
		v, err := p.Eval(&Context{Node: root, Pos: 1, Size: 1, NS: peNS{"a": "urn:a", "xs": "http://www.w3.org/2001/XMLSchema"}})
		if err != nil {
			return "", err
		}
		return ToString(v), nil
	}
	// kv shows a one-entry map as key=value.
	kv := func(m string) string {
		return `let $q := 1, $r := 2, $m := map{'a': 5} return ` +
			`map:for-each(` + m + `, function($k, $v) { string-join($k, '+') || '=' || string-join($v, '+') })`
	}
	for m, want := range map[string]string{
		`map{$q:1}`:                          "1=1",
		`map{$q:$r}`:                         "1=2",
		`map{$q :1}`:                         "1=1",
		`map{$q: 1}`:                         "1=1",
		`map{$q : $r}`:                       "1=2",
		`map{$q:'x'}`:                        "1=x",
		`map{$q:-1}`:                         "1=-1",
		`map{$q:.5}`:                         "1=0.5",
		`map{$q:(3)}`:                        "1=3",
		`map{$q:(: c :)3}`:                   "1=3",
		`map{$q: map{$r:3}(2)}`:              "1=3",
		`map{$q: b}`:                         "1=B",
		`map{$q:*[2]}`:                       "1=B",
		`map{$q:@x}`:                         "1=",
		`map{$q:./b}`:                        "1=B",
		`map{$q: Q{}b}`:                      "1=B",
		`map{b:1}`:                           "B=1",
		`map{a :b}`:                          "A=B",
		`map{a: b}`:                          "A=B",
		`map{Q{}b:1}`:                        "B=1",
		`map{Q{urn:a}*:c}`:                   "AB=C",
		`map{a:b:c}`:                         "AB=C",
		`map{a:*:c}`:                         "AB=C",
		`map{*:c:b}`:                         "C=B",
		`map{*:c:a:b}`:                       "C=AB",
		`map{a : b}`:                         "A=B",
		`map{$m?a:1}`:                        "5=1",
		`map{$m?a:b}`:                        "5=B",
		`map{$m?*:b}`:                        "5=B",
		`map{$m?*:a:b}`:                      "5=AB",
		`map{1 instance of xs:integer:2}`:    "true=2",
		`map{1 instance of xs:integer*:2}`:   "true=2",
		`map{1 instance of xs:integer*:a:b}`: "true=AB",
		`map{1 instance of element()*:a:b}`:  "false=AB",
		`map{if (1) then *:c else *:b:a:b}`:  "C=AB",
		`map{for $x in *:c return *:c:$q}`:   "C=1",
	} {
		got, err := eval(kv(m))
		if err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", m, got, err, want)
		}
	}
	for expr, want := range map[string]string{
		`let $q := 1 return map{$q: 1}($q)`: "1",
		`let $q:=1 return $q`:               "1",
		`let $a:q:=1 return $a:q`:           "1",
		`count(a:*)`:                        "1",
		`count(*:b)`:                        "2",
		`count(child::*:b)`:                 "2",
		`count(* except a:*)`:               "3",
		`count(*:b/self::a:*)`:              "1",
		`. ! *:c`:                           "C",
	} {
		if got, err := eval(expr); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", expr, got, err, want)
		}
	}
	// The longest match makes these a QName or a wildcard without a value
	// (the Note's map{a:b}), a second ':' has no meaning outside a map, and
	// Wildcard admits no whitespace (ws: explicit).
	for _, expr := range []string{
		`map{a:b}`, `map{a:*}`, `map{*:b}`, `map{$q:r}`, `map{$q:map{1:2}}`,
		`a:b:c`, `$a:b:c`, `a:`, `a:1`, `a: b`, `a: *`, `* :b`, `*: b`, `Q{u}a:b`,
		`$m?a:b`, `.?a:b`,
	} {
		if _, err := Parse(expr); err == nil {
			t.Errorf("%s was accepted", expr)
		}
	}
}
