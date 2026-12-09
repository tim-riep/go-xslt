package xslt

import (
	"strings"
	"testing"
)

// TestUserFunctionArgsOnStack runs stylesheet functions whose arguments
// live on the evaluation's ArgStack (xpath.hostArgsOnStack): nested calls
// of different arities inside an argument, the context item as an
// argument, a memoized function (its key is built from the arguments), a
// function reached through a second prefix of its namespace, a type error
// in an argument (XTTE0790) and a prefix bound to the F&O namespace, which
// keeps the heap slice. The results are the values the functions compute,
// which is what a slot overwritten by a nested call would change.
func TestUserFunctionArgsOnStack(t *testing.T) {
	const ss = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"
  xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" xmlns:g="urn:f" xmlns:xfn="http://www.w3.org/2005/xpath-functions">
  <xsl:output method="text"/>
  <xsl:function name="f:add" as="xs:integer">
    <xsl:param name="a" as="xs:integer"/><xsl:param name="b" as="xs:integer"/>
    <xsl:sequence select="$a + $b"/>
  </xsl:function>
  <xsl:function name="f:three" as="xs:string">
    <xsl:param name="a"/><xsl:param name="b"/><xsl:param name="c"/>
    <xsl:sequence select="string-join(($a, $b, $c) ! string(.), ',')"/>
  </xsl:function>
  <xsl:function name="f:fib" as="xs:integer" new-each-time="no">
    <xsl:param name="n" as="xs:integer"/>
    <xsl:sequence select="if ($n lt 2) then $n else f:fib($n - 1) + f:fib($n - 2)"/>
  </xsl:function>
  <xsl:function name="f:name" as="xs:string">
    <xsl:param name="e" as="element()"/>
    <xsl:sequence select="concat(name($e), '=', f:add(xs:integer($e/@n), count($e/*)))"/>
  </xsl:function>
  <xsl:template match="/">
    <xsl:for-each select="/r/e">
      <xsl:value-of select="f:name(.)"/>
      <xsl:text>;</xsl:text>
      <xsl:value-of select="f:three(f:add(1, f:add(2, 3)), g:add(@n, 10), f:fib(xs:integer(@n)))"/>
      <xsl:text>;</xsl:text>
      <xsl:value-of select="xfn:string-join((f:three('a', 'b', 'c'), f:add(1, 1)), '/')"/>
      <xsl:text>&#10;</xsl:text>
    </xsl:for-each>
  </xsl:template>
</xsl:stylesheet>`
	sheet, err := Compile(ss)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := sheet.Transform(`<r><e n="5"><x/><y/></e><e n="10"/></r>`, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "e=7;6,15,5;a,b,c/2\ne=10;6,20,55;a,b,c/2\n"
	if out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	// A type error in an argument is reported as before.
	bad := strings.Replace(ss, `f:add(1, f:add(2, 3))`, `f:add('x', 1)`, 1)
	sheet, err = Compile(bad)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = sheet.Transform(`<r><e n="1"/></r>`, nil); err == nil || !strings.Contains(err.Error(), "XTTE0790") {
		t.Errorf("want XTTE0790, got %v", err)
	}
}
