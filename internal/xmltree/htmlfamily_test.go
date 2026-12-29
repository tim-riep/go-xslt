package xmltree

import (
	"math/rand"
	"strings"
	"testing"
)

// TestSerializedNamesSurvive: what a method that writes XML gives for a tree is
// well-formed and has the names of the tree, also where HTML 5 has the
// namespaces of XHTML, SVG and MathML written without a prefix (Serialization
// 3.1 §6.1.2): an element with a default namespace of its own got two xmlns.
func TestSerializedNamesSurvive(t *testing.T) {
	uris := []string{"http://www.w3.org/1999/xhtml", "http://www.w3.org/2000/svg", "http://www.w3.org/1998/Math/MathML", "urn:a", "urn:b"}
	r := rand.New(rand.NewSource(1))
	var write func(b *strings.Builder, depth int, scope map[string]string)
	write = func(b *strings.Builder, depth int, scope map[string]string) {
		in := map[string]string{}
		for p, u := range scope {
			in[p] = u
		}
		decls := ""
		for _, p := range []string{"", "p", "q"} {
			if r.Intn(3) > 0 {
				continue
			}
			u := uris[r.Intn(len(uris))]
			if p == "" {
				if r.Intn(4) == 0 {
					u = ""
				}
				decls += ` xmlns="` + u + `"`
			} else {
				decls += ` xmlns:` + p + `="` + u + `"`
			}
			in[p] = u
		}
		name := func() string {
			for {
				if p := []string{"", "p", "q"}[r.Intn(3)]; p == "" {
					return "e"
				} else if in[p] != "" {
					return p + ":e"
				}
			}
		}
		n, attr := name(), ""
		if a := name(); a != "e" {
			attr = " " + a[:2] + `a="1"`
		}
		b.WriteString("<" + n + decls + attr + ">")
		for range r.Intn(3) {
			if depth < 5 {
				write(b, depth+1, in)
			}
		}
		b.WriteString("</" + n + ">")
	}
	var names func(b *strings.Builder, n *Node)
	names = func(b *strings.Builder, n *Node) {
		b.WriteString("(" + n.Space() + "|" + n.Local())
		for _, a := range n.Attrs {
			b.WriteString("@" + a.Space() + "|" + a.Local())
		}
		for _, c := range n.Children {
			names(b, c)
		}
		b.WriteString(")")
	}
	for i := 0; i < 3000; i++ {
		var src strings.Builder
		write(&src, 0, map[string]string{})
		doc, err := Parse(src.String())
		if err != nil {
			t.Fatal(err)
		}
		// A part of the tree is written with the namespaces above it.
		top := doc.Children[0]
		for r.Intn(3) == 0 && len(top.Children) > 0 {
			top = top.Children[0]
		}
		for _, o := range []SerializeOptions{{Method: "xml"}, {Method: "xhtml"}, {Method: "xhtml", HTMLVersion: "5.0"}, {Method: "xml", Indent: true}} {
			out := Serialize(top, o)
			back, err := Parse(out)
			if err != nil {
				t.Fatalf("%s %s: %v\n%s\n%s", o.Method, o.HTMLVersion, err, src.String(), out)
			}
			var want, got strings.Builder
			names(&want, top)
			for _, c := range back.Children {
				if c.Kind == KindElement {
					names(&got, c)
				}
			}
			if o.Indent {
				continue
			}
			if want.String() != got.String() {
				t.Fatalf("%s %s: names changed\n%s\n%s", o.Method, o.HTMLVersion, src.String(), out)
			}
		}
	}
}
