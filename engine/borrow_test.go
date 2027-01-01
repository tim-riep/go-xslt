package engine_test

import (
	"sync"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

const borrowHead = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" expand-text="yes"><xsl:output omit-xml-declaration="yes"/>`

// Content that an expression looks at, or that is numbered, is made of nodes of its own
// although the output is final: nothing writes to the shared Document.
func TestBorrowLeavesTheDocumentAlone(t *testing.T) {
	for name, body := range map[string]string{
		"perform-sort":   `<xsl:template match="/"><o><xsl:perform-sort><xsl:sort select="name(.//b/../..)"/><z><xsl:copy-of select="r/a"/></z><y><xsl:copy-of select="r/a"/></y></xsl:perform-sort></o></xsl:template>`,
		"message":        `<xsl:template match="/"><o><xsl:try><xsl:message terminate="yes"><w><xsl:copy-of select="r/a"/></w></xsl:message><xsl:catch xmlns:err="http://www.w3.org/2005/xqt-errors">{name($err:value//b/../..)}</xsl:catch></xsl:try></o></xsl:template>`,
		"assert":         `<xsl:template match="/"><o><xsl:try><xsl:assert test="false()"><w><xsl:copy-of select="r/a"/></w></xsl:assert><xsl:catch xmlns:err="http://www.w3.org/2005/xqt-errors">{name($err:value//b/../..)}</xsl:catch></xsl:try></o></xsl:template>`,
		"typed template": `<xsl:template match="/" as="node()*"><xsl:sequence select="r/i"/><w><xsl:copy-of select="r/a"/></w></xsl:template>`,
	} {
		src := `<r><a><b/></a>`
		for range 40 {
			src += `<i/>`
		}
		src += `</r>`
		doc, _ := engine.ParseDocument(engine.DocumentRequest{Source: src})
		if doc == nil {
			t.Fatal("no document")
		}
		look, d := engine.Compile(engine.Request{Stylesheet: borrowHead + `<xsl:template match="/"><o>{(//i[1] | //b | //a | /r)!name()} {r/a &lt;&lt; r/i[1]} {r/i[1] &lt;&lt; //b} {count(//b/ancestor::* | r)}</o></xsl:template></xsl:stylesheet>`})
		ss, d2 := engine.Compile(engine.Request{Stylesheet: borrowHead + body + `</xsl:stylesheet>`})
		if ss == nil || look == nil {
			t.Fatal(d, d2)
		}
		run := func(s *engine.Stylesheet) string {
			r := s.Transform(engine.TransformRequest{Document: doc})
			if len(r.Diagnostics) > 0 {
				return r.Diagnostics[0].Message
			}
			return r.Output
		}
		before := run(look)
		var wg sync.WaitGroup
		outs := [2]string{}
		for i := range outs {
			wg.Add(1)
			go func() { defer wg.Done(); outs[i] = run(ss) }()
		}
		wg.Wait()
		if after := run(look); after != before {
			t.Errorf("%s: the shared Document was changed", name)
		}
	}
}
