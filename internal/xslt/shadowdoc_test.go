package xslt

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// TestStaticExpressionsReadDocuments: a static expression may read documents and
// texts, in a shadow attribute as in use-when and a static variable (XSLT 3.0 §9.7).
func TestStaticExpressionsReadDocuments(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "c.xml"), []byte(`<c>v</c>`), 0o644); err != nil {
		t.Fatal(err)
	}
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/>
<xsl:variable name="d" static="yes" select="doc('c.xml')"/>
<xsl:template match="/"><xsl:value-of _select="'{doc('c.xml')/c}{$d/c}{unparsed-text('c.xml')}'"/><xsl:text use-when="doc-available('c.xml')">!</xsl:text></xsl:template></xsl:stylesheet>`
	ss, err := CompileFromFS(sheet, dir, fsaccess.New(dir))
	if err != nil {
		t.Fatal(err)
	}
	res, err := ss.TransformFull("<a/>", nil, dir)
	if err != nil || res.Output != "vv<c>v</c>!" {
		t.Errorf("%v %v", res, err)
	}
	if _, err := CompileFromFS(sheet, dir, fsaccess.New(t.TempDir())); err == nil {
		t.Error("read a file outside of the allowed directories")
	}
}
