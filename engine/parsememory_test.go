package engine_test

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

const reuseSchema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns="urn:i" xmlns:i="urn:i" targetNamespace="urn:i" elementFormDefault="qualified">
<xs:element name="doc"><xs:complexType><xs:sequence>
 <xs:element name="head" type="Head" minOccurs="0"/>
 <xs:element name="line" type="Line" minOccurs="0" maxOccurs="unbounded"/>
 <xs:any namespace="##other" processContents="lax" minOccurs="0" maxOccurs="unbounded"/>
</xs:sequence><xs:attribute name="v" type="xs:integer" default="1"/></xs:complexType>
 <xs:key name="k"><xs:selector xpath="i:line"/><xs:field xpath="@id"/></xs:key>
 <xs:keyref name="r" refer="k"><xs:selector xpath="i:line"/><xs:field xpath="@up"/></xs:keyref>
</xs:element>
<xs:complexType name="Head" mixed="true"><xs:choice minOccurs="0" maxOccurs="unbounded"><xs:element name="b" type="xs:date"/><xs:element name="ref" type="xs:IDREF"/></xs:choice></xs:complexType>
<xs:complexType name="Line"><xs:sequence><xs:element name="n" type="xs:decimal" nillable="true"/><xs:element name="t" type="xs:token" default="none"/></xs:sequence>
 <xs:attribute name="id" type="xs:ID" use="required"/><xs:attribute name="up" type="xs:NCName"/>%s</xs:complexType>
</xs:schema>`

// reuseInstances are documents of every size and kind of defect: what one leaves
// behind in the memory of a call must not be seen by the next.
func reuseInstances() []string {
	line := func(i int, attrs, n string) string {
		return fmt.Sprintf("  <line id=\"l%d\"%s>\n    <n>%s</n>\n    <t> a  b </t>\n  </line>\n", i, attrs, n)
	}
	many := func(n int) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(line(i, fmt.Sprintf(" up=\"l%d\"", i/2), fmt.Sprint(i)))
		}
		return b.String()
	}
	doc := func(body string) string { return "<doc xmlns=\"urn:i\">\n" + body + "</doc>" }
	return []string{
		doc(many(2)),
		doc(many(40)),
		doc(many(400)),
		doc(line(1, "", "1") + line(1, "", "2")), // one ID twice
		doc(line(1, " up=\"l9\"", "1")),          // a reference to nothing
		doc(line(1, "", "x") + line(2, " z=\"1\"", "-5")),                  // no decimal, an unknown attribute
		doc(`<head>a<b>2026-02-30</b><ref>l1</ref></head>`),                // no such day, no such ID
		doc(`<head>a<b>2026-02-28</b><ref>l1</ref></head>` + many(2)),      // valid
		doc(`<line id="l1"><t/></line>`),                                   // a child missing
		doc(many(3) + `<x xmlns="urn:x" xmlns:q="urn:q" q:y="1"><z/></x>`), // others
		doc(many(3) + `<x xmlns="urn:x">`),                                 // not well-formed
		"<doc xmlns=\"urn:i\"><line id=\"l1\"><n xsi:nil=\"true\" xmlns:xsi=\"http://www.w3.org/2001/XMLSchema-instance\"/><t/></line></doc>",
		"<!DOCTYPE doc [<!ATTLIST doc xmlns CDATA #FIXED 'urn:i'><!ENTITY e '<n xmlns=\"urn:i\">7</n>'>]><doc><line id='l1'>&e;<t/></line></doc>",
		`<p:doc xmlns:p="urn:i"><p:line id="a"><p:n>1</p:n><p:t/></p:line><p:line id="b" up="a"><p:n>1</p:n><p:t/></p:line></p:doc>`,
		`<i:doc xmlns:i="urn:i"><i:line id="a"><i:n>1</i:n><i:t/></i:line><i:head/></i:doc>`,
		"<other/>",
		"",
	}
}

// A document that nobody keeps is parsed in memory that serves the next one
// (xmltree.ParseMemory): the verdict on a document and the result of its
// transformation are those of the first call, whatever came before it and
// whatever runs beside it.
func TestParseMemoryLeavesNothingBehind(t *testing.T) {
	instances := reuseInstances()
	compile := func(version engine.XSDVersion, extra string) *engine.Schema {
		s, d := engine.CompileSchema(engine.ValidateRequest{Schemas: []string{fmt.Sprintf(reuseSchema, extra)}, Version: version})
		if s == nil {
			t.Fatal(d)
		}
		return s
	}
	schemas := []*engine.Schema{
		compile("1.0", ""),
		compile("1.1", `<xs:assert test="not(@up) or n ge 0" xpathDefaultNamespace="##targetNamespace"/>`),
	}
	style, d := engine.Compile(engine.Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:i="urn:i" exclude-result-prefixes="i">
<xsl:strip-space elements="*"/><xsl:key name="k" match="i:line" use="@id"/>
<xsl:template match="/"><r n="{count(//*)}" sum="{sum(//i:line/string-length(@id))}"><xsl:for-each-group select="//i:line" group-by="string-length(@id)"><g k="{current-grouping-key()}"><xsl:copy-of select="current-group()[last()]"/></g></xsl:for-each-group>
<xsl:for-each select="//i:line[@up]"><u><xsl:value-of select="key('k', @up)/i:n"/></u></xsl:for-each><xsl:message select="name(*)"/></r></xsl:template></xsl:stylesheet>`})
	if style == nil {
		t.Fatal(d)
	}
	type answer struct {
		valid [2]engine.ValidateResult
		res   engine.Result
	}
	ask := func(in string) (a answer) {
		for i, s := range schemas {
			a.valid[i] = s.Validate(engine.InstanceRequest{Instance: in})
			a.valid[i].DurationMs = 0
		}
		a.res = style.Transform(engine.TransformRequest{Source: in})
		a.res.DurationMs = 0
		return a
	}
	want := make([]answer, len(instances))
	for i, in := range instances {
		want[i] = ask(in)
	}
	// The verdicts themselves, so that not everything is refused.
	for i, valid := range []bool{true, true, true, false, false, false, false, true, false, true, false, true, true, true, false, false, false} {
		if want[i].valid[0].Valid != valid {
			t.Errorf("instance %d: valid %v, want %v: %v", i, !valid, valid, want[i].valid[0].Diagnostics)
		}
	}
	if o := want[4].res.Output; !strings.Contains(o, `<r n="4" sum="2">`) {
		t.Errorf("transformation: %s %v", o, want[4].res.Diagnostics)
	}
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Go(func() {
			x := uint32(g + 1)
			for range 300 {
				x = x*1664525 + 1013904223
				i := int(x>>16) % len(instances)
				if got := ask(instances[i]); !reflect.DeepEqual(got, want[i]) {
					t.Errorf("instance %d: another answer than the first time:\n%+v\nfirst\n%+v", i, got, want[i])
					return
				}
			}
		})
	}
	wg.Wait()
}
