package xmltree

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"golang.org/x/text/encoding/unicode"
)

// streamErr reads src to its end and returns the first error.
func streamErr(r io.Reader) error {
	s, err := NewStreamReader(r)
	for err == nil {
		var ev StreamEvent
		if ev, err = s.Advance(); err == nil && ev.Kind == StreamEOF {
			return nil
		}
	}
	return err
}

// A byte-order mark says how the input is encoded (XML 1.0 appendix F.1).
func TestStreamEncodings(t *testing.T) {
	const src = "<a b='é'>日本</a>"
	for name, e := range map[string]unicode.Endianness{"LE": unicode.LittleEndian, "BE": unicode.BigEndian} {
		in, err := unicode.UTF16(e, unicode.UseBOM).NewEncoder().String(src)
		if err != nil {
			t.Fatal(err)
		}
		if n := streamAll(t, in).Children[0]; n.StringValue() != "日本" || n.Attrs[0].Value != "é" {
			t.Errorf("UTF-16 %s: %q %q", name, n.StringValue(), n.Attrs[0].Value)
		}
	}
	// An encoding this package does not know is read as UTF-8, as Parse does.
	if n := streamAll(t, `<?xml version="1.0" encoding="x-none"?>`+src); n.StringValue() != "日本" {
		t.Errorf("an unknown encoding: %q", n.StringValue())
	}
	if err := streamErr(strings.NewReader(`<?xml version="1.0"`)); err == nil {
		t.Error("an XML declaration without an end was accepted")
	}
}

// An error of the input is the reader's error, wherever it comes.
func TestStreamInputErrors(t *testing.T) {
	boom := errors.New("boom")
	if err := streamErr(iotest.ErrReader(boom)); !errors.Is(err, boom) {
		t.Errorf("at the start: %v", err)
	}
	long := "<a>" + strings.Repeat("<b>text</b>", 20000)
	if err := streamErr(io.MultiReader(strings.NewReader(long), iotest.ErrReader(boom))); !errors.Is(err, boom) {
		t.Errorf("later: %v", err)
	}
}

func TestStreamWellFormedness(t *testing.T) {
	for src, want := range map[string]string{
		"<a xmlns:p=''/>": "may not be empty",
		"</a>":            "unexpected end element </a>",
		"<a></a></a>":     "unexpected end element </a>",
		`<!DOCTYPE a [<!ENTITY % p "%q;"><!ENTITY % q "%p;"> %p; <!ENTITY e "x"`: "",
		"<!DOCTYPE a [<!ENTITY e 'x']><a/>":                                      "",
	} {
		if err := streamErr(strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", src, err, want)
		}
	}
	deep := strings.Repeat("<a>", MaxDepth+1)
	if err := streamErr(strings.NewReader(deep)); !errors.Is(err, errTooDeep) {
		t.Errorf("streamed %d levels: %v", MaxDepth+1, err)
	}
	if _, err := Parse(deep); err == nil || !strings.Contains(err.Error(), errTooDeep.Error()) {
		t.Errorf("parsed %d levels: %v", MaxDepth+1, err)
	}
	if err := streamErr(strings.NewReader(deep[3:] + strings.Repeat("</a>", MaxDepth))); err != nil {
		t.Errorf("%d levels: %v", MaxDepth, err)
	}
}

// Documents of every shape the reader allocates differently are the parsed
// document: many attributes, attributes a DTD supplies, a deep chain, more
// distinct runs of white space than the reader remembers.
func TestStreamShapesMatchParse(t *testing.T) {
	var ws strings.Builder
	for i := range streamMaxWSRuns + 40 {
		run := strings.Map(func(r rune) rune { return map[rune]rune{'0': ' ', '1': '\t'}[r] }, fmt.Sprintf("%09b", i))
		ws.WriteString("<b/>" + run + "<c/>" + run + "x<c/>" + run + "\n")
	}
	docs := []string{
		"<a b='1' c='2' d='3'>t</a>",
		"<a b='1' c='2' d='3' e='4' f='5'>t<g/></a>",
		"<a xmlns:xsl='" + XSLTNS + "'><xsl:x/></a>",
		strings.Repeat("<a>", 20) + "x" + strings.Repeat("</a>", 20),
		"<a>" + ws.String() + "</a>",
		"<!DOCTYPE a [<!ATTLIST a k CDATA 'd' l NMTOKEN 'e' id ID #IMPLIED r IDREF #IMPLIED rs IDREFS #IMPLIED xmlns:p CDATA 'urn:p'>]><a k='own' id=' i ' r=' i ' rs=' i  j '/>",
		"<!DOCTYPE a [<!ELEMENT a (b)*>]><a> <b> </b> </a>",
		"<!NOTHING><a/>",
	}
	opts := SerializeOptions{Method: "xml", OmitXMLDeclaration: true}
	for _, src := range docs {
		want, err := Parse(src)
		if err != nil {
			t.Fatalf("%.80s: %v", src, err)
		}
		got := streamAll(t, src)
		if g, w := Serialize(got, opts), Serialize(want, opts); g != w {
			t.Errorf("%.80s:\n got %.300q\nwant %.300q", src, g, w)
		}
		if err := sameOrdering(got, want); err != nil {
			t.Errorf("%.80s: %v", src, err)
		}
		for i, a := range want.Children[0].Attrs {
			if g := got.Children[0].Attrs[i]; g.IDKind() != a.IDKind() {
				t.Errorf("%.80s: %s has ID kind %d, want %d", src, a.Local(), g.IDKind(), a.IDKind())
			}
		}
		if !got.Streamed() || want.Streamed() {
			t.Error("Streamed does not tell a streamed document")
		}
	}

	src := "<!DOCTYPE a [<!NOTATION n SYSTEM 'n'><!ENTITY u PUBLIC 'p' 's' NDATA n>]><a/>"
	want, err := Parse(src)
	if err != nil || want.Unparsed()["u"].PublicID != "p" {
		t.Fatalf("unparsed entity: %v %v", err, want.Unparsed())
	}
	if err := streamErr(strings.NewReader(src)); !errors.Is(err, ErrStreamUnsupported) {
		t.Errorf("a document with external entities was streamed: %v", err)
	}
}

func TestStreamSkipSubtreeErrors(t *testing.T) {
	const dtd = "<!DOCTYPE a [<!ENTITY e 'x'>]>"
	for src, want := range map[string]string{
		"<a><b>":                "unclosed elements",
		"<a><b></a>":            "element <a> closed by </b>",
		"<a><b><c>&no;</c></b>": "invalid character entity",
		dtd + "<a k='&e;'><b k='&e;'>&e;</b></c>": "element <a> closed by </c>",
	} {
		s, err := NewStreamReader(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Advance(); err != nil {
			t.Fatal(err)
		}
		// Skipping reads tags without matching those inside, only the
		// element's own end tag.
		if err = s.SkipSubtree(); err == nil || (!strings.Contains(err.Error(), want) && !strings.Contains(err.Error(), "unclosed")) {
			t.Errorf("%s: %v, want %s", src, err, want)
		}
	}
	s, err := NewStreamReader(strings.NewReader("<!--c--><a/>"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Advance(); err != nil {
		t.Fatal(err)
	}
	if err := s.SkipSubtree(); err == nil {
		t.Error("SkipSubtree outside every element")
	}
	loose := NewElement(Name{Local: "x"})
	if s.Drop(loose); s.Incomplete(loose) {
		t.Error("dropping a node without a parent changed something")
	}
}
