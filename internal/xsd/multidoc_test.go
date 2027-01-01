package xsd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSchemaDocumentSets has schemas of several documents, each written as its
// file names and bodies ("@" before the name: a document without a target
// namespace), the first one being the schema. valid says what it is, and the
// instances what they are against it.
func TestSchemaDocumentSets(t *testing.T) {
	const (
		include  = `<xs:include schemaLocation="b.xsd"/>`
		restrict = `<xs:simpleType name="s"><xs:restriction base="s"><xs:maxLength value="3"/></xs:restriction></xs:simpleType>`
		redefS   = `<xs:redefine schemaLocation="b.xsd">` + restrict + `</xs:redefine>`
		s        = `<xs:simpleType name="s"><xs:restriction base="xs:string"/></xs:simpleType>`
		keys     = `<xs:element name="r"><xs:complexType><xs:sequence><xs:element name="a" maxOccurs="9"><xs:complexType><xs:attribute name="k"/><xs:attribute name="f"/></xs:complexType></xs:element></xs:sequence></xs:complexType>` +
			`<xs:key name="k"><xs:selector xpath="a"/><xs:field xpath="@k"/></xs:key><xs:keyref name="f" refer="k"><xs:selector xpath="a"/><xs:field xpath="@f"/></xs:keyref></xs:element>`
		simple   = `<xs:complexType name="c1"><xs:simpleContent><xs:extension base="xs:string"/></xs:simpleContent></xs:complexType>`
		extended = `<xs:complexType name="c2"><xs:complexContent><xs:extension base="c1"><xs:sequence><xs:element name="a"/></xs:sequence></xs:extension></xs:complexContent></xs:complexType>`
		groups   = `<xs:attributeGroup name="ga"><xs:attribute name="p"/></xs:attributeGroup><xs:attributeGroup name="gb"><xs:attribute name="q"/><xs:attributeGroup ref="ga"/></xs:attributeGroup><xs:element name="r"><xs:complexType><xs:attributeGroup ref="gb"/></xs:complexType></xs:element>`
	)
	const (
		// The groups g and h, an element r with the content g.
		parts = `<xs:element name="a"/><xs:element name="b"/><xs:element name="c"/><xs:element name="r"><xs:complexType><xs:group ref="g"/></xs:complexType></xs:element>` +
			`<xs:group name="g"><xs:choice><xs:element ref="a"/></xs:choice></xs:group><xs:group name="h"><xs:choice><xs:element ref="b"/><xs:element ref="c"/></xs:choice></xs:group>`
		newG = `<xs:group name="g"><xs:choice><xs:group ref="g"/><xs:group ref="h"/></xs:choice></xs:group>`
		newH = `<xs:group name="h"><xs:choice><xs:element ref="b"/></xs:choice></xs:group>`
		ofB  = `<xs:redefine schemaLocation="b.xsd">`
		end  = `</xs:redefine>`
		// The group i is declared where g is redefined, as in the schemas of DITA:
		// a choice without members, for maxOccurs="0" is no particle.
		open = `<xs:element name="a"/><xs:element name="b"/><xs:element name="r"><xs:complexType><xs:choice><xs:group ref="g"/><xs:element ref="b"/></xs:choice></xs:complexType></xs:element>` +
			`<xs:group name="g"><xs:sequence><xs:choice><xs:group ref="n"/><xs:group ref="i"/></xs:choice></xs:sequence></xs:group><xs:group name="n"><xs:sequence><xs:choice><xs:element ref="a"/></xs:choice></xs:sequence></xs:group>`
		none = `<xs:group name="i"><xs:choice><xs:element ref="a" minOccurs="0" maxOccurs="0"/></xs:choice></xs:group>`
	)
	onlyAB := []docCheck{{`<r xmlns="t"><a/></r>`, true}, {`<r xmlns="t"><b/></r>`, true}, {`<r xmlns="t"><c/></r>`, false}}
	cases := []struct {
		name      string
		ver       int
		files     []string
		valid     bool
		instances []docCheck
	}{
		// Chameleon pre-processing (Structures 1.1 §F.1) is for every reference.
		{"chameleon-keyref", verBoth, []string{"a.xsd", include, "@b.xsd", keys}, true, []docCheck{
			{`<t:r xmlns:t="t"><a k="1"/><a k="2" f="1"/></t:r>`, true},
			{`<t:r xmlns:t="t"><a k="1"/><a k="2" f="3"/></t:r>`, false},
		}},
		{"chameleon-substitution-group", verBoth, []string{"a.xsd", include, "@b.xsd",
			`<xs:element name="h"/><xs:element name="m" substitutionGroup="h"/><xs:element name="r"><xs:complexType><xs:sequence><xs:element ref="h"/></xs:sequence></xs:complexType></xs:element>`}, true, []docCheck{
			{`<t:r xmlns:t="t"><t:m/></t:r>`, true},
			{`<t:r xmlns:t="t"><m/></t:r>`, false},
		}},
		{"chameleon-in-two-namespaces", verBoth, []string{
			"a.xsd", `<xs:import namespace="u" schemaLocation="u.xsd"/>` + include + `<xs:element name="r"><xs:complexType><xs:sequence><xs:element ref="e"/><xs:element ref="u:e"/></xs:sequence></xs:complexType></xs:element>`,
			"@b.xsd", `<xs:element name="e" type="s"/><xs:simpleType name="s"><xs:restriction base="xs:int"/></xs:simpleType>`,
			"u:u.xsd", include}, true, []docCheck{
			{`<r xmlns="t"><e>1</e><e xmlns="u">2</e></r>`, true},
			{`<r xmlns="t"><e>1</e><e xmlns="u">x</e></r>`, false},
		}},

		// So is one from a redefined component to another; only a reference to
		// itself means what it was.
		{"redefined-refers-to-redefined", verBoth, []string{"a.xsd", ofB + newG + newH + end, "b.xsd", parts}, true, onlyAB},
		{"redefined-refers-to-redefined-before", verBoth, []string{"a.xsd", ofB + newH + newG + end, "b.xsd", parts}, true, onlyAB},
		{"redefined-type-within-itself", verBoth, []string{"a.xsd", ofB + `<xs:complexType name="t"><xs:complexContent><xs:extension base="t"><xs:sequence><xs:element name="sub" type="t" minOccurs="0"/></xs:sequence></xs:extension></xs:complexContent></xs:complexType>` + end,
			"b.xsd", `<xs:complexType name="t"><xs:sequence><xs:element name="v"/></xs:sequence></xs:complexType><xs:element name="r" type="t"/>`}, true, []docCheck{
			{`<t:r xmlns:t="t"><v/><sub><v/><sub><v/></sub></sub></t:r>`, true},
			{`<t:r xmlns:t="t"><v/><sub><sub/></sub></t:r>`, false},
		}},
		// In 1.1 a reference within an element of the group is not to what the
		// group was (§4.2.4 clause 6.1); 1.0 counts it and allows only one.
		{"redefined-group-recursive", ver11, []string{"a.xsd", ofB + `<xs:group name="g"><xs:choice><xs:group ref="g"/><xs:element name="d"><xs:complexType><xs:group ref="g"/></xs:complexType></xs:element></xs:choice></xs:group>` + end, "b.xsd", parts}, true, []docCheck{
			{`<t:r xmlns:t="t"><d><d><t:a/></d></d></t:r>`, true}, {`<t:r xmlns:t="t"><d><t:b/></d></t:r>`, false},
		}},
		{"redefined-group-recursive", ver10, []string{"a.xsd", ofB + `<xs:group name="g"><xs:choice><xs:group ref="g"/><xs:element name="d"><xs:complexType><xs:group ref="g"/></xs:complexType></xs:element></xs:choice></xs:group>` + end, "b.xsd", parts}, false, nil},

		// A document that is included in one place and redefined in another gives
		// the redefined components, in either order; a component redefined twice
		// is an error.
		{"included-and-redefined", verBoth, []string{"a.xsd", include + ofB + newG + newH + end, "b.xsd", parts}, true, onlyAB},
		{"redefined-and-included", verBoth, []string{"a.xsd", ofB + newG + newH + end + include, "b.xsd", parts}, true, onlyAB},
		{"redefined-elsewhere", verBoth, []string{"a.xsd", include + `<xs:include schemaLocation="c.xsd"/>`, "b.xsd", parts, "c.xsd", ofB + newG + newH + end}, true, onlyAB},
		{"redefined-twice", verBoth, []string{"a.xsd", ofB + newH + end + `<xs:include schemaLocation="c.xsd"/>`, "b.xsd", parts, "c.xsd", ofB + newH + end}, false, nil},

		// A choice without members restricts a choice (src-redefine.6.2.2), and the
		// redefined group may refer to groups declared after it.
		{"redefined-as-a-choice-of-nothing", verBoth, []string{"a.xsd", ofB + `<xs:group name="g"><xs:choice><xs:group ref="i"/></xs:choice></xs:group>` + end + none, "b.xsd", open}, true, []docCheck{
			{`<r xmlns="t"><b/></r>`, true}, {`<r xmlns="t"><a/></r>`, false},
		}},
		{"redefined-as-another-choice", verBoth, []string{"a.xsd", ofB + `<xs:group name="g"><xs:choice><xs:element ref="b"/></xs:choice></xs:group>` + end + none, "b.xsd", open}, false, nil},

		// Every reference to a redefined type is to the redefined one (§4.2.4),
		// the literals checked against it included.
		{"redefined-default", verBoth, []string{"a.xsd", redefS, "b.xsd", s + `<xs:element name="e" type="s" default="abcd"/>`}, false, nil},
		{"redefined-default-ok", verBoth, []string{"a.xsd", redefS, "b.xsd", s + `<xs:element name="e" type="s" default="abc"/>`}, true, nil},
		{"redefined-enumeration", verBoth, []string{"a.xsd", redefS, "b.xsd", s + `<xs:simpleType name="d"><xs:restriction base="s"><xs:enumeration value="abcd"/></xs:restriction></xs:simpleType>`}, false, nil},
		{"redefined-attribute-group", verBoth, []string{"a.xsd",
			`<xs:redefine schemaLocation="b.xsd"><xs:attributeGroup name="ga"><xs:attributeGroup ref="ga"/><xs:attribute name="w"/></xs:attributeGroup></xs:redefine>`, "b.xsd", groups}, true, []docCheck{
			{`<r xmlns="t" p="1" q="1" w="1"/>`, true},
			{`<r xmlns="t" p="1" q="1" x="1"/>`, false},
		}},
		// The type that is redefined has to be correct as well.
		{"redefined-type-incorrect", verBoth, []string{"a.xsd",
			`<xs:redefine schemaLocation="b.xsd"><xs:complexType name="c2"><xs:complexContent><xs:extension base="c2"><xs:attribute name="w"/></xs:extension></xs:complexContent></xs:complexType></xs:redefine>` + simple, "b.xsd", extended}, false, nil},
		// The base of an anonymous type stands in a later document.
		{"inline-base-later", verBoth, []string{"a.xsd", include + `<xs:simpleType name="d"><xs:union><xs:simpleType><xs:restriction base="z"><xs:enumeration value="GG"/></xs:restriction></xs:simpleType></xs:union></xs:simpleType>`,
			"b.xsd", `<xs:simpleType name="z"><xs:union memberTypes="xs:int xs:hexBinary"/></xs:simpleType>`}, false, nil},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		var main string
		for i := 0; i < len(tc.files); i += 2 {
			name, ns := tc.files[i], "t"
			if rest, ok := strings.CutPrefix(name, "@"); ok {
				name, ns = rest, ""
			} else if n, rest, ok := strings.Cut(name, ":"); ok {
				name, ns = rest, n
			}
			head := `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:u="u">`
			if ns != "" {
				head = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:u="u" xmlns="` + ns + `" targetNamespace="` + ns + `">`
			}
			text := head + tc.files[i+1] + `</xs:schema>`
			if i == 0 {
				main = text
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, v := range versionsOf(tc.ver) {
			t.Run(tc.name+"/"+v.String(), func(t *testing.T) {
				s, err := Compile([]string{main}, dir, v)
				if (err == nil) != tc.valid {
					t.Fatalf("want valid=%v, got %v", tc.valid, err)
				}
				for _, d := range tc.instances {
					if res, err := s.Validate(d.inst); err != nil || res.Valid != d.valid {
						t.Errorf("%s: want valid=%v, got %v", d.inst, d.valid, err)
					}
				}
			})
		}
	}
}
