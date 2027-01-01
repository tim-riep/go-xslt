package xmltree

import (
	"html"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestXHTMLEntities: a document that names an XHTML DTD by its public identifier has
// the character entities of XHTML also where the DTD is not read (XML 1.0 §4.2.2).
func TestXHTMLEntities(t *testing.T) {
	const strict = `PUBLIC "-//W3C//DTD XHTML 1.0 Strict//EN" "http://www.w3.org/TR/xhtml1/DTD/xhtml1-strict.dtd"`
	for _, c := range []struct{ doctype, text, want string }{
		{`<!DOCTYPE html ` + strict + `>`, "a&nbsp;b&mdash;&lt;&eacute;", "a\u00a0b\u2014<\u00e9"},
		{`<!DOCTYPE html ` + strict + `[<!ENTITY nbsp "x"><!ENTITY two "&nbsp;&euro;">]>`, "&nbsp;&two;", "xx\u20ac"},
		{`<!DOCTYPE html [<!ENTITY % l PUBLIC "-//W3C//ENTITIES Latin 1 for XHTML//EN" "http://www.w3.org/TR/xhtml1/DTD/xhtml-lat1.ent">%l;]>`, "&uuml;", "\u00fc"},
		{`<!DOCTYPE html ` + strict + `>`, "&bogus;", "the entity bogus is not declared: the external subset http://www.w3.org/TR/xhtml1/DTD/xhtml1-strict.dtd of the DTD was not read"},
		{`<!DOCTYPE article PUBLIC "-//OASIS//DTD DocBook XML V4.5//EN" "http://www.oasis-open.org/docbook/xml/4.5/docbookx.dtd">`, "&nbsp;", "the entity nbsp is not declared: the external subset"},
		{`<!DOCTYPE html [<!ENTITY a "b">]>`, "&nbsp;", "invalid character entity"},
		{`<?xml version="1.0" standalone="yes"?><!DOCTYPE html ` + strict + `>`, "&nbsp;", "the document is standalone"},
	} {
		for _, src := range []string{c.doctype + "<p>" + c.text + "</p>", c.doctype + `<p a="` + c.text + `"/>`} {
			doc, err := Parse(src)
			if err != nil {
				if !strings.Contains(err.Error(), c.want) {
					t.Errorf("%s: %v", src, err)
				}
				continue
			}
			p := RootElement(doc)
			got := p.StringValue()
			if len(p.Attrs) > 0 {
				got = p.Attrs[0].Value
			}
			if got != c.want {
				t.Errorf("%s: %q, want %q", src, got, c.want)
			}
		}
	}
}

func TestXHTMLEntityTable(t *testing.T) {
	n := 0
	for i, name := range strings.Fields(xhtmlLatin1) {
		if n++; html.UnescapeString("&"+name+";") != string(rune(0xA0+i)) || xhtmlEntity(name) != rune(0xA0+i) {
			t.Errorf("%s: %U", name, xhtmlEntity(name))
		}
	}
	for rest := strings.Split(xhtmlSymbols[1:], " "); len(rest) > 1; rest = rest[2:] {
		n++
		c, _ := utf8.DecodeRuneInString(rest[1])
		// (HTML 5 has other characters for these two.)
		want := map[string]string{"lang": "\u2329", "rang": "\u232a"}[rest[0]]
		if want == "" {
			want = html.UnescapeString("&" + rest[0] + ";")
		}
		if want != string(c) || xhtmlEntity(rest[0]) != c {
			t.Errorf("%s: %U %U", rest[0], c, xhtmlEntity(rest[0]))
		}
	}
	if n != 248 || xhtmlEntity("amp") != 0 || xhtmlEntity("") != 0 {
		t.Errorf("%d entities", n)
	}
}
