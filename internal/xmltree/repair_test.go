package xmltree

import (
	"fmt"
	"strings"
	"testing"
)

// Names follow the 5th edition of XML 1.0, whatever the position.
func TestFifthEditionNames(t *testing.T) {
	const start, cont = "\u2C00", "\u0346" // NameStartChar, NameChar only
	var many strings.Builder
	many.WriteString("<r>")
	for i := range maxNameRepairs + 2 {
		fmt.Fprintf(&many, "<a%c/>", 0x2C00+i)
	}
	many.WriteString("</r>")
	for src, ok := range map[string]bool{
		"<" + start + "a/>":                                true,
		"<a" + cont + "/>":                                 true,
		"<" + cont + "a/>":                                 false,
		"<a " + cont + "k='v'/>":                           false,
		"<a k" + cont + start + "='v'/>":                   true,
		"<a xmlns:p" + start + "='u'/>":                    true,
		"<a xmlns:" + cont + "p='u'/>":                     false,
		"<" + cont + ":a xmlns:p='u'/>":                    false,
		"<a><b><" + cont + "/></b></a>":                    false,
		"<a " + start + ":k='v' xmlns:" + start + "='u'/>": true,
		many.String():                                      false, // beyond what is repaired
	} {
		doc, err := Parse(src)
		if (err == nil) != ok {
			t.Errorf("%.60s: %v", src, err)
			continue
		}
		if ok {
			want := strings.ReplaceAll(src, "'", `"`)
			if got := Serialize(doc, SerializeOptions{Method: "xml", OmitXMLDeclaration: true}); canonNS(got) != canonNS(want) {
				t.Errorf("%s came back as %s", src, got)
			}
		}
	}
	src := "<!DOCTYPE a [<!NOTATION n SYSTEM 'n'><!ENTITY e" + start + " SYSTEM 's' NDATA n>]><a" + start + "/>"
	if doc, err := Parse(src); err != nil || doc.Unparsed()["e"+start].SystemID != "s" {
		t.Errorf("an unparsed entity: %v", err)
	}
}

// XML 1.1 allows references to control characters (§2.2); its other
// references are XML 1.0's.
func TestXML11References(t *testing.T) {
	const decl = `<?xml version="1.1"?>`
	doc, err := ParseLenient11(decl + "<a k='&#1;&#x1F;'>&#2;&#X3;&#65;&#x42;&amp;&#9;</a>")
	if err == nil {
		t.Errorf("&#X3; is no reference: %q", doc.StringValue())
	}
	doc, err = ParseLenient11(decl + "<a k='&#1;&#x1F;'>&#2;&#65;&#x42;&amp;&#9;</a>")
	if err != nil {
		t.Fatal(err)
	}
	a := doc.Children[0]
	if a.StringValue() != "\x02AB&\t" || a.Attrs[0].Value != "\x01\x1f" {
		t.Errorf("%q %q", a.StringValue(), a.Attrs[0].Value)
	}
	for _, src := range []string{decl + "<a>&#X3;</a>", decl + "<a>&#0;</a>", decl + "<a>&#1</a>", decl + "<a>&#q;</a>", `<?xml version="1.0"?><a>&#1;</a>`, `<?xml version="1.1"`} {
		if _, err := ParseLenient11(src); err == nil {
			t.Errorf("%s was accepted", src)
		}
	}
}

func TestUnfinishedMarkup(t *testing.T) {
	for _, src := range []string{
		"<a>\n<!-- x", "<a>\n<![CDATA[ x", "<a>\n<? x", "<a>\n<?t x", "<a\n", "<a k='\n", "<!DOCTYPE a [\n", "<!DOCTYPE a [<!ENTITY e 'x", "<",
		"<a k", "<a k=", "<a>&", "<a>&#", "<a>&#x", "<a></", "<a></a", "<a/", "<!", "<a:b:c/>",
		"<1/>", "<a>&1;</a>", "<a>\u00d7</a><b", "<\u00d7/>", "<?1?><a/>",
		"<!DOCTYPE a [<!ATTLIST a k CDATA 'x]><a/>", "<!DOCTYPE a [<!ELEMENT a (b)", "<!DOCTYPE a [<!ENTITY % p 'x",
	} {
		if doc, err := Parse(src); err == nil {
			t.Errorf("%s was accepted: %s", src, Serialize(doc, SerializeOptions{Method: "xml"}))
		}
	}
}

func TestRetrievedText(t *testing.T) {
	latin := "caf\xe9"
	for _, c := range []struct{ in, charset, want string }{
		{latin, "ISO-8859-1", "café"},
		{latin, " iso-8859-1 ", "café"},
		{"\xEF\xBB\xBFx", "utf-8", "x"},
		{"\xFE\xFF\x00x", "UTF-16", "x"},
		{latin, "x-none", latin}, // no such encoding: what the text says of itself
		{"é", "x-none", "é"},
		{"é", "", "é"},
		{`<?xml version="1.0" encoding="ISO-8859-1"?>` + latin, "", `<?xml version="1.0" encoding="ISO-8859-1"?>café`},
		{`<?xml version="1.0" encoding = 'ISO-8859-1'?>` + latin, "", `<?xml version="1.0" encoding = 'ISO-8859-1'?>café`},
	} {
		if got := DecodeRetrievedTextAs([]byte(c.in), c.charset); got != c.want {
			t.Errorf("%q as %q: %q, want %q", c.in, c.charset, got, c.want)
		}
	}
	// A declaration that names no encoding leaves the octets as they are, for
	// the caller to refuse (FOUT1200).
	for _, d := range []string{"", "<?xml ", "<?xml version='1.0'?>", "<?xml encoding?>", "<?xml encoding=?>", "<?xml encoding=x?>", "<?xml encoding='x?>", "<?xml encoding='x-none'?>"} {
		if got := DecodeRetrievedText([]byte(d + latin)); got != d+latin {
			t.Errorf("%q: %q", d, got)
		}
	}
}
