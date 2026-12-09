package xslt

import "testing"

// TestRecycledFramesKeepCapturedBindings runs templates and functions
// whose frames go to the engine's free list (recycleFrame, a list linked
// through scopeFrame.next) and are reused by later calls, while function
// items made in some of the calls hold their frames: a recursion 50 deep
// whose every level makes a closure over its parameter and a local, and
// applies all of them after the descent. The closures must see the values
// of their own call, not those a later call bound into a reused frame, and
// a frame reused for a call must start empty (a missing local is an error,
// not a stale value).
func TestRecycledFramesKeepCapturedBindings(t *testing.T) {
	const ss = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"
  xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f">
  <xsl:output method="text"/>
  <xsl:template name="down" as="function(*)*">
    <xsl:param name="n" as="xs:integer"/>
    <xsl:variable name="sq" select="$n * $n"/>
    <xsl:variable name="fn" select="function() { $n + $sq }"/>
    <xsl:choose>
      <xsl:when test="$n le 0"><xsl:sequence select="()"/></xsl:when>
      <xsl:otherwise>
        <xsl:variable name="rest" as="function(*)*">
          <xsl:call-template name="down"><xsl:with-param name="n" select="$n - 1"/></xsl:call-template>
        </xsl:variable>
        <xsl:sequence select="(if ($n mod 2 = 0) then $fn else (), $rest)"/>
      </xsl:otherwise>
    </xsl:choose>
  </xsl:template>
  <xsl:function name="f:mk" as="function(*)">
    <xsl:param name="k" as="xs:integer"/>
    <xsl:variable name="d" select="$k * 10"/>
    <xsl:sequence select="function() { $k + $d }"/>
  </xsl:function>
  <xsl:function name="f:plain" as="xs:integer">
    <xsl:param name="k" as="xs:integer"/>
    <xsl:variable name="d" select="$k * 10"/>
    <xsl:sequence select="$k + $d"/>
  </xsl:function>
  <xsl:template match="/">
    <xsl:variable name="fs" as="function(*)*">
      <xsl:call-template name="down"><xsl:with-param name="n" select="50"/></xsl:call-template>
    </xsl:variable>
    <xsl:variable name="gs" select="for $i in 1 to 20 return (f:mk($i), f:plain($i))"/>
    <xsl:value-of select="sum($fs ! .()), count($fs), sum($gs ! (if (. instance of function(*)) then .() else .))" separator=" "/>
  </xsl:template>
</xsl:stylesheet>`
	sheet, err := Compile(ss)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := sheet.Transform(`<r/>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	// sum of n + n^2 over even n in 2..50: 650 + 22100; 25 closures;
	// 2 * 11 * (1 + … + 20) = 4620.
	if want := "22750 25 4620"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}
