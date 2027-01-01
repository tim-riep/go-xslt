package xpath

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestDistinctPlainNodes compares distinct-values of nodes with that of their
// atomized values, and of mixed values with the comparison of every pair.
func TestDistinctPlainNodes(t *testing.T) {
	var b strings.Builder
	b.WriteString("<r>")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "<v k='%d'>%s</v>", i*7%53, strings.Repeat("x", i*5%17))
	}
	b.WriteString("</r>")
	doc, err := xmltree.Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{"//v", "//v/@k", "(//v, //v/@k)", "//v[position() < 5]", "//none"} {
		for _, form := range [][2]string{
			{"distinct-values(%s)", "distinct-values(for $n in %s return data($n))"},
			{"count(distinct-values(%s))", "for $s in [data(%s)] return count(for $i in 1 to count($s?*) return $s?*[$i][not($s?*[position() < $i] = .)])"},
			{"distinct-values((data(%s), 1 to 40, 'x', xs:anyURI('xx'), 3.0, 3e0, xs:float('NaN'), number('x')))",
				"for $s in [(data(%s), 1 to 40, 'x', xs:anyURI('xx'), 3.0, 3e0, xs:float('NaN'), number('x'))] return for $i in 1 to count($s?*) return $s?*[$i][every $o in $s?*[position() < $i] satisfies not(deep-equal(($o, .)[1][. instance of xs:untypedAtomic] ! string(.), .) or deep-equal($o, .))]"},
		} {
			var out [2]string
			for i, f := range form {
				p, err := Parse(fmt.Sprintf(f, src))
				if err != nil {
					t.Fatal(err)
				}
				v, err := p.Eval(&Context{Node: doc, Pos: 1, Size: 1})
				if err != nil {
					t.Fatal(f, err)
				}
				for _, it := range Items(v) {
					out[i] += ToString(it) + ";"
				}
			}
			if out[0] != out[1] {
				t.Errorf("%s of %s:\n%s\n%s", form[0], src, out[0], out[1])
			}
		}
	}
}
