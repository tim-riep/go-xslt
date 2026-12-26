package xslt

import (
	"path/filepath"
	"strings"
	"testing"
)

// Static parameters, use-when and shadow attributes (§3.13, §9.5, §9.6).
func TestCoreStaticEvaluation(t *testing.T) {
	const ns = `xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema"`
	dir := t.TempDir()
	specWrite(t, dir, "a.xml", `<d>x</d>`)
	specWrite(t, dir, "m1.xsl", `<xsl:stylesheet version="3.0" `+ns+`><xsl:param name="p" static="yes" select="1"/></xsl:stylesheet>`)
	specWrite(t, dir, "m2.xsl", `<xsl:stylesheet version="3.0" `+ns+`><xsl:param name="p" static="yes"/></xsl:stylesheet>`)
	specWrite(t, dir, "m3.xsl", `<xsl:stylesheet version="3.0" `+ns+`><xsl:variable name="p" static="yes" select="1"/></xsl:stylesheet>`)
	sheet := func(attrs, b string) string {
		return `<xsl:stylesheet version="3.0" ` + ns + ` exclude-result-prefixes="#all" ` + attrs + `><xsl:output omit-xml-declaration="yes"/>` + b + `</xsl:stylesheet>`
	}
	tmpl := func(b string) string { return `<xsl:template match="/"><e>` + b + `</e></xsl:template>` }
	when := func(e string) string { return tmpl(`<xsl:if test="1" use-when="` + e + `">y</xsl:if>`) }
	const y, n = "<e>y</e>", "<e/>"
	for _, c := range []specCase{
		{sheet: sheet(``, when(`true()`)), want: y},
		{sheet: sheet(``, when(`false()`)), want: n},
		{sheet: sheet(``, when(`element-available('xsl:if')`)), want: y},
		{sheet: sheet(``, when(`element-available('xsl:none')`)), want: n},
		{sheet: sheet(``, when(`element-available('1x')`)), code: "XTDE1440"},
		{sheet: sheet(``, when(`function-available('q:x')`)), code: "XTDE1400"},
		{sheet: sheet(``, when(`type-available('1x')`)), code: "XTDE1428"},
		{sheet: sheet(``, when(`type-available('q:x')`)), code: "XTDE1428"},
		{sheet: sheet(``, when(`system-property('q:x')`)), code: "XTDE1390"},
		{sheet: sheet(``, when(`element-available('q:x')`)), code: "XTDE1440"},
		{sheet: sheet(``, when(`function-available('Q{http://www.w3.org/2005/xpath-functions}count', 1)`)), want: y},
		{sheet: sheet(``, when(`type-available('xs:date') and not(type-available('xs:none'))`)), want: y},
		{sheet: sheet(``, when(`system-property('xsl:version') = '3.0'`)), want: y},
		{sheet: sheet(``, when(`system-property('1x')`)), code: "XTDE1390"},
		{sheet: sheet(``, when(`function-available('current-group') or true()`)), want: y},
		{sheet: sheet(``, when(`doc('a.xml')/d = 'x'`)), want: y},
		{sheet: sheet(``, when(`doc-available('none.xml')`)), want: n},
		{sheet: sheet(``, when(`exists(doc('')/xsl:stylesheet)`)), want: y},
		{sheet: sheet(``, when(`. = 1`)), code: "XPDY0002"},
		{sheet: sheet(``, when(`$none`)), code: "XPST0008"},
		{sheet: sheet(``, when(`current-group()`)), code: "XPST0017"},
		{sheet: sheet(``, when(`document('a.xml')`)), code: "XPST0017"},
		{sheet: sheet(``, when(`q:f()`)), code: "XPST0081"},
		// The module's root and its declarations.
		{sheet: sheet(`use-when="1 idiv 0"`, tmpl(``)), code: "FOAR0001"},
		{sheet: sheet(`use-when="false()"`, `<xsl:none/>`), want: `<?xml version="1.0" encoding="UTF-8"?>`},
		{sheet: sheet(`use-when="false()" none="1"`, ``), code: "XTSE0090"},
		{sheet: sheet(``, `<xsl:param name="p" static="yes" select="1" use-when="doc-available('a.xml')"/>`+when(`$p = 1`)), want: y},
		{sheet: sheet(``, `<xsl:param name="p" static="yes" select="1" use-when="false()"/>`+when(`$p = 1`)), code: "XPST0008"},
		{sheet: sheet(``, `<xsl:param name="p" static="yes" select="1" use-when="1 idiv 0"/>`+tmpl(``)), code: "FOAR0001"},
		{sheet: sheet(``, `<xsl:param name="p" static="yes" select="1 idiv 0"/>`+tmpl(``)), code: "FOAR0001"},
		{sheet: sheet(``, `<xsl:param name="p" static="yes" select="'x'" as="xs:integer"/>`+tmpl(``)), code: "XTTE0590"},
		{sheet: sheet(``, `<xsl:variable name="p" static="yes" select="'x'" as="xs:integer"/>`+tmpl(``)), code: "XTTE0570"},
		{sheet: sheet(``, `<xsl:param name="p" static="yes"><x/></xsl:param>`+tmpl(``)), code: "XTSE0010"},
		{sheet: sheet(``, `<xsl:param name="p" static="yes" select="1"><xsl:none use-when="1 +"/></xsl:param>`+tmpl(``)), code: "XPST0003"},
		{sheet: sheet(``, `<xsl:variable name="p" select="2" use-when="1 +"/>`+tmpl(``)), code: "XPST0003"},
		// Two modules that disagree (XTSE3450), and that agree.
		{sheet: sheet(``, `<xsl:import href="m1.xsl"/><xsl:param name="p" static="yes" select="2"/>`+tmpl(``)), code: "XTSE3450"},
		{sheet: sheet(``, `<xsl:import href="m1.xsl"/><xsl:param name="p" static="yes" select="1"/>`+when(`$p = 1`)), want: y},
		{sheet: sheet(``, `<xsl:import href="m3.xsl"/><xsl:param name="p" static="yes" select="1"/>`+tmpl(``)), code: "XTSE3450"},
		{sheet: sheet(``, `<xsl:import href="m2.xsl"/><xsl:param name="p" static="yes"/>`+tmpl(``)), want: n},
		{sheet: sheet(``, `<xsl:import href="m2.xsl"/><xsl:param name="p" static="yes" select="1"/>`+tmpl(``)), code: "XTSE3450"},
		{sheet: sheet(``, `<xsl:include href="m1.xsl"/>`+when(`$p = 1`)), want: y},
		// Shadow attributes.
		{sheet: sheet(`_expand-text="{'yes'}"`, tmpl(`{1 + 1}`)), want: "<e>2</e>"},
		{sheet: sheet(`_expand-text="{1 +}"`, tmpl(``)), code: "XPST0003"},
		{sheet: sheet(``, `<xsl:param name="p" static="yes" select="'3'"/>`+tmpl(`<xsl:value-of _select="{$p} + {$p}"/>`)), want: "<e>6</e>"},
		{sheet: sheet(``, tmpl(`<x xsl:_expand-text="{'yes'}">{1 + 1}</x>`)), code: "XTSE0805"}, // on XSLT elements only (§3.13.2),
		{sheet: sheet(``, tmpl(`<x _a="{'1'}"/>`)), want: `<e><x _a="1"/></e>`},
		{sheet: sheet(``, tmpl(`<xsl:value-of _select="}"/>`)), code: "XTSE0370"},
		{sheet: sheet(``, tmpl(`<xsl:value-of _select="{1 idiv 0}"/>`)), code: "FOAR0001"},
		{sheet: sheet(``, `<xsl:template _name="{1 idiv 0}"/>`), code: "FOAR0001"},
		{sheet: sheet(``, `<xsl:param name="p" static="yes" _select="{1 idiv 0}"/>`), code: "FOAR0001"},
		{sheet: sheet(``, tmpl(`<xsl:if test="1" _use-when="{'false()'}">y</xsl:if>`)), want: n},
		{sheet: sheet(``, tmpl(`<xsl:none _use-when="{1 idiv 0}"/>`)), code: "FOAR0001"},
		// §3.9.2: what a later version adds is left out with its use-when.
		{sheet: `<xsl:stylesheet version="4.0" ` + ns + ` exclude-result-prefixes="#all"><xsl:output omit-xml-declaration="yes"/>` + tmpl(`<xsl:new use-when="future()"/>`) + `</xsl:stylesheet>`, want: n},
	} {
		c.name = c.sheet
		specCheck(t, dir, c)
	}

	// Values from the host.
	host := func(static map[string]string, b string) (string, error) {
		ss, err := CompileAtWithStatic(sheet(`xmlns:f="urn:f"`, b), filepath.Join(dir, "main.xsl"), static)
		if err != nil {
			return "", err
		}
		out, _, err := ss.Transform("<r/>", nil)
		return out, err
	}
	for _, c := range []struct{ name, value, decl, want, code string }{
		{"p", "1 + 1", `<xsl:param name="p" static="yes"/>`, "<e>2</e>", ""},
		{"p", "3", `<xsl:param name="p" static="yes" select="1"/>`, "<e>3</e>", ""},
		{"p", "3", `<xsl:param name="p" static="yes" select="1" as="xs:string"/>`, "", "XTTE0590"},
		{"p", "3 +", `<xsl:param name="p" static="yes" select="1"/>`, "", "XPST0003"},
		{"p", "3", `<xsl:variable name="p" static="yes" select="1"/>`, "<e>1</e>", ""},
		{"q", "3", `<xsl:param name="p" static="yes" select="1"/>`, "<e>1</e>", ""},
	} {
		got, err := host(map[string]string{c.name: c.value}, c.decl+tmpl(`<xsl:value-of select="$p"/>`))
		if c.code != "" && (err == nil || !strings.Contains(err.Error(), c.code)) || c.code == "" && (err != nil || got != c.want) {
			t.Errorf("%s = %s for %s: got %q, %v", c.name, c.value, c.decl, got, err)
		}
	}
	for _, name := range []string{"f:p", "Q{urn:f}p", "{urn:f}p"} {
		if got, err := host(map[string]string{name: "5"}, `<xsl:param name="f:p" static="yes"/>`+tmpl(`<xsl:value-of select="$f:p" use-when="$Q{urn:f}p = 5 and $f:p = 5"/>`)); err != nil || got != "<e>5</e>" {
			t.Errorf("a static parameter named %s by the host: %q, %v", name, got, err)
		}
	}
}
