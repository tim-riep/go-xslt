package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestKindTestsByTypeAnnotation: element(*, T) and attribute(*, T) match a node
// whose type annotation is T or derives from it (XPath 3.1 §2.5.5.3, §2.5.5.5).
// xs:untyped, the annotation of an element nothing validated, derives from
// xs:anyType only, and a list type not from xs:anyAtomicType (XDM 3.1 §2.7.1).
func TestKindTestsByTypeAnnotation(t *testing.T) {
	doc, err := xmltree.Parse(`<r a="1"><untyped/><int>1</int><list>1 2</list><complex/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	r := doc.Children[0]
	xs := func(l string, complex bool) *xmltree.SchemaTypeName {
		return &xmltree.SchemaTypeName{Namespace: nsXS, Local: l, Complex: complex}
	}
	r.Children[1].SetTypeAnno(int32(XSinteger))
	r.Children[1].SetSchemaType(xs("integer", false))
	r.Children[2].SetTypeAnno(int32(XSnmtoken))
	r.Children[2].SetListTyped(true)
	r.Children[2].SetSchemaType(xs("NMTOKENS", false))
	r.Children[3].SetSchemaType(&xmltree.SchemaTypeName{Namespace: "urn:t", Local: "c", Complex: true})
	for _, c := range []struct{ expr, want string }{
		{`*[self::element(*, xs:anyType)]`, "untyped int list complex"},
		{`*[self::element(*, xs:untyped)]`, "untyped"},
		{`*[self::element(*, xs:anySimpleType)]`, "int list"},
		{`*[self::element(*, xs:anyAtomicType)]`, "int"},
		{`*[self::element(*, xs:untypedAtomic)]`, ""},
		{`*[self::element(*, xs:decimal)]`, "int"},
		{`*[self::element(*, xs:integer)]`, "int"},
		{`*[self::element(*, xs:long)]`, ""},
		{`*[self::element(*, xs:NMTOKEN)]`, ""},
		{`*[self::element(*, xs:NMTOKENS)]`, "list"},
		{`@attribute(*, xs:anySimpleType)`, "a"},
		{`@attribute(*, xs:anyAtomicType)`, "a"},
		{`@attribute(*, xs:untypedAtomic)`, "a"},
		{`@attribute(*, xs:untyped)`, ""},
		{`@attribute(*, xs:integer)`, ""},
	} {
		p, err := Parse(`string-join((` + c.expr + `)/name(), ' ')`)
		if err != nil {
			t.Errorf("%s: %v", c.expr, err)
			continue
		}
		v, err := p.Eval(&Context{Node: r, Pos: 1, Size: 1})
		if got := ToString(v); err != nil || got != c.want {
			t.Errorf("%s = %q, %v; want %q", c.expr, got, err, c.want)
		}
	}
}
