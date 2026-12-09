package xslt

import (
	"strings"
	"testing"
)

// TestKeyMemoAnswersLikeTheIndex pins key()'s two memos (keyState: the
// last index, the last name's declarations) to what the maps and the
// declarations say: calls that alternate between two key names, between two
// trees of one name, a composite key, a key with a collation, and a key
// whose name is unknown, in one run, give the answers each lookup gives on
// its own.
func TestKeyMemoAnswersLikeTheIndex(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xsl:output method="text"/>
  <xsl:key name="by-id" match="o" use="@id"/>
  <xsl:key name="by-c" match="o" use="@c"/>
  <xsl:key name="pair" match="o" use="(@id, @c)" composite="yes"/>
  <xsl:key name="ci" match="o" use="@c" collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"/>
  <xsl:variable name="other"><r><o id="a" c="Y"/><o id="b" c="Y"/><o id="a" c="X"/></r></xsl:variable>
  <xsl:template match="/">
    <xsl:for-each select="/r/o">
      <xsl:value-of select="@id, count(key('by-id', @id)), count(key('by-c', @c)), count(key('by-id', @id, $other)), count(key('by-c', @c, $other)), count(key('pair', (@id, @c))), count(key('ci', lower-case(@c))), count(key('by-id', @id))"/>
      <xsl:text>;</xsl:text>
    </xsl:for-each>
  </xsl:template>
</xsl:stylesheet>`
	const src = `<r><o id="a" c="X"/><o id="b" c="X"/><o id="a" c="Y"/><o id="c" c="Z"/></r>`
	got := transform(t, sheet, src, nil)
	// Per o: id, by-id here, by-c here, by-id in $other, by-c in $other,
	// pair here, ci here (case-insensitive), by-id here again.
	want := "a 2 2 2 1 1 2 2;b 1 2 1 1 1 2 1;a 2 1 2 2 1 1 2;c 1 1 0 0 1 1 1;"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	// An unknown key name is still XTDE1260, after known ones were looked up.
	bad := strings.Replace(sheet, `count(key('by-id', @id))"/>`, `count(key('by-id', @id)), count(key('nope', @id))"/>`, 1)
	ss, err := Compile(bad)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ss.Transform(src, nil); err == nil || !strings.Contains(err.Error(), "XTDE1260") {
		t.Fatalf("unknown key: err = %v, want XTDE1260", err)
	}
	// A circular key is still XTDE0640 with the memo of another key warm.
	circ := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:key name="k1" match="o" use="@id"/>
  <xsl:key name="k2" match="o" use="count(key('k2', @id))"/>
  <xsl:template match="/"><xsl:value-of select="count(key('k1', 'a')), count(key('k1', 'a')), count(key('k2', 'a'))"/></xsl:template>
</xsl:stylesheet>`
	ss, err = Compile(circ)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ss.Transform(src, nil); err == nil || !strings.Contains(err.Error(), "XTDE0640") {
		t.Fatalf("circular key: err = %v, want XTDE0640", err)
	}
}
