package xslt

import (
	"strings"
	"testing"
)

// The parameters fn:serialize takes in a map reach the output method (F&O 3.1
// §14.7.3, Serialization 3.1 §6, §7, §10.1), with the defaults of its table.
func TestSerializeParameters(t *testing.T) {
	const x = `<html xmlns="http://www.w3.org/1999/xhtml"><head/><body><br/><a href="é">l</a></body></html>`
	for _, c := range []struct{ expr, want string }{
		{`serialize($h, map{'method':'html'})`, `<!DOCTYPE html><html><head><meta http-equiv="Content-Type" content="text/html; charset=UTF-8"></head><body><br><a href="%C3%A9">l</a></body></html>`},
		{`serialize($h, map{'method':'html','html-version':4.0,'include-content-type':false()})`, `<html><head></head><body><br><a href="%C3%A9">l</a></body></html>`},
		{`serialize($h, map{'method':'html','version':'4.01','include-content-type':false()})`, `<html><head></head><body><br><a href="%C3%A9">l</a></body></html>`},
		{`serialize($h, map{'method':'html','html-version':4.0,'media-type':'text/x','escape-uri-attributes':false()})`, `<html><head><meta http-equiv="Content-Type" content="text/x; charset=UTF-8"></head><body><br><a href="é">l</a></body></html>`},
		{`serialize($x, map{'method':'xhtml'})`, `<!DOCTYPE html>` + strings.Replace(strings.Replace(strings.Replace(x, `<head/>`, `<head><meta http-equiv="Content-Type" content="text/html; charset=UTF-8" /></head>`, 1), "é", "%C3%A9", 1), "<br/>", "<br />", 1)},
		{`serialize($x, map{'method':'xhtml','html-version':4.0,'include-content-type':false(),'escape-uri-attributes':false()})`, strings.Replace(strings.Replace(x, "<head/>", "<head></head>", 1), "<br/>", "<br />", 1)},
		// Without a namespace "br" is an HTML element for HTML 5 only (§6).
		{`serialize($h/html/body/br, map{'method':'xhtml','html-version':1.0})`, `<br></br>`},
		{`serialize($h/html/body/br, map{'method':'xhtml'})`, `<br />`},
		// The adaptive method hands the parameters on to the xml method.
		{`serialize($c, map{'method':'adaptive','cdata-section-elements':QName('','a')})`, `<a><![CDATA[1<2]]></a>`},
		{`serialize($c, map{'method':'adaptive','doctype-system':'s'})`, `<!DOCTYPE a SYSTEM "s"><a>1&lt;2</a>`},
		{`serialize($c, map{'method':'adaptive','standalone':true(),'omit-xml-declaration':false()})`, `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><a>1&lt;2</a>`},
		// A text node by itself has no parent in what is serialized (§2).
		{`serialize($c/a/text(), map{'method':'xml','cdata-section-elements':QName('','a')})`, `1&lt;2`},
		{`serialize($c, map{'method':'html','encoding':'nope'})`, `SESU0007`},
		{`serialize($p, map{'method':'html'})`, `SERE0015`},
		{`serialize($n, map{'encoding':'us-ascii'})`, `SERE0008`},
	} {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:err="http://www.w3.org/2005/xqt-errors" exclude-result-prefixes="#all">
<xsl:output method="text"/>
<xsl:variable name="h"><html><head/><body><br/><a href="é">l</a></body></html></xsl:variable>
<xsl:variable name="x">` + x + `</xsl:variable>
<xsl:variable name="c"><a>1&lt;2</a></xsl:variable>
<xsl:variable name="p"><xsl:processing-instruction name="q">a>b</xsl:processing-instruction></xsl:variable>
<xsl:variable name="n"><é/></xsl:variable>
<xsl:template match="/"><xsl:try select="` + strings.ReplaceAll(c.expr, `"`, "&quot;") + `"><xsl:catch select="local-name-from-QName($err:code)"/></xsl:try></xsl:template></xsl:stylesheet>`
		got, err := specRun(sheet, "<z/>")
		if err != nil {
			got = err.Error()
		}
		if strings.ReplaceAll(got, "\n", "") != c.want {
			t.Errorf("%s\n got %s\nwant %s", c.expr, got, c.want)
		}
	}
}
