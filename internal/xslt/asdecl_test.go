package xslt

import (
	"reflect"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// TestEngineCoerceAsMatchesGeneral pins engine.coerceAs and coerceSupplied
// (the type's parse remembered per declaration, asDecls) to the package-level
// coerceAs (the parse looked up by its text on every binding): the same
// value and verdict for every type and value, on a cold memo, a warm one, a
// second type text on the same element and a text that does not parse.
func TestEngineCoerceAsMatchesGeneral(t *testing.T) {
	doc, err := xmltree.Parse(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:p="urn:p"><xsl:param name="a"/><xsl:param name="b"/><xsl:param name="c" xpath-default-namespace="urn:p"/></xsl:stylesheet>`)
	if err != nil {
		t.Fatal(err)
	}
	root := doc.Children[0]
	var els []*xmltree.Node
	for _, c := range root.Children {
		if c.Kind == xmltree.KindElement {
			els = append(els, c)
		}
	}
	src, err := xmltree.Parse(`<orders><order id="1"><price>2.5</price></order><p:order xmlns:p="urn:p"/></orders>`)
	if err != nil {
		t.Fatal(err)
	}
	orders := src.Children[0]
	order, porder := orders.Children[0], orders.Children[1]
	fn := &xpath.Function{Arity: 1, Call: func(a []xpath.Object) (xpath.Object, error) { return a[0], nil }}
	values := []xpath.Object{
		nil, xpath.Sequence{}, "text", 3.5, true,
		xpath.NewString("s"), xpath.NewInteger(7), xpath.NewDouble(1.5), xpath.NewUntyped("12"), xpath.NewUntyped("x"),
		xpath.NodeSet{order}, xpath.NodeSet{porder}, xpath.NodeSet{order, porder}, xpath.NodeSet{order.Children[0]}, xpath.NodeSet{order.Attrs[0]},
		xpath.Sequence{xpath.NewInteger(1), xpath.NewInteger(2)}, xpath.Sequence{xpath.NewString("a"), order},
		fn, xpath.NewMapSized(0),
	}
	types := []string{
		"xs:string", "xs:string?", "xs:string*", "xs:integer", "xs:double", "xs:decimal+", "xs:anyAtomicType*", "xs:untypedAtomic",
		"item()", "item()*", "item()+", "empty-sequence()", "node()", "node()*", "element()", "element(order)", "element(order)*",
		"element(p:order)", "element(order, xs:untyped)", "attribute(id)", "text()", "document-node()",
		"map(*)", "map(xs:string, xs:decimal)", "array(*)", "function(*)", "function(item()) as item()",
		"xs:nosuchtype", "element(", "", "node(",
	}
	for _, el := range els {
		for _, as := range types {
			eng := &engine{sheet: &Stylesheet{}}
			p := &VarDef{as: as, el: el}
			for round := 0; round < 3; round++ { // cold, warm, warm
				for _, v := range values {
					want, wantOK := coerceAs(as, v, el)
					got, ok := eng.coerceAs(as, v, el)
					if ok != wantOK || !sameCoerced(got, want) {
						t.Errorf("coerceAs(%q, %#v) round %d: got (%#v, %v), general (%#v, %v)", as, v, round, got, ok, want, wantOK)
					}
					got, ok = eng.coerceSupplied(p, nil, v)
					if ok != wantOK || !sameCoerced(got, want) {
						t.Errorf("coerceSupplied(%q, %#v) round %d: got (%#v, %v), general (%#v, %v)", as, v, round, got, ok, want, wantOK)
					}
				}
			}
			// another type text on the same element, after the memo took as
			for _, other := range []string{"xs:integer", "element(order)", "bad("} {
				for _, v := range values {
					want, wantOK := coerceAs(other, v, el)
					got, ok := eng.coerceAs(other, v, el)
					if ok != wantOK || !sameCoerced(got, want) {
						t.Errorf("coerceAs(%q after %q, %#v): got (%#v, %v), general (%#v, %v)", other, as, v, got, ok, want, wantOK)
					}
				}
			}
		}
	}
	// A nil element (a declaration with no node) takes the general path.
	eng := &engine{sheet: &Stylesheet{}}
	for _, v := range values {
		want, wantOK := coerceAs("xs:string", v, nil)
		got, ok := eng.coerceAs("xs:string", v, nil)
		if ok != wantOK || !sameCoerced(got, want) {
			t.Errorf("coerceAs(nil el, %#v): got (%#v, %v), general (%#v, %v)", v, got, ok, want, wantOK)
		}
	}
}

// sameCoerced compares two results of a coercion. A map bound to a typed
// function test comes back wrapped (XPath 3.1 §3.1.5.3): two such functions
// are the same when their signatures are and both give the same for a call.
func sameCoerced(a, b xpath.Object) bool {
	f, isF := a.(*xpath.Function)
	g, isG := b.(*xpath.Function)
	if !isF || !isG || f == g {
		return reflect.DeepEqual(a, b)
	}
	if f.Arity != g.Arity || !reflect.DeepEqual(f.Params, g.Params) || !reflect.DeepEqual(f.Ret, g.Ret) {
		return false
	}
	arg := []xpath.Object{xpath.NewString("k")}
	va, ea := f.Call(arg)
	vb, eb := g.Call(arg)
	return reflect.DeepEqual(va, vb) && (ea == nil) == (eb == nil) && (ea == nil || ea.Error() == eb.Error())
}
