package xslt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// accTestDoc writes a random document of elements a, b and c, texts and comments.
func accTestDoc(r *rand.Rand, b *strings.Builder, depth int) {
	for range r.Intn(4) + 1 {
		switch n := r.Intn(6); {
		case n < 4 && depth > 0:
			name := string(rune('a' + r.Intn(3)))
			fmt.Fprintf(b, `<%s n="%d">`, name, r.Intn(5))
			accTestDoc(r, b, depth-1)
			fmt.Fprintf(b, `</%s>`, name)
		case n == 4:
			b.WriteString("<!--c-->")
		default:
			b.WriteString("t<?p?>")
		}
	}
}

// TestAccumulatorsMatchTheirDefinition compares the values of accumulators at
// every node of several trees, asked in turns and out of order, with what the
// nodes before it say (XSLT 3.0 §18.2.2).
func TestAccumulatorsMatchTheirDefinition(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema">
<xsl:mode use-accumulators="#all"/>
<xsl:accumulator name="entered" initial-value="0" as="xs:integer">
  <xsl:accumulator-rule match="a|b" select="$value + 1"/></xsl:accumulator>
<xsl:accumulator name="left" initial-value="0" as="xs:integer">
  <xsl:accumulator-rule match="a[@n > 1]" phase="end" select="$value + 1"/></xsl:accumulator>
<xsl:accumulator name="open" initial-value="()" as="xs:string*">
  <xsl:accumulator-rule match="*" select="$value, name()"/>
  <xsl:accumulator-rule match="*" phase="end" select="$value[position() lt last()]"/></xsl:accumulator>
<xsl:accumulator name="both" initial-value="'-'">
  <xsl:accumulator-rule match="node()" select="'none'"/>
  <xsl:accumulator-rule match="*:c | a/b"><xsl:sequence select="string(accumulator-before('entered') + accumulator-before('left'))"/></xsl:accumulator-rule></xsl:accumulator>
<xsl:template match="/">
  <xsl:variable name="copy"><xsl:copy-of select="r/*"/></xsl:variable>
  <xsl:variable name="trees" select="., $copy, parse-xml(serialize(r)), parse-xml('&lt;a>&lt;b/>&lt;/a>')"/>
  <xsl:for-each select="for $i in 1 to 40 return for $t in $trees return $t/descendant-or-self::node()[(position() * 7) mod 40 = $i - 1]">
    <xsl:variable name="n" select="."/>
    <xsl:variable name="done" select="preceding::node()"/>
    <xsl:variable name="up" select="ancestor-or-self::node()"/>
    <xsl:variable name="in" select="descendant::node()"/>
    <xsl:variable name="e" select="count(($done | $up)[self::a or self::b])"/>
    <xsl:variable name="l" select="count($done[self::a[@n > 1]])"/>
    <xsl:if test="not(accumulator-before('entered') = $e
      and accumulator-after('entered') = $e + count($in[self::a or self::b])
      and accumulator-before('left') = $l
      and accumulator-after('left') = $l + count(($n | $in)[self::a[@n > 1]])
      and deep-equal(accumulator-before('open'), $up/self::*/name())
      and deep-equal(accumulator-after('open'), ancestor::*/name())
      and accumulator-before('both') = (if (self::document-node()) then '-' else if (self::c or self::b/parent::a) then string($e + $l) else 'none'))">
      <wrong><xsl:copy-of select="path()"/></wrong>
    </xsl:if>
    <xsl:text>.</xsl:text>
  </xsl:for-each>
</xsl:template></xsl:stylesheet>`
	r := rand.New(rand.NewSource(5))
	for i := range 30 {
		var b strings.Builder
		b.WriteString("<r>")
		accTestDoc(r, &b, 4)
		b.WriteString("</r>")
		out, err := mtERun(t, sheet, b.String())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "wrong") || !strings.Contains(out, "..") {
			t.Fatalf("document %d: %.400s\n%s", i, out, b.String())
		}
	}
}

// TestAccTreeForms checks that the list a finished tree has and the map of a
// tree being streamed give the same values.
func TestAccTreeForms(t *testing.T) {
	doc, err := xmltree.Parse(`<r><a/><b><a/>t</b><a/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	list, byNode := &accTree{}, &accTree{byNode: map[*xmltree.Node]accPair{}}
	var all []*xmltree.Node
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		all = append(all, n)
		at := len(list.spans)
		list.values = append(list.values, xpath.Object(float64(at)), xpath.Object(float64(-at)))
		list.spans = append(list.spans, accSpan{int32(n.Order()), int32(2 * at), int32(2*at + 1)})
		byNode.byNode[n] = accPair{float64(at), float64(-at), true}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	for i := range 200 {
		n := all[(i*i+3*i)%len(all)]
		for _, after := range []bool{false, true} {
			a, okA := list.at(n, after)
			b, okB := byNode.at(n, after)
			if !okA || !okB || a != b {
				t.Fatalf("%d: %v %v, %v %v", i, a, okA, b, okB)
			}
		}
	}
	list.spans[3].after = -1
	if _, ok := list.at(all[3], true); ok {
		t.Error("a node the walk is still in has no value after it")
	}
	if last, count := 0, 0; !accNumbered(doc, &last, &count) || count != len(all) {
		t.Errorf("accNumbered counts %d of %d", count, len(all))
	}
	el := xmltree.NewElement(xmltree.Name{Local: "x"})
	el.Append(xmltree.NewText("t"))
	if last, count := 0, 0; accNumbered(el, &last, &count) {
		t.Error("a tree without orders is not numbered")
	}
}
