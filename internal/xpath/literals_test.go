package xpath

import (
	"fmt"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A list of literals is one value for all evaluations, and index-of finds a string in
// a short list: both must say what the general way says of the same list written so
// that it is no list of literals.
func TestLiteralLists(t *testing.T) {
	doc, err := xmltree.Parse(`<r><a k="b">b</a><a k="d">x</a><a k="2">2</a></r>`)
	if err != nil {
		t.Fatal(err)
	}
	lists := []string{"'a', 'b', 'c'", "'b', 'b'", "1, 2, 3", "'a', 1, 'b'", "1.5, 2e0, 'b'", "'', 'x'"}
	for _, l := range lists {
		plain := "(" + l + ")"
		general := "(" + l + ", ())"
		for _, form := range []string{"%s", "count(%s)", "%s[2]", "reverse(%s)", "index-of(%s, 'b')", "index-of(%s, 2)", "index-of(%s, xs:untypedAtomic('b'))",
			"index-of(%s, /r/a[1])", "index-of(%s, /r/a[3]/@k)", "index-of(%s, ())", "index-of(%s, ('a', 'b'))", "index-of(%s, xs:anyURI('b'))", "fn:index-of(%s, 'c')",
			"/r/a[1] = %s", "/r/a/@k = %s", "/r/a != %s", "/r/b = %s", "'b' = %s", "%s = 'b'", "%s = /r/a", "'b' != %s", "2 = %s", "%s instance of xs:string+",
			"for $x in /r/a return $x = %s", "sort(%s)", "string-join(%s, '-')", "(%s, 'z')", "for $x in (1, 2) return %s ! ($x, .)", "insert-before(%s, 2, 'n')", "max(%s)", "distinct-values((%s, %[1]s))"} {
			eval := func(list string) string {
				p, err := Parse(fmt.Sprintf(form, list))
				if err != nil {
					t.Fatal(err)
				}
				out := ""
				for range 3 {
					v, err := p.Eval(&Context{Node: doc, ArgStack: &ArgStack{}, NS: mapNS{"fn": nsFn, "xs": "http://www.w3.org/2001/XMLSchema"}})
					if err != nil {
						out += "error;"
						continue
					}
					for _, it := range Items(v) {
						at, _ := itemAtomType(it)
						out += fmt.Sprintf("%v %s,", at, ToString(it))
					}
					out += ";"
				}
				return out
			}
			if got, want := eval(plain), eval(general); got != want {
				t.Errorf(form+": %s, want %s", l, got, want)
			}
		}
	}
}
