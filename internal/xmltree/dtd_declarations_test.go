package xmltree

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What the DTD of a document gives its tree, by the full parser and by the
// stream reader (which refuses what it cannot do).
func TestDTDDeclarations(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"ents.dtd": `<?xml version="1.0" encoding="UTF-8"?><!-- <!ENTITY x "comment"> --><!ENTITY x "from dtd"><!ELEMENT a (b)>`,
		"part.ent": `<?xml version="1.0" encoding="UTF-8"?><b>part</b>`,
		"noend":    `<?xml version="1.0"`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	abs := filepath.ToSlash(filepath.Join(dir, "ents.dtd"))
	for _, c := range []struct{ name, src, want string }{
		// A comment or a processing instruction declares nothing (XML 1.0 §2.5, §2.6).
		{"entity in a comment", `<!DOCTYPE a [<!-- <!ENTITY e "x"> --><!ENTITY e "y">]><a>&e;</a>`, `<a>y</a>`},
		{"entity in a PI", `<!DOCTYPE a [<?p <!ENTITY e "x">?><!ENTITY e "y">]><a>&e;</a>`, `<a>y</a>`},
		{"attribute in a comment", `<!DOCTYPE a [<!-- <!ATTLIST a k CDATA "x"> --><!ELEMENT a ANY>]><a/>`, `<a/>`},
		{"content model in a comment", `<!DOCTYPE a [<!-- <!ELEMENT a (b)> --><!ELEMENT a (#PCDATA|b)*>]><a> <b/></a>`, `<a> <b/></a>`},
		{"comment in a literal", `<!DOCTYPE a [<!ENTITY e "x<!--c-->y"><!--"-->]><a>&e;</a>`, `<a>x<!--c-->y</a>`},
		// ">" is a character of a literal like any other (§2.3).
		{"> in a default value", `<!DOCTYPE a [<!ATTLIST a k CDATA "x>y" m CDATA 'z'>]><a/>`, `<a k="x&gt;y" m="z"/>`},
		{"> in a system identifier", `<!DOCTYPE a [<!ENTITY e SYSTEM "a>b"><!ENTITY f "F">]><a>&f;</a>`, `<a>F</a>`},
		// Default values (§3.3.2) and their normalization (§3.3.3).
		{"kinds of declared types", `<!DOCTYPE a [<!ATTLIST a k (u|v) "v" n NOTATION (g|h) "h" r CDATA #REQUIRED i CDATA #IMPLIED f CDATA #FIXED "F">]><a/>`, `<a k="v" n="h" f="F"/>`},
		{"the first declaration binds", `<!DOCTYPE a [<!ATTLIST a k CDATA "1"><!ATTLIST a k CDATA "2" m CDATA "3">]><a/>`, `<a k="1" m="3"/>`},
		{"references in a default", `<!DOCTYPE a [<!ENTITY e "E&#10;F"><!ATTLIST a k CDATA "&#65;&lt;&e;&#x9;.">]><a/>`, `<a k="A&lt;E F&#9;."/>`},
		{"white space in a default", "<!DOCTYPE a [<!ATTLIST a k CDATA \"x\ty\nz\">]><a/>", `<a k="x y z"/>`},
		{"present attribute", `<!DOCTYPE a [<!ATTLIST a k CDATA "d">]><a k="v"/>`, `<a k="v"/>`},
		{"declared twice, ID", `<!DOCTYPE a [<!ATTLIST a k ID #IMPLIED>]><a k="  i  "/>`, `<a k="i"/>`},
		{"list without attributes", `<!DOCTYPE a [<!ATTLIST a><!ATTLIST b k CDATA "x">]><a><b/></a>`, `<a><b k="x"/></a>`},
		{"white space in element content", `<!DOCTYPE a [<!ELEMENT a (b)><!ELEMENT b EMPTY><!ELEMENT c ANY>]><a> <b/> </a>`, `<a><b/></a>`},
		// Entities.
		{"first entity binds", `<!DOCTYPE a [<!ENTITY e "1"><!ENTITY e "2">]><a>&e;</a>`, `<a>1</a>`},
		{"character references", `<!DOCTYPE a [<!ENTITY e "a&#38;amp;b&#x26;#38;c&amp;lt;d&quot;">]><a>&e;</a>`, `<a>a&amp;b&amp;c&amp;lt;d"</a>`},
		{"predefined ones declared", `<!DOCTYPE a [<!ENTITY amp "&#38;#38;"><!ENTITY lt "&#38;#60;">]><a>&amp;&lt;</a>`, `<a>&amp;&lt;</a>`},
		{"markup", `<!DOCTYPE a [<!ENTITY e "<b/>">]><a>&e;&amp;&e;</a>`, `<a><b/>&amp;<b/></a>`},
		{"no reference in CDATA, comments, PIs", `<!DOCTYPE a [<!ENTITY e "<b/>">]><a><![CDATA[&e;]]><!--&e;--><?p &e;?><c/>&e;</a>`, `<a>&amp;e;<!--&e;--><?p &e;?><c/><b/></a>`},
		{"parameter entity", `<!DOCTYPE a [<!ENTITY % p "<!ENTITY f 'F'>">%p;<!ENTITY % q "">]><a>&f;</a>`, `<a>F</a>`},
		{"parameter entity in a file", `<!DOCTYPE a [<!ENTITY % p SYSTEM "ents.dtd">%p;]><a>&x;</a>`, `<a>from dtd</a>`},
		{"public parameter entity", `<!DOCTYPE a [<!ENTITY % p PUBLIC "pub" "` + abs + `">%p;]><a>&x;</a>`, `<a>from dtd</a>`},
		{"unusable parameter entities", `<!DOCTYPE a [<!ENTITY % p SYSTEM "none">%p;%undeclared;<!ENTITY f "F">]><a>&f;</a>`, `<a>F</a>`},
		{"public external subset", `<!DOCTYPE a PUBLIC "pub" "ents.dtd"><a> &x;</a>`, `<a> from dtd</a>`},
		{"absolute external subset", `<!DOCTYPE a SYSTEM "` + abs + `"><a> <b/></a>`, `<a><b/></a>`},
		{"internal subset wins", `<!DOCTYPE a SYSTEM "ents.dtd" [<!ENTITY x "mine">]><a>&x;</a>`, `<a>mine</a>`},
		{"external entity", `<!DOCTYPE a [<!ENTITY p SYSTEM "part.ent"><!ENTITY p SYSTEM "none">]><a>&p;&p;</a>`, `<a><b>part</b><b>part</b></a>`},
		{"public external entity", `<!DOCTYPE a [<!ENTITY p PUBLIC "pub" "part.ent">]><a>&p;</a>`, `<a><b>part</b></a>`},
		{"unused external entity that is missing", `<!DOCTYPE a [<!ENTITY p SYSTEM "none">]><a/>`, `<a/>`},
	} {
		doc, err := ParseLenient11WithBase(c.src, dir)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := Serialize(doc, SerializeOptions{Method: "xml", OmitXMLDeclaration: true}); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		got, err := streamed(c.src)
		if err == nil && got != c.want || err != nil && !errors.Is(err, ErrStreamUnsupported) {
			t.Errorf("%s, streamed: %s %v, want %s", c.name, got, err, c.want)
		}
	}
	for name, src := range map[string]string{
		"undeclared":        `<!DOCTYPE a [<!ENTITY e "x">]><a>&f;</a>`,
		"in a comment only": `<!DOCTYPE a [<!--<!ENTITY e "x">-->]><a>&e;</a>`,
		"unterminated":      `<!DOCTYPE a [<!ENTITY e "x]><a/>`,
		"no end":            `<!DOCTYPE a [<!ATTLIST a k CDATA "x"`,
		"comment open":      `<!DOCTYPE a [<!-- ]><a/>`,
		"text declaration":  `<!DOCTYPE a [<!ENTITY p SYSTEM "noend">]><a>&p;</a>`,
		"recursive default": `<!DOCTYPE a [<!ENTITY e "&f;"><!ENTITY f "&e;">]><a>&e;</a>`,
	} {
		if doc, err := ParseLenient11WithBase(src, dir); err == nil {
			t.Errorf("%s: parsed as %s", name, Serialize(doc, SerializeOptions{Method: "xml"}))
		}
	}
}

// streamed reads src with the stream reader and serializes the tree it made.
func streamed(src string) (string, error) {
	r, err := NewStreamReader(strings.NewReader(src))
	if err != nil {
		return "", err
	}
	for {
		ev, err := r.Advance()
		if err != nil {
			return "", err
		}
		if ev.Kind == StreamEOF {
			return Serialize(r.Doc(), SerializeOptions{Method: "xml", OmitXMLDeclaration: true}), nil
		}
	}
}

// A declaration cut off anywhere is an error, never a panic or a loop.
func TestDTDCutOff(t *testing.T) {
	const decl = `<!NOTATION n PUBLIC "p"><!ENTITY e PUBLIC "p" "s" NDATA n><!ENTITY e "v"><!ATTLIST a k NOTATION (x|y) "x" l ID #IMPLIED>` +
		`<!ELEMENT a ((b, c?)+ | (d | e)*)><!ELEMENT b (#PCDATA | c)*><!ENTITY %p "q">%p;<!--c--><?p i?>`
	src := `<!DOCTYPE a PUBLIC "p" "s" [` + strings.Replace(decl, "%p ", "% p ", 1) + `]>`
	if strings.Contains(src, "%p;") {
		src = strings.Replace(src, `"q"`, `""`, 1)
	}
	for i := len("<!DOCTYPE"); i < len(src); i++ {
		if _, err := readDTD(src[:i], 0, "", nil, nil); err == nil {
			t.Fatalf("%q: no error", src[:i])
		}
		if _, err := Parse(src[:i] + "<a/>"); err == nil {
			t.Fatalf("%q: no error", src[:i]+"<a/>")
		}
	}
	d, err := readDTD(src, 0, "", nil, nil)
	if err != nil || d.end != len(src) {
		t.Fatalf("%v, ends at %d of %d", err, d.end, len(src))
	}
	if u := d.unparsed; len(u) != 1 || u["e"] != (UnparsedEntity{PublicID: "p", SystemID: "s"}) {
		t.Errorf("unparsed %v", u)
	}
	if len(d.elemOnly) != 1 || !d.elemOnly["a"] {
		t.Errorf("element content %v", d.elemOnly)
	}
	for in, want := range map[string]int{"": -1, "a&b": 1, "<!--&-->&": 8, "<!--&": -1, "<b>&": 3, "<![CDATA[&]]>": -1} {
		if got := nextReference(in, 0); got != want {
			t.Errorf("nextReference(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestDefaultValueExpansionIsBounded(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	src := `<!DOCTYPE a [<!ENTITY e "` + big + `"><!ATTLIST a k CDATA "` + strings.Repeat("&e;", 40) + `">]><a/>`
	if _, err := Parse(src); err == nil || !strings.Contains(err.Error(), "entity expansion exceeds") {
		t.Errorf("40 MB of default value: %v", err)
	}
}

// XML 1.0 §4.2: the first declaration of an entity is binding, an unparsed
// one's too; §4.4.1: a parameter entity in a file needs a place to be read from.
func TestFirstDeclarationBinds(t *testing.T) {
	doc, err := Parse(`<!DOCTYPE a [<!NOTATION n SYSTEM "n"><!ENTITY u SYSTEM "1" NDATA n><!ENTITY u SYSTEM "2" NDATA n><!ENTITY % p SYSTEM "x.dtd">]><a/>`)
	if err != nil {
		t.Fatal(err)
	}
	if u := doc.Unparsed()["u"]; u.SystemID != "1" {
		t.Errorf("the second declaration counts: %+v", u)
	}
}
