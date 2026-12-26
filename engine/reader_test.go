package engine_test

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

func TestTransformFromReader(t *testing.T) {
	res := engine.TransformFromReader(strings.NewReader("<a>x</a>"), engine.Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
<xsl:output method="text"/><xsl:template match="a">[<xsl:value-of select="."/>]</xsl:template></xsl:stylesheet>`})
	if res.HasErrors() || res.Output != "[x]" {
		t.Errorf("%+v", res)
	}
}
