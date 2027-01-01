package xslt

import "testing"

// TestHomeDocIsStripped: the stylesheet module read by doc(”) or document(”)
// is a source document, so xsl:strip-space applies to it (XSLT 3.0 §4.4), it is
// one and the same document however it is read, and the module the stylesheet
// was compiled from keeps its white space.
func TestHomeDocIsStripped(t *testing.T) {
	src := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
<xsl:strip-space elements="*"/><xsl:output method="text"/>
<xsl:variable name="sp"> <xsl:text>a</xsl:text> <xsl:text>b</xsl:text></xsl:variable>
<xsl:template match="/"><xsl:value-of select="
  count(doc('')//xsl:stylesheet/text()), count(document('')/*/text()), doc('') is document(''),
  doc('') is (1 ! doc(''))[1], (function() { doc('') })() is doc(''), count(('' ! doc#1(.))/*/text()), $sp"/></xsl:template>
</xsl:stylesheet>`
	ss, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		res, err := ss.TransformEntry("<a/>", Entry{}, "")
		if err != nil {
			t.Fatal(err)
		}
		if want := "0 0 true true true 0 ab"; res.Output != want {
			t.Errorf("run %d: %q, want %q", i, res.Output, want)
		}
	}
}
