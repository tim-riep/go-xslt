package xsd

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The types of the value-constraint tests: mixed content and what xsi:type
// can put in its place.
const vcTypes = `
  <xs:complexType name="mixed" mixed="true"><xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence></xs:complexType>
  <xs:complexType name="only"><xs:complexContent><xs:restriction base="mixed"><xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>
  <xs:complexType name="empty"><xs:complexContent><xs:restriction base="mixed"/></xs:complexContent></xs:complexType>
  <xs:complexType name="same" mixed="true"><xs:complexContent><xs:restriction base="mixed"><xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>
  <xs:complexType name="ext" mixed="true"><xs:complexContent><xs:extension base="mixed"><xs:attribute name="k"/></xs:extension></xs:complexContent></xs:complexType>
  <xs:complexType name="needs" mixed="true"><xs:complexContent><xs:restriction base="mixed"><xs:sequence><xs:element name="a"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>
  <xs:complexType name="simple"><xs:simpleContent><xs:restriction base="mixed"><xs:simpleType><xs:restriction base="xs:string"/></xs:simpleType></xs:restriction></xs:simpleContent></xs:complexType>
  <xs:complexType name="number"><xs:simpleContent><xs:restriction base="mixed"><xs:simpleType><xs:restriction base="xs:int"/></xs:simpleType></xs:restriction></xs:simpleContent></xs:complexType>
  <xs:simpleType name="short"><xs:restriction base="xs:string"><xs:maxLength value="2"/></xs:restriction></xs:simpleType>`

// TestValueConstraintInstanceType: a value constraint that supplies the
// content must be a valid default for a type given by xsi:type (cvc-elt 5.1.1,
// Element Default Valid (Immediate): 1.0 §3.3.6, 1.1 §3.3.6.2).
func TestValueConstraintInstanceType(t *testing.T) {
	const invalid = "cvc-elt.5.1.1"
	typed := func(name, typ, content string) string {
		return "<" + name + wsXSI + ` xmlns:xs="http://www.w3.org/2001/XMLSchema" xsi:type="` + typ + `">` + content + "</" + name + ">"
	}
	cases := []wsCase{
		// Nilled: the constraint does not apply.
		{`<mn` + wsXSI + ` xsi:type="only" xsi:nil="true"/>`, ""},
		{typed("mn", "only", ""), invalid},
		// Simple types: the value has to be valid for the actual type, and is
		// not normalized for it.
		{typed("s", "short", ""), "cvc-"}, {typed("s", "short", "xy"), ""}, {typed("s2", "short", ""), ""},
		{typed("sp", "xs:token", ""), invalid}, {typed("sp", "xs:string", ""), ""}, {typed("sp", "xs:token", " y "), ""},
		{typed("dec", "xs:int", ""), ""}, {typed("dec", "xs:int", "7"), ""},
		{typed("any", "xs:int", ""), "cvc-"}, {typed("any", "xs:string", ""), ""}, {typed("any", "xs:anyType", ""), ""},
		{typed("any", "only", ""), invalid},
	}
	for _, n := range []string{"m", "md"} { // fixed, default
		cases = append(cases,
			wsCase{"<" + n + "/>", ""}, wsCase{typed(n, "mixed", ""), ""}, wsCase{typed(n, "same", ""), ""}, wsCase{typed(n, "ext", ""), ""},
			wsCase{typed(n, "only", ""), invalid}, wsCase{typed(n, "only", "<!-- --><?p ?>"), invalid}, wsCase{typed(n, "empty", ""), invalid},
			wsCase{typed(n, "simple", ""), ""}, wsCase{typed(n, "number", ""), "cvc-"},
			// Mixed, but the particle is not emptiable: the content model says so.
			wsCase{typed(n, "needs", ""), "cvc-complex-type.2.4"})
	}
	// With children of its own the element is what is validated.
	cases = append(cases, wsCase{typed("md", "only", "<a/>"), ""}, wsCase{typed("md", "only", " "), ""},
		wsCase{typed("md", "needs", "<a/>"), ""}, wsCase{typed("md", "number", "5"), ""}, wsCase{typed("free", "only", ""), ""})
	wsCheck(t, vcTypes+`
  <xs:element name="m" type="mixed" fixed="x"/>
  <xs:element name="md" type="mixed" default="x"/>
  <xs:element name="mn" type="mixed" default="x" nillable="true"/>
  <xs:element name="free" type="mixed"/>
  <xs:element name="s" type="xs:string" default="xyz"/>
  <xs:element name="s2" type="xs:string" default="xy"/>
  <xs:element name="sp" type="xs:string" default=" x "/>
  <xs:element name="dec" type="xs:decimal" default=" 5 "/>
  <xs:element name="any" default="x"/>`, cases)
}

// TestFixedElementChildren: under a fixed value constraint an element has no
// element children, whatever its type (cvc-elt 5.2.2.1).
func TestFixedElementChildren(t *testing.T) {
	const invalid = "cvc-elt.5.2.2.1"
	only := func(name, content string) string {
		return "<" + name + wsXSI + ` xsi:type="only">` + content + "</" + name + ">"
	}
	wsCheck(t, vcTypes+`
  <xs:element name="m" type="mixed" fixed="x"/>
  <xs:element name="md" type="mixed" default="x"/>
  <xs:element name="free" type="mixed"/>`, []wsCase{
		{only("m", "<a/>"), invalid}, {only("m", " <a/> "), invalid}, {"<m><a/></m>", invalid}, {"<m>x<a/></m>", invalid},
		{only("m", " "), ""}, {"<m>x</m>", ""}, {only("md", "<a/>"), ""}, {"<md><a/></md>", ""}, {only("free", "<a/>"), ""},
	})
}

// check11 is wsCheck for XSD 1.1 alone, through Validate and ValidateNode.
func check11(t *testing.T, schema string, cases []wsCase) {
	t.Helper()
	s, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">` + schema + `</xs:schema>`}, "", Version11)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		res, err := s.Validate(c.inst)
		if err != nil {
			t.Fatalf("%q: %v", c.inst, err)
		}
		if res.Valid != (c.rule == "") || !res.Valid && !strings.Contains(res.Errors[0].Code, c.rule) {
			t.Errorf("%q: valid=%v %v, want rule %q", c.inst, res.Valid, res.Errors, c.rule)
		}
		doc, err := xmltree.Parse(c.inst)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateNode(doc, NodeValidateOptions{Strict: true, Document: true}); (err == nil) != (c.rule == "") {
			t.Errorf("ValidateNode %q: %v, want rule %q", c.inst, err, c.rule)
		}
	}
}

// TestValueConstraintTypeAlternative: a type alternative is not an
// "instance-specified type definition", so 5.1.1 does not apply to it;
// 5.2.2.1 does.
func TestValueConstraintTypeAlternative(t *testing.T) {
	check11(t, vcTypes+`
  <xs:element name="m" type="mixedk" fixed="x"><xs:alternative test="@k" type="onlyk"/></xs:element>
  <xs:complexType name="mixedk" mixed="true"><xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence><xs:attribute name="k"/></xs:complexType>
  <xs:complexType name="onlyk"><xs:complexContent><xs:restriction base="mixedk"><xs:sequence><xs:element name="a" minOccurs="0"/></xs:sequence></xs:restriction></xs:complexContent></xs:complexType>`,
		[]wsCase{{`<m/>`, ""}, {`<m k=""/>`, ""}, {`<m k=""><a/></m>`, "cvc-elt.5.2.2.1"}})
}

// TestAssertSuppliedContent: an element that takes its value constraint's
// value has it as $value (§3.13.4.1 clause 2.3.1) and, in the data model an
// assertion is evaluated against, as a text node (clause 1.3; XDM §6.2.4).
func TestAssertSuppliedContent(t *testing.T) {
	el := func(name, constraint, base string, tests ...string) string {
		out := `<xs:element name="` + name + `" ` + constraint + `><xs:complexType><xs:simpleContent><xs:extension base="` + base + `"><xs:attribute name="k"/>`
		for _, x := range tests {
			out += `<xs:assert test="` + x + `"/>`
		}
		return out + `</xs:extension></xs:simpleContent></xs:complexType></xs:element>`
	}
	const rule = "cvc-assertion"
	check11(t, `
  <xs:simpleType name="ints"><xs:list itemType="xs:int"/></xs:simpleType>
  <xs:simpleType name="intOrName"><xs:union memberTypes="xs:int xs:NCName"/></xs:simpleType>`+
		el("d", `default="5"`, "xs:int", "$value = 5", "$value instance of xs:integer")+
		el("f", `fixed="5"`, "xs:int", "$value = 5")+
		el("no", `default="6"`, "xs:int", "$value = 5")+
		el("ws", `default=" 5 "`, "xs:int", "$value = 5", "string(.) = '5'")+
		el("list", `default="1 2 3"`, "ints", "count($value) = 3", "sum($value) = 6")+
		el("union", `default="5"`, "intOrName", "$value + 1 = 6")+
		el("dot", `default="5"`, "xs:int", ". = '5'", "string(.) = '5'", "count(node()) = 1", "text() = '5'", "data(.) instance of xs:untypedAtomic")+
		el("none", ``, "xs:string", "$value = ''", "empty(node())")+
		el("zero", `default=""`, "xs:string", "$value = ''", "empty(node())")+`
  <xs:element name="mix" default="x"><xs:complexType mixed="true"><xs:sequence/><xs:assert test="empty($value)"/></xs:complexType></xs:element>
  <xs:element name="p"><xs:complexType><xs:sequence>
    <xs:element name="n" type="xs:int" default="5" maxOccurs="9"/>
    <xs:element name="u" type="intOrName" default="7" minOccurs="0"/>
    <xs:element name="l" type="ints" default="1 2" minOccurs="0"/>
    <xs:element name="z" type="xs:string" nillable="true" default="q" minOccurs="0"/>
    <xs:element name="e" type="xs:string" minOccurs="0"/>
  </xs:sequence><xs:attribute name="sum" type="xs:int"/>
    <xs:assert test="sum(n) = @sum"/>
    <xs:assert test="every $n in n satisfies data($n) instance of xs:integer and count($n/text()) = 1"/>
    <xs:assert test="every $u in u satisfies $u + 1 = 8"/>
    <xs:assert test="every $l in l satisfies count(data($l)) = 2"/>
    <xs:assert test="every $z in z satisfies string($z) = (if ($z/@*) then '' else 'q')"/>
    <xs:assert test="empty(e/node())"/>
    <xs:assert test="every $n in n satisfies $n &lt;&lt; $n/text() and (every $m in $n/following-sibling::* satisfies $n/text() &lt;&lt; $m)"/>
    <xs:assert test="deep-equal(for $x in (.//text() | .//*) return name($x), for $x in .//node() return name($x))"/>
  </xs:complexType></xs:element>`, []wsCase{
		{"<d/>", ""}, {"<d>5</d>", ""}, {"<d><!-- --></d>", ""}, {"<d>6</d>", rule}, {"<d k='1'/>", ""},
		{"<f/>", ""}, {"<f>5</f>", ""}, {"<no/>", rule}, {"<no>5</no>", ""}, {"<ws/>", ""},
		{"<list/>", ""}, {"<list>6 0 0</list>", ""}, {"<list>1</list>", rule}, {"<union/>", ""}, {"<union>5</union>", ""},
		{"<dot/>", ""}, {"<dot>5</dot>", ""}, {"<dot k='1'/>", ""}, {"<none/>", ""}, {"<zero/>", ""}, {"<mix/>", ""},
		{"<p sum='5'><n/></p>", ""}, {"<p sum='0'><n/></p>", rule}, {"<p sum='13'><n/><n>3</n><n/></p>", ""},
		{"<p sum='13'><n/><n>3</n><n/><u/><l/><z/><e/></p>", ""}, {"<p sum='5'><n/><u>8</u></p>", rule},
		{"<p sum='5'><n/><z" + wsXSI + " xsi:nil='true'/></p>", ""},
	})
}
