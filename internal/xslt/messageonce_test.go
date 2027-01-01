package xslt

import (
	"strings"
	"testing"
)

// What a message that ends the run, or an assertion that fails, has to say is worked out
// once: the messages in it are not said twice, and $err:value is what the text is made of.
func TestMessageContentIsEvaluatedOnce(t *testing.T) {
	const inner = `<xsl:message>inner</xsl:message>`
	for _, c := range []struct{ body, msgs, value string }{
		{`<xsl:message terminate="yes">` + inner + `outer</xsl:message>`, "inner|outer", "outer:1"},
		{`<xsl:message terminate="{'true'}" select="1, 2">` + inner + `<a b="c">x</a></xsl:message>`, `inner|1 2<a b="c">x</a>`, "1 2 x:3"},
		{`<xsl:assert test="false()">` + inner + `outer</xsl:assert>`, "inner|outer", "outer:1"},
		{`<xsl:message terminate="yes" select="//@k"/>`, "a", "a:1"},
		{`<xsl:message terminate="yes" select="1 div 0"/>`, "err:FOAR0001: division by zero", ":0"},
		{`<xsl:message terminate="yes" select="map{'a':1}"/>`, "", ":1"},
		{`<xsl:message terminate="no">` + inner + `outer</xsl:message>`, "inner|outer", ""},
	} {
		rr, err := coreEntry(t, `<xsl:stylesheet version="3.0" xmlns:xsl="`+NS+`" xmlns:err="http://www.w3.org/2005/xqt-errors" exclude-result-prefixes="#all"><xsl:output method="text"/><xsl:template match="/"><xsl:try>`+c.body+
			`<xsl:catch><xsl:value-of select="$err:value[not(. instance of function(*))]"/>:<xsl:value-of select="count($err:value)"/></xsl:catch></xsl:try></xsl:template></xsl:stylesheet>`, `<r k="a"/>`, Entry{})
		if err != nil {
			t.Errorf("%s: %v", c.body, err)
			continue
		}
		if got := strings.Join(rr.Messages, "|"); got != c.msgs && c.msgs != "" || rr.Output != c.value {
			t.Errorf("%s: messages %q, value %q", c.body, got, rr.Output)
		}
	}
}
