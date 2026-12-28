package xmltree

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFiles puts files into a new directory.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// checkRead parses src with both readers: want is the serialized document, or
// a part of the error's text behind "error: ".
func checkRead(t *testing.T, name, src, dir, want string) {
	t.Helper()
	wantErr, isErr := strings.CutPrefix(want, "error: ")
	doc, err := ParseLenient11WithBase(src, dir)
	switch {
	case isErr && (err == nil || !strings.Contains(err.Error(), wantErr)):
		t.Errorf("%s: error %v, want %q", name, err, wantErr)
	case !isErr && err != nil:
		t.Errorf("%s: %v", name, err)
	case !isErr:
		if got := Serialize(doc, SerializeOptions{Method: "xml", OmitXMLDeclaration: true}); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	got, err := streamed(src)
	if errors.Is(err, ErrStreamUnsupported) {
		return // left to the full parser
	}
	if isErr && err == nil || !isErr && (err != nil || got != want) {
		t.Errorf("%s, streamed: %s %v, want %s", name, got, err, want)
	}
}

// What the text of an entity gives (XML 1.0 §4.4, §4.5 and Appendix D).
func TestEntityText(t *testing.T) {
	for _, c := range []struct{ dtd, body, want string }{
		{`<!ENTITY e "&#38;#x41;">`, `<a k="&e;">&e;</a>`, `<a k="A">A</a>`},
		{`<!ENTITY e "&#38;#38;">`, `<a k="&e;">&e;</a>`, `<a k="&amp;">&amp;</a>`},
		{`<!ENTITY e "&#38;amp;">`, `<a k="&e;">&e;</a>`, `<a k="&amp;">&amp;</a>`},
		{`<!ENTITY e "&#38;#38;lt;">`, `<a k="&e;">&e;</a>`, `<a k="&amp;lt;">&amp;lt;</a>`},
		{`<!ENTITY example "<p>An (&#38;#38;) num (&#38;#38;#38;) gen (&amp;amp;).</p>">`, `<a>&example;</a>`,
			`<a><p>An (&amp;) num (&amp;#38;) gen (&amp;amp;).</p></a>`},
		{`<!ENTITY e "&#60;b/>">`, `<a>&e;</a>`, `<a><b/></a>`},
		{`<!ENTITY e "x &f;"><!ENTITY f "<i/>">`, `<a>&e;</a>`, `<a>x <i/></a>`},
		{`<!ENTITY e "<b>&u;</b>"><!ENTITY u "&#38;#38;lt;">`, `<a>&e;</a>`, `<a><b>&amp;lt;</b></a>`},
		{`<!ENTITY e "<![CDATA[&u;]]>"><!ENTITY u "x">`, `<a>&e;</a>`, `<a>&amp;u;</a>`},
		{`<!ENTITY e "&#38;#60;">`, `<a k="&e;">&e;</a>`, `<a k="&lt;">&lt;</a>`},
		{`<!ENTITY e "&lt;b/>">`, `<a k="&e;">&e;</a>`, `<a k="&lt;b/&gt;">&lt;b/&gt;</a>`},
		{`<!ENTITY e "]">`, `<a>&e;]></a>`, `<a>]]&gt;</a>`},
		{`<!ENTITY e "&#34;x'">`, `<a k="&e;">&e;</a>`, `<a k="&#34;x'">"x'</a>`},
		// White space in the text is a space in an attribute's value, a
		// reference to such a character within it is not (§3.3.3).
		{"<!ENTITY e \"x&#9;y&#38;#9;z\nq\">", `<a k="&e;">&e;</a>`, "<a k=\"x y&#9;z q\">x\ty\tz\nq</a>"},
		{"<!ENTITY e \"x\r\ny\rz\">", `<a>&e;</a>`, "<a>x\ny\nz</a>"},
		// Only what is referred to is looked at.
		{`<!ENTITY e "a&nix;"><!ENTITY f "<b>"><!ENTITY g "&g;">`, `<a/>`, `<a/>`},
		{`<!ENTITY e "a&nix;">`, `<a>&e;</a>`, `error: is not declared`},
		{`<!ENTITY e "a&f;"><!ENTITY f "b&e;">`, `<a>&e;</a>`, `error: recursive`},
		{`<!ENTITY e "a&f;"><!ENTITY f "b&e;">`, `<a k="&e;"/>`, `error: recursive`},
		{`<!ENTITY e "&#38;">`, `<a>&e;</a>`, `error: begins no reference`},
		{`<!ENTITY e "&#38;">`, `<a>&e;amp;</a>`, `error: begins no reference`},
		{`<!ENTITY e "&#60;">`, `<a k="&e;"/>`, `error: `},
		{`<!ENTITY e "&f;"><!ENTITY f "a&#60;b/>">`, `<a k="&e;"/>`, `error: `},
		{`<!ENTITY e "<b>">`, `<a>&e;</b></a>`, `error: an element does not end`},
		{`<!ENTITY e "</a><a>">`, `<a>&e;</a>`, `error: `},
		{`<!ENTITY e "<!--">`, `<a>&e;--></a>`, `error: `},
		{`<!ENTITY e "]]>">`, `<a>&e;</a>`, `error: "]]>"`},
		{`<!ENTITY e "x">`, `<a/>&e;`, `error: `},
		{`<!ENTITY e "a & b">`, `<a/>`, `error: begins no reference`},
		{`<!ENTITY e "a&#0;">`, `<a/>`, `error: illegal character reference`},
		{`<!ENTITY e SYSTEM "f" NDATA n>`, `<a>&e;</a>`, `error: `},
		{`<!ENTITY e SYSTEM "f">`, `<a k="&e;"/>`, `error: `},
		// In a default the entity must be declared before (§4.1).
		{`<!ENTITY e "&#38;lt;"><!ATTLIST a k CDATA "[&e;]">`, `<a/>`, `<a k="[&lt;]"/>`},
		{`<!ATTLIST a k CDATA "[&e;]"><!ENTITY e "x">`, `<a/>`, `error: is not declared before`},
	} {
		checkRead(t, c.dtd, "<!DOCTYPE a ["+c.dtd+"]>"+c.body, "", c.want)
	}
}

// What an attribute-list declaration does to the attributes (§3.3).
func TestAttlist(t *testing.T) {
	for _, c := range []struct{ dtd, body, want string }{
		{`<!ATTLIST a x:k CDATA "v" xmlns:x CDATA "urn:x">`, `<a/>`, `<a xmlns:x="urn:x" x:k="v"/>`},
		{`<!ATTLIST b x:k CDATA "v">`, `<a xmlns:x="urn:x"><b/></a>`, `<a xmlns:x="urn:x"><b x:k="v"/></a>`},
		{`<!ATTLIST b x:k CDATA "v">`, `<a><b/></a>`, `error: x`},
		{`<!ATTLIST a xmlns CDATA "urn:d">`, `<a/>`, `<a xmlns="urn:d"/>`},
		{`<!ATTLIST a xml:space (default|preserve) "preserve" xml:lang CDATA "en">`, `<a/>`, `<a xml:space="preserve" xml:lang="en"/>`},
		// The element type is its name as written: "x:b" is another one.
		{`<!ATTLIST x:b k CDATA "v"><!ATTLIST b k CDATA "w">`, `<a xmlns:x="u" xmlns:y="u"><x:b/><y:b/><b/></a>`,
			`<a xmlns:x="u" xmlns:y="u"><x:b k="v"/><y:b/><b k="w"/></a>`},
		// Values of tokenized types are collapsed, others not.
		{`<!ATTLIST a k NMTOKENS #IMPLIED l CDATA #IMPLIED m (u|v) #IMPLIED>`, `<a k="  p   q " l="  p   q " m=" u "/>`,
			`<a k="p q" l="  p   q " m="u"/>`},
		{`<!ATTLIST a k NMTOKENS "  p   q ">`, `<a/>`, `<a k="p q"/>`},
		// A space made by a character reference counts, a tab does not.
		{`<!ATTLIST a k NMTOKENS #IMPLIED>`, `<a k="&#32; p&#9;&#x20;q"/>`, `<a k="p&#9; q"/>`},
		{`<!ATTLIST a k CDATA "1"><!ATTLIST a k CDATA "2" l CDATA "3">`, `<a/>`, `<a k="1" l="3"/>`},
		{`<!ATTLIST a k CDATA "1" l CDATA "2">`, `<a l="x"/>`, `<a l="x" k="1"/>`},
	} {
		checkRead(t, c.dtd+c.body, "<!DOCTYPE a ["+c.dtd+"]>"+c.body, "", c.want)
	}
	doc, err := Parse(`<!DOCTYPE a [<!ATTLIST x:a x:k ID #IMPLIED>]><x:a xmlns:x="u" xmlns:y="u" y:k="n" x:k=" i "/>`)
	if err == nil {
		t.Errorf("two attributes of one name accepted: %v", doc)
	}
	doc, err = Parse(`<!DOCTYPE a [<!ATTLIST x:a x:k ID #IMPLIED k IDREFS #IMPLIED>]><x:a xmlns:x="u" k=" i  j " x:k=" i "/>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range doc.Children[len(doc.Children)-1].Attrs {
		if a.IDKind() == 0 {
			t.Errorf("%s has no ID kind", a.Local())
		}
	}
}

// Declarations that match no production, and their neighbours that do.
func TestDTDGrammar(t *testing.T) {
	for _, decl := range []string{
		`<!ELEMENT a EMPTY>`, `<!ELEMENT a ANY >`, `<!ELEMENT a (#PCDATA)>`, `<!ELEMENT a ( #PCDATA )*>`,
		`<!ELEMENT a (#PCDATA | b | c)*>`, `<!ELEMENT a (b)>`, `<!ELEMENT a ( b? , ( c | d+ )* , e )+>`, `<!ELEMENT a:b (c:d)>`,
		`<!ATTLIST a>`, `<!ATTLIST a >`, `<!ATTLIST a k ID #IMPLIED l IDREF #REQUIRED m IDREFS #IMPLIED n ENTITY #IMPLIED o ENTITIES #IMPLIED p NMTOKEN #IMPLIED>`,
		`<!ATTLIST a k ( 1 | -x | .y ) #FIXED '1'>`, `<!ATTLIST a k NOTATION (n|m) #IMPLIED>`,
		`<!ENTITY e 'x'>`, `<!ENTITY e SYSTEM "s">`, `<!ENTITY e PUBLIC "p" 's'>`, `<!ENTITY e SYSTEM "s" NDATA n >`, `<!ENTITY % p "x">`, `<!ENTITY % p PUBLIC "p" "s">`,
		`<!NOTATION n SYSTEM "s">`, `<!NOTATION n PUBLIC "p">`, `<!NOTATION n PUBLIC "p" "s" >`,
		`<?p don't ]> ?>`, `<!-- don't ]> "-->`, " \t\r\n",
	} {
		if _, err := Parse("<!DOCTYPE a [" + decl + "]><a/>"); err != nil {
			t.Errorf("%s: %v", decl, err)
		}
		checkRead(t, decl, "<!DOCTYPE a ["+decl+"]><a/>", "", readOnly(decl))
	}
	for _, decl := range []string{
		`<!ELEMENT a>`, `<!ELEMENT a b>`, `<!ELEMENTa EMPTY>`, `<!ELEMENT a EMPTY b>`, `<!ELEMENT a ()>`, `<!ELEMENT a (b,c|d)>`, `<!ELEMENT a (b c)>`,
		`<!ELEMENT a (#PCDATA)+>`, `<!ELEMENT a (#PCDATA|b)>`, `<!ELEMENT a (#PCDATA,b)*>`, `<!ELEMENT a (b|#PCDATA)*>`, `<!ELEMENT a (b ?)>`, `<!ELEMENT a (b)**>`,
		`<!ELEMENT a (b>`, `<!ELEMENT a (b))>`, `<!ELEMENT 1 ANY>`, `<!element a ANY>`, `<!ELEMENT a (b) -->`,
		`<!ATTLIST a k>`, `<!ATTLIST a k CDATA>`, `<!ATTLIST a k cdata #IMPLIED>`, `<!ATTLIST a k CDATA #IMPLIEDl CDATA #IMPLIED>`, `<!ATTLIST a k CDATA#IMPLIED>`,
		`<!ATTLIST a k () "x">`, `<!ATTLIST a k (x,y) "x">`, `<!ATTLIST a k NOTATION(n) #IMPLIED>`, `<!ATTLIST a k CDATA x>`, `<!ATTLIST a k CDATA "<">`,
		`<!ATTLIST a k CDATA #FIXED>`, `<!ATTLIST a k CDATA #FIXED"x">`, `<!ATTLIST a k CDATA "&">`, `<!ATTLIST a k CDATA "x>`,
		`<!ENTITY e>`, `<!ENTITY e x>`, `<!ENTITY e"x">`, `<!ENTITY e SYSTEM>`, `<!ENTITY e PUBLIC "p">`, `<!ENTITY e PUBLIC "p""s">`, `<!ENTITY e SYSTEM "s"NDATA n>`,
		`<!ENTITY e "x" NDATA n>`, `<!ENTITY % p SYSTEM "s" NDATA n>`, `<!ENTITY %p "x">`, `<!ENTITY e PUBLIC "{" "s">`, `<!ENTITY e "x" "y">`, `<!ENTITY e "%p;">`,
		`<!NOTATION n>`, `<!NOTATION n "s">`, `<!NOTATION n PUBLIC "p""s">`, `<!NOTATION n SYSTEM>`,
		`<![INCLUDE[]]>`, `<!FOO x>`, `x`, `&e;`, `% p;`, `%p`, `<a/>`, `<?xml version="1.0"?>`, `<?XML x?>`, `<!-- a -- b -->`, `<!--->`, `<!- x -->`, "<!--\x01-->", `<!ENTITY % p "<!ELEMENT a">%p; ANY>`,
	} {
		for _, read := range []func(string) error{
			func(s string) error { _, err := Parse(s); return err },
			func(s string) error { _, err := streamed(s); return err },
		} {
			if err := read("<!DOCTYPE a [" + decl + "]><a/>"); err == nil {
				t.Errorf("%s: no error", decl)
			}
		}
	}
	for src, ok := range map[string]bool{
		`<!DOCTYPE a><a/>`: true, `<!DOCTYPE a ><a/>`: true, `<!DOCTYPE a[]><a/>`: true, `<!DOCTYPE a [] ><a/>`: true,
		`<!DOCTYPE a SYSTEM "s"><a/>`: true, `<!DOCTYPE a PUBLIC "p" "s"[]><a/>`: true,
		`<!DOCTYPE><a/>`: false, `<!DOCTYPEa><a/>`: false, `<!DOCTYPE a b><a/>`: false, `<!DOCTYPE a SYSTEM><a/>`: false, `<!DOCTYPE a PUBLIC "p"><a/>`: false,
		`<!DOCTYPE a [] []><a/>`: false, `<!DOCTYPE a SYSTEM "s" x><a/>`: false, `<!DOCTYPE a [<!ELEMENT a ANY>><a/>`: false, `<!doctype a><a/>`: false,
	} {
		if _, err := Parse(src); (err == nil) != ok {
			t.Errorf("%s: %v", src, err)
		}
	}
}

// readOnly is <a/> with what the declaration gives it.
func readOnly(decl string) string {
	if strings.Contains(decl, "#FIXED") {
		return `<a k="1"/>`
	}
	return `<a/>`
}

// Files: the external subset, parameter entities, external entities (§2.8,
// §3.4, §4.2 to §4.4).
func TestDTDFiles(t *testing.T) {
	utf16 := func(s string) string {
		b := []byte{0xFE, 0xFF}
		for _, r := range s {
			b = append(b, byte(r>>8), byte(r))
		}
		return string(b)
	}
	dir := writeFiles(t, map[string]string{
		"defaults.dtd": `<!ELEMENT a (b*)><!ATTLIST a k CDATA "from file" l CDATA "file too"><!ENTITY % late "x">`,
		"cond.dtd": `<!ENTITY % yes "INCLUDE"><!ENTITY % no "IGNORE">` +
			`<![%yes;[<!ENTITY e "in">]]><![ %no; [<!ENTITY e "out"> <![INCLUDE[ x ]]> ' ]]><![INCLUDE[<![IGNORE[<!ENTITY f "no">]]><!ENTITY f "yes">]]>`,
		"inside.dtd":   `<!ENTITY % model "b | c"><!ELEMENT a (#PCDATA | %model;)*><!ENTITY % t "CDATA 'v'"><!ATTLIST a k %t;><!ENTITY % half "ha"><!ENTITY e "[%half;]">`,
		"badcond.dtd":  `<![INCLUDE[<!ENTITY e "x">`,
		"badcond2.dtd": `<![FOO[]]>`,
		"badcond3.dtd": `]]>`,
		"nest.dtd":     `<!ENTITY % open "<!ELEMENT a ANY"><!ENTITY f "F"> %open; >`,
		"utf16.ent":    utf16(`<?xml version="1.0" encoding="UTF-16"?>é<b/>`),
		"latin1.ent":   "<?xml encoding='ISO-8859-1'?>\xe9",
		"utf8bom.ent":  "\ufeffé",
		"crlf.ent":     "1\r\n2\r3",
		"two.ent":      `<b/><b/>`,
		"open.ent":     `<b>`,
		"textdecl.ent": `<?xml version="1.0"?>x`,
		"late.ent":     ` <?xml version="1.0" encoding="UTF-8"?>x`,
		"names.ent":    "<é\U0001F600 é\U0001F600='1'/>",
		"doctype.ent":  `<!DOCTYPE b><b/>`,
	})
	for _, c := range []struct{ name, src, want string }{
		{"declarations of the external subset", `<!DOCTYPE a SYSTEM "defaults.dtd"><a> <b/> </a>`, `<a k="from file" l="file too"><b/></a>`},
		{"internal ones first", `<!DOCTYPE a SYSTEM "defaults.dtd" [<!ATTLIST a k CDATA "mine">]><a/>`, `<a k="mine" l="file too"/>`},
		{"conditional sections", `<!DOCTYPE a SYSTEM "cond.dtd"><a>&e;&f;</a>`, `<a>inyes</a>`},
		{"section switched off", `<!DOCTYPE a SYSTEM "cond.dtd" [<!ENTITY % no "INCLUDE">]><a>&e;</a>`, `error: `},
		{"references within declarations", `<!DOCTYPE a SYSTEM "inside.dtd"><a>&e;</a>`, `<a k="v">[ha]</a>`},
		{"through a parameter entity", `<!DOCTYPE a [<!ENTITY % d SYSTEM "inside.dtd">%d;]><a>&e;</a>`, `<a k="v">[ha]</a>`},
		{"open section", `<!DOCTYPE a SYSTEM "badcond.dtd"><a/>`, `error: `},
		{"unknown section", `<!DOCTYPE a SYSTEM "badcond2.dtd"><a/>`, `error: `},
		{"section end alone", `<!DOCTYPE a SYSTEM "badcond3.dtd"><a/>`, `error: `},
		{"standalone and declared outside", `<?xml version="1.0" standalone="yes"?><!DOCTYPE a SYSTEM "cond.dtd"><a>&e;</a>`, `error: standalone`},
		{"standalone=no", `<?xml version="1.0" standalone="no"?><!DOCTYPE a SYSTEM "cond.dtd"><a>&e;</a>`, `<a>in</a>`},
		{"UTF-16", `<!DOCTYPE a [<!ENTITY e SYSTEM "utf16.ent">]><a>&e;</a>`, `<a>é<b/></a>`},
		{"Latin-1", `<!DOCTYPE a [<!ENTITY e SYSTEM "latin1.ent">]><a>&e;</a>`, `<a>é</a>`},
		{"byte order mark", `<!DOCTYPE a [<!ENTITY e SYSTEM "utf8bom.ent">]><a>&e;</a>`, `<a>é</a>`},
		{"line ends", `<!DOCTYPE a [<!ENTITY e SYSTEM "crlf.ent">]><a>&e;</a>`, "<a>1\n2\n3</a>"},
		{"no root element", `<!DOCTYPE a [<!ENTITY e SYSTEM "two.ent">]><a>&e;</a>`, `<a><b/><b/></a>`},
		{"unbalanced", `<!DOCTYPE a [<!ENTITY e SYSTEM "open.ent">]><a>&e;</b></a>`, `error: does not end`},
		{"unbalanced, unused", `<!DOCTYPE a [<!ENTITY e SYSTEM "open.ent">]><a/>`, `<a/>`},
		{"text declaration without an encoding", `<!DOCTYPE a [<!ENTITY e SYSTEM "textdecl.ent">]><a>&e;</a>`, `error: text declaration`},
		{"declaration not at the start", `<!DOCTYPE a [<!ENTITY e SYSTEM "late.ent">]><a>&e;</a>`, `error: `},
		{"DOCTYPE in an entity", `<!DOCTYPE a [<!ENTITY e SYSTEM "doctype.ent">]><a>&e;</a>`, `error: `},
		{"in an attribute", `<!DOCTYPE a [<!ENTITY e SYSTEM "latin1.ent">]><a k="&e;"/>`, `error: external`},
		{"in an attribute, through another", `<!DOCTYPE a [<!ENTITY f "&e;"><!ENTITY e SYSTEM "latin1.ent">]><a k="&f;"/>`, `error: external`},
		{"missing file", `<!DOCTYPE a [<!ENTITY e SYSTEM "none">]><a>&e;</a>`, `error: `},
		{"names of the fifth edition", `<!DOCTYPE a [<!ENTITY e SYSTEM "names.ent">]><a>&e;</a>`, "<a><é\U0001F600 é\U0001F600=\"1\"/></a>"},
	} {
		checkRead(t, c.name, c.src, dir, c.want)
	}
}

// A node that comes out of an entity has the place of the reference, and the
// nodes and errors behind it have their own.
func TestPlacesBehindEntities(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"in.ent":  "<i>\n\n\n</i>",
		"out.ent": "<o>\n&in;<p/>\n</o>",
	})
	src := "<!DOCTYPE a [\n<!ENTITY m \"<m>\n\n<n/></m>\">\n<!ENTITY in SYSTEM 'in.ent'>\n<!ENTITY out SYSTEM 'out.ent'>\n<!ENTITY alias '&in;'>\n<!ENTITY none ''>]>\n" +
		"<a>&m;<b/>&none;\n<c/>&out;<d\nk='\n'/><e/> &alias;<f/>\n  &out;</a>\n<?g?>"
	doc, err := ParseWithBase(src, dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.Kind == KindElement || n.Kind == KindPI {
			base := n.EntityBase()
			got = append(got, fmt.Sprintf("%s %d:%d %s", n.Local(), n.Line, n.Col, base[strings.LastIndex(base, "/")+1:]))
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	want := "a 9:1 |m 9:4 |n 9:4 |b 9:7 |c 10:1 |o 10:5 out.ent|i 10:5 in.ent|p 10:5 out.ent|d 10:10 |e 12:4 |i 12:9 in.ent|f 12:16 |o 13:3 out.ent|i 13:3 in.ent|p 13:3 out.ent|g 14:1 "
	if s := strings.Join(got, "|"); s != want {
		t.Errorf("places\n%s, want\n%s", s, want)
	}
	for body, want := range map[string]string{
		"<a>&m;\n<b></a>":   "10:4",
		"<a>&m;\n&m; &x;":   "10:8",
		"<a>\n<m k='&m;'/>": "10:7",
	} {
		_, err := ParseWithBase(src[:strings.Index(src, "<a>")]+body, dir)
		var pe *ParseError
		if !errors.As(err, &pe) || fmt.Sprintf("%d:%d", pe.Line, pe.Col) != want {
			t.Errorf("%q: %d:%d %v, want %s", body, pe.Line, pe.Col, err, want)
		}
	}
}

// Many entities and many references cost what their text does.
func TestEntityShapesAreLinear(t *testing.T) {
	var chain, flat strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&chain, `<!ENTITY e%d "&e%d;">`, i, i+1)
		fmt.Fprintf(&flat, `<!ENTITY e%d "<b/>">`, i)
	}
	doc, err := Parse(`<!DOCTYPE a [` + chain.String() + `<!ENTITY e20000 "<b/>">]><a>&e0;</a>`)
	if err != nil || len(doc.Children[len(doc.Children)-1].Children) != 1 {
		t.Errorf("chain: %v", err)
	}
	doc, err = Parse(`<!DOCTYPE a [` + flat.String() + `]><a>` + strings.Repeat("&e7;&e19999;", 50000) + `</a>`)
	if err != nil || len(doc.Children[len(doc.Children)-1].Children) != 100000 {
		t.Errorf("flat: %v", err)
	}
	// 2^40 references to nothing: each entity is worked out once.
	var double strings.Builder
	double.WriteString(`<!ENTITY e0 "">`)
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&double, `<!ENTITY e%d "&e%d;&e%d;">`, i, i-1, i-1)
	}
	if _, err := Parse(`<!DOCTYPE a [` + double.String() + `]><a>` + strings.Repeat("&e40;", 1000) + `</a>`); err != nil {
		t.Errorf("empty entities: %v", err)
	}
}
