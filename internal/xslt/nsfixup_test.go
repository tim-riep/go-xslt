package xslt

import "testing"

// nsShow is a template that writes the names and the namespaces in scope of all
// elements of $v, "!" behind a name whose prefix is not bound.
const nsShow = `<xsl:template name="show"><xsl:param name="v"/><xsl:for-each select="$v/descendant-or-self::*">` +
	`<xsl:value-of select="name()"/>(<xsl:value-of select="for $p in sort(in-scope-prefixes(.)[. ne 'xml']) return $p || '=' || namespace-uri-for-prefix($p, .)"/>)` +
	`<xsl:if test="exists((., @*)[contains(name(), ':')][not(namespace-uri() = namespace-uri-for-prefix(substring-before(name(), ':'), (self::*, ..)[1]))])">!</xsl:if>` +
	`</xsl:for-each></xsl:template>`

// The names of a constructed tree and the namespaces in scope there (XSLT 3.0
// §5.7.1, §5.7.3, §11.9): every name has a namespace node, a prefix is only
// changed where it is taken, and the namespaces of an element are in scope for
// all below it that do not say otherwise.
func TestNamespaceFixup(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="urn:p" xmlns:q="urn:q" exclude-result-prefixes="#all">` +
		`<xsl:output method="text"/>` + nsShow + `<xsl:template match="/"><xsl:variable name="v">`
	const tail = `</xsl:variable><xsl:call-template name="show"><xsl:with-param name="v" select="$v"/></xsl:call-template></xsl:template></xsl:stylesheet>`
	const src = `<p:a xmlns:p="urn:p" xmlns:z="urn:z" p:x="1"><b><c xmlns="urn:d"/></b></p:a>`
	var cases []insCase
	for _, c := range [][3]string{
		{`<xsl:element name="p:e"/>`, "p:e(p=urn:p)"},
		{`<xsl:element name="p:e" namespace="urn:n"/>`, "p:e(p=urn:n)"},
		{`<xsl:element name="p:e" namespace=""/>`, "e()"},
		{`<xsl:element name="e" namespace="urn:n"><xsl:element name="f"/></xsl:element>`, "e(=urn:n)f()"},
		{`<e><xsl:attribute name="p:k" select="1"/></e>`, "e(p=urn:p)"},
		{`<e><xsl:attribute name="p:k" namespace="" select="1"/></e>`, "e()"},
		{`<e><xsl:attribute name="k" namespace="urn:n" select="1"/></e>`, "e(ns=urn:n)"},
		{`<e><xsl:attribute name="p:k" namespace="urn:n" select="1"/><xsl:attribute name="p:l" select="1"/></e>`, "e(p=urn:n p_1=urn:p)"},
		{`<p:e><xsl:attribute name="p:k" namespace="urn:n" select="1"/></p:e>`, "p:e(p=urn:p p_1=urn:n)"},
		{`<e><xsl:namespace name="s" select="'urn:s'"/><f/></e>`, "e(s=urn:s)f(s=urn:s)"},
		{`<e><xsl:namespace name="s" select="'urn:s'"/><xsl:namespace name="s" select="'urn:s'"/></e>`, "e(s=urn:s)"},
		{`<e><xsl:namespace name="s" select="'urn:s'"/><xsl:namespace name="s" select="'urn:t'"/></e>`, "", "XTDE0430"},
		{`<e><xsl:namespace name="" select="'urn:s'"/></e>`, "", "XTDE0440"},
		{`<p:e><xsl:namespace name="" select="'urn:s'"/><f/></p:e>`, "p:e(=urn:s p=urn:p)f(p=urn:p)"},
		// An excluded namespace is there under the prefix of the name that needs
		// it, and under no other (§11.1.3).
		{`<e xmlns:c="urn:c" xmlns:a2="urn:a" xmlns:a="urn:a" a:k="1" xsl:exclude-result-prefixes="a2"/>`, "e(a=urn:a c=urn:c)"},
		{`<a2:e xmlns:c="urn:c" xmlns:a2="urn:a" xmlns:a="urn:a" xsl:exclude-result-prefixes="a"/>`, "a2:e(a2=urn:a c=urn:c)"},
		{`<p:e xmlns:p2="urn:p" xsl:exclude-result-prefixes="p"/>`, "p:e(p=urn:p)"},
		// Copies.
		{`<xsl:copy-of select="*"/>`, "p:a(p=urn:p z=urn:z)b(p=urn:p z=urn:z)c(=urn:d p=urn:p z=urn:z)"},
		{`<e><xsl:sequence select="*/b"/></e>`, "e()b(p=urn:p z=urn:z)c(=urn:d p=urn:p z=urn:z)"},
		{`<xsl:copy-of select="*" copy-namespaces="no"/>`, "p:a(p=urn:p)b()c(=urn:d)"},
		{`<xsl:for-each select="*"><xsl:copy copy-namespaces="no"><xsl:copy-of select="@*"/></xsl:copy></xsl:for-each>`, "p:a(p=urn:p)"},
		{`<xsl:for-each select="*/b"><xsl:copy/></xsl:for-each>`, "b(p=urn:p z=urn:z)"},
		{`<e><xsl:copy-of select="*/@p:x"/></e>`, "e(p=urn:p)"},
		// inherit-namespaces="no" keeps out the namespaces of that element, not
		// those of the elements around it.
		{`<e><xsl:namespace name="s" select="'urn:s'"/><f xsl:inherit-namespaces="no"><xsl:namespace name="t" select="'urn:t'"/><g/></f></e>`,
			"e(s=urn:s)f(s=urn:s t=urn:t)g(s=urn:s)"},
		{`<xsl:element name="p:e" inherit-namespaces="no"><f/><p:g/></xsl:element>`, "p:e(p=urn:p)f()p:g(p=urn:p)"},
	} {
		cases = append(cases, insCase{c[0], head + c[0] + tail, src, c[1], c[2]})
	}
	insEnv{}.check(t, cases)
}

// A namespace node in the sequence of a typed variable, parameter or function is
// an item beside the elements there: it is not in scope for them.
func TestNamespaceNodeBesideElements(t *testing.T) {
	const items = `<e/><xsl:namespace name="p" select="'urn:p'"/><xsl:element name="p:f" namespace="urn:p"><g p:k="1"/></xsl:element><xsl:copy-of select="*/h"/>`
	const want = "e()p:f(p=urn:p)g(p=urn:p)h(z=urn:z)p:f(p=urn:p)g(p=urn:p)h(z=urn:z)|p=urn:p"
	const show = `<xsl:call-template name="show"><xsl:with-param name="v" select="$v[self::*]"/></xsl:call-template>` +
		`<xsl:variable name="c"><xsl:copy-of select="$v[position() > 2]"/></xsl:variable><xsl:call-template name="show"><xsl:with-param name="v" select="$c/*"/></xsl:call-template>` +
		`|<xsl:value-of select="$v[2]/name(), $v[2]" separator="="/>`
	sheet := func(decls, body string) string {
		return `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:u="urn:u" xmlns:p="urn:p" exclude-result-prefixes="#all">` +
			`<xsl:output method="text"/>` + nsShow + decls + `<xsl:template match="/">` + body + `</xsl:template></xsl:stylesheet>`
	}
	const src = `<a xmlns:z="urn:z"><h/></a>`
	insEnv{}.check(t, []insCase{
		{"variable", sheet("", `<xsl:variable name="v" as="node()*">`+items+`</xsl:variable>`+show), src, want, ""},
		{"template", sheet(`<xsl:template name="t" as="node()*">`+items+`</xsl:template>`, `<xsl:variable name="v" as="node()*"><xsl:call-template name="t"/></xsl:variable>`+show), src, want, ""},
		{"function", sheet(`<xsl:function name="u:f" as="node()*"><xsl:param name="a"/><xsl:for-each select="$a">`+items+`</xsl:for-each></xsl:function>`, `<xsl:variable name="v" select="u:f(/)"/>`+show), src, want, ""},
	})
}

// What the serializer makes of them: a prefix is kept where it can be, and no
// prefix is declared twice on one element.
func TestNamespaceFixupSerialized(t *testing.T) {
	const head = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="urn:p" xmlns:q="urn:q" exclude-result-prefixes="#all">` +
		`<xsl:output omit-xml-declaration="yes"/><xsl:template match="/">`
	const tail = `</xsl:template></xsl:stylesheet>`
	const src = `<p:a xmlns:p="urn:p" p:x="1"><b/></p:a>`
	var cases []insCase
	for _, c := range [][2]string{
		{`<p:e><xsl:element name="r:f" namespace="urn:p"/></p:e>`, `<p:e xmlns:p="urn:p"><r:f xmlns:r="urn:p"/></p:e>`},
		{`<p:e><xsl:element name="p:f" namespace="urn:n"/></p:e>`, `<p:e xmlns:p="urn:p"><p:f xmlns:p="urn:n"/></p:e>`},
		{`<p:e><xsl:attribute name="p:k" namespace="urn:n" select="1"/></p:e>`, `<p:e xmlns:p="urn:p" xmlns:p_1="urn:n" p_1:k="1"/>`},
		{`<xsl:element name="e" namespace="urn:n"><xsl:element name="f"/></xsl:element>`, `<e xmlns="urn:n"><f xmlns=""/></e>`},
		{`<q:e xsl:inherit-namespaces="no"><xsl:namespace name="" select="'urn:s'"/><q:f/></q:e>`, `<q:e xmlns:q="urn:q" xmlns="urn:s"><q:f xmlns=""/></q:e>`},
		// A literal result element gets no undeclaration: it inherits.
		{`<p:e xmlns="urn:d"><p:f k="q" xmlns=""><p:g/><h/></p:f></p:e>`, `<p:e xmlns="urn:d" xmlns:p="urn:p"><p:f k="q"><p:g/><h xmlns=""/></p:f></p:e>`},
	} {
		cases = append(cases, insCase{c[0], head + c[0] + tail, src, c[1], ""})
	}
	insEnv{}.check(t, cases)
}

// Prefixes that are not in scope are undeclared under XML 1.1, by the xhtml
// method as by the xml method (Serialization 3.1 §5.1.8).
func TestPrefixesUndeclared(t *testing.T) {
	const body = `<p:e xmlns:p="urn:p" xsl:inherit-namespaces="no"><xsl:element name="f"/></p:e>`
	var cases []insCase
	for _, c := range [][2]string{
		{`method="xml" version="1.1" undeclare-prefixes="yes"`, `<p:e xmlns:p="urn:p"><f xmlns:p=""/></p:e>`},
		{`method="xhtml" version="1.1" undeclare-prefixes="yes"`, `<p:e xmlns:p="urn:p"><f xmlns:p=""></f></p:e>`},
		{`method="xml" version="1.1" undeclare-prefixes="no"`, `<p:e xmlns:p="urn:p"><f/></p:e>`},
		{`method="xml"`, `<p:e xmlns:p="urn:p"><f/></p:e>`},
	} {
		cases = append(cases, insCase{c[0], `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes" ` + c[0] + `/>` +
			`<xsl:template match="/">` + body + `</xsl:template></xsl:stylesheet>`, "<a/>", c[1], ""})
	}
	insEnv{}.check(t, cases)
}

// A source element with a prefix that undeclares the default namespace, for the
// QNames in its content: a copy of the whole says so, its own copy put
// elsewhere inherits what is there (XSLT 3.0 §5.7.3, Serialization 3.1 §5).
func TestDefaultNamespaceUndeclared(t *testing.T) {
	const src = `<p:a xmlns:p="urn:p" xmlns="urn:d"><p:b ref="k" xmlns=""><p:c/><c/></p:b><d/></p:a>`
	const same = `<p:a xmlns:p="urn:p" xmlns="urn:d"><p:b xmlns="" ref="k"><p:c/><c/></p:b><d/></p:a>`
	const inherits = `<p:a xmlns="urn:d" xmlns:p="urn:p"><p:b ref="k"><p:c/><c xmlns=""/></p:b><d/></p:a>`
	var cases []insCase
	for _, c := range [][2]string{
		{`<xsl:copy-of select="."/>`, same},
		{`<xsl:sequence select="."/>`, same},
		{`<xsl:value-of disable-output-escaping="yes" select="serialize(.)"/>`, same},
		{`<xsl:apply-templates select="." mode="i"/>`, inherits},
		{`<xsl:copy-of select="*/*[1]"/>`, `<p:b xmlns:p="urn:p" ref="k"><p:c/><c/></p:b>`},
		{`<e xmlns="urn:e"><xsl:copy-of select="*/*[1]"/></e>`, `<e xmlns="urn:e"><p:b xmlns:p="urn:p" ref="k"><p:c/><c xmlns=""/></p:b></e>`},
	} {
		cases = append(cases, insCase{c[0], `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>` +
			`<xsl:mode name="i" on-no-match="shallow-copy"/><xsl:template match="/">` + c[0] + `</xsl:template></xsl:stylesheet>`, src, c[1], ""})
	}
	insEnv{}.check(t, cases)
}

// Patterns with a self or a descendant step (XSLT 3.0 §5.5.3: a node matches if
// the pattern, evaluated from one of its ancestors or itself, selects it), and
// several predicates of a PredicatePattern.
func TestPatternAxesWithPredicates(t *testing.T) {
	const src = `<r><a x="1"><b><a x="2"/><c/><a x="3"/></b></a><a x="4"/></r>`
	for _, c := range [][2]string{
		{".[@x][@x]", "1234"}, {".[@x][position()=1]", "1234"}, {".[@x][2]", ""}, {".[self::a][@x > 2]", "34"}, {".[last()=1][@x]", "1234"},
		{"self::a[1][@x]", "1234"}, {"self::a[last()=1]", "1234"}, {"a/self::a[1][@x]", "1234"}, {"b/self::*/a[2]", "3"}, {"b//self::a", "23"},
		{"a//self::a[@x>2]", "34"}, {"/self::node()/r/a", "14"}, {"/self::r/a", ""},
		{"descendant::a[2]", "23"}, {"descendant::a[position()=2]", "23"}, {"descendant::a[@x][3]", "3"}, {"r/descendant::a[3]", "3"}, {"/descendant::a[2]", "2"},
		{"descendant-or-self::a[2]", "23"}, {"descendant-or-self::*[2]", "12"}, {"descendant::a", "1234"}, {"/descendant::a", "1234"},
	} {
		insEnv{}.check(t, []insCase{{c[0], `<xsl:template match="/"><xsl:apply-templates select="//a" mode="m"/></xsl:template>` +
			`<xsl:mode name="m" on-no-match="deep-skip"/><xsl:template match="` + c[0] + `" mode="m"><xsl:value-of select="@x"/></xsl:template>`, src, c[1], ""}})
	}
	// The top of a tree is a descendant of nothing.
	insEnv{}.check(t, []insCase{{"parentless", `<xsl:template match="/"><xsl:variable name="v" as="element()"><a/></xsl:variable><xsl:apply-templates select="$v"/></xsl:template>` +
		`<xsl:template match="descendant::a">D</xsl:template><xsl:template match="a" priority="-1">A</xsl:template>`, "", "A", ""}})
}

// An attribute after a zero-length text node removes it (XSLT 3.0 §5.7.1): what xsl:copy-of
// adds after that begins at the front.
func TestCopyAfterZeroLengthText(t *testing.T) {
	const src = `<r xmlns:p="u"><a k="1"/><b xmlns:q="v">t</b></r>`
	for _, empty := range []string{`<xsl:text/>`, `<xsl:value-of select="''"/>`, `<xsl:value-of select="()"/>`} {
		for sel, want := range map[string]string{
			"a/@k":               `<x k="1"/>`,
			"a/@k, b":            `<x k="1"><b>t</b></x>`,
			"a/@k, b, a":         `<x k="1"><b>t</b><a k="1"/></x>`,
			"(a/@k, b)[. != '']": `<x k="1"><b>t</b></x>`,
		} {
			for _, attrs := range []string{` copy-namespaces="no"`, ` copy-namespaces="no" copy-accumulators="yes"`, ` copy-namespaces="no" validation="strip"`} {
				sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output omit-xml-declaration="yes"/>
<xsl:template match="/r"><x>` + empty + `<xsl:copy-of select="` + sel + `"` + attrs + `/></x></xsl:template></xsl:stylesheet>`
				ss, err := Compile(sheet)
				if err != nil {
					t.Fatal(err)
				}
				got, _, err := ss.Transform(src, nil)
				if err != nil || got != want {
					t.Errorf("%s %s%s: %q, %v; want %q", empty, sel, attrs, got, err, want)
				}
			}
		}
	}
}
