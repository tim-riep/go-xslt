package xslt

import (
	"strings"
	"testing"
)

const exslHead = `<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:exsl="http://exslt.org/common" exclude-result-prefixes="exsl" version="`

// exsl:node-set as exslt.org defines it: nodes as they are, a tree as its root node,
// anything else as a text node.
func TestExsltNodeSet(t *testing.T) {
	for _, version := range []string{"1.0", "3.0"} {
		for _, bc := range []bool{false, true} {
			for expr, want := range map[string]string{
				`count(exsl:node-set($t)/a)`:                                        "2",
				`exsl:node-set($t)/a[2]`:                                            "y",
				`sum(exsl:node-set($t)/a/@n)`:                                       "3",
				`count(exsl:node-set(/r/i))`:                                        "2",
				`generate-id(exsl:node-set(/r/i[1])) = generate-id(/r/i[1])`:        "true",
				`count(exsl:node-set(/none))`:                                       "0",
				`exsl:node-set('text')`:                                             "text",
				`count(exsl:node-set('text')/self::text())`:                         "1",
				`exsl:node-set(1.5)`:                                                "1.5",
				`exsl:node-set(true())`:                                             "true",
				`count(exsl:node-set(//i/..))`:                                      "1",
				`function-available('exsl:node-set')`:                               "true",
				`function-available('exsl:object-type')`:                            "false",
				`element-available('exsl:document')`:                                "true",
				`element-available('exsl:other')`:                                   "false",
				`string(exsl:node-set('b') | exsl:node-set(//none)) = 'b'`:          "true",
				`generate-id(exsl:node-set('b')) = generate-id(exsl:node-set('b'))`: "false",
			} {
				sheet := exslHead + version + `"><xsl:output method="text"/><xsl:template match="/"><xsl:variable name="t"><a n="1">x</a><a n="2">y</a></xsl:variable><xsl:value-of select="` + expr + `"/></xsl:template></xsl:stylesheet>`
				ss, err := CompileWith(sheet, "", CompileOptions{Features: &Features{BackwardsCompatible: bc}})
				if err != nil {
					t.Errorf("%s: %v", expr, err)
					continue
				}
				rr, err := ss.TransformEntry(`<r><i>1</i><i>2</i></r>`, Entry{}, "")
				if err != nil || rr.Output != want {
					t.Errorf("version %s, %s: %+v, %v, want %s", version, expr, rr, err, want)
				}
			}
		}
	}
	for expr, want := range map[string]string{
		`for-each(('a', 'b'), exsl:node-set#1) ! name(..)`:                               "",
		`function-lookup(xs:QName('exsl:node-set'), 1)('x')`:                             "x",
		`function-available('exsl:node-set', 1), function-available('exsl:node-set', 2)`: "true false",
		`exsl:node-set(['x'])`: "x",
	} {
		if got := insRun(t, exslHead+`3.0" xmlns:xs="http://www.w3.org/2001/XMLSchema"><xsl:output method="text"/><xsl:variable name="u" use-when="not(function-available('exsl:node-set'))" select="none:none()"/><xsl:template match="/"><xsl:value-of select="`+expr+`"/></xsl:template></xsl:stylesheet>`, `<r/>`); strings.TrimSpace(got) != want {
			t.Errorf("%s: %q, want %q", expr, got, want)
		}
	}
	for expr, code := range map[string]string{
		`exsl:node-set()`:           "XPST0017",
		`exsl:node-set(1, 2)`:       "XPST0017",
		`exsl:object-type(1)`:       "XPST0017",
		`exsl:node-set((1, 2))`:     "XPTY0004",
		`exsl:node-set(map{})`:      "FOTY0013",
		`exsl:node-set(['x', 'y'])`: "XPTY0004",
		`exsl:node-set(string#1)`:   "FOTY0013",
	} {
		got := insRun(t, exslHead+`3.0"><xsl:template match="/"><xsl:value-of select="`+expr+`"/></xsl:template></xsl:stylesheet>`, `<r/>`)
		if !strings.Contains(got, code) {
			t.Errorf("%s: %q, want %s", expr, got, code)
		}
	}
}

// A function of the stylesheet with that name is the one that is called.
func TestExsltNodeSetOverridden(t *testing.T) {
	got := insRun(t, exslHead+`3.0"><xsl:output method="text"/><xsl:function name="exsl:node-set"><xsl:param name="x"/><xsl:sequence select="'own'"/></xsl:function><xsl:template match="/"><xsl:value-of select="exsl:node-set(1)"/></xsl:template></xsl:stylesheet>`, `<r/>`)
	if got != "own" {
		t.Errorf("%q", got)
	}
}

func TestExsltDocument(t *testing.T) {
	run := func(attrs, body string) (*RunResult, error) {
		ss, err := CompileWith(strings.Replace(exslHead, " exclude", " "+attrs+" exclude", 1)+`1.0"><xsl:output omit-xml-declaration="yes"/><xsl:template match="/"><main>`+body+`</main></xsl:template></xsl:stylesheet>`, "", CompileOptions{})
		if err != nil {
			return nil, err
		}
		return ss.TransformEntry(`<r n="7"><i>1</i></r>`, Entry{}, "")
	}
	const ext = `extension-element-prefixes="exsl"`
	rr, err := run(ext, `<exsl:document href="f{/r/@n}.html" method="html" indent="no"><p><br/><xsl:value-of select="r/i"/></p><xsl:fallback>no</xsl:fallback></exsl:document>`+
		`<exsl:document href="x.txt" method="text">a&lt;b</exsl:document>`+
		`<exsl:document href="x.xml" method="xml" version="1.0" encoding="ISO-8859-1" omit-xml-declaration="no" standalone="yes" doctype-system="d.dtd" cdata-section-elements="p"><p>a&lt;</p></exsl:document>`)
	if err != nil {
		t.Fatal(err)
	}
	if rr.Output != "<main/>" || len(rr.Secondary) != 3 {
		t.Fatalf("%+v", rr)
	}
	for i, want := range []SecondaryDoc{{Href: "f7.html", Content: "<p><br>1</p>"}, {Href: "x.txt", Content: "a<b"},
		{Href: "x.xml", Content: "<?xml version=\"1.0\" encoding=\"ISO-8859-1\" standalone=\"yes\"?><!DOCTYPE p SYSTEM \"d.dtd\"><p><![CDATA[a<]]></p>"}} {
		if got := rr.Secondary[i]; got.Href != want.Href || strings.TrimSpace(got.Content) != want.Content {
			t.Errorf("%+v, want %+v", got, want)
		}
	}
	if _, err := run(ext, `<exsl:document method="text">a</exsl:document>`); err == nil || !strings.Contains(err.Error(), "href") {
		t.Errorf("without href: %v", err)
	}
	// Not declared to be an extension element, it is an element of the result.
	rr, err = run("", `<exsl:document href="x">a</exsl:document>`)
	if err != nil || rr.Output != `<main><exsl:document xmlns:exsl="http://exslt.org/common" href="x">a</exsl:document></main>` {
		t.Errorf("%+v %v", rr, err)
	}
	rr, err = run(ext, `<exsl:other><xsl:fallback>f</xsl:fallback></exsl:other>`)
	if err != nil || rr.Output != "<main>f</main>" {
		t.Errorf("%+v %v", rr, err)
	}
}

// insRun is the output of a run, or its error.
func insRun(t *testing.T, sheet, source string) string {
	t.Helper()
	ss, err := CompileWith(sheet, "", CompileOptions{})
	if err != nil {
		return err.Error()
	}
	rr, err := ss.TransformEntry(source, Entry{}, "")
	if err != nil {
		return err.Error()
	}
	return rr.Output
}
