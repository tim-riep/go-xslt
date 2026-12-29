package xpath

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestGenerateIDFormat pins the spelling of generate-id(): "d", the
// number of the tree in the run, "n", the order (and "ns" and the prefix for a
// namespace node); a context without a run has the address of the root instead.
func TestGenerateIDFormat(t *testing.T) {
	doc, err := xmltree.Parse(`<a xmlns:p="u" x="1"><b>t</b><!--c--></a>`)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []*xmltree.Node
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		nodes = append(nodes, n)
		nodes = append(nodes, n.Attrs...)
		nodes = append(nodes, n.NSDecls()...)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	nodes = append(nodes, xmltree.NewElement(xmltree.Name{Local: "loose"}))
	ctx := &Context{ArgStack: NewArgStack()}
	for i, n := range nodes {
		tail := "n" + strconv.Itoa(n.Order())
		if n.Kind == xmltree.KindNamespace {
			tail += "ns" + n.Local()
		}
		tree := 1
		if i == len(nodes)-1 {
			tree = 2
		}
		for c, want := range map[*Context]string{ctx: fmt.Sprint("d", tree), {}: fmt.Sprintf("dt%p", n.Root())} {
			got, err := fnGenerateID(c, []Object{NodeSet{n}})
			if err != nil {
				t.Fatal(err)
			}
			if s := ToString(got); s != want+tail {
				t.Errorf("generate-id = %q, want %q", s, want+tail)
			}
		}
	}
}
