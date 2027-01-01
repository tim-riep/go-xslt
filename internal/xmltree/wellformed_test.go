package xmltree

import (
	"errors"
	"strings"
	"testing"
)

// What is not well-formed by XML 1.0 is refused where it stands, by the parser
// and by the stream reader (issues 79 to 83 and what the W3C XML suite adds).
func TestNotWellFormed(t *testing.T) {
	for _, c := range []struct {
		src       string
		msg       string
		line, col int
	}{
		// §4.1, WFC: Legal Character (issue 79).
		{"<a>&#xD800;</a>", "illegal character code U+D800", 1, 4},
		{"<a>\n x&#xDFFF;</a>", "illegal character code U+DFFF", 2, 3},
		{"<a b=\"&#xDFFF;\"/>", "illegal character code U+DFFF", 1, 7},
		{"<a>&#55296;</a>", "illegal character code U+D800", 1, 4},
		{"<a>&#xD83D;&#xDE00;</a>", "illegal character code U+D83D", 1, 4},
		{"<a>&#xFFFE;</a>", "illegal character code U+FFFE", 0, 0},
		{"<a>&#x110000;</a>", "&#x110000;", 0, 0},
		{"<a>&#0;</a>", "illegal character code U+0000", 0, 0},
		{"<!DOCTYPE a [\n<!ENTITY e 'x&#xD800;'>]><a>&e;</a>", "illegal character reference &#xD800;", 2, 14},
		{"<!DOCTYPE a [<!ENTITY e '&#55296;'>]><a/>", "illegal character reference &#55296;", 1, 26},
		{"<!DOCTYPE a [<!ATTLIST a b CDATA '&#x110000;'>]><a/>", "illegal character reference &#x110000;", 1, 35},
		{"<!DOCTYPE a [<!ENTITY e '&#1;'>]><a/>", "illegal character reference &#1;", 1, 26},

		// §3.1 [40], [44] (issue 80).
		{`<a b="1"c="2"/>`, "white space is missing before an attribute", 1, 9},
		{`<a b='1'c='2'></a>`, "white space is missing before an attribute", 1, 9},
		{`<a xmlns:x="u"x:b="1"/>`, "white space is missing before an attribute", 1, 15},
		{"<r>\n<a b=\"1\" c=\"2\"d=\"3\"/></r>", "white space is missing before an attribute", 2, 15},

		// §2.6 [17], §2.8 [22] (issue 81).
		{"<a><?xml x?></a>", "the XML declaration must stand at the very start", 1, 4},
		{"<a><?XML x?></a>", "must not be called XML", 1, 4},
		{"<?xMl version=\"1.0\"?><a/>", "must not be called xMl", 1, 1},
		{"<a/><?xml version=\"1.0\"?>", "the XML declaration must stand at the very start", 1, 5},
		{"<!--c-->\n<?xml version=\"1.0\"?><a/>", "the XML declaration must stand at the very start", 2, 1},
		{"\n<?xml version=\"1.0\"?><a/>", "the XML declaration must stand at the very start", 2, 1},
		{" <?xml version=\"1.0\"?><a/>", "the XML declaration must stand at the very start", 1, 2},
		{"<?xml version=\"1.0\"?><?xml version=\"1.0\"?><a/>", "the XML declaration must stand at the very start", 1, 22},

		// §2.8 [23] to [26] (issue 82).
		{`<?xml encoding="UTF-8"?><a/>`, "must begin with the version", 1, 1},
		{`<?xml?><a/>`, "must begin with the version", 1, 1},
		{`<?xml ?><a/>`, "must begin with the version", 1, 1},
		{`<?xml standalone="yes"?><a/>`, "must begin with the version", 1, 1},
		{`<?xml encoding="UTF-8" version="1.0"?><a/>`, "must begin with the version", 1, 1},
		{`<?xml version="1.0" version="1.0"?><a/>`, "each once and in this order", 1, 1},
		{`<?xml version=""?><a/>`, `invalid version ""`, 1, 1},
		{`<?xml version="1."?><a/>`, `invalid version "1."`, 1, 1},
		{`<?xml version="2.0"?><a/>`, `invalid version "2.0"`, 1, 1},
		{`<?xml version="1.0a"?><a/>`, `invalid version "1.0a"`, 1, 1},
		{`<?xml version=1.0?><a/>`, "version is not quoted", 1, 1},
		{`<?xml version='1.0"?><a/>`, "version is not quoted", 1, 1},
		{`<?xml version?><a/>`, "version has no value", 1, 1},
		{`<?xml version "1.0"?><a/>`, "version has no value", 1, 1},

		// §2.8, §2.9 [32], §4.3.3 [81] (issue 83).
		{`<?xml version="1.0" standalone="maybe"?><a/>`, `invalid standalone "maybe"`, 1, 1},
		{`<?xml version="1.0" standalone="YES"?><a/>`, `invalid standalone "YES"`, 1, 1},
		{`<?xml version="1.0" standalone=""?><a/>`, `invalid standalone ""`, 1, 1},
		{`<?xml version="1.0" foo="x"?><a/>`, "may hold only version", 1, 1},
		{`<?xml version="1.0" VERSION="1.0"?><a/>`, "may hold only version", 1, 1},
		{`<?xml version="1.0" x?><a/>`, "may hold only version", 1, 1},
		{`<?xml version="1.0" standalone="yes" encoding="UTF-8"?><a/>`, "each once and in this order", 1, 1},
		{`<?xml version="1.0"encoding="UTF-8"?><a/>`, "white space is missing before encoding", 1, 1},
		{`<?xml version="1.0" encoding="UTF-8"standalone="yes"?><a/>`, "white space is missing before standalone", 1, 1},
		{`<?xml version="1.0" encoding=""?><a/>`, `invalid encoding ""`, 1, 1},
		{`<?xml version="1.0" encoding=" UTF-8"?><a/>`, `invalid encoding " UTF-8"`, 1, 1},
		{`<?xml version="1.0" encoding="8bit"?><a/>`, `invalid encoding "8bit"`, 1, 1},

		// §2.2, §2.5, §2.6: characters, and the space behind a target.
		// §2.1 [1]: every element is closed, and in its place.
		{"<a>\n  <p:b xmlns:p='p'>\n", "element <p:b> is not closed", 2, 3},
		{"<a><b/>", "element <a> is not closed", 1, 1},
		{"<a>\n<b></a></b>", "element <b> closed by </a>", 2, 4},

		{"<a>\n<!-- \f --></a>", "illegal character code U+000C", 2, 1},
		{"<a><!--\uFFFF--></a>", "illegal character code U+FFFF", 1, 4},
		{"<a><!--\xff--></a>", "invalid UTF-8", 1, 4},
		{"<a><?p \f?></a>", "illegal character code U+000C", 1, 4},
		{"<a><?p+x?></a>", "white space is missing behind the processing instruction target p", 1, 4},

		// §2.1 [1], §2.8 [22], [27]: what stands beside the root element.
		{"<a/>\n<b/>", "more than one root element", 2, 1},
		{"<a></a><a></a>", "more than one root element", 1, 8},
		{"<a/><![CDATA[]]>", "CDATA section outside the root element", 1, 5},
		{"<![CDATA[ ]]><a/>", "CDATA section outside the root element", 1, 1},
		{"&#32;<a/>", "reference outside the root element", 1, 1},
		{"<a/> &#32;", "reference outside the root element", 1, 6},
		{"<!DOCTYPE a><!DOCTYPE a><a/>", "more than one DOCTYPE", 1, 13},
		{"<a/><!DOCTYPE a>", "the DOCTYPE must stand before the root element", 1, 5},
		{"<a><!DOCTYPE a></a>", "the DOCTYPE must stand before the root element", 1, 4},
		{"<!doctype a><a/>", "a markup declaration may stand only in a DTD", 1, 1},
		{"<a><!ELEMENT a ANY></a>", "a markup declaration may stand only in a DTD", 1, 4},
	} {
		for name, parse := range map[string]func(string) (*Node, error){"Parse": Parse, "ParseLenient11": ParseLenient11} {
			_, err := parse(c.src)
			var pe *ParseError
			if !errors.As(err, &pe) || !strings.Contains(pe.Msg, c.msg) {
				t.Errorf("%s %q: %v, want %q", name, c.src, err, c.msg)
			} else if c.line != 0 && (pe.Line != c.line || pe.Col != c.col) {
				t.Errorf("%s %q: at %d:%d, want %d:%d", name, c.src, pe.Line, pe.Col, c.line, c.col)
			}
		}
		for _, chunk := range []int{0, 1, 2, 7} {
			if _, err := drainChunk(c.src, chunk); err == nil || !strings.Contains(err.Error(), c.msg) {
				t.Errorf("streamed by %d %q: %v, want %q", chunk, c.src, err, c.msg)
			}
		}
	}
}

func drainChunk(src string, chunk int) (*Node, error) {
	s, err := newStreamReaderChunk(strings.NewReader(src), chunk)
	for err == nil {
		var ev StreamEvent
		if ev, err = s.Advance(); err == nil && ev.Kind == StreamEOF {
			return s.Doc(), nil
		}
	}
	return nil, err
}

// The neighbours of what TestNotWellFormed refuses are well-formed.
func TestWellFormedNeighbours(t *testing.T) {
	for src, want := range map[string]string{
		"<a>&#xD7FF;&#xE000;&#xFFFD;&#x10000;&#x10FFFF;</a>": "<a>\uD7FF\uE000\uFFFD\U00010000\U0010FFFF</a>",
		"<a>\uFFFD</a>": "<a>\uFFFD</a>",
		"<a><![CDATA[&#xD800;]]><!--&#xD800;--><?p &#xD800;?></a>":                   "<a>&amp;#xD800;<!--&#xD800;--><?p &#xD800;?></a>",
		"<!DOCTYPE a [<!--&#xD800;--><?p &#xD800;?><!ENTITY e '&#x41;'>]><a>&e;</a>": "<a>A</a>",

		`<a b="1" c="2"/>`:                `<a b="1" c="2"/>`,
		"<a b=\"1\"\n\tc = '2'/>":         `<a b="1" c="2"/>`,
		`<a b="1"/>`:                      `<a b="1"/>`,
		`<a b="1"><c d=""/></a>`:          `<a b="1"><c d=""/></a>`,
		`<a b='"' c="'"/>`:                `<a b="&#34;" c="'"/>`,
		`<a><b c="1"/>"d"<b/></a>`:        `<a><b c="1"/>"d"<b/></a>`,
		`<a xmlns:x="u" x:b="1"/>`:        `<a xmlns:x="u" x:b="1"/>`,
		`<a><?xmlx y?><?xml-y z?></a>`:    `<a><?xmlx y?><?xml-y z?></a>`,
		`<?xml-stylesheet href="s"?><a/>`: `<?xml-stylesheet href="s"?><a/>`,
		`<a><?p?><?q ?></a>`:              `<a><?p ?><?q ?></a>`,

		`<?xml version="1.0"?><a/>`:                                              `<a/>`,
		"\uFEFF<?xml version=\"1.0\"?><a/>":                                      `<a/>`,
		"<?xml\n version = '1.0'\tencoding = 'utf-8' standalone = 'no' ?>\n<a/>": `<a/>`,
		`<?xml version="1.0" standalone="yes"?><a/>`:                             `<a/>`,
		// §2.8: "it will process it as a 1.0 document".
		`<?xml version="1.2"?><a/>`: `<a/>`,

		" \n<a/>\n ":                                  `<a/>`,
		"<!--c--><?p?><a/><!--d--><?q?>":              `<!--c--><?p ?><a/><!--d--><?q ?>`,
		"<!--b--><!DOCTYPE a><!--c--><a/>":            `<!--b--><!--c--><a/>`,
		"<!-- <!DOCTYPE a> --><a><![CDATA[<a>]]></a>": `<!-- <!DOCTYPE a> --><a>&lt;a></a>`,
	} {
		opts := SerializeOptions{Method: "xml", OmitXMLDeclaration: true}
		check := func(how string, n *Node, err error) {
			t.Helper()
			if err != nil {
				t.Errorf("%s %q: %v", how, src, err)
			} else if got := strings.ReplaceAll(strings.ReplaceAll(Serialize(n, opts), "&gt;", ">"), "&quot;", "&#34;"); got != want {
				t.Errorf("%s %q: %q, want %q", how, src, got, want)
			}
		}
		n, err := Parse(src)
		check("Parse", n, err)
		n, err = ParseLenient11(src)
		check("ParseLenient11", n, err)
		for _, chunk := range []int{0, 1, 2, 7} {
			n, err = drainChunk(src, chunk)
			check("streamed", n, err)
		}
	}
}

// White space around the "=" of a declaration hid the encoding and the version.
func TestXMLDeclWithSpaces(t *testing.T) {
	latin := "<?xml version = \"1.0\" encoding\n=\n'ISO-8859-1'?><a>\xe9</a>"
	n, err := Parse(latin)
	if err != nil || n.StringValue() != "é" {
		t.Errorf("Parse: %v", err)
	}
	if n, err = drainChunk(latin, 0); err != nil || n.StringValue() != "é" {
		t.Errorf("streamed: %v", err)
	}
	src := `<?xml version = "1.1"?><!DOCTYPE a [<!ENTITY e "&#1;">]><a>&#2;</a>`
	if n, err = ParseLenient11(src); err != nil || n.StringValue() != "\x02" {
		t.Errorf("version 1.1: %v", err)
	}
	if _, err = Parse(`<?xml version="1.1"?><!DOCTYPE a [<!ENTITY e "&#1;">]><a/>`); err != nil {
		t.Errorf("a character of XML 1.1 in an entity: %v", err)
	}
}

// A subtree that is skipped, not built, is asked for the same.
func TestSkippedSubtreeWellFormed(t *testing.T) {
	for src, ok := range map[string]bool{
		"<a><b c='1' d='2'><?p x?></b></a>": true,
		"<a><b><c d='1'e='2'/></b></a>":     false,
		"<a><b><?xml x?></b></a>":           false,
		"<a><b>&#xD800;</b></a>":            false,
		"<a><b><!DOCTYPE a></b></a>":        false,
	} {
		s, err := NewStreamReader(strings.NewReader(src))
		for i := 0; i < 2 && err == nil; i++ {
			_, err = s.Advance() // a, b
		}
		if err == nil {
			err = s.SkipSubtree()
		}
		if (err == nil) != ok {
			t.Errorf("%s: %v", src, err)
		}
	}
}

// checkLong gives the answer of checkString, wherever the odd byte stands.
func TestCheckLongMatchesCheckString(t *testing.T) {
	pieces := []string{"", "\t", "\n", "\r", " ", "~", "\x7f", "\x00", "\x1f", "é", "\x80", "\xc3", "\uFFFD", "\uFFFE", "\U0001F600", "\xed\xa0\x80"}
	for before := range 18 {
		for after := range 10 {
			for _, p := range pieces {
				for _, q := range pieces {
					s := strings.Repeat("a", before) + p + strings.Repeat("b", after) + q
					a, b := &tokenizer{}, &tokenizer{}
					if x, y := a.checkLong(s), b.checkString(s); x != y || (a.err == nil) != (b.err == nil) || a.err != nil && a.err.Error() != b.err.Error() {
						t.Fatalf("%q: %v (%v), want %v (%v)", s, x, a.err, y, b.err)
					}
				}
			}
		}
	}
}
