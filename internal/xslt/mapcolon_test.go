package xslt

import "testing"

// TestVariableBeforeMapColon: a variable whose only reference is a map key
// written against its ':' is referenced. Taking "$q:" for a prefix marked the
// variable unused, and its evaluation was skipped.
func TestVariableBeforeMapColon(t *testing.T) {
	for s, want := range map[string]bool{
		`map{$q:1}`: true, `map{$q:$r}`: true, `map{$q:'x'}`: true, `$q:*`: true,
		`$q`: true, `$p:q`: true, `$Q{u}q`: true, `$ q:1`: true, `$é:q`: true,
		`$q:r`: false, `$qq:1`: false, `$r:1`: false,
	} {
		if got := textMentionsVar(s, "q"); got != want {
			t.Errorf("textMentionsVar(%q, q) = %v, want %v", s, got, want)
		}
	}

	ss := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
<xsl:output method="text"/>
<xsl:template match="/">
<xsl:param name="p" select="1"/>
<xsl:variable name="q" select="$p"/>
<xsl:variable name="r" select="$p"/>
<xsl:value-of select="map{$q:$r}($p), map{$q:7}(1)"/>
</xsl:template>
</xsl:stylesheet>`
	if got := transform(t, ss, `<r/>`, nil); got != "1 7" {
		t.Errorf("got %q, want %q", got, "1 7")
	}
}
