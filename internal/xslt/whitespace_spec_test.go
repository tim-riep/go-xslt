package xslt

import (
	"strings"
	"testing"
)

// TestOnlyXMLWhiteSpace: a whitespace text node (XSLT 3.0 §4.3), what
// fn:normalize-space strips (F&O 3.1 §5.4.5) and what a cast collapses (§19.2)
// is XML's space, tab, CR and LF. A no-break space, NEL, an em space and an
// ideographic space are characters like any other.
func TestOnlyXMLWhiteSpace(t *testing.T) {
	const strip = `<xsl:strip-space elements="*"/><xsl:template match="/"><xsl:value-of select="count(//text()), string-length(r)"/></xsl:template>`
	eval := func(sel string) string {
		return `<xsl:template match="/"><xsl:variable name="c" select="string(r)"/><xsl:value-of select="` + sel + `"/></xsl:template>`
	}
	for _, c := range []string{"\u00a0", "\u0085", "\u2003", "\u3000"} {
		src := "<r>" + c + "</r>"
		specRunAll(t, "", []specCase{
			{name: "strip-space", src: strings.ReplaceAll("<r><p>C</p> <p> </p><p> C </p></r>", "C", c), want: "2 4", sheet: strip},
			{name: "normalize-space", src: src, want: "7", sheet: eval(`string-length(normalize-space(' ' || $c || 'a  b' || $c || ' c '))`)},
			{name: "numbers", src: src, want: "", sheet: eval(`for $t in ('1' || $c, $c || '1') return ($t[. castable as xs:integer], $t[. castable as xs:double], $t[. castable as xs:decimal], $t[. castable as xs:boolean], $t[number(.) = 1])`)},
			{name: "other casts", src: src, want: "", sheet: eval(`($c || '2020-01-01')[. castable as xs:date], ($c || 'P1D')[. castable as xs:dayTimeDuration], ($c || 'a')[. castable as xs:NCName or . castable as xs:QName], ($c || 'ff')[. castable as xs:hexBinary]`)},
			{name: "tokenize", src: src, want: "1", sheet: eval(`count(tokenize('a' || $c || 'b'))`)},
			{name: "XML white space", src: src, want: "a b 5 true", sheet: eval(`normalize-space('&#9;a &#10;&#13; b '), xs:integer('&#9;5&#10; '), ' true ' castable as xs:boolean`)},
		})
	}
}
