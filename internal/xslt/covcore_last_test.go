package xslt

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// A character XML 1.0 has no form for is found in every way of writing (SERE0006).
func TestCoreIllegalCharacterWritten(t *testing.T) {
	const src = `<?xml version="1.1"?><r a="&#1;"/>`
	ss, err := Compile(specXML(`<xsl:template match="/"><e><f/><xsl:value-of select="r/@a"/></e></xsl:template>`))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	for _, inc := range []bool{false, true} {
		if _, err := ss.TransformFullTo(&b, src, nil, "", inc); err == nil || !strings.Contains(err.Error(), "SERE0006") {
			t.Errorf("incremental %v: %v", inc, err)
		}
	}
	if _, err := ss.TransformFull(src, nil, ""); err == nil || !strings.Contains(err.Error(), "SERE0006") {
		t.Errorf("string: %v", err)
	}
}

// Wherever the destination fails, the caller learns of it.
func TestCoreEncodedOutputErrors(t *testing.T) {
	for name, sheet := range map[string]string{
		"xml":  coreSheetOut(`encoding="utf-16"`, `<xsl:template match="/"><e>text</e></xsl:template>`),
		"json": coreSheetOut(`method="json" encoding="utf-16"`, `<xsl:template match="/"><xsl:sequence select="1 to 1"/></xsl:template>`),
	} {
		ss, err := Compile(sheet)
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		if _, err := ss.TransformEntryTo(&b, "<r/>", Entry{EncodeOutput: true}, "", false); err != nil {
			t.Fatal(err)
		}
		for n := range b.Len() {
			if _, err := ss.TransformEntryTo(&coreFailWriter{n}, "<r/>", Entry{EncodeOutput: true}, "", false); !errors.Is(err, errCoreWrite) {
				t.Errorf("%s, %d octets taken: %v", name, n, err)
			}
		}
	}
}

// Errors in the parts of a constructor, whatever way it is evaluated.
func TestCoreConstructorErrors(t *testing.T) {
	coreRun(t, []coreCase{
		{body: `<xsl:attribute-set name="s"><xsl:attribute name="x">1</xsl:attribute></xsl:attribute-set><xsl:template match="/"><e xsl:use-attribute-sets="s" a="{1 div 0}"/></xsl:template>`, code: "FOAR0001"},
		{body: `<xsl:attribute-set name="s"><xsl:attribute name="x">1</xsl:attribute></xsl:attribute-set><xsl:template match="/"><e xsl:use-attribute-sets="s" x="2"/></xsl:template>`, want: `<e x="2"/>`},
		{body: `<xsl:variable name="v" as="xs:integer"><xsl:variable name="w" select="0"/><xsl:sequence select="1 idiv $w"/></xsl:variable><xsl:value-of select="$v"/>`, code: "FOAR0001"},
		{body: `<xsl:variable name="v" as="xs:integer"><xsl:if test="true()"><xsl:sequence><xsl:sequence select="1"/></xsl:sequence></xsl:if></xsl:variable><xsl:value-of select="$v"/>`, want: "1"},
	})
	coreFeatRun(t, "", "3.0", Features{SchemaAware: true}, []coreCase{
		{body: `<xsl:copy type="xs:date" validation="strict"/>`, code: "XTSE1505"},
		{body: `<xsl:copy-of select="." type="xs:date" validation="strict"/>`, code: "XTSE1505"},
	})
}

// Names in expressions (§3.9.1, §5.1.1, §5.5.2) and with-param (§8.3).
func TestCoreLateNames(t *testing.T) {
	coreRun(t, []coreCase{
		{body: `<xsl:value-of select="'1' castable as nope:date"/>`, code: "XPST0081"},
		{body: `<xsl:value-of select="1 instance of nope:date" use-when="false()"/>`, want: ``},
		{body: `<xsl:value-of version="4.0" select="if (true()) then 1 else nope:f()"/>`, want: `1`},
		{body: `<xsl:iterate select="1"><xsl:next-iteration><xsl:with-param select="1"/></xsl:next-iteration></xsl:iterate>`, code: "XTSE0010"},
		{body: `<xsl:break/><e/>`, code: "XTSE0010"},
		{body: `<xsl:if test="1"><xsl:next-iteration/>x</xsl:if>`, code: "XTSE0010"},
		{body: `<xsl:iterate select="1"><xsl:break/>x</xsl:iterate>`, code: "XTSE3120"},
		{body: `<xsl:template name="Q{urn:x"/><xsl:template match="/"/>`, code: "XTSE0020"},
		{body: `<xsl:template match="a" priority=""/><xsl:template match="/"/>`, code: "XTSE0530"},
		{body: `<xsl:strip-space elements="Q{urn:x"/><xsl:template match="/"/>`, code: "XTSE"},
		{body: `<xsl:variable name="v" static="yes" select="transform(map{})"/><xsl:template match="/"/>`, code: "FOXT0002"},
		{body: `<xsl:value-of select="map{'a': 1}"/>`, code: "FOTY0013"},
		{body: `<xsl:variable name="v" as="item()*"><xsl:sequence select="map{'a': 1}"/></xsl:variable><xsl:for-each select="$v"><xsl:value-of select="."/></xsl:for-each>`, code: "FOTY0013"},
		{body: `<xsl:variable name="v" as="item()*" select="function($x) {$x}, 1"/><xsl:value-of select="$v"/>`, code: "FOTY0013"},
		{body: `<e><xsl:try>a<xsl:attribute name="b"/><xsl:catch select="'c'"/></xsl:try></e>`, code: "XTDE0410"},
		{body: `<e>x<xsl:where-populated><xsl:attribute name="b">1</xsl:attribute></xsl:where-populated></e>`, code: "XTDE0410"},
		{body: `<e>x<xsl:where-populated><xsl:sequence select="/r/@a"/></xsl:where-populated></e>`, src: `<r a="1"/>`, code: "XTDE0410"},
		{body: `<e><xsl:where-populated><xsl:sequence select="map{'a': 1}"/></xsl:where-populated></e>`, code: "XTDE0450"},
		{body: `<xsl:for-each select="1, 2"><xsl:sort select="1, ."/><a/></xsl:for-each>`, code: "XTTE1020"},
		{body: `<xsl:for-each select="r/a, r/b"><xsl:sort><xsl:sequence select="@x, @y"/></xsl:sort><a/></xsl:for-each>`, src: `<r><a x="1" y="2"/><b/></r>`, code: "XTTE1020"},
		{body: `<xsl:apply-templates select="1 to 2" mode="m"/>`, want: "12"},
	})
}

// The members of a collection that cannot be read are left out.
func TestCoreCollectionMembers(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "a.xml", `<a/>`)
	a := filepath.Join(dir, "a.xml")
	rr, err := coreEntry(t, `<xsl:template match="/"><xsl:value-of select="count(collection('urn:c'))"/></xsl:template>`, "<r/>", Entry{Collections: map[string][]string{"urn:c": {a, filepath.Join(dir, "none.xml")}}})
	if err != nil || rr.Output != "1" {
		t.Errorf("%+v, %v", rr, err)
	}
}

// So is a ">" in a processing instruction under the html method (SERE0015).
func TestHTMLProcessingInstructionInEveryResult(t *testing.T) {
	pi := `<p><b><xsl:processing-instruction name="p">a` + "%s" + `b</xsl:processing-instruction></b></p>`
	for _, body := range []string{pi, `<xsl:result-document href="o.html" method="html">` + pi + `</xsl:result-document>`} {
		for _, bad := range []bool{false, true} {
			c := "-"
			if bad {
				c = "&gt;"
			}
			ss, err := CompileFrom(`<xsl:stylesheet version="3.0" `+specNS+`><xsl:output method="html"/><xsl:template match="/">`+strings.Replace(body, "%s", c, 1)+`</xsl:template></xsl:stylesheet>`, "")
			if err != nil {
				t.Fatal(err)
			}
			check := func(how string, err error) {
				if got := err != nil && strings.Contains(err.Error(), "SERE0015"); got != bad || err != nil && !bad {
					t.Errorf("%s, %s: %v", how, body, err)
				}
			}
			_, err = ss.TransformFull("<r/>", nil, "")
			check("text", err)
			for _, inc := range []bool{false, true} {
				var b strings.Builder
				_, err = ss.TransformFullTo(&b, "<r/>", nil, "", inc)
				check("writer", err)
			}
		}
	}
}
