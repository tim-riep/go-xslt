package xslt

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// A package with white space rules of its own reads its own trees (§4.4), and
// what it has read cannot be written either (XTDE1500).
func TestCorePackageDocuments(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "d.xml", `<d> <e/> </d>`)
	uri := "file://" + filepath.ToSlash(filepath.Join(dir, "d.xml"))
	pkgs := []string{
		pkAPkg("urn:pkA:s", "", `<xsl:strip-space elements="*"/><xsl:function name="l:n" visibility="public"><xsl:param name="u"/><xsl:sequence select="count(doc($u)/d/node())"/></xsl:function>
			<xsl:function name="l:same" visibility="public"><xsl:param name="u"/><xsl:sequence select="doc($u) is doc($u)"/></xsl:function>`),
		pkAPkg("urn:pkA:k", "", `<xsl:strip-space elements="d"/><xsl:function name="l:k" visibility="public"><xsl:param name="u"/><xsl:sequence select="count(doc($u)/d/node())"/></xsl:function>`),
	}
	use := `<xsl:use-package name="urn:pkA:s"/><xsl:use-package name="urn:pkA:k"/>`
	call := `l:n('` + uri + `'), count(doc('` + uri + `')/d/node()), l:k('` + uri + `'), l:same('` + uri + `')`
	pkAWant(t, "a tree for each package", pkAMain(use+`<xsl:template match="/"><xsl:value-of select="`+call+`"/></xsl:template>`), pkgs, "1 3 1 true")
	pkAWantErr(t, "a document only the package has read", pkAMain(use+`<xsl:template match="/"><xsl:value-of select="l:n('`+uri+`')"/><xsl:result-document href="`+uri+`"><x/></xsl:result-document></xsl:template>`), pkgs, "XTDE1500")

	// The source document is known under its URI to a package too.
	ss, err := pkACompile(t, pkAMain(use+`<xsl:template match="/"><xsl:value-of select="doc('file:///none/urn-src.xml') is /, l:n('file:///none/urn-src.xml')"/></xsl:template>`), pkgs)
	if err != nil {
		t.Fatal(err)
	}
	if rr, err := ss.TransformEntry(`<d><e/></d>`, Entry{SourceURI: "file:///none/urn-src.xml"}, "/none"); err != nil || rr.Output != "true 1" {
		t.Errorf("the source by its URI: %+v, %v", rr, err)
	}
}

// Without a network an http URI is a resource that cannot be read (F&O 3.1
// §14.6), not one that does not exist.
func TestCoreNetworkOff(t *testing.T) {
	const u = "http://core.invalid/x.xml#f"
	coreRun(t, []coreCase{
		{body: `<xsl:value-of select="doc-available('` + u + `')"/>`, want: "false"},
		{body: `<xsl:value-of select="doc('` + u + `')"/>`, code: "FODC0002"},
		{body: `<xsl:source-document streamable="yes" href="` + u + `"><xsl:value-of select="count(*)"/></xsl:source-document>`, code: "FODC0002"},
		{body: `<xsl:output name="o" parameter-document="` + u + `"/><xsl:template match="/"/>`, code: "SEPM0017"},
		{body: `<xsl:result-document parameter-document="` + u + `"><x/></xsl:result-document>`, code: "SEPM0017"},
	})
}

// A result written while it is made is the one made at once.
func TestCoreWrittenWhileMade(t *testing.T) {
	const sheet = `<xsl:function name="f:v" as="element()*" xmlns:f="urn:f"><xsl:param name="i"/><xsl:if test="$i mod 2 = 0"><xsl:sequence select="$i/.."/></xsl:if></xsl:function>
		<xsl:template name="t" as="xs:integer"><xsl:param name="i"/><xsl:sequence select="xs:integer($i)"/></xsl:template>
		<xsl:template match="/"><r><xsl:for-each select="1 to 3000"><a n="{.}"><xsl:call-template name="t"><xsl:with-param name="i" select="."/></xsl:call-template></a></xsl:for-each></r></xsl:template>`
	ss, err := Compile(specXML(sheet))
	if err != nil {
		t.Fatal(err)
	}
	want, err := ss.TransformFull("<r/>", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := ss.TransformFullTo(&b, "<r/>", nil, "", true); err != nil || b.String() != want.Output || !strings.Contains(want.Output, `<a n="3000">3000</a></r>`) {
		t.Errorf("%d octets written, want %d; %v", b.Len(), len(want.Output), err)
	}
	// SERE0006 is found in what was written before the end, too.
	bad, err := Compile(specXML(`<xsl:template match="/"><r><xsl:for-each select="1 to 3"><a/></xsl:for-each><xsl:text>x</xsl:text><xsl:value-of select="json-to-xml('&quot;\u0001&quot;', map{'escape': false()})"/></r></xsl:template>`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bad.TransformFullTo(&b, "<r/>", nil, "", true); err != nil && !strings.Contains(err.Error(), "SERE0006") {
		t.Errorf("character #x1: %v", err)
	}
}

// Modules without an element.
func TestCoreNoElement(t *testing.T) {
	dir := t.TempDir()
	specWrite(t, dir, "c.xsl", `<!-- c -->`)
	if _, err := Compile(`<!-- c -->`); err == nil {
		t.Error("a stylesheet without an element was compiled")
	}
	specCheck(t, dir, specCase{name: "import", sheet: specXML(`<xsl:import href="c.xsl"/>`), code: "XTSE0165"})
	if _, err := CompileAtWithPackages(pkAMain(`<xsl:use-package name="urn:pkA:lib"/>`), filepath.Join(dir, "main.xsl"), nil, []PackageSource{{Name: "urn:pkA:lib", Path: filepath.Join(dir, "c.xsl")}}); err == nil || !strings.Contains(err.Error(), "XTSE3000") {
		t.Errorf("package: %v", err)
	}
}

// The focus a function item saved: only that of a node of the streamed
// document is lost.
func TestCoreSavedFocusElsewhere(t *testing.T) {
	const sheet = `<xsl:accumulator name="n" initial-value="0"><xsl:accumulator-rule match="t" select="$value + 1"/></xsl:accumulator><xsl:mode use-accumulators="n"/>
		<xsl:template match="/"><xsl:variable name="v"><t/></xsl:variable><xsl:variable name="f" select="$v/t ! accumulator-before#1"/><xsl:variable name="g" select="$v/t ! copy-of#0"/><xsl:value-of select="$f('n'), name($g())"/></xsl:template>`
	for _, streamed := range []bool{false, true} {
		if rr, err := coreEntry(t, sheet, "<r/>", Entry{SourceStreamed: streamed}); err != nil || rr.Output != "1 t" {
			t.Errorf("streamed %v: %+v, %v", streamed, rr, err)
		}
	}
}
