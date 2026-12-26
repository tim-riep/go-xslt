package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Packages: versions and version ranges (XSLT 3.0 §3.5.1), xsl:expose,
// xsl:accept and xsl:override (§3.5.3).

// insPkgCase is a principal module (the body of an xsl:package unless it is a
// whole one), the packages it can use, and what is expected.
type insPkgCase struct {
	name string
	main string
	pkgs []string
	want string
	code string
}

func insPkgCheck(t *testing.T, cases []insPkgCase) {
	t.Helper()
	for _, c := range cases {
		main := c.main
		if !strings.HasPrefix(main, "<xsl:package") && !strings.HasPrefix(main, "<xsl:stylesheet") {
			main = pkAMain(main)
		}
		if c.code != "" {
			pkAWantErr(t, c.name, main, c.pkgs, c.code)
		} else {
			pkAWant(t, c.name, main, c.pkgs, c.want)
		}
	}
}

// insUse is an xsl:use-package of urn:p with the content given.
func insUse(body string) string {
	return `<xsl:use-package name="urn:p">` + body + `</xsl:use-package>`
}

func TestInsPackageVersions(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	lib := func(ver string) PackageSource {
		return PackageSource{Path: write("v"+strings.ReplaceAll(ver, " ", "_")+".xsl",
			pkAPkg("urn:p", ver, `<xsl:variable name="l:v" visibility="public" select="'`+ver+`'"/>`))}
	}
	var all []PackageSource
	for _, v := range []string{"1.3.5", "1", "1.3-beta", "2.0-rc1", "1.35", "2.0", "4.0.1", "1.3", "4.0-beta", "1-alpha-2"} {
		all = append(all, lib(v))
	}
	all = append(all,
		PackageSource{Path: filepath.Join(dir, "absent.xsl")},
		PackageSource{Path: write("broken.xsl", "<xsl:package")},
		PackageSource{Path: write("other.xsl", "<other/>")},
		// A version that is none, so no range can match the package.
		PackageSource{Name: "urn:p", Version: "9.x", Path: filepath.Join(dir, "v1.xsl")})
	// Several versions may match: this processor takes the highest one.
	for _, c := range []struct{ rng, want string }{
		{"*", "4.0.1"},
		{"1.3", "1.3"},
		{"1.3.0", "1.3"}, // trailing zeros are discarded
		{"1.3.*", "1.3.5"},
		{"1.*", "1.35"},
		{"1.3.5.*", "1.3.5"},
		{"1.3-beta", "1.3-beta"},
		{"1-alpha-2", "1-alpha-2"}, // one name part, with a hyphen in it
		{"1.35+", "4.0.1"},
		{"to 1.3", "1.3"},
		{"to 1.3.*", "1.3.5"},
		{"to 4.0", "4.0-beta"},
		{"1.4 to 2.0-rc1", "2.0-rc1"},
		{"1.3-alpha to 1.3-gamma", "1.3-beta"},
		{"0.9, 1.3 , 1", "1.3"},
		{"4.0.1.0+", "4.0.1"},
	} {
		got, err := insPkgVersion(all, c.rng)
		if err != nil || got != c.want {
			t.Errorf("package-version=%q: got %q, %v, want version %s", c.rng, got, err, c.want)
		}
	}
	for _, c := range []struct{ rng, code string }{
		{"5+", "XTSE3000"},
		{"4.0.2.7.*", "XTSE3000"},
		{"to 0.5", "XTSE3000"},
		{"9.x", "XTSE0020"},
		{"", "XTSE0020"},
		{"1,,2", "XTSE0020"},
		{"1..2", "XTSE0020"},
		{"1.", "XTSE0020"},
		{"1-", "XTSE0020"},
		{"1 2", "XTSE0020"},
		{"1 2 to 3", "XTSE0020"},
		{"1 to 2 3", "XTSE0020"},
		{"1 to", "XTSE0020"},
		{"to", "XTSE0020"},
		{"x to 2", "XTSE0020"},
		{"1 to x", "XTSE0020"},
		{"1 to x.*", "XTSE0020"},
		{"x+", "XTSE0020"},
		{"x.*", "XTSE0020"},
		{"to 2+", "XTSE0020"},
		{"99999999999999999999999", "XTSE0020"}, // beyond this processor's limit
	} {
		if got, err := insPkgVersion(all, c.rng); err == nil || !strings.Contains(err.Error(), c.code) {
			t.Errorf("package-version=%q: got %q, %v, want %s", c.rng, got, err, c.code)
		}
	}
}

func insPkgVersion(pkgs []PackageSource, rng string) (string, error) {
	rr, err := insEnv{pkgs: pkgs}.run(pkAMain(
		`<xsl:use-package name="urn:p" package-version="`+rng+`"/><xsl:template match="/"><xsl:value-of select="$l:v"/></xsl:template>`), "")
	if err != nil {
		return "", err
	}
	return rr.Output, nil
}

func TestInsExpose(t *testing.T) {
	pkg := func(body string) string {
		return pkAPkg("urn:main", "", `<xsl:output method="text"/><xsl:mode/>`+body+`<xsl:template match="/">ok</xsl:template>`)
	}
	insPkgCheck(t, []insPkgCase{
		{name: "a mode, a function and a template made public", main: pkg(`<xsl:expose component="*" names="l:*" visibility="public"/>
			<xsl:mode name="l:m"/><xsl:function name="l:f"><xsl:sequence select="1"/></xsl:function><xsl:template name="l:t"/>`), want: "ok"},
		{name: "a name in no namespace", main: pkg(`<xsl:expose component="template" names="Q{}t" visibility="final"/><xsl:template name="t"/>`), want: "ok"},
		{name: "raising a private component", main: pkg(`<xsl:expose component="template" names="l:t" visibility="public"/><xsl:template name="l:t" visibility="private"/>`), code: "XTSE3010"},
		{name: "raising a private component to final", main: pkg(`<xsl:expose component="template" names="l:t" visibility="final"/><xsl:template name="l:t" visibility="private"/>`), code: "XTSE3010"},
		{name: "a public component made abstract", main: pkg(`<xsl:expose component="template" names="l:t" visibility="abstract"/><xsl:template name="l:t" visibility="public"/>`), code: "XTSE3010"},
		{name: "an undeclared visibility made abstract", main: pkg(`<xsl:expose component="template" names="l:*" visibility="abstract"/><xsl:template name="l:t"/>`), code: "XTSE3025"},
		{name: "no such template", main: pkg(`<xsl:expose component="template" names="l:none" visibility="public"/>`), code: "XTSE3020"},
		{name: "a function without its arity", main: pkg(`<xsl:expose component="function" names="l:f" visibility="public"/><xsl:function name="l:f"><xsl:sequence select="1"/></xsl:function>`), code: "XTSE3020"},
		{name: "a function with something else than an arity", main: pkg(`<xsl:expose component="function" names="l:f#" visibility="public"/><xsl:function name="l:f"><xsl:sequence select="1"/></xsl:function>`), code: "XTSE3020"},
		{name: "a function with a name for an arity", main: pkg(`<xsl:expose component="function" names="l:f#x" visibility="public"/><xsl:function name="l:f"><xsl:sequence select="1"/></xsl:function>`), code: "XTSE3020"},
		{name: "component=* with a name", main: pkg(`<xsl:expose component="*" names="l:t" visibility="public"/><xsl:template name="l:t"/>`), code: "XTSE3022"},
		{name: "a kind that is none", main: pkg(`<xsl:expose component="key" names="*" visibility="public"/>`), code: "XTSE0020"},
		{name: "a visibility that is none", main: pkg(`<xsl:expose component="mode" names="*" visibility="hidden"/>`), code: "XTSE0020"},
		{name: "the unnamed mode", main: pkg(`<xsl:expose component="mode" names="#unnamed" visibility="public"/>`), code: "XTSE0020"},
		{name: "a prefix without a namespace", main: pkg(`<xsl:expose component="mode" names="q:*" visibility="public"/>`), code: "XTSE0020"},
		{name: "in a stylesheet", main: `<xsl:expose component="mode" names="*" visibility="public"/>`, code: "XTSE0010"},
		{name: "in a stylesheet of a later version", main: `<xsl:stylesheet version="4.0" ` + pkANS + `><xsl:output method="text"/>
			<xsl:expose component="function" names="f" visibility="public"/><xsl:expose component="template mode" names="a* b" visibility="public"/>
			<xsl:template match="/">ok</xsl:template></xsl:stylesheet>`, want: "ok"},
		{name: "a package in a stylesheet", main: `<xsl:stylesheet version="3.0" ` + pkANS + `><xsl:package version="3.0"/></xsl:stylesheet>`, code: "XTSE0010"},
	})
}

func TestInsAccept(t *testing.T) {
	lib := pkAPkg("urn:p", "", `
		<xsl:template name="l:t" visibility="public">T</xsl:template>
		<xsl:template name="l:priv">P</xsl:template>
		<xsl:template name="l:fin" visibility="final">F</xsl:template>
		<xsl:function name="l:f" visibility="public"><xsl:sequence select="'f0'"/></xsl:function>
		<xsl:function name="l:f" visibility="public"><xsl:param name="x"/><xsl:sequence select="'f1'"/></xsl:function>
		<xsl:mode name="l:m" visibility="public"/>
		<xsl:mode name="l:n" visibility="final"/>
		<xsl:template match="*" mode="l:m">m</xsl:template>
		<xsl:attribute-set name="l:as" visibility="public"><xsl:attribute name="a" select="1"/></xsl:attribute-set>`)
	call := `<xsl:template match="/"><xsl:call-template name="l:t"/></xsl:template>`
	insPkgCheck(t, []insPkgCase{
		{name: "one arity hidden", main: insUse(`<xsl:accept component="function" names="l:f#1" visibility="hidden"/>`) + insOne(`<xsl:value-of select="l:f()"/>`), pkgs: []string{lib}, want: "f0"},
		{name: "the hidden arity", main: insUse(`<xsl:accept component="function" names="l:f#1" visibility="hidden"/>`) + insOne(`<xsl:value-of select="l:f(1)"/>`), pkgs: []string{lib}, code: "XPST0017"},
		{name: "all hidden", main: insUse(`<xsl:accept component="*" names="*" visibility="hidden"/>`) + call, pkgs: []string{lib}, code: "XTSE0650"},
		{name: "a name before a wildcard", main: insUse(`<xsl:accept component="template" names="l:t" visibility="private"/><xsl:accept component="*" names="*:*" visibility="hidden"/>`) + call, pkgs: []string{lib}, want: "T"},
		{name: "nothing matches", main: insUse(`<xsl:accept component="template" names="l:none" visibility="public"/>`) + call, pkgs: []string{lib}, code: "XTSE3030"},
		{name: "a name with component=*", main: insUse(`<xsl:accept component="*" names="l:t" visibility="private"/>`) + call, pkgs: []string{lib}, code: "XTSE3032"},
		{name: "a private component", main: insUse(`<xsl:accept component="template" names="l:priv" visibility="public"/>`) + call, pkgs: []string{lib}, code: "XTSE3040"},
		{name: "a final component made public", main: insUse(`<xsl:accept component="template" names="l:fin" visibility="public"/>`) + call, pkgs: []string{lib}, code: "XTSE3040"},
		{name: "a public component made abstract", main: insUse(`<xsl:accept component="template" names="l:t" visibility="abstract"/>`) + call, pkgs: []string{lib}, code: "XTSE3040"},
		{name: "accepted and overridden", main: insUse(`<xsl:accept component="template" names="l:t" visibility="private"/><xsl:override><xsl:template name="l:t">O</xsl:template></xsl:override>`) + call, pkgs: []string{lib}, code: "XTSE3051"},
		{name: "the same name in two packages", main: insUse("") + `<xsl:use-package name="urn:q"/>` + call,
			pkgs: []string{lib, pkAPkg("urn:q", "", `<xsl:template name="l:t" visibility="public">Q</xsl:template>`)}, code: "XTSE3050"},
		{name: "one of them hidden", main: insUse(`<xsl:accept component="template" names="l:t" visibility="hidden"/>`) + `<xsl:use-package name="urn:q"/>` + call,
			pkgs: []string{lib, pkAPkg("urn:q", "", `<xsl:template name="l:t" visibility="public">Q</xsl:template>`)}, want: "Q"},
		{name: "redeclared", main: insUse("") + `<xsl:template name="l:t">M</xsl:template>` + call, pkgs: []string{lib}, code: "XTSE3050"},
		{name: "a rule for a mode of the used package", main: insUse("") + `<xsl:template match="a" mode="#default l:m">M</xsl:template>` + call, pkgs: []string{lib}, code: "XTSE3050"},
		{name: "a rule for a mode of its own", main: insUse("") + `<xsl:template match="r" mode="#unnamed x">M</xsl:template><xsl:template match="/"><xsl:apply-templates/><xsl:apply-templates mode="l:m"/></xsl:template>`, pkgs: []string{lib}, want: "Mm"},
		{name: "a package that is not there", main: insUse("") + call, code: "XTSE3000"},
		{name: "a used package using a package that is not there", main: insUse("") + call, pkgs: []string{pkAPkg("urn:p", "", `<xsl:use-package name="urn:none"/>`)}, code: "XTSE3000"},
		{name: "a package using itself", main: insUse("") + call, pkgs: []string{pkAPkg("urn:p", "", insUse(""))}, code: "XTSE3005"},
		{name: "two packages using each other", main: insUse("") + call, pkgs: []string{pkAPkg("urn:p", "", `<xsl:use-package name="urn:q"/>`), pkAPkg("urn:q", "", insUse(""))}, code: "XTSE3005"},
		{name: "expose fails in the used package's own package", main: insUse("") + call,
			pkgs: []string{pkAPkg("urn:p", "", `<xsl:use-package name="urn:q"/>`), pkAPkg("urn:q", "", `<xsl:expose component="mode" names="l:none" visibility="public"/>`)}, code: "XTSE3020"},
		{name: "an attribute set of the used package", main: strings.Replace(pkAMain(insUse("")+`<xsl:attribute-set name="b"><xsl:attribute name="b" select="2"/></xsl:attribute-set>
			<xsl:template match="/"><o xsl:use-attribute-sets="l:as b"/></xsl:template>`), `method="text"`, `omit-xml-declaration="yes"`, 1), pkgs: []string{lib}, want: `<o a="1" b="2"/>`},
	})
}

func TestInsOverride(t *testing.T) {
	const f = `<xsl:function name="l:f" as="xs:string" visibility="public" %s><xsl:param name="x" as="xs:integer"/><xsl:sequence select="'f'"/></xsl:function>`
	lib := pkAPkg("urn:p", "", strings.Replace(f, "%s", "", 1)+`
		<xsl:function name="l:any" visibility="public"><xsl:param name="x"/><xsl:sequence select="'any'"/></xsl:function>
		<xsl:template name="l:t" visibility="public" as="xs:string">
			<xsl:context-item as="node()" use="optional"/>
			<xsl:param name="a" as="xs:string?" select="'a'"/>
			<xsl:param name="tun" tunnel="yes" as="xs:string" select="'t'"/>
			<xsl:sequence select="$a || $tun"/>
		</xsl:template>
		<xsl:template name="l:fin" visibility="final">F</xsl:template>
		<xsl:template name="l:abs" visibility="abstract"/>
		<xsl:variable name="l:v" visibility="public" as="xs:integer" select="1"/>
		<xsl:param name="l:p" as="xs:integer" select="1"/>
		<xsl:variable name="l:any-v" visibility="public" select="1"/>
		<xsl:mode name="l:m" visibility="public"/>
		<xsl:mode name="l:n" visibility="final"/>
		<xsl:template match="*" mode="l:m">m</xsl:template>
		<xsl:attribute-set name="l:as" visibility="public"><xsl:attribute name="a" select="1"/></xsl:attribute-set>
		<xsl:attribute-set name="l:st" visibility="public" streamable="yes"><xsl:attribute name="a" select="1"/></xsl:attribute-set>`)
	abs := `<xsl:template name="l:abs">A</xsl:template>`
	run := `<xsl:template match="/"><xsl:value-of select="l:f(1), l:any(1), $l:v, $l:p"/>,<xsl:call-template name="l:t"/>,<xsl:call-template name="l:abs"/>,<xsl:apply-templates select="r" mode="l:m"/></xsl:template>`
	tmpl := func(attrs, body string) string {
		return `<xsl:template name="l:t" ` + attrs + `>` + body + `</xsl:template>`
	}
	const ctx = `<xsl:context-item use="optional" as=" node( ) "/>`
	const a = `<xsl:param name="a" as="xs:string?"/>`
	var cases []insPkgCase
	add := func(name, decls, want, code string) {
		cases = append(cases, insPkgCase{name: name, main: insUse(`<xsl:override>`+abs+decls+`</xsl:override>`) + run, pkgs: []string{lib}, want: want, code: code})
	}
	add("the abstract template only", ``, "f any 1 1,at,A,m", "")
	add("a function", strings.Replace(f, "%s", `new-each-time="maybe"`, 1), "f any 1 1,at,A,m", "")
	add("a function of another determinism", strings.Replace(f, "%s", `new-each-time="yes"`, 1), "", "XTSE3070")
	add("a function of another determinism (no)", strings.Replace(f, "%s", `new-each-time="no"`, 1), "", "XTSE3070")
	add("a function with another result", strings.Replace(strings.Replace(f, "%s", "", 1), `as="xs:string"`, `as="xs:string?"`, 1), "", "XTSE3070")
	add("a function without a result type", strings.Replace(strings.Replace(f, "%s", "", 1), `as="xs:string"`, ``, 1), "", "XTSE3070")
	add("a function with another parameter", strings.Replace(strings.Replace(f, "%s", "", 1), `as="xs:integer"`, `as="xs:int"`, 1), "", "XTSE3070")
	add("a function with a parameter without a type", strings.Replace(strings.Replace(f, "%s", "", 1), `as="xs:integer"`, ``, 1), "", "XTSE3070")
	add("item()* written out", `<xsl:function name="l:any" as="item( ) *"><xsl:param name="y" as="item()*"/><xsl:sequence select="'over'"/></xsl:function>`, "f over 1 1,at,A,m", "")
	add("a function of another arity", `<xsl:function name="l:f" as="xs:string"><xsl:sequence select="'f'"/></xsl:function>`, "", "XTSE3058")
	add("a template", tmpl(`as="xs:string"`, ctx+a+`<xsl:param name="new" select="'n'"/><xsl:sequence select="$new"/>`), "f any 1 1,n,A,m", "")
	add("a template without the parameter", tmpl(`as="xs:string"`, ctx+`<xsl:sequence select="''"/>`), "", "XTSE3070")
	add("a template with a required parameter more", tmpl(`as="xs:string"`, ctx+a+`<xsl:param name="new" required="yes"/><xsl:sequence select="''"/>`), "", "XTSE3070")
	add("a parameter now required", tmpl(`as="xs:string"`, ctx+`<xsl:param name="a" as="xs:string?" required="yes"/><xsl:sequence select="''"/>`), "", "XTSE3070")
	add("a parameter of another type", tmpl(`as="xs:string"`, ctx+`<xsl:param name="a"/><xsl:sequence select="''"/>`), "", "XTSE3070")
	add("a tunnel parameter that is none now", tmpl(`as="xs:string"`, ctx+a+`<xsl:param name="tun" as="xs:string" select="''"/><xsl:sequence select="''"/>`), "", "XTSE3070")
	add("a parameter that is a tunnel one now", tmpl(`as="xs:string"`, ctx+`<xsl:param name="a" as="xs:string?" tunnel="yes"/><xsl:sequence select="''"/>`), "", "XTSE3070")
	add("another context item", tmpl(`as="xs:string"`, a+`<xsl:sequence select="''"/>`), "", "XTSE3070")
	add("another use of the context item", tmpl(`as="xs:string"`, `<xsl:context-item use="absent"/>`+a+`<xsl:sequence select="''"/>`), "", "XTSE3070")
	add("a template with another result", tmpl(`as="xs:string*"`, ctx+a+`<xsl:sequence select="''"/>`), "", "XTSE3070")
	add("a template without a result type", tmpl(``, ctx+a+`<xsl:sequence select="''"/>`), "", "XTSE3070")
	add("a final template", `<xsl:template name="l:fin">O</xsl:template>`, "", "XTSE3060")
	add("a template that is not there", `<xsl:template name="l:none">O</xsl:template>`, "", "XTSE3058")
	add("a variable by a parameter", `<xsl:param name="l:v" as="xs:integer" select="2"/>`, "f any 2 1,at,A,m", "")
	add("a variable of another type", `<xsl:variable name="l:v" as="xs:decimal" select="2"/>`, "", "XTSE3070")
	add("a variable without a type", `<xsl:variable name="l:v" select="2"/>`, "", "XTSE3070")
	add("a variable that gets a type", `<xsl:variable name="l:any-v" as="xs:integer" select="2"/>`, "", "XTSE3070")
	add("a rule", `<xsl:template match="r" mode="l:m">r</xsl:template>`, "f any 1 1,at,A,r", "")
	add("a rule in the unnamed mode", `<xsl:template match="r">r</xsl:template>`, "", "XTSE3440")
	add("a rule in #unnamed", `<xsl:template match="r" mode="#unnamed">r</xsl:template>`, "", "XTSE3440")
	add("a rule in #default", `<xsl:template match="r" mode="#default">r</xsl:template>`, "", "XTSE3440")
	add("a rule in #all", `<xsl:template match="r" mode="#all">r</xsl:template>`, "", "XTSE3440")
	add("a rule in the default mode l:m", `<xsl:template match="r" default-mode="l:m">r</xsl:template>`, "f any 1 1,at,A,r", "")
	add("a rule in a final mode", `<xsl:template match="r" mode="l:n">r</xsl:template>`, "", "XTSE3060")
	add("a rule in a final mode by default", `<xsl:template match="r" default-mode="l:n">r</xsl:template>`, "", "XTSE3060")
	add("a rule with xsl:apply-imports", `<xsl:template match="r" mode="l:m"><a><xsl:apply-imports/></a></xsl:template>`, "", "XTSE3460")
	add("twice the same", `<xsl:variable name="l:v" as="xs:integer" select="2"/><xsl:variable name="l:v" as="xs:integer" select="3"/>`, "", "XTSE3055")
	add("a streamable attribute set by one that is not", `<xsl:attribute-set name="l:st"><xsl:attribute name="a" select="2"/></xsl:attribute-set>`, "", "XTSE3070")
	add("a streamable attribute set by one that is", `<xsl:attribute-set name="l:st" streamable="yes"><xsl:attribute name="a" select="2"/></xsl:attribute-set>`, "f any 1 1,at,A,m", "")
	add("xsl:original for an abstract component", `<xsl:template name="l:abs"><xsl:call-template name="xsl:original"/></xsl:template>`, "", "XTSE30")
	cases = append(cases,
		insPkgCase{name: "an override and a declaration of the same name", main: insUse(`<xsl:override>`+abs+`<xsl:variable name="l:v" as="xs:integer" select="2"/></xsl:override>`) +
			`<xsl:variable name="l:v" as="xs:integer" select="3"/>` + run, pkgs: []string{lib}, code: "XTSE3055"},
		insPkgCase{name: "the abstract template not overridden", main: insUse("") + run, pkgs: []string{lib}, code: "XTSE0650"},
	)
	insPkgCheck(t, cases)
}

// Two unions with the same members are the same type, whatever their names and
// the order of the members (XSLT 3.0 §3.5.3.3, note).
func TestInsOverrideUnionTypes(t *testing.T) {
	schema := insSchema(`<xs:simpleType name="u0"><xs:union memberTypes="xs:integer xs:date"/></xs:simpleType>
		<xs:simpleType name="u2"><xs:union memberTypes="u3 xs:integer"/></xs:simpleType>
		<xs:simpleType name="u3"><xs:union memberTypes="xs:date"/></xs:simpleType>
		<xs:simpleType name="u4"><xs:union memberTypes="xs:integer xs:string"/></xs:simpleType>
		<xs:simpleType name="r1"><xs:restriction base="xs:integer"/></xs:simpleType>`)
	lib := pkAPkg("urn:p", "", insSchema(`<xs:simpleType name="u1"><xs:union memberTypes="xs:integer xs:date"/></xs:simpleType>`)+`<xsl:function name="l:f" as="u1*" visibility="public"><xsl:param name="x" as="u1*"/><xsl:sequence select="$x"/></xsl:function>`)
	dir := t.TempDir()
	path := filepath.Join(dir, "p.xsl")
	if err := os.WriteFile(path, []byte(lib), 0o644); err != nil {
		t.Fatal(err)
	}
	e := insEnv{pkgs: []PackageSource{{Path: path}}, feat: Features{SchemaAware: true}}
	sheet := func(res, par string) string {
		return pkAMain(schema + insUse(`<xsl:override><xsl:function name="l:f" as="`+res+`"><xsl:param name="x" as="`+par+`"/><xsl:sequence select="$x, 7"/></xsl:function></xsl:override>`) +
			insOne(`<xsl:value-of select="l:f(3)"/>`))
	}
	e.check(t, []insCase{
		{name: "the same members", sheet: sheet("u2*", "u2*"), want: "3 7"},
		{name: "another occurrence", sheet: sheet("u2+", "u0*"), code: "XTSE3070"},
		{name: "another occurrence of the parameter", sheet: sheet("u0*", "u2?"), code: "XTSE3070"},
		{name: "other members", sheet: sheet("u4*", "u0*"), code: "XTSE3070"},
		{name: "other members of the parameter", sheet: sheet("u0*", "u4*"), code: "XTSE3070"},
		{name: "a built-in type", sheet: sheet("xs:integer*", "u0*"), code: "XTSE3070"},
		{name: "a restriction", sheet: sheet("u0*", "r1*"), code: "XTSE3070"},
		{name: "a node test", sheet: sheet("u0*", "element()*"), code: "XTSE3070"},
	})
}

// Errors in a package that a used package uses (XSLT 3.0 §3.5.2).
func TestInsPackagesOfPackages(t *testing.T) {
	use := func(name string) string { return `<xsl:use-package name="` + name + `"/>` }
	const main = `<xsl:use-package name="urn:p"/><xsl:template match="/">x</xsl:template>`
	insPkgCheck(t, []insPkgCase{
		{name: "a package that is not there", main: main, pkgs: []string{pkAPkg("urn:p", "1", use("urn:none"))}, code: "XTSE3000"},
		{name: "packages that use each other", main: main, pkgs: []string{pkAPkg("urn:p", "1", use("urn:q")), pkAPkg("urn:q", "1", use("urn:p"))}, code: "XTSE3005"},
		{name: "an error in what it exposes", main: main, pkgs: []string{pkAPkg("urn:p", "1", use("urn:q")), pkAPkg("urn:q", "1", `<xsl:expose component="template" names="none" visibility="public"/>`)}, code: "XTSE3020"},
	})
}
