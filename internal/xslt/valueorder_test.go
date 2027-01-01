package xslt

import (
	"strings"
	"testing"
)

// Values are compared by the operators of XPath wherever a stylesheet orders or
// looks them up: xsl:sort by lt (XSLT 3.0 §13.1.2, XTDE1030 where it is an
// error), xsl:merge-key likewise (XTTE2230), key() by eq (§20.2.2).
func TestValuesAreOrderedByTheirOperators(t *testing.T) {
	const date, dateTime = "xs:date('2001-01-01')", "xs:dateTime('2001-01-01T00:00:00')"
	run := func(body, decl string) string {
		out, err := mtERun(t, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" exclude-result-prefixes="xs">
<xsl:output method="text"/>`+decl+`<xsl:template match="/">`+body+`</xsl:template></xsl:stylesheet>`, `<r><a/></r>`)
		if err != nil {
			for _, code := range []string{"XTDE1030", "XTTE2230", "XPTY0004"} {
				if strings.Contains(err.Error(), code) {
					return code
				}
			}
			return err.Error()
		}
		return out
	}
	sorted := func(items, sort string) string {
		return run(`<xsl:for-each select="`+items+`"><xsl:sort `+sort+`/><xsl:value-of select=". instance of xs:double, ''" separator=""/>/</xsl:for-each>`, "")
	}
	merged := func(a, b string) string {
		return run(`<xsl:merge><xsl:merge-source select="`+a+`"><xsl:merge-key select="."/></xsl:merge-source>`+
			`<xsl:merge-source select="`+b+`"><xsl:merge-key select="."/></xsl:merge-source>`+
			`<xsl:merge-action><xsl:value-of select="current-merge-group() ! (. instance of xs:double)"/>/</xsl:merge-action></xsl:merge>`, "")
	}
	keyed := func(use, value, composite string) string {
		return run(`<xsl:value-of select="count(key('k', `+value+`))"/>`, `<xsl:key name="k" match="a" use="`+use+`" composite="`+composite+`"/>`)
	}
	for _, c := range []struct{ name, got, want string }{
		{"sort date dateTime", sorted("("+date+", "+dateTime+")", ""), "XTDE1030"},
		{"sort untyped number", sorted("(xs:untypedAtomic('1'), 1)", ""), "XTDE1030"},
		{"sort untyped string", sorted("(xs:untypedAtomic('1'), '0')", ""), "false/false/"},
		{"sort boolean string", sorted("(true(), 'a')", ""), "XTDE1030"},
		{"sort QNames", sorted("(xs:QName('a'), xs:QName('b'))", ""), "XTDE1030"},
		{"sort one QName", sorted("xs:QName('a')", ""), "false/"},
		{"sort gYears", sorted("(xs:gYear('2001'), xs:gYear('2000'))", ""), "XTDE1030"},
		{"sort dates as text", sorted("("+date+", "+dateTime+")", `data-type="text"`), "false/false/"},
		{"sort float double", sorted("(xs:float('0.1'), 0.1e0)", ""), "true/false/"},
		{"sort float double, numbers", sorted("(xs:float('0.1'), 0.1e0)", `data-type="number"`), "true/false/"},
		{"merge date dateTime", merged(date, dateTime), "XTTE2230"},
		{"merge dates", merged(date, date), "false false/"},
		{"merge float double", merged("xs:float('0.1')", "0.1e0"), "true/false/"},
		{"key -0", keyed("0e0", "-0e0", "no"), "1"},
		{"key NaN", keyed("number('x')", "number('x')", "no"), "0"},
		{"composite key NaN", keyed("(number('x'), 1)", "(number('x'), 1.0)", "yes"), "1"},
		{"key timezone", keyed("xs:time('12:00:00')", "xs:time('12:00:00Z')", "no"), "1"},
		{"key duration", keyed("xs:dayTimeDuration('PT24H')", "xs:duration('P1D')", "no"), "1"},
		{"key duration as text", keyed("xs:dayTimeDuration('PT24H')", "'P1D'", "no"), "0"},
		{"key boolean as text", keyed("true()", "'true'", "no"), "0"},
		{"key date dateTime", keyed(date, dateTime, "no"), "0"},
		{"key binary", keyed("xs:hexBinary('0a')", "xs:hexBinary('0A')", "no"), "1"},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", c.name, c.got, c.want)
		}
	}
}
