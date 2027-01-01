package xslt

import (
	"regexp"
	"strings"
	"testing"
)

// The ids of generate-id are the same in every run, differ for all nodes a run ever
// had, those of trees it has long dropped included, and consist of ASCII
// letters and digits (F&O 3.1 §14.5.4).
func TestGenerateIDs(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:f="urn:f" xmlns:xs="http://www.w3.org/2001/XMLSchema">
<xsl:output method="text"/>
<xsl:function name="f:id"><xsl:param name="i"/><xsl:variable name="v"><x><xsl:value-of select="$i"/></x></xsl:variable><xsl:sequence select="generate-id($v/x)"/></xsl:function>
<xsl:variable name="inner"><xsl:document><xsl:copy-of select="."/></xsl:document></xsl:variable>
<xsl:variable name="t"><xsl:sequence select="transform(map{'stylesheet-text':$s,'source-node':/})?output"/></xsl:variable>
<xsl:variable name="s" as="xs:string">&lt;xsl:transform version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">&lt;xsl:template match="/">&lt;i>&lt;xsl:value-of select="generate-id(z)"/>&lt;/i>&lt;/xsl:template>&lt;/xsl:transform></xsl:variable>
<xsl:key name="k" match="z" use="generate-id()"/>
<xsl:template match="/"><xsl:value-of select="generate-id(.), generate-id(z), generate-id($inner/z), for $i in 1 to 5000 return f:id($i), z/namespace::*/generate-id()"/><xsl:value-of select="'|', count(key('k', generate-id(z))), generate-id(z) = z/generate-id(), $t/i = generate-id(z)"/></xsl:template></xsl:stylesheet>`
	var first string
	for range 3 {
		got, err := specRun(sheet, `<z xmlns:a-b="urn:1" xmlns:ab="urn:2"/>`)
		if err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = got
		} else if got != first {
			t.Fatal("another run gives other ids")
		}
	}
	ids, rest, _ := strings.Cut(first, "|")
	if strings.TrimSpace(rest) != "1 true true" {
		t.Errorf("got %q", rest)
	}
	seen := map[string]bool{}
	for _, id := range strings.Fields(ids) {
		if seen[id] || !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`).MatchString(id) {
			t.Fatalf("id %q stands for two nodes or is no id", id)
		}
		seen[id] = true
	}
	if len(seen) != 5006 {
		t.Errorf("%d ids", len(seen))
	}
}
