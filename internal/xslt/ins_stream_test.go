package xslt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const insStreamDoc = `<data id="D"><rec id="r1"><v>1</v></rec><x>-</x><rec id="r2"><v>2</v><!--c--></rec><rec id="r3"><v>3</v><w/></rec></data>`

// insStreamCase is a body of xsl:source-document over insStreamDoc. want is
// what the specification says it gives, read as a stream or as a tree. streams
// says whether the streaming dispatcher takes the body once the static
// analysis is out of the way: a body it takes is read record by record, any
// other must be left to the tree.
type insStreamCase struct {
	name, decls, body, want, code string
	streams                       bool
}

func insStreamRun(t *testing.T, sheet, dir string) (string, bool, error) {
	t.Helper()
	ss, err := CompileWith(sheet, dir, CompileOptions{})
	if err != nil {
		return "", false, err
	}
	before := strbStreamedRuns.Load()
	res, err := ss.TransformEntry("", Entry{Template: "main"}, dir)
	if err != nil {
		return "", strbStreamedRuns.Load() > before, err
	}
	return res.Output, strbStreamedRuns.Load() > before, nil
}

func insStreamCheck(t *testing.T, doc string, cases []insStreamCase) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "d.xml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	strbSkipClassify = true
	defer func() { strbSkipClassify = false }()
	for _, c := range cases {
		for _, streamable := range []string{"yes", "no"} {
			sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" exclude-result-prefixes="#all"><xsl:output omit-xml-declaration="yes"/>` + c.decls +
				`<xsl:template name="main"><xsl:source-document href="d.xml" streamable="` + streamable + `">` + c.body + `</xsl:source-document></xsl:template></xsl:stylesheet>`
			got, streamed, err := insStreamRun(t, sheet, dir)
			name := c.name + ", streamable=" + streamable
			switch {
			case c.code != "":
				if err == nil || !strings.Contains(err.Error(), c.code) {
					t.Errorf("%s: want error %s, got %q, %v", name, c.code, got, err)
				}
			case err != nil:
				t.Errorf("%s: %v", name, err)
			case got != c.want:
				t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
			}
			if want := c.streams && streamable == "yes"; streamed != want {
				t.Errorf("%s: read as a stream: %v, want %v", name, streamed, want)
			}
		}
	}
}

func insEach(body string) string {
	return `<xsl:for-each select="/data/rec">` + body + `</xsl:for-each>`
}

// Every instruction written for a record gives the same whether the records
// come from a stream or from a tree, and one that looks beyond its record is
// not streamed (XSLT 3.0 §18.1: the result does not depend on streaming).
func TestInsStreamBodies(t *testing.T) {
	const at = `<xsl:value-of select="@id"/>`
	const count = `count(../rec)`
	const up = `<xsl:value-of select="` + count + `"/>`
	insStreamCheck(t, insStreamDoc, []insStreamCase{
		{name: "element and attribute", streams: true, want: `<e1 a="r1" b="1"/><e2 a="r2" b="2"/><e3 a="r3" b="3"/>`,
			body: insEach(`<xsl:element name="e{v}"><xsl:attribute name="{'a'}" select="@id"/><xsl:attribute name="b"><xsl:value-of select="v"/></xsl:attribute></xsl:element>`)},
		{name: "copy, comment, processing instruction", streams: true, want: `<rec><!--r1--><?p 1?></rec><rec><!--r2--><?p 2?></rec><rec><!--r3--><?p 3?></rec>`,
			body: insEach(`<xsl:copy><xsl:comment select="@id"/><xsl:processing-instruction name="{'p'}" select="v"/></xsl:copy>`)},
		{name: "copy with select", streams: true, want: `<v>*</v><v>*</v><v>*</v>`, body: insEach(`<xsl:copy select="v">*</xsl:copy>`)},
		{name: "variables", streams: true, want: `r11;r22;r33;`,
			body: insEach(`<xsl:variable name="a" select="@id"/><xsl:variable name="b"><xsl:value-of select="v"/></xsl:variable><xsl:value-of select="$a || $b"/>;`)},
		{name: "choose", streams: true, want: `one two other `,
			body: insEach(`<xsl:choose><xsl:when test="v=1">one </xsl:when><xsl:when test="v=2">two </xsl:when><xsl:otherwise>other </xsl:otherwise></xsl:choose>`)},
		{name: "analyze-string", streams: true, want: `r[1]r[2]r[3]`,
			body: insEach(`<xsl:analyze-string select="@id" regex="{'[0-9]'}" flags="{''}"><xsl:matching-substring>[<xsl:value-of select="."/>]</xsl:matching-substring><xsl:non-matching-substring><xsl:value-of select="."/></xsl:non-matching-substring></xsl:analyze-string>`)},
		{name: "a sorted loop in a record", streams: true, want: `v,v,w,v,`,
			body: insEach(`<xsl:for-each select="*"><xsl:sort select="name()" order="{'desc' || 'ending'}"/><xsl:sort><xsl:value-of select="."/></xsl:sort><xsl:value-of select="name()"/>,</xsl:for-each>`)},
		{name: "iterate in a record", streams: true, want: `(v) (v) (v)`,
			body: insEach(`<xsl:iterate select="*"><xsl:param name="p" select="1"/><xsl:on-completion>?</xsl:on-completion><xsl:break select="'(' || name() || ')'"/></xsl:iterate>`)},
		{name: "a named template", streams: true, want: `r1!r2!r3!`, decls: `<xsl:template name="t"><xsl:param name="s"/>` + at + `<xsl:value-of select="$s"/><xsl:if test="$s = 'again'"><xsl:call-template name="t"/></xsl:if></xsl:template>`,
			body: insEach(`<xsl:call-template name="t"><xsl:with-param name="s" select="'!'"/></xsl:call-template>`)},
		{name: "template rules with parameters", streams: true, want: `1a2a3a`, decls: `<xsl:template match="v" mode="m"><xsl:param name="s"/><xsl:value-of select=". || $s"/></xsl:template><xsl:template match="w" mode="m"/>`,
			body: insEach(`<xsl:apply-templates select="*" mode="m"><xsl:sort select="name()"/><xsl:with-param name="s" select="'a'"/></xsl:apply-templates>`)},
		{name: "sequence with a body", streams: true, want: `<v>1</v><v>2</v><v>3</v>`, body: insEach(`<xsl:sequence><xsl:copy-of select="v"/></xsl:sequence>`)},
		{name: "a wrapper with attributes", streams: true, want: `<o a="2" b="x"><i/><i/><i/></o>`, body: `<o a="{1 + 1}" b="x">` + insEach(`<i/>`) + `</o>`},
		{name: "white space around the consumer", streams: true, want: `r1r2r3`, body: "\n  " + insEach(at) + "\n"},
		{name: "a comment of the expression and a literal with a path", streams: true, want: `//r1//r2//r3`, body: insEach(`<xsl:value-of select="'//' (: ../ (: nested :) last() :) || @id"/>`)},
		{name: "relative and explicit steps", streams: true, want: `r1r2r3`, body: `<xsl:for-each select="./child::data/child::rec">` + at + `</xsl:for-each>`},

		// What reaches beyond the record.
		{name: "above, in an element's name", want: `<e3/><e3/><e3/>`, body: insEach(`<xsl:element name="e{` + count + `}"/>`)},
		{name: "above, in a literal attribute", want: `<e a="3"/><e a="3"/><e a="3"/>`, body: insEach(`<e a="{` + count + `}"/>`)},
		{name: "above, in a sort key", want: `123`, body: insEach(`<xsl:for-each select="v"><xsl:sort select="count(../../rec)"/><xsl:value-of select="."/></xsl:for-each>`)},
		{name: "above, in the order of a sort", want: `123`, body: insEach(`<xsl:for-each select="v"><xsl:sort select="." order="{if (../../rec) then 'ascending' else 'descending'}"/><xsl:value-of select="."/></xsl:for-each>`)},
		{name: "above, in a variable", want: `333`, body: insEach(`<xsl:variable name="a">` + up + `</xsl:variable><xsl:value-of select="$a"/>`)},
		{name: "above, in the select of an application", want: `333`, decls: `<xsl:template match="data"><xsl:value-of select="count(rec)"/></xsl:template>`, body: insEach(`<xsl:apply-templates select=".."/>`)},
		{name: "above, in a when", want: `yyy`, body: insEach(`<xsl:choose><xsl:when test="` + count + ` = 3">y</xsl:when></xsl:choose>`)},
		{name: "above, in a called template", want: `333`, decls: `<xsl:template name="t">` + up + `</xsl:template>`, body: insEach(`<xsl:call-template name="t"/>`)},
		{name: "above, in a parameter of a call", want: `333`, decls: `<xsl:template name="t"><xsl:param name="p"/><xsl:value-of select="$p"/></xsl:template>`, body: insEach(`<xsl:call-template name="t"><xsl:with-param name="p" select="` + count + `"/></xsl:call-template>`)},
		{name: "above, in a parameter of an application", want: `333`, decls: `<xsl:template match="v"><xsl:param name="p"/><xsl:value-of select="$p"/></xsl:template>`, body: insEach(`<xsl:apply-templates select="v"><xsl:with-param name="p" select="` + count + `"/></xsl:apply-templates>`)},
		{name: "above, in a rule's parameter", want: `333`, decls: `<xsl:template match="rec"><xsl:param name="p" select="` + count + `"/><xsl:value-of select="$p"/></xsl:template>`, body: `<xsl:apply-templates select="data/rec"/>`},
		{name: "above, in a rule's content", want: `333`, decls: `<xsl:template match="rec">` + up + `</xsl:template>`, body: `<xsl:apply-templates select="data/rec"/>`},
		{name: "above, in an inner iterate's parameter", want: `333`, body: insEach(`<xsl:iterate select="v"><xsl:param name="p" select="0"/><xsl:on-completion><xsl:value-of select="$p"/></xsl:on-completion><xsl:next-iteration><xsl:with-param name="p" select="count(../../rec)"/></xsl:next-iteration></xsl:iterate>`)},
		{name: "above, in an inner iterate's initial value", want: `333`, body: insEach(`<xsl:iterate select="v"><xsl:param name="p" select="count(ancestor::data/rec)"/><xsl:value-of select="$p"/></xsl:iterate>`)},
		{name: "position in a rule", want: `123`, decls: `<xsl:template match="rec"><xsl:value-of select="position()"/></xsl:template>`, body: `<xsl:apply-templates select="data/rec"/>`},
		{name: "attribute sets in a record", want: `<e a="r1"/><e a="r2"/><e a="r3"/>`, decls: `<xsl:attribute-set name="s"><xsl:attribute name="a" select="@id"/></xsl:attribute-set>`, body: insEach(`<e xsl:use-attribute-sets="s"/>`)},
		{name: "attribute sets on the wrapper", want: `<e a="D"><i/><i/><i/></e>`, decls: `<xsl:attribute-set name="s"><xsl:attribute name="a" select="data/@id"/></xsl:attribute-set>`, body: `<e xsl:use-attribute-sets="s">` + insEach(`<i/>`) + `</e>`},
		{name: "a wrapper that reads the document", want: `<e a="3"><i/><i/><i/></e>`, body: `<e a="{count(data/rec)}">` + insEach(`<i/>`) + `</e>`},
		{name: "a wrapper that counts children", want: `<e a="1"><i/><i/><i/></e>`, body: `<e a="{count(node())}">` + insEach(`<i/>`) + `</e>`},
		{name: "a wrapper that reads its focus by a call", want: `<e a="1-23"><i/><i/><i/></e>`, body: `<e a="{string ( )}">` + insEach(`<i/>`) + `</e>`},
		{name: "two consumers", want: `<v>1</v><v>2</v><v>3</v>3`, body: `<xsl:copy-of select="data/rec/v"/><xsl:value-of select="count(data/rec)"/>`},
		{name: "records at any depth", want: `1`, body: `<xsl:for-each select="data//w"><xsl:value-of select="count(.)"/></xsl:for-each>`},
		{name: "a sorted application", want: `321`, decls: `<xsl:template match="rec"><xsl:value-of select="v"/></xsl:template>`, body: `<xsl:apply-templates select="data/rec"><xsl:sort select="v" order="descending"/></xsl:apply-templates>`},
	})
}

// The path to the records, and the condition on the last step of it.
func TestInsStreamRecords(t *testing.T) {
	const doc = `<n:data xmlns:n="urn:f"><n:rec k="1"><v>a</v></n:rec><other k="2"/><n:rec k="3"><w/></n:rec></n:data>`
	each := func(sel string) string {
		return `<xsl:for-each select="` + sel + `"><xsl:value-of select="position() || @k"/>,</xsl:for-each>`
	}
	insStreamCheck(t, doc, []insStreamCase{
		{name: "prefixes", streams: true, want: "11,23,", body: each("f:data/f:rec")},
		{name: "a default namespace", streams: true, want: "11,23,", body: `<xsl:for-each select="data/rec" xpath-default-namespace="urn:f"><xsl:value-of select="position() || @k"/>,</xsl:for-each>`},
		{name: "any element", streams: true, want: "11,22,33,", body: each("f:data/*")},
		{name: "a comparison", streams: true, want: "13,", body: each("f:data/f:rec[@k > 2]")},
		{name: "an attribute that exists", streams: true, want: "11,22,33,", body: each("f:data/*[@k]")},
		{name: "a child that exists", streams: true, want: "11,", body: each("f:data/f:rec[v]")},
		{name: "a function that gives a boolean", streams: true, want: "13,", body: each("f:data/f:rec[empty(v)]")},
		{name: "a bracket in a literal", want: "11,", body: each("f:data/f:rec[v != ']']")},
		{name: "a predicate in a predicate", want: "11,", body: each("f:data/f:rec[v[. = 'a']]")},
		{name: "two predicates", want: "11,", body: each("f:data/f:rec[@k][v]")},
		{name: "a predicate on the way", want: "11,23,", body: each("f:data[*]/f:rec")},
		{name: "a number", want: "13,", body: each("f:data/f:rec[2]")},
		{name: "a number that is computed", want: "13,", body: each("f:data/f:rec[1 + 1]")},
		{name: "a predicate that looks up", want: "11,23,", body: each("f:data/f:rec[../other]")},
		{name: "an attribute", want: "1,2,", body: `<xsl:for-each select="f:data/f:rec/@k"><xsl:value-of select="position()"/>,</xsl:for-each>`},
		{name: "a namespace by its wildcard", want: "11,23,", body: each("f:data/f:*")},
		{name: "a predicate of two values", code: "FORG0006", body: each("f:data/f:rec[(true(), false())]")},
		{name: "a predicate that fails", streams: true, code: "FORG0001", body: each("f:data/f:rec[xs:date(v) = xs:date('2020-01-01')]")},
	})
}

// xsl:iterate, xsl:for-each-group and xsl:fork over records (XSLT 3.0 §7.2,
// §14, §16.1), and errors raised while a stream is read.
func TestInsStreamConsumers(t *testing.T) {
	const at = `<xsl:value-of select="@id"/>`
	iter := func(params, body string) string {
		return `<xsl:iterate select="data/rec">` + params + body + `</xsl:iterate>`
	}
	group := func(attrs, body string) string {
		return `<xsl:for-each-group select="data/rec" ` + attrs + `>` + body + `</xsl:for-each-group>`
	}
	fork := func(branches ...string) string {
		return `<xsl:fork><xsl:sequence>` + strings.Join(branches, `</xsl:sequence><xsl:sequence>`) + `</xsl:sequence></xsl:fork>`
	}
	const members = `<g><xsl:value-of select="count(current-group())"/></g>`
	insStreamCheck(t, insStreamDoc, []insStreamCase{
		{name: "parameters kept and set", streams: true, want: "x0x1x3|6", body: iter(`<xsl:param name="a" select="'x'"/><xsl:param name="b" as="xs:integer" select="0"/><xsl:on-completion>|<xsl:value-of select="$b"/></xsl:on-completion>`,
			`<xsl:value-of select="$a || $b"/><xsl:next-iteration><xsl:with-param name="b" select="xs:integer(v) + $b"/></xsl:next-iteration>`)},
		{name: "a parameter converted to its type", streams: true, want: "0123", body: iter(`<xsl:param name="b" as="xs:integer" select="0"/><xsl:on-completion><xsl:value-of select="$b"/></xsl:on-completion>`,
			`<xsl:value-of select="$b"/><xsl:next-iteration><xsl:with-param name="b" select="v"/></xsl:next-iteration>`)},
		{name: "a parameter of another type", streams: true, code: "XTTE0590", body: iter(`<xsl:param name="b" as="xs:integer" select="0"/>`,
			`<xsl:next-iteration><xsl:with-param name="b" select="'x'"/></xsl:next-iteration>`)},
		{name: "a parameter with content", streams: true, want: "111", body: iter(`<xsl:param name="a">1</xsl:param>`, `<xsl:value-of select="$a"/>`)},
		{name: "a parameter with a text instruction", streams: true, want: "111", body: iter(`<xsl:param name="a"><xsl:text>1</xsl:text></xsl:param>`, `<xsl:value-of select="$a"/>`)},
		{name: "a parameter that reads the document", want: "333", body: iter(`<xsl:param name="a" select="count(data/rec)"/>`, `<xsl:value-of select="$a"/>`)},
		{name: "a parameter with an instruction that does", want: "333", body: iter(`<xsl:param name="a"><xsl:value-of select="count(data/rec)"/></xsl:param>`, `<xsl:value-of select="$a"/>`)},
		{name: "a parameter in error", streams: true, code: "FOAR0001", body: iter(`<xsl:param name="a" select="1 div 0"/>`, `<xsl:value-of select="$a"/>`)},
		{name: "a break", streams: true, want: "r1!", body: iter(`<xsl:on-completion>?</xsl:on-completion>`, `<xsl:choose><xsl:when test="v = 2"><xsl:break>!</xsl:break></xsl:when><xsl:otherwise>`+at+`</xsl:otherwise></xsl:choose>`)},
		{name: "an error in a record", streams: true, code: "FOAR0001", body: iter(``, `<xsl:value-of select="1 div 0"/>`)},
		{name: "an error at the end", streams: true, code: "FOAR0001", body: iter(`<xsl:on-completion><xsl:value-of select="1 div 0"/></xsl:on-completion>`, at)},

		{name: "groups from a start", streams: true, want: "<g>1</g><g>2</g>", body: group(`group-starting-with="rec[v = 2]"`, members)},
		{name: "groups to an end", streams: true, want: "<g>2</g><g>1</g>", body: group(`group-ending-with="rec[v = 2]"`, members)},
		{name: "a pattern in error matches nothing", streams: true, want: "<g>3</g>", body: group(`group-starting-with="rec[1 div 0 = 1]"`, members)},
		{name: "a pattern that counts", want: "<g>1</g><g>2</g>", body: group(`group-starting-with="rec[2]"`, members)},
		{name: "a pattern that looks up", want: "<g>3</g>", body: group(`group-starting-with="rec[../w]"`, members)},
		{name: "a circularity in a pattern", code: "XTDE0640", decls: `<xsl:variable name="c" select="$d"/><xsl:variable name="d" select="$c"/>`, body: group(`group-starting-with="rec[$c]"`, members)},
		{name: "an error in a group", streams: true, code: "FOAR0001", body: group(`group-starting-with="rec"`, `<xsl:value-of select="1 div 0"/>`)},
		{name: "groups by key", streams: true, want: "<g>3</g>", body: group(`group-adjacent="name()"`, members)},
		{name: "sorted groups", want: "<g>1</g><g>2</g>", body: group(`group-starting-with="rec[v = 2]"`, `<xsl:sort select="count(current-group())"/>`+members)},

		{name: "a fork", streams: true, want: "r1r2r3<v>1</v><v>2</v><v>3</v>", body: fork(insEach(at), insEach(`<xsl:copy-of select="v"/>`))},
		{name: "a fork with attributes", streams: true, want: `<o a="1" b="2"/>`, body: `<o>` + fork(insEach(`<xsl:if test="v = 1"><xsl:attribute name="a" select="v"/></xsl:if>`), insEach(`<xsl:if test="v = 2"><xsl:attribute name="b" select="v"/></xsl:if>`)) + `</o>`},
		{name: "a fork of a grouping", streams: true, want: "<g>1</g><g>2</g>", body: `<xsl:fork>` + group(`group-starting-with="rec[v = 2]"`, members) + `</xsl:fork>`},
		{name: "a fork with a completion in error", streams: true, code: "FOAR0001", body: fork(insEach(at), iter(`<xsl:on-completion><xsl:value-of select="1 div 0"/></xsl:on-completion>`, ``))},
		{name: "a fork with an error in a branch", streams: true, code: "FOAR0001", body: fork(insEach(at), insEach(`<xsl:value-of select="1 div 0"/>`))},
		{name: "a fork with a parameter in error", streams: true, code: "FOAR0001", body: fork(insEach(at), iter(`<xsl:param name="a" select="1 div 0"/>`, `<xsl:value-of select="$a"/>`))},
		{name: "a fork over two paths", want: "r1r2r3-", body: fork(insEach(at), `<xsl:for-each select="data/x"><xsl:value-of select="."/></xsl:for-each>`)},
		{name: "a fork over paths of two lengths", want: "r1r2r3D", body: fork(insEach(at), `<xsl:for-each select="data">`+at+`</xsl:for-each>`)},
		{name: "a fork with a select", want: "r1r2r33", body: `<xsl:fork><xsl:sequence>` + insEach(at) + `</xsl:sequence><xsl:sequence select="count(data/rec)"/></xsl:fork>`},
		{name: "a fork with two instructions in a branch", want: "r1r2r3r1r2r33", body: fork(insEach(at), insEach(at)+`<xsl:value-of select="count(data/rec)"/>`)},
		{name: "a fork with a sorted branch", want: "r1r2r3r1r2r3", body: fork(insEach(at), insEach(`<xsl:sort select="v"/>`+at))},
		{name: "a fork with a branch that looks up", want: "r1r2r3333", body: fork(insEach(at), insEach(`<xsl:value-of select="count(../rec)"/>`))},
		{name: "an empty fork", want: "", body: `<xsl:fork/>`},
	})
}

// Accumulators read while a document is streamed (XSLT 3.0 §18.2).
func TestInsStreamAccumulators(t *testing.T) {
	acc := func(name, rules string) string {
		return `<xsl:accumulator name="` + name + `" initial-value="0" streamable="yes">` + rules + `</xsl:accumulator>`
	}
	body := func(use, body string) string {
		return `<xsl:source-document href="d.xml" streamable="yes" use-accumulators="` + use + `">` + body + `</xsl:source-document>`
	}
	n := acc("n", `<xsl:accumulator-rule match="rec" select="$value + 1"/>`)
	z := acc("a", `<xsl:accumulator-rule match="rec" phase="end" select="$value + 10"/><xsl:accumulator-rule match="/" phase="start" select="5"/>`)
	const read = `<xsl:value-of select="accumulator-before('n'), accumulator-after( &quot;a&quot; )"/>;`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "d.xml"), []byte(insStreamDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	strbSkipClassify = true
	defer func() { strbSkipClassify = false }()
	for _, c := range []insStreamCase{
		{name: "two accumulators", streams: true, decls: n + z, body: body("n a", insEach(read)), want: "1 15;2 25;3 35;"},
		{name: "a name that is computed", decls: n + z, body: body("n a", insEach(`<xsl:value-of select="accumulator-before(string('n'))"/>;`)), want: "1;2;3;"},
		{name: "a name after white space and beside a like one", streams: true, decls: n + `<xsl:function name="f:my-accumulator-before"><xsl:param name="p"/><xsl:sequence select="$p"/></xsl:function>`, body: body("n", insEach(`<xsl:value-of select="accumulator-before ( 'n' ), f:my-accumulator-before(4), count(accumulator-before)"/>;`)), want: "1 4 0;2 4 0;3 4 0;"},
		{name: "in a group and in a fork of groups", streams: true, decls: n + z, body: body("n a", `<xsl:fork><xsl:for-each-group select="data/rec" group-ending-with="rec[v = 2]">`+read+`</xsl:for-each-group></xsl:fork>`), want: "1 15;3 35;"},
		{name: "a name with a computed end", decls: n + z, body: body("n a", insEach(`<xsl:value-of select="accumulator-before('' || 'n')"/>;`)), want: "1;2;3;"},
		{name: "a function whose name ends alike", streams: true, decls: n + `<xsl:function name="f:my-accumulator-before"><xsl:param name="p"/><xsl:sequence select="$p"/></xsl:function>`, body: body("n", insEach(`<xsl:value-of select="f:my-accumulator-before('q')"/>;`)), want: "q;q;q;"},
		{name: "an element of that name", streams: true, decls: n, body: body("n", insEach(`<xsl:value-of select="count(accumulator-before)"/>;`)), want: "0;0;0;"},
		{name: "an initial value in error", streams: true, decls: `<xsl:accumulator name="n" initial-value="1 div 0" streamable="yes"><xsl:accumulator-rule match="rec" select="1"/></xsl:accumulator>` + z, body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an initial value of another type", streams: true, decls: `<xsl:accumulator name="n" as="xs:integer" initial-value="'x'" streamable="yes"><xsl:accumulator-rule match="rec" select="1"/></xsl:accumulator>` + z, body: body("n a", insEach(read)), code: "XPTY0004"},
		{name: "an error at the start of the document", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="/" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error at the end of the document", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="/" phase="end" select="1 div 0"/>`), body: body("n a", insEach(read)), want: "1 0;2 0;3 0;"},
		{name: "an error above a record", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="data" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error at the end of its parent", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="data" phase="end" select="1 div 0"/>`), body: body("n a", insEach(read)), want: "1 0;2 0;3 0;"},
		{name: "an error at a record", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="rec" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error at the end of a record", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="rec" phase="end" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error in a record", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="v" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error at the end of an element in a record", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="v" phase="end" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error at a text in a record", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="v/text()" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error at a comment", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="comment()" phase="end" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error at the start of a text between the records", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="x/text()" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error between the records", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="x" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
		{name: "an error at a text between the records", streams: true, decls: n + acc("a", `<xsl:accumulator-rule match="x/text()" phase="end" select="1 div 0"/>`), body: body("n a", insEach(read)), code: "FOAR0001"},
	} {
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:f="urn:f" exclude-result-prefixes="#all"><xsl:output omit-xml-declaration="yes"/>` + c.decls + `<xsl:template name="main">` + c.body + `</xsl:template></xsl:stylesheet>`
		got, streamed, err := insStreamRun(t, sheet, dir)
		switch {
		case c.code != "":
			if err == nil || !strings.Contains(err.Error(), c.code) {
				t.Errorf("%s: want error %s, got %q, %v", c.name, c.code, got, err)
			}
		case err != nil || got != c.want:
			t.Errorf("%s: got %q, %v, want %q", c.name, got, err, c.want)
		}
		if streamed != c.streams {
			t.Errorf("%s: read as a stream: %v", c.name, streamed)
		}
	}
}

// A document that turns out not to be well-formed while it is streamed is an
// error, wherever the reader is (F&O 3.1 §14.6.1: FODC0002).
func TestInsStreamMalformed(t *testing.T) {
	for name, doc := range map[string]string{
		"before the records":      `<data><x></y>`,
		"in a record":             `<data><rec id="r1"><v>1</x></rec></data>`,
		"the end in a record":     `<data><rec id="r1"><v>1</v>`,
		"beside the records":      `<data><x><y></x></data>`,
		"after the records":       `<data><rec id="r1"/>`,
		"text after the root":     `<data><rec id="r1"/></data>x`,
		"text before the root":    `x<data><rec id="r1"/></data>`,
		"nothing but white space": ` `,
	} {
		insStreamCheck(t, doc, []insStreamCase{{name: name, streams: true, code: "FODC0002", body: insEach(`<xsl:value-of select="v"/>`)}})
	}
}

// A called template sees the current group only where nothing is
// declared-streamable around the call (XSLT 3.0 §14.2.1).
func TestInsStreamGroupInTemplate(t *testing.T) {
	for streamable, code := range map[string]string{"yes": "XTDE1061", "no": ""} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "d.xml"), []byte(insStreamDoc), 0o600); err != nil {
			t.Fatal(err)
		}
		c := insCase{name: streamable, code: code, want: "2;1;", sheet: specSheet(`<xsl:template name="t"><xsl:value-of select="count(current-group())"/>;</xsl:template>
<xsl:template match="/"><xsl:source-document href="d.xml" streamable="` + streamable + `"><xsl:for-each-group select="data/rec" group-ending-with="rec[v = 2]"><xsl:call-template name="t"/></xsl:for-each-group></xsl:source-document></xsl:template>`)}
		insEnv{dir: dir}.check(t, []insCase{c})
	}
}
