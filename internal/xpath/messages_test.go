package xpath

import (
	"slices"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Syntax errors say what is wrong and where.
func TestSyntaxErrorPlaces(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`let $a = 1 return $a`, `expected ":=", got "=" at character 8`},
		{`if (a) then b`, `expected 'else', got the end of the expression`},
		{`(1, 2 3)`, `got "3" at character 7`},
		{`'äöü' = ('x' 'y')`, `got "y" at character 15`},
		{`a b`, `unexpected "b" at character 3 behind the expression`},
		{`1 = 2 = 3`, `unexpected "=" at character 7 behind the expression`},
		{`a[b)`, `got ")" at character 4`},
		{`for $x of y return 1`, `got "of" at character 8`},
		{`(: = :) let $a = 1 return 2`, `got "="`},
	} {
		_, err := Parse(c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "XPST0003") {
			t.Errorf("%s: %v, want %s", c.src, err, c.want)
		}
	}
	if _, err := Parse(`(: = :) let $a = 1 return 2`); strings.Contains(err.Error(), "character") {
		t.Errorf("a place behind a comment: %v", err)
	}
}

func TestDescribeValue(t *testing.T) {
	doc, err := xmltree.Parse(`<p:r xmlns:p="urn:p" k="v"><e/><f>text</f><!--c--><?pi x?></p:r>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ expr, want string }{
		{`()`, `the empty sequence`},
		{`1`, `xs:integer "1"`},
		{`1.50`, `xs:decimal "1.5"`},
		{`'a"b'`, `xs:string "a\"b"`},
		{`true()`, `xs:boolean "true"`},
		{`xs:date('2024-01-01')`, `xs:date "2024-01-01"`},
		{`string-join((1 to 30) ! 'ä')`, `xs:string "` + strings.Repeat("ä", 20) + `"…`},
		{`(1, 'a')`, `a sequence of 2 items starting with xs:integer "1"`},
		{`/`, `a document node`},
		{`/*`, `the element p:r`},
		{`/*/e`, `the empty element e`},
		{`/*/f`, `the element f with "text"`},
		{`/*/f/text()`, `the text node "text"`},
		{`/*/@k`, `the attribute k with "v"`},
		{`/*/comment()`, `a comment`},
		{`/*/processing-instruction()`, `the processing instruction pi`},
		{`/*/namespace::p`, `a namespace node`},
		{`map{}`, `a map`},
		{`[1]`, `an array`},
		{`count#1`, `a function item`},
	} {
		p, err := Parse(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Eval(&Context{Node: doc})
		if err != nil {
			t.Fatal(err)
		}
		if got := DescribeValue(v); got != c.want {
			t.Errorf("%s: %s, want %s", c.expr, got, c.want)
		}
	}
	if got := DescribeValue("x"); got != `xs:string "x"` {
		t.Error(got)
	}
	if got := DescribeValue(float64(2)); got != `xs:double "2"` {
		t.Error(got)
	}
	if got := DescribeValue(false); got != `xs:boolean "false"` {
		t.Error(got)
	}
}

func TestDidYouMean(t *testing.T) {
	names := []string{"select", "separator", "disable-output-escaping", "substring", "sum", "a"}
	for name, want := range map[string]string{
		"selct": "select", "slecet": "select", "Select": "select", "seperator": "separator", "subsrting": "substring",
		"su": "sum", "nothing": "", "x": "", "select": "", strings.Repeat("a", 61): "",
	} {
		if want != "" {
			want = ` (did you mean "` + want + `"?)`
		}
		if got := DidYouMean(name, slices.Values(names)); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	for _, c := range [][2]string{{"ab", "ba"}, {"abc", "ab"}, {"", "a"}, {"kitten", "sitten"}} {
		if d := editDistance(c[0], c[1], 9); d != 1 {
			t.Errorf("%q to %q: %d", c[0], c[1], d)
		}
	}
	if d := editDistance("kitten", "sitting", 9); d != 3 {
		t.Error(d)
	}
}

func TestNoSuchFunction(t *testing.T) {
	more, err := NewSigCatalog("fn:current-group() as item()*\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		u    NameUse
		uri  string
		want string
	}{
		{NameUse{Local: "cuont", Arity: 1}, nsFn, `there is no function cuont() (did you mean "count"?)`},
		{NameUse{Local: "curent-group"}, nsFn, `there is no function curent-group() (did you mean "current-group"?)`},
		{NameUse{Local: "current-group", Arity: 1}, nsFn, `does not accept 1 argument, it takes 0`},
		{NameUse{Prefix: "xs", Local: "integr", Arity: 1}, nsXS, `there is no function xs:integr() (did you mean "integer"?)`},
		{NameUse{Prefix: "xs", Local: "integer", Arity: 2}, nsXS, `it takes 1`},
		{NameUse{Local: "substring", Arity: 1}, nsFn, `it takes 2 or 3`},
		{NameUse{Local: "concat", Arity: 1}, nsFn, `it takes 2 or more`},
	} {
		if err := NoSuchFunction(c.u, c.uri, more); !strings.HasPrefix(err.Error(), "err:XPST0017: ") || !strings.HasSuffix(err.Error(), c.want) {
			t.Errorf("%v, want %s", err, c.want)
		}
	}
}

// An error has ONE code, the one of what failed, and names the operator as it
// is written.
func TestErrorCodesStandOnce(t *testing.T) {
	doc, err := xmltree.Parse(`<a><b>five</b><c>99999999999999999999-01-01</c></a>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ expr, want string }{
		{`/a/b = 1`, `err:FORG0001: invalid xs:double "five"`},
		{`1 = (/a/b, 2)`, `err:FORG0001: invalid xs:double "five"`},
		{`max((/a/b, 1))`, `err:FORG0001: invalid xs:double "five"`},
		{`/a/b = current-date()`, `err:FORG0001: invalid xs:date "five"`},
		{`/a/c = current-date()`, `err:FODT0001: year`}, // a date, beyond what is supported
		{`current-date() = /a/c`, `err:FODT0001: year`},
		{`true() eq 1`, `err:XPTY0004: xs:boolean and xs:integer are not comparable with eq`},
		{`true() = 1`, `err:XPTY0004: xs:boolean and xs:integer are not comparable with =`},
	} {
		p, err := Parse(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Eval(&Context{Node: doc, Pos: 1, Size: 1})
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%s: %v, want %s", c.expr, err, c.want)
		}
	}
}
