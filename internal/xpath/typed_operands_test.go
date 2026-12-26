package xpath

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestPositionsAreAtomized checks that an array position is atomized before it is
// converted to xs:integer, in a call and in a lookup (XPath 3.1 §3.1.5.2 and
// §3.11.3.2, where the key specifier is fn:data(KS)).
func TestPositionsAreAtomized(t *testing.T) {
	specCheck(t, false, []specCase{
		{"[1](abs#1)", "!FOTY0013"},
		{"[1](map{})", "!FOTY0013"},
		{"[1]([1])", "xs:integer 1|"},
		{"[1]?(abs#1)", "!FOTY0013"},
		{"[1]?(map{})", "!FOTY0013"},
		{"[5, 6]?([2, 1])", "xs:integer 6|xs:integer 5|"},
		{"map{1: 2}?(abs#1)", "!FOTY0013"},
		{"map{'a': 2}?(['a'])", "xs:integer 2|"},
		{"map{'1': 2}?(a[1]/@k)", "xs:integer 2|"},
		{"[5, 6]?(a/@k)", "xs:integer 5|xs:integer 6|"},
		{"[5, 6](a[2]/@k)", "xs:integer 6|"},
		{"[5, 6](a[1])", "!FORG0001"},
		{"[5, 6]('1')", "!XPTY0004"},
		{"[5, 6]?('1')", "!XPTY0004"},
		{"[5, 6]?1.0", "!XPST0003"},
		{"array:get([5, 6], a[2]/@k)", "xs:integer 6|"},
	})
}

// typedElement is an element that validation gave a complex type with the given
// kind of content.
func typedElement(t *testing.T, src string, content xmltree.SchemaContent) *xmltree.Node {
	t.Helper()
	doc, err := xmltree.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	n := doc.Children[0]
	n.SetSchemaType(&xmltree.SchemaTypeName{Namespace: "urn:t", Local: "T", Complex: true, Content: content})
	return n
}

// An element whose type has element-only content has no typed value (XDM 3.1
// §6.2.2, FOTY0012), and neither has a function or a map (FOTY0013): whatever
// atomizes the one refuses the others.
func TestValuesWithoutTypedValue(t *testing.T) {
	doc, err := xmltree.Parse(`<r><b k="1"><c/></b><b k="2"/><b/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	abs := &Function{Arity: 1, Name: "f", Call: func(a []Object) (Object, error) { return a[0], nil }}
	n := typedElement(t, "<eo><c>1</c></eo>", xmltree.ContentElementOnly)
	atomizing := 0
	for _, e := range operandExprs {
		src := operandMark.ReplaceAllLiteralString(e, "$v")
		run := func(v Object) string {
			p, err := Parse(src)
			if err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			r, err := p.Eval(&Context{Node: doc, Pos: 1, Size: 1, NS: formNS, ArgStack: NewArgStack(), Resolver: rsTextOnly{}, Vars: mapVars{"v": v}})
			if err != nil {
				return tyErrCode(err)
			}
			return formText(r)
		}
		el, fn, m := run(NodeSet{n}), run(abs), run(NewMap())
		if el == "FOTY0012" {
			atomizing++
		}
		if (el == "FOTY0012") != (fn == "FOTY0013") || (el == "FOTY0012") != (m == "FOTY0013") {
			t.Errorf("%s: element-only %.60s, function %.60s, map %.60s", src, el, fn, m)
		}
	}
	if atomizing < 100 {
		t.Errorf("only %d expressions atomize their operand", atomizing)
	}
}

// F&O 3.1 §18.1: a constructor function is "$arg cast as xs:T?" of the atomized
// argument.
func TestConstructorsAtomizeTypedNodes(t *testing.T) {
	empty := typedElement(t, "<e/>", xmltree.ContentEmpty)
	only := typedElement(t, "<e><c>1</c></e>", xmltree.ContentElementOnly)
	mixed := typedElement(t, "<e>1</e>", xmltree.ContentMixed)
	for _, name := range []string{"string", "integer", "double", "decimal", "boolean", "numeric", "untypedAtomic", "anyURI", "token", "byte"} {
		p, err := Parse("xs:" + name + "($v)")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			n    *xmltree.Node
			want string
		}{{empty, ""}, {only, "!FOTY0012"}, {mixed, "one"}} {
			v, err := p.Eval(&Context{NS: formNS, ArgStack: NewArgStack(), Vars: mapVars{"v": NodeSet{c.n}}})
			got := formText(v)
			switch {
			case err != nil:
				got = "!" + tyErrCode(err)
			case len(Items(v)) == 1:
				got = "one"
			}
			if got != c.want {
				t.Errorf("xs:%s of %v content: %s, want %s", name, c.n.SchemaType().Content, got, c.want)
			}
		}
	}
}
