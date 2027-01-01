package xslt

import "testing"

// Without @as the value of a function is the sequence its body gives, item for item
// (XSLT 3.0 §10.3.3: the default is item()*): atomic values stay what they are, and
// what xsl:value-of and xsl:text make are text nodes.
func TestUntypedFunctionValues(t *testing.T) {
	for body, want := range map[string]string{
		`<xsl:sequence select="1"/><xsl:sequence select="2, 3"/>`:                                    "integer:1 integer:2 integer:3",
		`<xsl:sequence select="1"/>t<xsl:sequence select="2"/>`:                                      "integer:1 text:t integer:2",
		`<xsl:value-of select="5"/>`:                                                                 "text:5",
		`<xsl:for-each select="1 to 3"><xsl:value-of select="."/></xsl:for-each>`:                    "text:1 text:2 text:3",
		`<xsl:if test="true()">x</xsl:if>`:                                                           "text:x",
		`<xsl:text>a</xsl:text><xsl:text>b</xsl:text>`:                                               "text:a text:b",
		`<xsl:value-of select="5"/><xsl:sequence select="6"/>`:                                       "text:5 integer:6",
		`<xsl:iterate select="1 to 4"><xsl:sequence select=". * 2"/></xsl:iterate>`:                  "integer:2 integer:4 integer:6 integer:8",
		`<xsl:variable name="v" select="7"/><xsl:sequence select="$v"/><xsl:sequence select="'s'"/>`: "integer:7 string:s",
	} {
		ss, err := Compile(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="f">
<xsl:output method="text"/><xsl:function name="f:f">` + body + `</xsl:function>
<xsl:template match="/"><xsl:value-of select="for $x in f:f() return (if ($x instance of text()) then 'text:' else if ($x instance of xs:integer) then 'integer:' else if ($x instance of xs:string) then 'string:' else '?:') || $x"/></xsl:template></xsl:stylesheet>`)
		if err != nil {
			t.Fatal(err)
		}
		if got, _, err := ss.Transform("<a/>", nil); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", body, got, err, want)
		}
	}
	// So a number may be compared with it.
	ss, _ := Compile(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="f"><xsl:output method="text"/>
<xsl:function name="f:f"><xsl:value-of select="5"/></xsl:function><xsl:template match="/"><xsl:value-of select="f:f() = 5"/></xsl:template></xsl:stylesheet>`)
	if got, _, err := ss.Transform("<a/>", nil); err != nil || got != "true" {
		t.Errorf("f:f() = 5: %q, %v", got, err)
	}
}
