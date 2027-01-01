package xslt

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What a name means where packages use packages (XSLT 3.0 §3.5.3.5): every
// xsl:use-package has a copy of its own, and an override counts in the copy it
// is written for.
func TestPackageReferences(t *testing.T) {
	show := func(e string) string {
		return `<xsl:template match="/"><xsl:value-of select="` + e + `"/></xsl:template>`
	}
	base := pkAPkg("urn:pkA:base", "", `
		<xsl:variable name="l:c" visibility="public" select="22"/>
		<xsl:variable name="l:b" visibility="private" select="$l:c * 2"/>
		<xsl:variable name="l:a" visibility="final" select="$l:b + 1"/>
		<xsl:function name="l:g" visibility="public"><xsl:sequence select="'g' || $l:c"/></xsl:function>
		<xsl:function name="l:f" visibility="public"><xsl:sequence select="'f' || $l:c || l:g()"/></xsl:function>`)
	// The example of §3.5.3.5.
	pkAWant(t, "the example of the specification", pkAMain(`<xsl:use-package name="urn:pkA:base"><xsl:override>
		<xsl:variable name="l:c" visibility="private" select="$xsl:original + 3"/></xsl:override></xsl:use-package>`+show(`$l:a`)), []string{base}, "51")
	pkAWant(t, "the references of the original are rebound too", pkAMain(`<xsl:use-package name="urn:pkA:base"><xsl:override>
		<xsl:variable name="l:c" select="1"/><xsl:function name="l:g"><xsl:sequence select="'G'"/></xsl:function>
		<xsl:function name="l:f"><xsl:sequence select="'(' || xsl:original() || ')'"/></xsl:function></xsl:override></xsl:use-package>`+show(`l:f()`)), []string{base}, "(f1G)")

	// Two copies: what one user overrides is not overridden in the other's.
	mid := pkAPkg("urn:pkA:mid", "", `<xsl:use-package name="urn:pkA:base"/>
		<xsl:function name="l:mid" visibility="public"><xsl:sequence select="$l:a, l:f()"/></xsl:function>`)
	pkAWant(t, "two copies of a package", pkAMain(`<xsl:use-package name="urn:pkA:base"><xsl:override><xsl:variable name="l:c" select="1"/></xsl:override></xsl:use-package>
		<xsl:use-package name="urn:pkA:mid"/>`+show(`$l:a, l:f(), l:mid()`)), []string{base, mid}, "3 f1g1 45 f22g22")
	// An override two levels up reaches down where the package between
	// passes the component on.
	pass := pkAPkg("urn:pkA:pass", "", `<xsl:use-package name="urn:pkA:base"><xsl:accept component="variable" names="l:c" visibility="public"/></xsl:use-package>
		<xsl:function name="l:mid" visibility="public"><xsl:sequence select="$l:a, l:f()"/></xsl:function>`)
	pkAWant(t, "an override two levels up", pkAMain(`<xsl:use-package name="urn:pkA:pass"><xsl:override><xsl:variable name="l:c" select="1"/></xsl:override></xsl:use-package>`+
		show(`l:mid()`)), []string{base, pass}, "3 f1g1")

	// An abstract component that both users of a package implement.
	abs := pkAPkg("urn:pkA:abs", "", `<xsl:template name="l:s" visibility="abstract"/>
		<xsl:function name="l:call" visibility="public"><xsl:call-template name="l:s"/></xsl:function>`)
	left := pkAPkg("urn:pkA:left", "", `<xsl:use-package name="urn:pkA:abs"><xsl:override><xsl:template name="l:s" visibility="private">left</xsl:template></xsl:override></xsl:use-package>
		<xsl:function name="l:left" visibility="public"><xsl:sequence select="l:call()"/></xsl:function>`)
	for _, order := range [][2]string{{"abs", "left"}, {"left", "abs"}} {
		use := map[string]string{"left": `<xsl:use-package name="urn:pkA:left"/>`,
			"abs": `<xsl:use-package name="urn:pkA:abs"><xsl:override><xsl:template name="l:s">main</xsl:template></xsl:override></xsl:use-package>`}
		pkAWant(t, "an abstract component implemented twice", pkAMain(use[order[0]]+use[order[1]]+show(`l:call(), l:left()`)), []string{abs, left}, "mainleft")
	}

	// Modes are components: one a used package keeps to itself, and the
	// unnamed one, are others than those of the same name elsewhere (§3.5.4).
	modes := pkAPkg("urn:pkA:modes", "", `<xsl:mode name="l:m" visibility="private"/><xsl:mode/>
		<xsl:template match="i" mode="l:m #unnamed">lib:<xsl:value-of select="."/></xsl:template>
		<xsl:template match="i" mode="#all" priority="-9">never</xsl:template>
		<xsl:function name="l:apply" visibility="public"><xsl:param name="n"/><xsl:apply-templates select="$n" mode="l:m"/>,<xsl:apply-templates select="$n"/>;</xsl:function>`)
	pkAWant(t, "modes of one name", pkAMain(`<xsl:use-package name="urn:pkA:modes"/><xsl:template match="i" mode="l:m">main:<xsl:value-of select="."/></xsl:template>
		<xsl:template match="/"><xsl:value-of select="l:apply(r/i[1])"/>|<xsl:apply-templates select="r/i[1]" mode="l:m"/>|<xsl:apply-templates select="r/i[1]"/></xsl:template>`), []string{modes}, "lib:1,lib:1;|main:1|1")
	pkAWant(t, "#current in a function of a used package", pkAMain(`<xsl:use-package name="urn:pkA:cur"/><xsl:template match="i">main</xsl:template>
		<xsl:template match="/"><xsl:value-of select="l:cur(r/i[1])"/></xsl:template>`), []string{pkAPkg("urn:pkA:cur", "", `<xsl:mode/><xsl:template match="i">lib</xsl:template>
		<xsl:function name="l:cur" visibility="public"><xsl:param name="n"/><xsl:apply-templates select="$n" mode="#current"/></xsl:function>`)}, "lib")
	used := pkAPkg("urn:pkA:used", "", `<xsl:use-package name="urn:pkA:modes"/><xsl:function name="l:x" visibility="public"><xsl:apply-templates select="()" mode="l:m"/></xsl:function>`)
	pkAWantErr(t, "a mode the package cannot see", pkAMain(`<xsl:use-package name="urn:pkA:used"/>`+show(`l:x()`)), []string{modes, used}, "XTSE3085")

	// Attribute sets, in the order in which they are named.
	sets := pkAPkg("urn:pkA:sets", "", `<xsl:attribute-set name="l:g" visibility="public"><xsl:attribute name="x">g</xsl:attribute><xsl:attribute name="y">g</xsl:attribute></xsl:attribute-set>
		<xsl:attribute-set name="l:h" visibility="public" use-attribute-sets="l:g"><xsl:attribute name="y">h</xsl:attribute></xsl:attribute-set>`)
	for _, c := range [][2]string{{"l:g xsl:original", "x=G y=h z=H"}, {"xsl:original l:g", "x=G y=G z=H"}} {
		pkAWant(t, "xsl:original among "+c[0], pkAMain(`<xsl:use-package name="urn:pkA:sets"><xsl:override>
			<xsl:attribute-set name="l:g" use-attribute-sets="xsl:original"><xsl:attribute name="x">G</xsl:attribute><xsl:attribute name="y">G</xsl:attribute></xsl:attribute-set>
			<xsl:attribute-set name="l:h" use-attribute-sets="`+c[0]+`"><xsl:attribute name="z">H</xsl:attribute></xsl:attribute-set></xsl:override></xsl:use-package>
			<xsl:template match="/"><xsl:variable name="e"><e xsl:use-attribute-sets="l:h"/></xsl:variable><xsl:for-each select="$e/e/@*"><xsl:sort select="name()"/><xsl:value-of select="name() || '=' || ."/><xsl:if test="position() ne last()"><xsl:text> </xsl:text></xsl:if></xsl:for-each></xsl:template>`), []string{sets}, c[1])
	}
}

// What a package shows, and which names clash (§3.5.3.1 to §3.5.3.3).
func TestPackageManifest(t *testing.T) {
	show := func(e string) string {
		return `<xsl:template match="/"><xsl:value-of select="` + e + `"/></xsl:template>`
	}
	lib := pkAPkg("urn:pkA:lib", "", `<xsl:function name="l:pub" visibility="public"><xsl:sequence select="'pub'"/></xsl:function>
		<xsl:function name="l:priv"><xsl:sequence select="'priv'"/></xsl:function><xsl:param name="l:p" select="'p'"/>
		<xsl:template name="l:t" visibility="public">t</xsl:template><xsl:mode name="l:m" visibility="public"/><xsl:template match="/" mode="l:m">m</xsl:template>`)
	use := func(children string) string {
		return `<xsl:use-package name="urn:pkA:lib">` + children + `</xsl:use-package>`
	}
	// A call that is never made is an error all the same.
	pkAWantErr(t, "a private function named", pkAMain(use("")+show(`if (1 = 2) then l:priv() else 1`)), []string{lib}, "XPST0017")
	pkAWantErr(t, "a hidden template named", pkAMain(use(`<xsl:accept component="*" names="*" visibility="hidden"/>`)+`<xsl:template match="/"><xsl:if test="false()"><xsl:call-template name="l:t"/></xsl:if></xsl:template>`), []string{lib}, "XTSE0650")
	// No xsl:accept matches an xsl:param (§3.5.3.2).
	pkAWant(t, "a wildcard passes over parameters", pkAMain(use(`<xsl:accept component="*" names="*" visibility="hidden"/>`)+show(`$l:p`)), []string{lib}, "p")
	pkAWantErr(t, "a parameter named", pkAMain(use(`<xsl:accept component="variable" names="l:p" visibility="hidden"/>`)+show(`1`)), []string{lib}, "XTSE3030")
	pkAWantErr(t, "one name of two unknown", pkAMain(use(`<xsl:accept component="function" names="l:pub#0 l:none#0" visibility="private"/>`)+show(`1`)), []string{lib}, "XTSE3030")
	// The same library without its parameter, which is always visible.
	plain := strings.Replace(lib, `<xsl:param name="l:p" select="'p'"/>`, ``, 1)
	// One package used twice gives two components of each name.
	pkAWantErr(t, "a package used twice", pkAMain(use("")+use("")+show(`l:pub()`)), []string{lib}, "XTSE3050")
	pkAWant(t, "a package used twice, once hidden", pkAMain(use(`<xsl:accept component="*" names="*" visibility="hidden"/>`)+use("")+show(`l:pub()`)), []string{plain}, "pub")

	// An overriding component has the visibility it states, else private
	// (§3.5.3.3): the second package shows its own l:pub, or does not.
	for vis, code := range map[string]string{` visibility="public"`: "XTSE3050", "": ""} {
		second := pkAPkg("urn:pkA:second", "", use(`<xsl:override><xsl:function name="l:pub"`+vis+`><xsl:sequence select="'second'"/></xsl:function></xsl:override>`)+
			`<xsl:function name="l:second" visibility="public"><xsl:sequence select="l:pub()"/></xsl:function>`)
		main := pkAMain(use("") + `<xsl:use-package name="urn:pkA:second"/>` + show(`l:pub(), l:second()`))
		if code == "" {
			pkAWant(t, "a private override", main, []string{plain, second}, "pub second")
		} else {
			pkAWantErr(t, "a public override", main, []string{plain, second}, code)
		}
	}

	// The components of included and imported modules are the package's.
	inc := pkAFile{"inc.xsl", `<xsl:stylesheet version="3.0" ` + pkANS + ` xmlns:l="urn:pkA:l"><xsl:function name="l:inc" visibility="public"><xsl:sequence select="'inc', l:hid()"/></xsl:function><xsl:function name="l:hid"><xsl:sequence select="'hid'"/></xsl:function></xsl:stylesheet>`}
	pkg := pkAPkg("urn:pkA:lib", "", `<xsl:include href="inc.xsl"/>`)
	if got, err := pkARun(t, pkAMain(use("")+show(`l:inc()`)), []string{pkg}, inc); err != nil || got != "inc hid" {
		t.Errorf("a function of an included module: %q, %v", got, err)
	}
	pkAWantErr(t, "a private function of an included module", pkAMain(use("")+show(`l:hid()`)), []string{pkg}, "XPST0017", inc)

	// Entry points, and the parameters a host can set (§2.3).
	entry := func(accept string, e Entry) (string, error) {
		ss, err := pkACompile(t, pkAMain(use(accept)+show(`$l:p`)), []string{lib})
		if err != nil {
			t.Fatal(err)
		}
		res, err := ss.TransformEntry(`<r/>`, e, "")
		if err != nil {
			return "", err
		}
		return res.Output, nil
	}
	all := `<xsl:accept component="*" names="*" visibility="public"/>`
	for _, c := range []struct {
		accept string
		e      Entry
		want   string
	}{
		{"", Entry{Template: "{urn:pkA:l}t"}, "XTDE0040"},
		{all, Entry{Template: "{urn:pkA:l}t"}, "t"},
		{"", Entry{Mode: "{urn:pkA:l}m"}, "XTDE0045"},
		{all, Entry{Mode: "{urn:pkA:l}m"}, "m"},
		{"", Entry{Function: "{urn:pkA:l}pub"}, "XTDE0041"},
		{all, Entry{Function: "{urn:pkA:l}pub"}, "pub"},
		{all, Entry{Function: "{urn:pkA:l}priv"}, "XTDE0041"},
		{"", Entry{ParamSelects: map[string]string{"p": "'host'"}}, "host"},
	} {
		got, err := entry(c.accept, c.e)
		if err != nil {
			got = err.Error()
		}
		if got != c.want && !(strings.HasPrefix(c.want, "XT") && strings.Contains(got, c.want)) {
			t.Errorf("accept %q, entry %+v: got %q, want %s", c.accept, c.e, got, c.want)
		}
	}
}

// Global variables, keys and accumulators are evaluated in the initial setting
// of the dynamic context (XSLT 3.0 §5.3.4), whatever asks for them first.
func TestInitialContextOfGlobals(t *testing.T) {
	const sheet = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:err="http://www.w3.org/2005/xqt-errors" exclude-result-prefixes="#all">
		<xsl:mode use-accumulators="a"/>
		<xsl:output omit-xml-declaration="yes"/>
		<xsl:template name="probe"><xsl:param name="tun" tunnel="yes" select="'none'"/>
			<xsl:variable name="d"><q/></xsl:variable>
			<xsl:value-of select="$tun, $x, '[' || regex-group(1) || ']'"/>,<xsl:apply-templates select="$d/q" mode="#current"/>
			<xsl:try><xsl:sequence select="current-group()"/><xsl:catch errors="err:XTDE1061">,-</xsl:catch></xsl:try>
			<xsl:try><xsl:sequence select="current-grouping-key()"/><xsl:catch errors="err:XTDE1071">,-</xsl:catch></xsl:try>
			<xsl:for-each select="$d"><xsl:try><xsl:next-match/><xsl:catch errors="err:XTDE0560">,-</xsl:catch></xsl:try></xsl:for-each>
		</xsl:template>
		<xsl:template match="q">unnamed</xsl:template><xsl:template match="q" mode="m">m</xsl:template>
		<xsl:variable name="first"><xsl:apply-templates select="$tree/*" mode="m"><xsl:with-param name="tun" select="'T'" tunnel="yes"/></xsl:apply-templates></xsl:variable>
		<xsl:variable name="late"><xsl:call-template name="probe"/></xsl:variable>
		<xsl:variable name="plain" select="$x || regex-group(1)"/>
		<xsl:variable name="tree"><r><i>1</i></r></xsl:variable>
		<xsl:variable name="x" select="'global'"/>
		<xsl:key name="k" match="r"><xsl:variable name="v"><xsl:call-template name="probe"/></xsl:variable><xsl:sequence select="string($v)"/></xsl:key>
		<xsl:key name="x" match="r" use="$x"/>
		<xsl:accumulator name="a" initial-value="$x"><xsl:accumulator-rule match="r"><xsl:variable name="v"><xsl:call-template name="probe"/></xsl:variable><xsl:sequence select="$value || ':' || string($v)"/></xsl:accumulator-rule></xsl:accumulator>
		<xsl:template match="r" mode="m">
			<xsl:variable name="root" select="/"/>
			<xsl:for-each-group select="*" group-by="'key'"><xsl:variable name="x" select="'local'"/>
				<xsl:analyze-string select="'ab'" regex="(a)b"><xsl:matching-substring>
					<v><xsl:value-of select="$x, $plain"/></v>
					<v><xsl:value-of select="$late"/></v>
					<v><xsl:value-of select="count(key('k', $late, $root)), count(key('x', 'global', $root))"/></v>
					<v><xsl:value-of select="$root/accumulator-after('a')"/></v>
				</xsl:matching-substring></xsl:analyze-string>
			</xsl:for-each-group>
		</xsl:template>
		<xsl:template match="i"><xsl:text>2</xsl:text></xsl:template><xsl:template match="i" mode="m"><xsl:text>1</xsl:text></xsl:template>
		<xsl:template match="/">%s</xsl:template>
	</xsl:stylesheet>`
	const probe = "none global [],unnamed,-,-,-"
	// Asked for from the global $first, before they have been evaluated, and
	// from a template, for a document of its own.
	for _, body := range []string{`<xsl:copy-of select="$first"/>`,
		`<xsl:apply-templates mode="m"><xsl:with-param name="tun" select="'T'" tunnel="yes"/></xsl:apply-templates>`} {
		ss, err := Compile(strings.Replace(sheet, "%s", body, 1))
		if err != nil {
			t.Fatal(err)
		}
		out, _, err := ss.Transform(`<r><i>1</i></r>`, nil)
		if err != nil {
			t.Fatal(err)
		}
		tree, err := xmltree.Parse(`<o>` + out + `</o>`)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"local global", probe, "1 1", "global:" + probe}
		for i, v := range tree.Children[0].Children {
			if got := v.StringValue(); got != want[i] {
				t.Errorf("value %d: got %q, want %q", i, got, want[i])
			}
		}
	}

	// A sort key written as a sequence constructor has no current mode either.
	ss, err := Compile(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/>
		<xsl:template match="/"><xsl:apply-templates select="r" mode="m"/></xsl:template>
		<xsl:template match="r" mode="m"><xsl:for-each select="i"><xsl:sort data-type="number"><xsl:apply-templates select="." mode="#current"/></xsl:sort><xsl:value-of select="."/></xsl:for-each></xsl:template>
		<xsl:template match="i" mode="m"><xsl:value-of select="position() * ."/></xsl:template>
		<xsl:template match="i"><xsl:value-of select="- number(.)"/></xsl:template></xsl:stylesheet>`)
	if err != nil {
		t.Fatal(err)
	}
	if out, _, err := ss.Transform(`<r><i>1</i><i>2</i><i>3</i></r>`, nil); err != nil || out != "321" {
		t.Errorf("sort key: %q, %v", out, err)
	}
}
