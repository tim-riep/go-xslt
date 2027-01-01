package xslt

import (
	"strings"
	"testing"
)

// A namespace node an element inherits is one node, however often the axis is
// asked for it (XDM 3.1 §6.4): in two expressions, in a key with two
// declarations, in a pattern with a position.
func TestInheritedNamespaceNodeIdentity(t *testing.T) {
	const src = `<a xmlns:p="u" xmlns:q="v"><b/></a>`
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/>` +
		`<xsl:key name="k" match="namespace-node()" use="name()"/><xsl:key name="k" match="b/namespace::*" use="name()"/>` +
		`<xsl:template match="namespace::*[1]" mode="m">[1]</xsl:template><xsl:template match="namespace::*[2]" mode="m">[2]</xsl:template>` +
		`<xsl:template match="namespace::*[last()]" mode="m">[last]</xsl:template>` +
		`<xsl:template match="/"><xsl:variable name="x" select="//b/namespace::p"/><xsl:variable name="y" select="//b/namespace::*[name() = 'p']"/>` +
		`<xsl:variable name="all" select="//namespace::*"/>`
	const tail = `</xsl:template></xsl:stylesheet>`
	var cases []insCase
	for _, c := range [][2]string{
		{"$x is $y", "true"},
		{"$x is /a/namespace::p", "false"},
		{"count($x | $y)", "1"},
		{"count(($x, $y)/.)", "1"},
		{"count($x except $y)", "0"},
		{"count($x intersect $y)", "1"},
		{"$x << $y or $y << $x", "false"},
		{"count(//b/namespace::*[. << $x]) + count(//b/namespace::*[. >> $x]) + 1 = count(//b/namespace::*)", "true"},
		{"deep-equal(//b/namespace::*/name(), (//b/namespace::p | //b/namespace::* | //b/namespace::q)/name())", "true"},
		{"count(outermost(($x, $y)))", "1"},
		{"count(key('k', 'p')), count(key('k', ('p', 'q')) | $x)", "2 4"},
		{"count($all), count($all | //namespace::*), count(//b/namespace::*[. intersect $all])", "6 6 3"},
		{"(//b/namespace::* ! generate-id()) = generate-id($x)", "true"},
	} {
		cases = append(cases, insCase{c[0], head + `<xsl:value-of select="` + strings.ReplaceAll(c[0], "<<", "&lt;&lt;") + `"/>` + tail, src, c[1], ""})
	}
	cases = append(cases, insCase{"positions in a pattern", head + `<xsl:apply-templates select="//b/namespace::*" mode="m"/>` + tail, src, "[1][2][last]", ""})
	insEnv{}.check(t, cases)
}
