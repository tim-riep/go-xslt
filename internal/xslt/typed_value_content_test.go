package xslt

import (
	"strings"
	"testing"
)

// TestTypedValueByContentType: the typed value of an element follows the content
// type its complex type declares (XDM 3.1 §6.2.2), not what the element happens
// to hold: none for element-only content, even without children; the empty
// sequence for empty content; the string value for mixed content, even of
// elements alone.
func TestTypedValueByContentType(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"
  xmlns:xs="http://www.w3.org/2001/XMLSchema">
 <xsl:output method="text"/>
 <xsl:import-schema><xs:schema>
  <xs:complexType name="only"><xs:sequence><xs:element name="i" type="xs:string" minOccurs="0"/></xs:sequence></xs:complexType>
  <xs:complexType name="mixed" mixed="true"><xs:sequence><xs:element name="i" type="xs:string" minOccurs="0"/></xs:sequence></xs:complexType>
  <xs:complexType name="empty"><xs:sequence/><xs:attribute name="a"/></xs:complexType>
  <xs:complexType name="more"><xs:complexContent><xs:extension base="only"><xs:attribute name="a"/></xs:extension></xs:complexContent></xs:complexType>
  <xs:element name="r"><xs:complexType><xs:sequence>
   <xs:element name="only" type="only"/><xs:element name="only0" type="only"/>
   <xs:element name="mixed" type="mixed"/><xs:element name="mixed0" type="mixed"/>
   <xs:element name="empty" type="empty"/><xs:element name="more" type="more"/>
  </xs:sequence></xs:complexType></xs:element>
 </xs:schema></xsl:import-schema>
 <xsl:template match="/">
  <xsl:variable name="r" as="element(r)"><r xsl:validation="strict"><only><i>x</i></only><only0/><mixed><i>x</i></mixed><mixed0/><empty/><more><i>x</i></more></r></xsl:variable>
  <xsl:for-each select="$r, $r/*, analyze-string('c','((c))')/*">
   <xsl:value-of select="local-name()"/>
   <xsl:try><xsl:text>=</xsl:text><xsl:value-of select="count(data(.)), data(.) instance of xs:untypedAtomic"/>
    <xsl:catch errors="*:FOTY0012">none</xsl:catch></xsl:try>
   <xsl:text>;</xsl:text>
  </xsl:for-each>
 </xsl:template>
</xsl:stylesheet>`
	SetSchemaAware(true)
	defer SetSchemaAware(false)
	res, err := mtERun(t, sheet, "<x/>")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.ReplaceAll(res, "=none", "none")
	const want = "rnone;onlynone;only0none;mixed=1 true;mixed0=1 true;empty=0 false;morenone;match=1 true;"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
