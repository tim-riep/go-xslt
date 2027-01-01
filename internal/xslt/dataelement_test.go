package xslt

import "testing"

// User-defined data elements are ignored with all they hold (XSLT 3.0 §3.7.3); only one
// in no namespace is an error, XTSE0130. EXSLT's func:function is such an element.
func TestDataElementsAreIgnored(t *testing.T) {
	sheet := func(data, attrs string) string {
		return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:d="d" exclude-result-prefixes="d"` + attrs + `>` + data +
			`<xsl:template match="/"><r><xsl:value-of select="count(document('')/*/d:x)"/></r></xsl:template></xsl:stylesheet>`
	}
	for _, attrs := range []string{``, ` extension-element-prefixes="d"`} {
		for _, data := range []string{
			`<d:x><xsl:param name="p"/><xsl:when/><xsl:nothing select="("/></d:x>`,
			`<d:x name="f"><xsl:call-template name="none"/><xsl:value-of select="$none + none()"/></d:x>`,
			`<d:x xsl:nothing="1"><e xsl:use-attribute-sets="none" a="{"/><xsl:copy use-attribute-sets="none"/></d:x>`,
			`<d:x><xsl:template match="/">wrong</xsl:template><xsl:apply-templates mode="none"/></d:x>`,
		} {
			ss, err := CompileFrom(sheet(data, attrs), "")
			if err != nil {
				t.Errorf("%s: %v", data, err)
				continue
			}
			if out, _, err := ss.Transform("<a/>", nil); err != nil || out != `<?xml version="1.0" encoding="UTF-8"?><r>1</r>` {
				t.Errorf("%s: %q %v", data, out, err)
			}
		}
	}
	if _, err := CompileFrom(sheet(`<x/>`, ``), ""); err == nil {
		t.Error("an element in no namespace")
	}
}
