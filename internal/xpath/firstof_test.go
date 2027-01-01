package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// (A, B)[1] evaluates no more than it needs and gives what the whole sequence would.
func TestFirstOfSequence(t *testing.T) {
	doc, err := xmltree.Parse(`<r a="1"><b>x</b><b>y</b><c><b>z</b></c></r>`)
	if err != nil {
		t.Fatal(err)
	}
	parts := []string{"()", "1", "'s'", "b", "@a", "@none", "//b", "c/b", "none", "[1, 2]", "map{1: 2}", "(2, 3)", "(//b)[2]", "(none, ())", "(b[2], b[1])", "1 to 0", "text()",
		"b/string()", "b[. = 'y']", "function() { 1 }", "reverse(b)", "c | b[1]"}
	for _, a := range parts {
		for _, b := range parts {
			for _, c := range []string{"", ", 'last'"} {
				run := func(e string, stack *ArgStack) string {
					p, err := Parse(e)
					if err != nil {
						t.Fatal(e, err)
					}
					v, err := p.Eval(&Context{Node: doc.Children[0], Pos: 1, Size: 1, ArgStack: stack, NS: mapNS{"map": nsMap}})
					if err != nil {
						return "error " + err.Error()
					}
					if s, ok := v.(string); ok {
						v = NewString(s) // the same value
					}
					return singleShow(v)
				}
				short, long := "("+a+", "+b+c+")[1]", "for $s in [("+a+", "+b+c+")] return $s?1[position() = 1]"
				if g, w := run(short, new(ArgStack)), run(long, nil); g != w {
					t.Errorf("%s = %s, want %s", short, g, w)
				}
				if g, w := run("string-join("+short+" ! 'i')", nil), run("string-join(("+long+") ! 'i')", nil); g != w {
					t.Errorf("%s has %s, want %s", short, g, w)
				}
			}
		}
	}
	p, _ := Parse("(@a, error())[1]")
	if v, err := p.Eval(&Context{Node: doc.Children[0], Pos: 1, Size: 1}); err != nil || ToString(v) != "1" {
		t.Error(v, err)
	}
}
