package xsd

import "testing"

// TestRecordedDeclsMatchModel pins the declarations the counting matcher
// records per child (bigRun.decls, read by validateChildrenIn in place of
// childModel.decl) to the model's own lookup: with checkMatchDecls on, a
// recorded declaration that differs from cm.decls' answer panics. The
// models cover the shapes the record depends on — a sequence and a choice
// of unique names (recorded), two same-named particles with different
// declarations (uniqueDecls false: nothing recorded), a substitution-group
// member (matched under the head's particle, not recorded), a model the
// NFA decides (the record stays where the counting run left it) — and the
// verdicts are those of the same run without the record.
func TestRecordedDeclsMatchModel(t *testing.T) {
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xs:element name="head" type="xs:string"/>
  <xs:element name="m1" substitutionGroup="head" type="xs:string"/>
  <xs:element name="m2" substitutionGroup="head" type="xs:string"/>
  <xs:element name="seq"><xs:complexType><xs:sequence>
    <xs:element name="a" type="xs:string"/>
    <xs:element name="b" type="xs:int" minOccurs="0" maxOccurs="unbounded"/>
    <xs:element ref="head" maxOccurs="unbounded"/>
    <xs:choice minOccurs="0" maxOccurs="unbounded">
      <xs:element name="c" type="xs:string"/>
      <xs:element name="d" type="xs:string"/>
    </xs:choice>
  </xs:sequence></xs:complexType></xs:element>
  <xs:element name="dup"><xs:complexType><xs:sequence>
    <xs:element name="x" type="xs:string" default="one"/>
    <xs:element name="y" type="xs:string" minOccurs="0"/>
    <xs:element name="x" type="xs:string" default="two"/>
  </xs:sequence></xs:complexType></xs:element>
  <xs:element name="nfa"><xs:complexType><xs:sequence>
    <xs:element name="p" type="xs:string" maxOccurs="2"/>
    <xs:any namespace="##other" processContents="lax" minOccurs="0"/>
    <xs:element name="q" type="xs:string" minOccurs="0"/>
  </xs:sequence></xs:complexType></xs:element>
  <xs:element name="all"><xs:complexType><xs:all>
    <xs:element name="e" type="xs:string"/>
    <xs:element name="f" type="xs:string" minOccurs="0"/>
  </xs:all></xs:complexType></xs:element>
  <xs:element name="root"><xs:complexType><xs:sequence>
    <xs:element ref="seq" maxOccurs="unbounded"/>
    <xs:element ref="dup" minOccurs="0" maxOccurs="unbounded"/>
    <xs:element ref="nfa" minOccurs="0" maxOccurs="unbounded"/>
    <xs:element ref="all" minOccurs="0" maxOccurs="unbounded"/>
  </xs:sequence></xs:complexType></xs:element>
</xs:schema>`
	instances := map[string]bool{
		`<root><seq><a/><b>1</b><b>2</b><head/><m1/><m2/><c/><d/><c/></seq></root>`:                            true,
		`<root><seq><a/><head/></seq><dup><x/><y/><x/></dup><nfa><p/><p/><q/></nfa><all><f/><e/></all></root>`: true,
		`<root><seq><a/><b>x</b><head/></seq></root>`:                                                          false, // b is not an int
		`<root><seq><a/><m1/><c/><e/></seq></root>`:                                                            false, // e is not in the model
		`<root><seq><a/></seq></root>`:                                                                         false, // head missing
		`<root><dup><x/><x/></dup></root>`:                                                                     false, // seq missing
	}
	for _, v := range []Version{Version10, Version11} {
		s, err := Compile([]string{schema}, "", v)
		if err != nil {
			t.Fatalf("%v: compile: %v", v, err)
		}
		for inst, want := range instances {
			plain, err := s.Validate(inst)
			if err != nil {
				t.Fatalf("%v: %s: %v", v, inst, err)
			}
			checkMatchDecls = true
			checked, err := s.Validate(inst)
			checkMatchDecls = false
			if err != nil {
				t.Fatalf("%v: %s (checked): %v", v, inst, err)
			}
			if plain.Valid != want || checked.Valid != want {
				t.Errorf("%v: %s: valid %v / %v, want %v (%v)", v, inst, plain.Valid, checked.Valid, want, plain.Errors)
			}
		}
	}
}
