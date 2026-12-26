package xslt

import (
	"strings"
	"testing"
)

// insStreamable is a rule body, in a mode declared streamable, for an element
// doc of a streamed document, and whether XSLT 3.0 §19.8.4 and §19.8.5 make it
// guaranteed-streamable.
type insStreamable struct {
	name, decls, body string
	ok                bool
}

func insStreamableCheck(t *testing.T, cases []insStreamable) {
	t.Helper()
	for _, c := range cases {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f"><xsl:mode streamable="yes"/><xsl:mode name="s" streamable="yes"/><xsl:mode name="n" streamable="no"/>` +
			c.decls + `<xsl:template match="doc">` + c.body + `</xsl:template></xsl:stylesheet>`
		_, err := CompileWith(sheet, "", CompileOptions{Features: &Features{StrictStreaming: true, StreamingClaim: true}})
		switch {
		case c.ok && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case !c.ok && (err == nil || !strings.Contains(err.Error(), "err:XTSE3430:")):
			t.Errorf("%s: want error XTSE3430, got %v", c.name, err)
		}
	}
}

func TestInsStreamabilityOfInstructions(t *testing.T) {
	fn := func(name, category, param, as, sel string) string {
		return `<xsl:function name="f:` + name + `" streamability="` + category + `" as="` + as + `"><xsl:param name="n" as="` + param + `"/><xsl:sequence select="` + sel + `"/></xsl:function>`
	}
	insStreamableCheck(t, []insStreamable{
		// §19.8.4.5 xsl:apply-templates
		{name: "apply-templates", ok: true, body: `<xsl:apply-templates/>`},
		{name: "apply-templates to a streamable mode", ok: true, body: `<xsl:apply-templates select="a" mode="s"/>`},
		{name: "apply-templates to a mode that is not", body: `<xsl:apply-templates select="a" mode="n"/>`},
		{name: "apply-templates sorted", body: `<xsl:apply-templates select="a"><xsl:sort select="@k"/></xsl:apply-templates>`},
		{name: "apply-templates to copies, sorted", ok: true, body: `<xsl:apply-templates select="copy-of(a)"><xsl:sort select="@k"/><xsl:sort><xsl:value-of select="b"/></xsl:sort></xsl:apply-templates>`},
		{name: "apply-templates upwards", body: `<xsl:apply-templates select=".."/>`},
		{name: "apply-templates to descendants", body: `<xsl:apply-templates select=".//a"/>`},
		{name: "apply-templates in a loop over copies", ok: true, body: `<xsl:for-each select="copy-of(a)"><xsl:apply-templates/></xsl:for-each>`},
		{name: "apply-templates within an ancestor", body: `<xsl:for-each select=".."><xsl:apply-templates/></xsl:for-each>`},
		{name: "apply-templates twice", body: `<xsl:apply-templates/><xsl:apply-templates/>`},
		{name: "a parameter atomized", ok: true, body: `<xsl:apply-templates select="@k"><xsl:with-param name="p" as="xs:string" select="string(a)"/></xsl:apply-templates>`},
		{name: "a parameter with the node", body: `<xsl:apply-templates select="@k"><xsl:with-param name="p" select="a"/></xsl:apply-templates>`},
		{name: "a parameter with content", ok: true, body: `<xsl:apply-templates select="@k"><xsl:with-param name="p"><xsl:value-of select="a"/></xsl:with-param></xsl:apply-templates>`},

		// §19.8.4.18, .19 loops and groups
		{name: "for-each", ok: true, body: `<xsl:for-each select="a"><xsl:value-of select="."/></xsl:for-each>`},
		{name: "for-each reading twice", body: `<xsl:for-each select="a"><xsl:value-of select="b"/><xsl:value-of select="c"/></xsl:for-each>`},
		{name: "groups of copies by key", ok: true, body: `<xsl:for-each-group select="copy-of(a)" group-by="b"><xsl:value-of select="current-group()"/></xsl:for-each-group>`},
		{name: "groups of copies from a pattern, sorted", ok: true, body: `<xsl:for-each-group select="copy-of(a)" group-starting-with="a[b]"><xsl:sort select="c"/><xsl:value-of select="current-group()"/></xsl:for-each-group>`},
		{name: "groups by key", body: `<xsl:for-each-group select="a" group-by="@k"><xsl:value-of select="count(current-group())"/></xsl:for-each-group>`},
		{name: "groups by key in a fork", ok: true, body: `<xsl:fork><xsl:for-each-group select="a" group-by="@k"><xsl:value-of select="count(current-group())"/></xsl:for-each-group></xsl:fork>`},
		{name: "groups in a fork that keep their nodes", body: `<xsl:fork><xsl:for-each-group select="a" group-by="@k"><xsl:sequence select="current-group()"/></xsl:for-each-group></xsl:fork>`},
		{name: "groups by a key that reads", body: `<xsl:for-each-group select="a" group-adjacent="b"><xsl:value-of select="count(current-group())"/></xsl:for-each-group>`},
		{name: "groups by adjacent attributes", ok: true, body: `<xsl:for-each-group select="a" group-adjacent="@k"><xsl:value-of select="current-group()"/></xsl:for-each-group>`},
		{name: "groups from a pattern that reads", body: `<xsl:for-each-group select="a" group-starting-with="a[b = 1]"><xsl:value-of select="count(current-group())"/></xsl:for-each-group>`},
		{name: "groups from an attribute", ok: true, body: `<xsl:for-each-group select="a" group-starting-with="a[@k = 1]"><xsl:value-of select="current-group()"/></xsl:for-each-group>`},
		{name: "groups of descendants that are read", body: `<xsl:for-each-group select=".//a" group-adjacent="@k"><xsl:value-of select="current-group()"/></xsl:for-each-group>`},

		// §19.8.4.22 xsl:iterate
		{name: "iterate", ok: true, body: `<xsl:iterate select="a"><xsl:param name="p" select="0"/><xsl:on-completion><xsl:value-of select="$p"/></xsl:on-completion><xsl:value-of select="b"/><xsl:next-iteration><xsl:with-param name="p" select="$p + 1"/></xsl:next-iteration></xsl:iterate>`},
		{name: "iterate over descendants, reading", body: `<xsl:iterate select=".//a"><xsl:value-of select="."/></xsl:iterate>`},
		{name: "iterate over descendants, attributes only", ok: true, body: `<xsl:iterate select=".//a"><xsl:value-of select="@k"/></xsl:iterate>`},
		{name: "iterate with a parameter that reads", body: `<xsl:iterate select="a"><xsl:param name="p" select="string(b)"/><xsl:value-of select="$p"/></xsl:iterate>`},
		{name: "iterate with a completion that reads", body: `<xsl:iterate select="a"><xsl:on-completion><xsl:value-of select="b"/></xsl:on-completion><xsl:value-of select="@k"/></xsl:iterate>`},
		{name: "iterate reading twice", body: `<xsl:iterate select="a"><xsl:value-of select="b"/><xsl:value-of select="b"/></xsl:iterate>`},
		{name: "iterate over copies", ok: true, body: `<xsl:iterate select="copy-of(a)"><xsl:param name="p" select="0"/><xsl:on-completion>.</xsl:on-completion><xsl:value-of select="b, c, $p"/></xsl:iterate>`},

		// §19.8.4.20 xsl:fork, §19.8.4.23 xsl:map, §19.8.4.25 xsl:merge
		{name: "a fork", ok: true, body: `<xsl:fork><xsl:sequence select="string(a)"/><xsl:sequence select="count(b)"/></xsl:fork>`},
		{name: "an empty fork", ok: true, body: `<xsl:fork/>`},
		{name: "a fork with a branch that reads twice", body: `<xsl:fork><xsl:sequence select="string(a)"/><xsl:sequence><xsl:value-of select="b"/><xsl:value-of select="b"/></xsl:sequence></xsl:fork>`},
		{name: "a map of what is read", ok: true, body: `<xsl:variable name="m" as="map(*)"><xsl:map><xsl:map-entry key="1" select="string(a)"/><xsl:map-entry key="2" select="string(b)"/></xsl:map></xsl:variable><xsl:value-of select="$m(1), $m(2)"/>`},
		{name: "a map of nodes", body: `<xsl:variable name="m" as="map(*)"><xsl:map><xsl:map-entry key="1" select="a"/></xsl:map></xsl:variable>`},
		{name: "a map with a choice in it, read twice", body: `<xsl:variable name="m" as="map(*)"><xsl:map><xsl:if test="@k"><xsl:map-entry key="1" select="string(a)"/></xsl:if><xsl:map-entry key="2" select="string(b)"/></xsl:map></xsl:variable>`},
		{name: "a merge of other documents", ok: true, body: `<xsl:merge><xsl:merge-source select="1, 2"><xsl:merge-key select="."/></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-key()"/></xsl:merge-action></xsl:merge>`},
		{name: "a merge of the stream", body: `<xsl:merge><xsl:merge-source select="a"><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action/></xsl:merge>`},

		// §19.8.4.36 .. .40: variables, the attributes of a sort, xsl:number, xsl:try
		{name: "a variable that holds a node", body: `<xsl:variable name="v" select="a"/><xsl:value-of select="$v"/>`},
		{name: "a variable that holds a string", ok: true, body: `<xsl:variable name="v" as="xs:string" select="a"/><xsl:value-of select="$v"/>`},
		{name: "a lookup in a map held by a variable", ok: true, body: `<xsl:variable name="m" as="map(*)" select="map{'x': 1}"/><xsl:variable name="a" as="array(*)" select="[1]"/><xsl:value-of select="$m(@k), $a(1)"/>`},
		{name: "xsl:number by position in the document", body: `<xsl:number count="a"/>`},
		{name: "xsl:number of a value", ok: true, body: `<xsl:number value="count(a)"/>`},
		{name: "a try that reads once", ok: true, body: `<xsl:try><xsl:value-of select="a"/><xsl:catch>x</xsl:catch></xsl:try>`},
		{name: "a try whose catch reads too", body: `<xsl:try><xsl:value-of select="a"/><xsl:catch><xsl:value-of select="b"/></xsl:catch></xsl:try>`},
		{name: "a template without a focus", ok: true, decls: `<xsl:template name="t"><xsl:context-item use="absent"/>1</xsl:template>`, body: `<xsl:call-template name="t"/><xsl:value-of select="a"/>`},
		{name: "a template with a focus", body: `<xsl:call-template name="t"/>`, decls: `<xsl:template name="t">1</xsl:template>`},

		// §19.8.4.35 xsl:source-document
		{name: "another document", ok: true, body: `<xsl:source-document href="x.xml" streamable="yes"><xsl:value-of select="a"/></xsl:source-document><xsl:value-of select="a"/>`},
		{name: "another document within a group", body: `<xsl:for-each-group select="a" group-adjacent="@k"><xsl:source-document href="x.xml" streamable="yes"><x a="{count(current-group())}"/></xsl:source-document></xsl:for-each-group>`},
		{name: "a fork of a grouping in another document", body: `<xsl:for-each-group select="a" group-adjacent="@k"><xsl:source-document href="x.xml"><xsl:fork><xsl:for-each-group select="b" group-adjacent="@k"><xsl:value-of select="current-group()"/></xsl:for-each-group></xsl:fork></xsl:source-document></xsl:for-each-group>`},

		// §19.8.5 functions
		{name: "deep descent", ok: true, decls: fn("g", "deep-descent", "element()?", "node()*", "$n//b"), body: `<xsl:value-of select="count(f:g(.))"/>`},
		{name: "deep descent into several nodes", decls: fn("g", "deep-descent", "element()*", "node()*", "$n//b"), body: ``},
		{name: "deep descent without a parameter", decls: `<xsl:function name="f:g" streamability="shallow-descent" as="node()*"><xsl:param name="n"/><xsl:sequence select="$n/a"/></xsl:function>`, body: ``},
		{name: "a parameter that holds no node", ok: true, decls: fn("g", "absorbing", "xs:string*", "xs:string*", "$n, $n"), body: `<xsl:value-of select="f:g(a)"/>`},
		{name: "a parameter with a prefix", ok: true, decls: `<xsl:function name="f:g" streamability="absorbing" as="xs:string"><xsl:param name="f:n" as="element()"/><xsl:sequence select="string($f:n)"/></xsl:function>`, body: `<xsl:value-of select="f:g(.)"/>`},
		{name: "a parameter with a prefix, read twice", decls: `<xsl:function name="f:g" streamability="absorbing" as="xs:string*"><xsl:param name="f:n" as="element()"/><xsl:sequence select="string($f:n), string($f:n)"/></xsl:function>`, body: ``},
		{name: "an absorbing function that gives nodes", decls: fn("g", "absorbing", "element()", "element()*", "$n/b"), body: ``},

		// §19.8.6 attribute sets
		{name: "attribute sets", ok: true, decls: `<xsl:attribute-set name="s" streamable="yes" use-attribute-sets="r"><xsl:attribute name="a" select="@k"/></xsl:attribute-set><xsl:attribute-set name="r" streamable="yes"><xsl:attribute name="b" select="@l"/></xsl:attribute-set>`, body: `<x xsl:use-attribute-sets="s"/>`},
	})
}

// The content of xsl:fork (XSLT 3.0 §16.1), and a streamable merge source
// (§15.4).
func TestInsForkAndMergeSource(t *testing.T) {
	fork := func(content string) string { return insOne(`<xsl:fork>` + content + `</xsl:fork>`) }
	const feg = `<xsl:for-each-group select="1" group-by="."/>`
	source := func(attrs string) string {
		return insOne(`<xsl:merge><xsl:merge-source ` + attrs + `><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action/></xsl:merge>`)
	}
	insEnv{feat: Features{StrictStreaming: true}}.check(t, []insCase{
		{name: "a literal element", sheet: fork(`<a/>`), code: "XTSE0010"},
		{name: "another instruction", sheet: fork(`<xsl:value-of select="1"/>`), code: "XTSE0010"},
		{name: "a grouping and a sequence", sheet: fork(feg + `<xsl:sequence select="1"/>`), code: "XTSE0010"},
		{name: "two groupings", sheet: fork(feg + feg), code: "XTSE0010"},
		{name: "a fallback", sheet: fork(`<xsl:fallback><xsl:message terminate="yes"/></xsl:fallback><xsl:sequence select="1"/>`), want: "1"},
		{name: "a fallback between and beside a grouping", sheet: fork(`<xsl:fallback/>` + feg + `<xsl:fallback/>`), want: ""},
		{name: "a streamable source without for-each-source", sheet: source(`select="a" streamable="yes"`), code: "XTSE3430"},
		{name: "a streamable source, sorted", sheet: source(`for-each-source="'x.xml'" select="a/b" streamable="yes" sort-before-merge="yes"`), code: "XTSE3430"},
		{name: "a streamable source of descendants", sheet: source(`for-each-source="'x.xml'" select=".//b" streamable="yes"`), code: "XTSE3430"},
		{name: "a second source at fault", sheet: insOne(`<xsl:merge><xsl:merge-source select="a" streamable="yes"><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action/></xsl:merge><xsl:merge><xsl:merge-source select="a" streamable="yes"><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action/></xsl:merge>`), code: "XTSE3430"},
	})
}

// Functions declared streamable (XSLT 3.0 §19.8.5), descendants that are read,
// and instructions within others.
func TestInsStreamabilityOfFunctions(t *testing.T) {
	fn := func(category, params, as, body string) string {
		return `<xsl:function name="f:f" streamability="` + category + `" as="` + as + `">` + params + body + `</xsl:function>`
	}
	const one = `<xsl:param name="n" as="node()"/>`
	insStreamableCheck(t, []insStreamable{
		{name: "an absorbing function of strings", ok: true, decls: fn("absorbing", `<xsl:param name="n" as="xs:string*"/>`, "xs:integer", `<xsl:sequence select="count($n)"/>`), body: `<xsl:value-of select="f:f(a)"/>`},
		{name: "an absorbing function of one element", ok: true, decls: fn("absorbing", `<xsl:param name="n" as="element(a)"/>`, "xs:string", `<xsl:sequence select="string($n)"/>`), body: `x`},
		{name: "an absorbing function that sorts what it is given", decls: fn("absorbing", `<xsl:param name="n" as="node()*"/>`, "xs:string*", `<xsl:perform-sort select="$n"><xsl:sort select="@k"/></xsl:perform-sort>`), body: `x`},
		{name: "an absorbing function that applies templates of another mode", decls: fn("absorbing", one, "xs:string*", `<xsl:apply-templates select="$n" mode="n"/>`), body: `x`},
		{name: "an inspection of several nodes", decls: fn("inspection", `<xsl:param name="n" as="node()*"/>`, "xs:string*", `<xsl:sequence select="$n/name()"/>`), body: `x`},
		{name: "an inspection of values", ok: true, decls: fn("inspection", `<xsl:param name="n" as="xs:string*"/>`, "xs:string*", `<xsl:sequence select="$n[1]"/>`), body: `x`},
		{name: "an inspection that reads", decls: fn("inspection", one, "xs:string", `<xsl:sequence select="string($n)"/>`), body: `x`},
		{name: "a shallow descent", ok: true, decls: fn("shallow-descent", one, "element()*", `<xsl:sequence select="$n/*"/>`), body: `x`},
		{name: "a shallow descent that goes deep", decls: fn("shallow-descent", one, "element()*", `<xsl:sequence select="$n//*"/>`), body: `x`},
		{name: "a deep descent", ok: true, decls: fn("deep-descent", one, "element()*", `<xsl:sequence select="$n//*"/>`), body: `x`},
		{name: "an ascent", ok: true, decls: fn("ascent", one, "node()*", `<xsl:sequence select="$n/.."/>`), body: `x`},
		{name: "an ascent that goes down", decls: fn("ascent", one, "node()*", `<xsl:sequence select="$n/*"/>`), body: `x`},
		{name: "a filter", ok: true, decls: fn("filter", one, "node()?", `<xsl:sequence select="$n[@k]"/>`), body: `x`},
		{name: "a filter that goes on", decls: fn("filter", one, "node()?", `<xsl:sequence select="$n/.."/>`), body: `x`},

		// §19.8.4.18: a body that reads, for nodes that may contain each other.
		{name: "for-each on descendants, reading", body: `<xsl:for-each select="//a/b"><xsl:value-of select="."/></xsl:for-each>`},
		{name: "for-each on the descendant axis, reading", body: `<xsl:for-each select="descendant::a[@k = '[']"><xsl:value-of select="."/></xsl:for-each>`},
		{name: "for-each on the descendant axis, attributes only", ok: true, body: `<xsl:for-each select="descendant::a[@k = ']']"><xsl:value-of select="@k"/></xsl:for-each>`},

		// §19.8.4.20, .25: branches and actions are assessed as well.
		{name: "a fork whose branch reads twice", body: `<xsl:fork><xsl:sequence><xsl:value-of select="a"/><xsl:value-of select="b"/></xsl:sequence></xsl:fork>`},
		{name: "a merge action that reads copies", ok: true, body: `<xsl:variable name="c" select="copy-of(a)"/><xsl:merge><xsl:merge-source select="$c"><xsl:merge-key select="@k"/></xsl:merge-source><xsl:merge-action><xsl:value-of select="current-merge-group()"/></xsl:merge-action></xsl:merge>`},
	})
}
