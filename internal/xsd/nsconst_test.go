package xsd

import (
	"testing"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The parser hands out the XSD namespace as the constant this package compares
// with, so that the comparison is one of pointers (xmltree.XSDNS).
func TestXSDNamespaceIsTheConstant(t *testing.T) {
	doc, err := xmltree.ParseLenient11(`<x:schema xmlns:x="http://www.w3.org/2001/XMLSchema"><x:element name="a"/></x:schema>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{xmltree.XSDNS, doc.Children[0].Space(), doc.Children[0].Children[0].Space()} {
		if s != xsNS || unsafe.StringData(s) != unsafe.StringData(xsNS) {
			t.Errorf("%q is not the constant", s)
		}
	}
}
