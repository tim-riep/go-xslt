package xslt

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// findEl returns the first element named local (in the XSLT namespace) with
// the given name attribute, or the first such element when name is "".
func findEl(n *xmltree.Node, local, name string) *xmltree.Node {
	if n.Kind == xmltree.KindElement && n.Name.Space == NS && n.Name.Local == local {
		if v, _ := n.AttrLocal("name"); name == "" || v == name {
			return n
		}
	}
	for _, c := range n.Children {
		if e := findEl(c, local, name); e != nil {
			return e
		}
	}
	return nil
}

// TestTypedSubsetDecision checks suppliedSubsetOfTyped: a with-param whose
// select is a subset shape over a variable lexically bound to the same plain
// node type is known to match a '*' parameter; every other shape takes the
// check.
func TestTypedSubsetDecision(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">`
	// Each case: the stylesheet; the decision for the FIRST xsl:with-param
	// against the xsl:param named "p" of the template named "t".
	cases := []struct {
		src  string
		want bool
	}{
		// the recursive walk: the template's own param, no content
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="subsequence($p, 2)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, true},
		// a local variable with a select
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:variable name="v" as="element(order)*" select="orders/order"/><xsl:for-each select="1 to 3"><xsl:call-template name="t"><xsl:with-param name="p" select="subsequence($v, ., 1)"/></xsl:call-template></xsl:for-each></xsl:template></xsl:stylesheet>`, true},
		// the other subset shapes
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="$p[price > 1][2]"/></xsl:call-template></xsl:template></xsl:stylesheet>`, true},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="reverse(tail(remove(head($p), 1)))"/></xsl:call-template></xsl:template></xsl:stylesheet>`, true},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="$p"/></xsl:call-template></xsl:template></xsl:stylesheet>`, true},
		// node() and attribute(N), a braced name
		{head + `<xsl:template name="t"><xsl:param name="p" as="node()*"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($p)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, true},
		{head + `<xsl:template name="t"><xsl:param name="p" as="attribute(id)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($p)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, true},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(Q{urn:x}order)*"/><xsl:variable name="v" as="element(Q{urn:x}order)*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, true},
		// not a subset shape
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="($p, $p)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="insert-before($p, 1, $p)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="$p/order"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="subsequence($p, ?)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		// the receiving type admits not any number
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)+"/><xsl:call-template name="t"><xsl:with-param name="p" select="subsequence($p, 2)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)"/><xsl:call-template name="t"><xsl:with-param name="p" select="$p"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		// another item type, a typed element, an atomic type
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:variable name="v" as="element(item)*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:variable name="v" as="element()*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order, xs:untyped)*" xmlns:xs="http://www.w3.org/2001/XMLSchema"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($p)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="xs:integer*" xmlns:xs="http://www.w3.org/2001/XMLSchema"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($p)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		// a prefixed name in the type
		{head + `<xsl:template name="t" xmlns:o="urn:o"><xsl:param name="p" as="element(o:order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($p)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		// the variable's value is not checked: a body, no as, a static one
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:variable name="v" as="element(order)*"><xsl:sequence select="()"/></xsl:variable><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:variable name="v" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:param name="q" as="element(order)*"><order/></xsl:param><xsl:call-template name="t"><xsl:with-param name="p" select="tail($q)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:variable name="v" static="yes" as="element(order)*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		// a nearer declaration shadows the typed one
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:variable name="v" as="element(order)*" select="()"/><xsl:for-each select="1"><xsl:variable name="v" select="'x'"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:for-each></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t" xmlns:f="urn:f"><xsl:param name="p" as="element(order)*"/><xsl:variable name="v" as="element(order)*" select="()"/><xsl:variable name="f:v" select="'x'"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		// a global, a prefixed reference
		{head + `<xsl:variable name="v" as="element(order)*" select="()"/><xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t" xmlns:f="urn:f"><xsl:param name="p" as="element(order)*"/><xsl:variable name="f:v" as="element(order)*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($f:v)"/></xsl:call-template></xsl:template></xsl:stylesheet>`, false},
		// through xsl:catch, xsl:on-completion
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:try><xsl:variable name="v" as="element(order)*" select="()"/><xsl:catch><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:catch></xsl:try></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:iterate select="1"><xsl:param name="q" as="element(order)*" select="()"/><xsl:on-completion><xsl:call-template name="t"><xsl:with-param name="p" select="tail($q)"/></xsl:call-template></xsl:on-completion></xsl:iterate></xsl:template></xsl:stylesheet>`, false},
		// an xsl:iterate param (rebound per iteration)
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:iterate select="1 to 3"><xsl:param name="q" as="element(order)*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($q)"/></xsl:call-template></xsl:iterate></xsl:template></xsl:stylesheet>`, false},
		// a different default element namespace at the two elements
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:for-each select="1" xpath-default-namespace="urn:x"><xsl:variable name="v" as="element(order)*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:for-each></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(order)*"/><xsl:for-each select="1" xpath-default-namespace="urn:x"><xsl:variable name="v" as="element(*)*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:for-each></xsl:template></xsl:stylesheet>`, false},
		{head + `<xsl:template name="t"><xsl:param name="p" as="element(*)*"/><xsl:for-each select="1" xpath-default-namespace="urn:x"><xsl:variable name="v" as="element(*)*" select="()"/><xsl:call-template name="t"><xsl:with-param name="p" select="tail($v)"/></xsl:call-template></xsl:for-each></xsl:template></xsl:stylesheet>`, true},
	}
	for i, c := range cases {
		doc, err := xmltree.Parse(c.src)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		tmpl := findEl(doc, "template", "t")
		pEl := findEl(tmpl, "param", "p")
		wp := findEl(tmpl, "with-param", "")
		if pEl == nil || wp == nil {
			t.Fatalf("case %d: elements not found", i)
		}
		as, _ := pEl.AttrLocal("as")
		sel, _ := wp.AttrLocal("select")
		ps, err := xpath.Parse(sel)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		p := &VarDef{name: xmltree.Name{Local: "p"}, as: as, el: pEl, isParam: true}
		cp := &VarDef{name: xmltree.Name{Local: "p"}, sel: ps, el: wp}
		if got := suppliedSubsetOfTyped(cp, p); got != c.want {
			t.Errorf("case %d: decision %v, want %v\n%s", i, got, c.want, c.src)
		}
	}
}

// TestTypedSubsetStillChecks runs the recursive walk whose check is skipped
// and a call where the supplied subset is of the wrong type, which must
// still be XTTE0590.
func TestTypedSubsetStillChecks(t *testing.T) {
	const walk = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xsl:output method="text"/>
  <xsl:template name="walk" as="xs:decimal">
    <xsl:param name="nodes" as="element(order)*"/>
    <xsl:param name="acc" as="xs:decimal"/>
    <xsl:choose>
      <xsl:when test="empty($nodes)"><xsl:sequence select="$acc"/></xsl:when>
      <xsl:otherwise>
        <xsl:call-template name="walk">
          <xsl:with-param name="nodes" select="subsequence($nodes, 2)"/>
          <xsl:with-param name="acc" select="$acc + xs:decimal($nodes[1]/price)"/>
        </xsl:call-template>
      </xsl:otherwise>
    </xsl:choose>
  </xsl:template>
  <xsl:template match="/">
    <xsl:variable name="orders" as="element(order)*" select="orders/order"/>
    <xsl:call-template name="walk">
      <xsl:with-param name="nodes" select="subsequence($orders, 2)"/>
      <xsl:with-param name="acc" select="0"/>
    </xsl:call-template>
  </xsl:template>
</xsl:stylesheet>`
	const src = `<orders><order><price>1.5</price></order><order><price>2</price></order><order><price>3.25</price></order></orders>`
	ss, err := Compile(walk)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := ss.Transform(src, nil)
	if err != nil || out != "5.25" {
		t.Fatalf("walk: %q, %v", out, err)
	}
	// The same walk, but $orders holds items and the param wants orders: the
	// subset shape is over a variable of another type, so the check runs.
	bad := strings.Replace(walk, `as="element(order)*" select="orders/order"`, `as="element(item)*" select="orders/item"`, 1)
	bad = strings.Replace(bad, `<orders>`, ``, 1)
	ss, err = Compile(bad)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = ss.Transform(`<orders><item/><item/><order><price>1</price></order></orders>`, nil)
	if err == nil || !strings.Contains(err.Error(), "XTTE0590") {
		t.Fatalf("wrong-typed subset: %v", err)
	}
}
