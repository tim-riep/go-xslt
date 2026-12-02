package xpath

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestAttributeChildUnionIsNormalized checks that the union of an attribute
// step and a child step, which evalStepUnionInto builds without normalizing
// (every attribute of a node precedes every child, each list is in document
// order), is what normalize would make of it, over parsed and constructed
// trees, with and without document-order numbers, for the tests of the
// identity template and name tests.
func TestAttributeChildUnionIsNormalized(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	var gen func(d int) string
	gen = func(d int) string {
		s := "<e"
		for i, n := 0, r.Intn(4); i < n; i++ {
			s += fmt.Sprintf(` a%d="%d"`, i, r.Intn(9))
		}
		if r.Intn(3) == 0 {
			s += ` xmlns:p="urn:p" p:x="1"`
		}
		s += ">"
		for i, n := 0, r.Intn(4); i < n; i++ {
			switch r.Intn(4) {
			case 0:
				s += "text"
			case 1:
				s += "<!--c-->"
			case 2:
				s += "<?pi x?>"
			default:
				if d > 0 {
					s += gen(d - 1)
				} else {
					s += "<f/>"
				}
			}
		}
		return s + "</e>"
	}
	selects := []string{"@*|node()", "@*|*", "@a1|e", "@*|text()", "@*|comment()"}
	var parsed []*Parsed
	for _, sel := range selects {
		p, err := Parse(sel)
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, p)
	}
	nsr := peNS{"p": "urn:p"}
	checked := 0
	for i := 0; i < 300; i++ {
		doc, err := xmltree.Parse(gen(2))
		if err != nil {
			t.Fatal(err)
		}
		// Once numbered (as a parsed document is) and once not (as a tree
		// the engine constructs): docOrderBefore takes both branches.
		for _, numbered := range []bool{true, false} {
			if !numbered {
				var strip func(n *xmltree.Node)
				strip = func(n *xmltree.Node) {
					xmltree.SetOrder(n, 0, 0)
					for _, a := range n.Attrs {
						xmltree.SetOrder(a, 0, 0)
					}
					for _, c := range n.Children {
						strip(c)
					}
				}
				strip(doc)
			}
			var walk func(n *xmltree.Node)
			walk = func(n *xmltree.Node) {
				for _, p := range parsed {
					u := p.root.(*UnionExpr)
					ls, rs := unionStep(u.L), unionStep(u.R)
					if ls == nil || rs == nil {
						t.Fatalf("%s is not a union of two steps", p.text)
					}
					ctx := &Context{Node: n, NS: nsr}
					got, err := evalStepUnionInto(ls, rs, ctx, nil)
					if err != nil {
						t.Fatal(err)
					}
					want := append(NodeSet(nil), got...).normalize()
					if len(got) != len(want) {
						t.Fatalf("%s: %d nodes, normalized %d", p.text, len(got), len(want))
					}
					for j := range got {
						if got[j] != want[j] {
							t.Fatalf("%s: node %d differs from the normalized union", p.text, j)
						}
					}
					checked++
				}
				for _, c := range n.Children {
					walk(c)
				}
			}
			walk(doc)
		}
	}
	t.Logf("%d unions checked", checked)
}
