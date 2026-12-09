package xslt

import (
	"strings"
	"testing"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestXSLTNamespaceIsTheConstant pins the contract behind every
// `el.Name.Space == NS` of the compiler: the readers bind a declaration of
// the XSLT namespace to xmltree.XSLTNS itself, and that constant is the
// same string data as this package's NS, so the comparison is the string
// equality's pointer test rather than a comparison of the bytes.
func TestXSLTNamespaceIsTheConstant(t *testing.T) {
	if NS != xmltree.XSLTNS {
		t.Fatalf("NS %q differs from xmltree.XSLTNS %q", NS, xmltree.XSLTNS)
	}
	if unsafe.StringData(NS) != unsafe.StringData(xmltree.XSLTNS) {
		t.Fatalf("NS and xmltree.XSLTNS are not the same string data")
	}
	src := `<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0">` +
		`<xsl:template match="/"><out xmlns="http://www.w3.org/1999/XSL/Transform" xsl:use-attribute-sets=""/></xsl:template></xsl:stylesheet>`
	doc, err := xmltree.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	root := doc.Children[0]
	tmpl := root.Children[0]
	out := tmpl.Children[0]
	for _, n := range []*xmltree.Node{root, tmpl, out, out.Attrs[0]} {
		if n.Name.Space != NS {
			t.Fatalf("%s: namespace %q", n.Name.Local, n.Name.Space)
		}
		if unsafe.StringData(n.Name.Space) != unsafe.StringData(NS) {
			t.Fatalf("%s: Name.Space is a copy of the source, not the constant", n.Name.Local)
		}
	}
	for _, d := range root.NSDecls() {
		if d.Value == NS && unsafe.StringData(d.Value) != unsafe.StringData(NS) {
			t.Fatalf("namespace node %q: Value is a copy of the source", d.Name.Local)
		}
	}
	// The streaming reader hands out the same string.
	sr, err := xmltree.NewStreamReader(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	for {
		ev, err := sr.Advance()
		if err != nil {
			t.Fatal(err)
		}
		if ev.Node == nil {
			break
		}
		if ev.Kind == xmltree.StreamEnter && ev.Node.Name.Space == NS {
			if unsafe.StringData(ev.Node.Name.Space) != unsafe.StringData(NS) {
				t.Fatalf("streamed %s: Name.Space is a copy of the window", ev.Node.Name.Local)
			}
			break
		}
	}

}
