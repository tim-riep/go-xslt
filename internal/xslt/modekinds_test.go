package xslt

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// TestModeKindsMatchWalk pins the kind memo of matchingTemplates to the walk
// over the rules: for every node of a document, in the unnamed mode and a
// named one, the memo's list is the walk's, element for element; and a mode
// with a rule that reads more than a kind keeps the walk.
func TestModeKindsMatchWalk(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">`
	cases := []struct {
		src      string
		unnamed  bool // every rule of the unnamed mode is kind-only
		namedAll bool // the same for mode m
	}{
		{head + `<xsl:template match="@*|node()"><xsl:copy><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template></xsl:stylesheet>`, true, true},
		{head + `<xsl:template match="/"/><xsl:template match="*"/><xsl:template match="text()"/><xsl:template match="@*" mode="m"/></xsl:stylesheet>`, false, true}, // "/" is an absolute pattern, not a kind test
		{head + `<xsl:template match="*"/><xsl:template match="node()" priority="2"/><xsl:template match="comment()|processing-instruction()" mode="#all"/><xsl:template match="text()" mode="m"/></xsl:stylesheet>`, true, true},
		{head + `<xsl:template match="@*|node()"/><xsl:template match="order"/></xsl:stylesheet>`, false, true},
		{head + `<xsl:template match="*[@a]"/><xsl:template match="node()" mode="m"/></xsl:stylesheet>`, false, true},
		{head + `<xsl:template match="node()"/><xsl:template match="e" mode="m"/><xsl:template match="node()" mode="m"/></xsl:stylesheet>`, true, false},
		{head + `<xsl:template name="n"/><xsl:template match="document-node()"/></xsl:stylesheet>`, false, true},
	}
	doc, err := xmltree.Parse(`<r a="1" xmlns:p="urn:p">t<!--c--><?pi x?><e b="2"><order/></e></r>`)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []*xmltree.Node
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		nodes = append(nodes, n)
		nodes = append(nodes, n.Attrs...)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	nodes = append(nodes, &xmltree.Node{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: "p"}, Value: "urn:p"})
	for i, c := range cases {
		ss, err := Compile(c.src)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		ss.NoNextMatch = false // whole lists, not only the winning rule
		for _, mode := range []string{"", "m"} {
			eng := &engine{sheet: ss}
			want := c.unnamed
			if mode != "" {
				want = c.namedAll
			}
			if got := eng.modeKinds(mode) != nil; got != want {
				t.Errorf("case %d mode %q: memo %v, want %v", i, mode, got, want)
			}
			for _, n := range nodes {
				a := eng.matchingTemplates(n, mode)
				b := eng.matchingTemplatesWalk(n, ss.modeRules.of(mode).rules, false)
				if len(a) != len(b) {
					t.Errorf("case %d mode %q node kind %d: memo %d candidates, walk %d", i, mode, n.Kind, len(a), len(b))
					continue
				}
				for j := range a {
					if a[j] != b[j] {
						t.Errorf("case %d mode %q node kind %d: candidate %d differs", i, mode, n.Kind, j)
					}
				}
				// (The list kept for a kind, which every node of it is given.)
				if a := ss.modeRules.of(mode).cands[xpath.MatchKind(n)]; cap(a) != len(a) {
					t.Errorf("case %d mode %q node kind %d: list of %d has capacity %d", i, mode, n.Kind, len(a), cap(a))
				}
			}
		}
	}
}
