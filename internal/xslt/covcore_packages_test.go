package xslt

import (
	"path/filepath"
	"strings"
	"testing"
)

// Overriding and using components of another package from code written there
// (XSLT 3.0 §3.5): each package goes on seeing its own.
func TestCorePackageComponents(t *testing.T) {
	const lib = `<xsl:variable name="l:v" select="'lib'" visibility="public"/>
		<xsl:variable name="l:own" select="$l:v || '!'" visibility="public"/>
		<xsl:variable name="l:p" select="1" visibility="private"/>
		<xsl:function name="l:p" visibility="public"><xsl:sequence select="$l:p, $l:p"/></xsl:function>
		<xsl:function name="l:f" visibility="public"><xsl:param name="a"/><xsl:sequence select="'f' || $a"/></xsl:function>
		<xsl:function name="l:hidden" visibility="private"><xsl:sequence select="'h'"/></xsl:function>
		<xsl:function name="l:lookup" visibility="public"><xsl:sequence select="exists(function-lookup(xs:QName('l:hidden'), 0)), function-lookup(xs:QName('l:f'), 1)('x')"/></xsl:function>
		<xsl:function name="l:ref" visibility="public"><xsl:sequence select="(l:f#1)('y')"/></xsl:function>
		<xsl:function name="l:abs" visibility="abstract"><xsl:param name="a"/></xsl:function>
		<xsl:template name="l:t" visibility="public">t</xsl:template>`
	pkgs := []string{pkAPkg("urn:pkA:lib", "", lib)}
	const abs = `<xsl:function name="l:abs" visibility="public"><xsl:param name="a"/><xsl:sequence select="$a"/></xsl:function>`
	use := func(override, rest string) string {
		return pkAMain(`<xsl:use-package name="urn:pkA:lib"><xsl:override>` + abs + override + `</xsl:override></xsl:use-package>` + rest)
	}
	show := func(e string) string {
		return `<xsl:template match="/"><xsl:value-of select="` + e + `"/></xsl:template>`
	}
	const over = `<xsl:variable name="l:v" select="$xsl:original || '+'" visibility="public"/><xsl:function name="l:f" visibility="public"><xsl:param name="a"/><xsl:sequence select="xsl:original($a) || '+'"/></xsl:function>`
	pkAWant(t, "original variable and function", use(over, show(`$l:v, $l:v, $l:own, l:f(1), l:ref()`)), pkgs, "lib+ lib+ lib+! f1+ fy+")
	pkAWant(t, "original as a function item", use(`<xsl:function name="l:f" visibility="public"><xsl:param name="a"/><xsl:sequence select="(xsl:original#1)($a) || '-'"/></xsl:function>`, show(`l:f(1)`)), pkgs, "f1-")
	pkAWant(t, "function-lookup() in both packages", use(``, show(`l:lookup(), exists(function-lookup(xs:QName('l:hidden'), 0)), exists(function-lookup(xs:QName('l:f'), 1))`)), pkgs, "true fx false true")
	pkAWant(t, "the same variable name in both", use(``, `<xsl:variable name="l:p" select="'main'"/>`+show(`$l:p, l:p(), $l:own`)), pkgs, "main 1 1 lib!")
	// A private component is no conflict with one of the same name elsewhere,
	// and a local variable hides both (§3.5.3, §9.7).
	both := []string{pkAPkg("urn:pkA:lib", "", `<xsl:variable name="l:p" select="'lib'"/><xsl:function name="l:g"><xsl:sequence select="'libg'"/></xsl:function><xsl:template name="l:t">libt</xsl:template>
		<xsl:function name="l:f" visibility="public"><xsl:param name="a"/><xsl:sequence select="$l:p, l:g(), $a"/></xsl:function>
		<xsl:function name="l:local" visibility="public"><xsl:param name="l:p"/><xsl:sequence select="$l:p, (for $l:p in 1 to 2 return $l:p)"/></xsl:function>
		<xsl:template name="l:call" visibility="public"><xsl:call-template name="l:t"/></xsl:template>`)}
	pkAWant(t, "components of one name in two packages", pkAMain(`<xsl:use-package name="urn:pkA:lib"/><xsl:variable name="l:p" select="'main'"/><xsl:function name="l:g"><xsl:sequence select="'maing'"/></xsl:function><xsl:template name="l:t">maint</xsl:template>`+
		`<xsl:template match="/"><xsl:value-of select="$l:p, l:g(), l:f(0), l:local(7)"/>,<xsl:call-template name="l:t"/>,<xsl:call-template name="l:call"/></xsl:template>`), both, "main maing lib libg 0 7 1 2,maint,libt")
	pkAWantErr(t, "an error in the original", pkAMain(`<xsl:use-package name="urn:pkA:lib"><xsl:override><xsl:variable name="l:v" select="$xsl:original" visibility="public"/></xsl:override></xsl:use-package>`+show(`$l:v`)),
		[]string{pkAPkg("urn:pkA:lib", "", `<xsl:variable name="l:v" select="1 idiv 0" visibility="public"/>`)}, "FOAR0001")
	pkAWantErr(t, "an error in a variable of the package", pkAMain(`<xsl:use-package name="urn:pkA:lib"/><xsl:variable name="l:v" select="1"/>`+show(`$l:v, l:f(1)`)),
		[]string{pkAPkg("urn:pkA:lib", "", `<xsl:variable name="l:v" select="1 idiv 0" visibility="private"/><xsl:function name="l:f" visibility="public"><xsl:param name="a"/><xsl:sequence select="$l:v"/></xsl:function>`)}, "FOAR0001")
	pkAWantErr(t, "a hidden function called", use(``, show(`l:hidden()`)), pkgs, "XPST0017")
	pkAWantErr(t, "a hidden variable", use(``, show(`$l:p`)), pkgs, "XPST0008")

	// Two packages that use a third, one overriding its variable.
	base := pkAPkg("urn:pkA:base", "", `<xsl:variable name="l:v" select="'base'" visibility="public"/>`)
	left := pkAPkg("urn:pkA:left", "", `<xsl:use-package name="urn:pkA:base"><xsl:accept component="variable" names="*" visibility="private"/><xsl:override><xsl:variable name="l:v" select="'left'" visibility="private"/></xsl:override></xsl:use-package><xsl:function name="l:left" visibility="public"><xsl:sequence select="$l:v, $l:v"/></xsl:function>`)
	right := pkAPkg("urn:pkA:right", "", `<xsl:use-package name="urn:pkA:base"><xsl:accept component="variable" names="*" visibility="private"/></xsl:use-package><xsl:function name="l:right" visibility="public"><xsl:sequence select="$l:v, $l:v"/></xsl:function>`)
	for _, order := range []string{`<xsl:use-package name="urn:pkA:left"/><xsl:use-package name="urn:pkA:right"/>`, `<xsl:use-package name="urn:pkA:right"/><xsl:use-package name="urn:pkA:left"/>`} {
		pkAWant(t, "a diamond "+order, pkAMain(order+show(`l:left(), l:right(), l:left()`)), []string{base, left, right}, "left left base base left left")
	}

	// §3.5.5: a character map cannot be used from another package.
	pkAWantErr(t, "character map of another package", pkAMain(`<xsl:use-package name="urn:pkA:c"/><xsl:output use-character-maps="l:m"/><xsl:template match="/"/>`),
		[]string{pkAPkg("urn:pkA:c", "", `<xsl:character-map name="l:m"><xsl:output-character character="a" string="b"/></xsl:character-map>`)}, "XTSE1590")
	// White space rules, output definitions and keys are the package's own.
	pkAWant(t, "named template of a package", use(``, `<xsl:template match="/"><xsl:call-template name="l:t"/></xsl:template>`), pkgs, "t")

	// §2.3.4: a template of a used package is an entry point only if accepted
	// by name.
	for _, c := range []struct{ accept, code string }{{``, "XTDE0040"}, {`<xsl:accept component="template" names="l:t" visibility="public"/>`, ""}} {
		ss, err := pkACompile(t, pkAMain(`<xsl:use-package name="urn:pkA:lib">`+c.accept+`<xsl:override>`+abs+`</xsl:override></xsl:use-package>`), pkgs)
		if err != nil {
			t.Fatal(err)
		}
		_, err = ss.TransformEntry("<r/>", Entry{Template: "{urn:pkA:l}t"}, "")
		if (c.code == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c.code) {
			t.Errorf("entry at a used package's template with %q: %v", c.accept, err)
		}
	}
}

// What a package file must be (§3.5, §3.10).
func TestCorePackageLoading(t *testing.T) {
	use := pkAMain(`<xsl:use-package name="urn:pkA:lib"/><xsl:template match="/">ok</xsl:template>`)
	pkg := pkAPkg("urn:pkA:lib", "", `<xsl:variable name="l:v" select="1"/>`)
	attr := func(a string) string { return strings.Replace(pkg, `version="3.0"`, `version="3.0" `+a, 1) }
	for _, c := range []struct{ name, main, text, code string }{
		{"fine", use, pkg, ""},
		{"not well-formed", use, "<xsl:package", "XTSE3000"},
		{"no package", use, `<xsl:stylesheet version="3.0" ` + pkANS + ` name="urn:pkA:lib"/>`, "XTSE0165"},
		{"static error in use-when", use, attr(`use-when="1 +"`), "XPST0003"},
		{"attribute xsl:package does not have", use, attr(`x="1"`), "XTSE0090"},
		{"child of xsl:use-package", pkAMain(`<xsl:use-package name="urn:pkA:lib"><xsl:param name="x"/></xsl:use-package>`), pkg, "XTSE0010"},
		{"literal in xsl:use-package", pkAMain(`<xsl:use-package name="urn:pkA:lib"><x/></xsl:use-package>`), pkg, "XTSE0010"},
		{"xsl:accept with a bad attribute", pkAMain(`<xsl:use-package name="urn:pkA:lib"><xsl:accept component="template" names="*" visibility="public" x="1"/></xsl:use-package>`), pkg, "XTSE0090"},
		{"xsl:use-package without a name", pkAMain(`<xsl:use-package/>`), pkg, "XTSE0010"},
	} {
		if c.code == "" {
			pkAWant(t, c.name, c.main, []string{c.text}, "ok")
			continue
		}
		dir := t.TempDir()
		specWrite(t, dir, "p.xsl", c.text)
		_, err := CompileAtWithPackages(c.main, filepath.Join(dir, "main.xsl"), nil, []PackageSource{{Name: "urn:pkA:lib", Version: "1.0", Path: filepath.Join(dir, "p.xsl")}})
		if err == nil || !strings.Contains(err.Error(), c.code) {
			t.Errorf("%s: want error %q, got %v", c.name, c.code, err)
		}
	}
	// A registered file that is not there.
	if _, err := CompileAtWithPackages(use, "/none/main.xsl", nil, []PackageSource{{Name: "urn:pkA:lib", Version: "1.0", Path: "/none/p.xsl"}}); err == nil || !strings.Contains(err.Error(), "XTSE3000") {
		t.Errorf("a missing package file: %v", err)
	}
}
