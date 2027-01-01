package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestNameIndexMatchesWalk asks one document for //name and //@name so often that
// the lists are made, and compares each answer with the walk over the tree.
func TestNameIndexMatchesWalk(t *testing.T) {
	const src = `<r xmlns:p="urn:p" xmlns:q="urn:q" id="0" p:id="p0"><id id="1"><p:id q:id="2" id="3"/>text<!--c--><?id x?></id>` +
		`<q:x xmlns:p="urn:q" p:id="4"><id/><r id="5"><p:x/></r></q:x><p:id>a</p:id></r>`
	doc, err := xmltree.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	ns := plainNS{"p": "urn:p", "q": "urn:q"}
	var exprs []string
	for _, path := range []string{"//", "/r//", ".//", "//r//", "/descendant::", "//id/", "//*//"} {
		for _, name := range []string{"id", "r", "x", "none", "p:id", "q:id", "p:x", "q:x", "*", "p:*", "*:id"} {
			exprs = append(exprs, path+name, "exists("+path+name+")", "count("+path+name+")", "("+path+name+")[2]", path+name+"[1]", path+name+"/..")
			if path != "/descendant::" {
				exprs = append(exprs, path+"@"+name, "exists("+path+"@"+name+")", "count("+path+"@"+name+")", path+"@"+name+"/..", path+"@"+name+"[. > 2]")
			}
		}
	}
	args := NewArgStack()
	for round := range 2 {
		for _, src := range exprs {
			p, err := Parse(src)
			if err != nil {
				t.Fatal(src, err)
			}
			got, gerr := p.Eval(&Context{Node: doc, Pos: 1, Size: 1, NS: ns, ArgStack: args})
			disableLazy = true
			q, _ := Parse(src)
			want, werr := q.Eval(&Context{Node: doc, Pos: 1, Size: 1, NS: ns})
			disableLazy = false
			if (gerr != nil) != (werr != nil) {
				t.Fatalf("%s: %v, by walking %v", src, gerr, werr)
			}
			g, w := Items(got), Items(want)
			same := len(g) == len(w)
			for i := 0; same && i < len(g); i++ {
				if n, ok := w[i].(*xmltree.Node); ok {
					same = g[i] == n
				} else {
					same = ToString(FromItems(g[i:i+1])) == ToString(FromItems(w[i:i+1]))
				}
			}
			if !same {
				t.Fatalf("round %d: %s gives %d items, by walking %d", round, src, len(g), len(w))
			}
		}
	}
	if args.names.ids == nil {
		t.Fatal("the lists were not made")
	}
	// Another document has lists of its own.
	other, _ := xmltree.Parse(`<r><id/></r>`)
	p, _ := Parse("count(//id)")
	if got, _ := p.Eval(&Context{Node: other, Pos: 1, Size: 1, ArgStack: args}); ToString(got) != "1" {
		t.Fatalf("//id of another document: %s", ToString(got))
	}
}
