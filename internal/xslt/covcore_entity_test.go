package xslt

import (
	"path/filepath"
	"testing"
)

// A module spliced in from an external entity names its own modules relative
// to the entity, for static declarations too (§3.11).
func TestCoreEntityModules(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, filepath.Join("x", "imp.xsl"), specXML(`<xsl:param name="s" static="yes" select="'x'"/>`))
	specWrite(t, dir, filepath.Join("x", "e.ent"), `<xsl:import href="imp.xsl"/>`)
	specWrite(t, dir, "imp.xsl", specXML(`<xsl:param name="s" static="yes" select="'wrong'"/>`))
	specCheck(t, dir, specCase{name: "entity", want: "x", sheet: `<!DOCTYPE xsl:stylesheet [<!ENTITY e SYSTEM "x/e.ent">]><xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">&e;<xsl:output method="text"/><xsl:template match="/"><xsl:value-of _select="'{$s}'"/></xsl:template></xsl:stylesheet>`})
	// A module that is not there, and one the host has not allowed.
	specCheck(t, dir, specCase{name: "missing", code: "XTSE0165", sheet: specXML(`<xsl:import href="none.xsl"/>`)})
}
