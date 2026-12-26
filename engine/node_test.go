package engine

import (
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
)

const nodeSource = `<?xml version="1.0"?><!-- top --><?style a="b"?>
<r:root xmlns:r="urn:r" xmlns="urn:d" a="1" r:a="2">
  <item xml:id=" i1 ">one<![CDATA[ & ]]>two<!-- c --><b xmlns="">x</b>&lt;</item><?pi?>
  <item/>
</r:root>`

func outline(n Node, depth int, b *strings.Builder) {
	nm := n.Name()
	line, col := n.Position()
	fmt.Fprintf(b, "%s%s {%s}%s:%s %q %d:%d", strings.Repeat(" ", depth), n.Kind(), nm.Space, nm.Prefix, nm.Local, n.Value(), line, col)
	for p, u := range n.Namespaces() {
		fmt.Fprintf(b, " %s=%s", p, u)
	}
	b.WriteString("\n")
	for a := range n.Attrs() {
		outline(a, depth+1, b)
	}
	for c := range n.Children() {
		if c.Parent() != n {
			b.WriteString("WRONG PARENT\n")
		}
		outline(c, depth+1, b)
	}
}

func TestNodeReads(t *testing.T) {
	doc := mustParseDocument(t, DocumentRequest{Source: nodeSource, SourceURI: "http://example.com/a.xml"})
	var b strings.Builder
	outline(doc.Root(), 0, &b)
	const want = `document {}: "\n  one & twox<\n  \n" 0:0
 comment {}: " top " 1:22
 processing-instruction {}:style "a=\"b\"" 1:34
 element {urn:r}r:root "\n  one & twox<\n  \n" 2:1 r=urn:r =urn:d
  attribute {}:a "1" 2:1
  attribute {urn:r}r:a "2" 2:1
  text {}: "\n  " 2:53
  element {urn:d}:item "one & twox<" 3:3
   attribute {http://www.w3.org/XML/1998/namespace}xml:id "i1" 3:3
   text {}: "one & two" 3:23
   comment {}: " c " 3:44
   element {}:b "x" 3:54 =
    text {}: "x" 3:66
   text {}: "<" 3:71
  processing-instruction {}:pi "" 3:82
  text {}: "\n  " 3:88
  element {urn:d}:item "" 4:3
  text {}: "\n" 4:10
`
	if got := b.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if doc.SourceURI() != "http://example.com/a.xml" {
		t.Errorf("SourceURI %q", doc.SourceURI())
	}

	root := first(doc.Root().Elements())
	if !root.Is("urn:r", "root") || root.Is("", "root") || root != first(doc.Root().Elements()) {
		t.Error("the document element is not what it is")
	}
	if v, ok := root.Attr("", "a"); v != "1" || !ok {
		t.Errorf("@a = %q %v", v, ok)
	}
	if v, ok := root.Attr("urn:r", "a"); v != "2" || !ok {
		t.Errorf("@r:a = %q %v", v, ok)
	}
	if _, ok := root.Attr("urn:x", "a"); ok {
		t.Error("an attribute that is not there")
	}
	item := first(root.Elements())
	in := first(item.Elements())
	for _, c := range []struct {
		n      Node
		prefix string
		uri    string
	}{{item, "r", "urn:r"}, {item, "", "urn:d"}, {in, "", ""}, {in, "r", "urn:r"}, {in, "nope", ""},
		{in, "xml", "http://www.w3.org/XML/1998/namespace"}, {first(item.Attrs()), "r", "urn:r"}, {first(in.Children()), "r", "urn:r"}} {
		if uri, ok := c.n.LookupPrefix(c.prefix); uri != c.uri || ok != (c.uri != "") {
			t.Errorf("%s: prefix %q = %q %v, want %q", c.n.Name().Local, c.prefix, uri, ok, c.uri)
		}
	}
	// A walk can stop at any place.
	all := slices.Collect(doc.Root().Descendants())
	if len(all) != 14 {
		t.Errorf("%d descendants", len(all))
	}
	for i := range all {
		n := 0
		for d := range doc.Root().Descendants() {
			if d != all[n] {
				t.Fatalf("descendant %d differs", n)
			}
			if n++; n > i {
				break
			}
		}
	}
}

func first(seq func(func(Node) bool)) (f Node) {
	for n := range seq {
		return n
	}
	return f
}

func TestZeroNode(t *testing.T) {
	var none *Document
	doc := mustParseDocument(t, DocumentRequest{Source: "<a/>"})
	for _, n := range []Node{{}, none.Root(), doc.Root().Parent(), first(first(doc.Root().Elements()).Children())} {
		var b strings.Builder
		outline(n, 0, &b)
		_, attr := n.Attr("", "a")
		_, ns := n.LookupPrefix("xml")
		if b.String() != "none {}: \"\" 0:0\n" || attr || ns || n.Is("", "") || n.Parent() != (Node{}) || first(n.Elements()) != n || first(n.Descendants()) != n {
			t.Errorf("not nothing: %s", b.String())
		}
	}
	if none.SourceURI() != "" || doc.SourceURI() != "" || NodeKind(99).String() != "unknown" {
		t.Error("names of nothing")
	}
}

// events writes what encoding/xml reads in a text; nodeEvents what is in a node.
func events(t *testing.T, text string) string {
	t.Helper()
	var b strings.Builder
	d := xml.NewDecoder(strings.NewReader(text))
	chars := ""
	for {
		tok, err := d.Token()
		if s, ok := tok.(xml.CharData); ok {
			chars += string(s)
			continue
		}
		if chars != "" {
			fmt.Fprintf(&b, "text %q\n", chars)
			chars = ""
		}
		if err == io.EOF {
			return b.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		switch x := tok.(type) {
		case xml.StartElement:
			fmt.Fprintf(&b, "<%s|%s", x.Name.Space, x.Name.Local)
			for _, a := range x.Attr {
				if a.Name.Space != "xmlns" && a.Name.Local != "xmlns" {
					fmt.Fprintf(&b, " %s|%s=%q", a.Name.Space, a.Name.Local, a.Value)
				}
			}
			b.WriteString("\n")
		case xml.EndElement:
			b.WriteString(">\n")
		case xml.Comment:
			fmt.Fprintf(&b, "comment %q\n", string(x))
		}
	}
}

func nodeEvents(n Node, b *strings.Builder) string {
	for c := range n.Children() {
		switch c.Kind() {
		case NodeElement:
			fmt.Fprintf(b, "<%s|%s", c.Name().Space, c.Name().Local)
			for a := range c.Attrs() {
				fmt.Fprintf(b, " %s|%s=%q", a.Name().Space, a.Name().Local, a.Value())
			}
			b.WriteString("\n")
			nodeEvents(c, b)
			b.WriteString(">\n")
		case NodeText:
			fmt.Fprintf(b, "text %q\n", c.Value())
		case NodeComment:
			fmt.Fprintf(b, "comment %q\n", c.Value())
		}
	}
	return b.String()
}

// The text of a run for both forms is the text of a plain run, and its document
// the one of a run for the document alone.
func TestOutputAndDocument(t *testing.T) {
	doc := mustParseDocument(t, DocumentRequest{Source: docSource})
	const tree = `<xsl:template match="/"><rep xmlns:r="urn:r" z="&lt;&amp;"><r:a>1<xsl:text/>2 é</r:a><xsl:comment>c</xsl:comment><xsl:copy-of select="//o:item"/><b/><p>x</p></rep></xsl:template>`
	for name, decl := range map[string]string{
		"default":   ``,
		"xml":       `<xsl:output method="xml" omit-xml-declaration="yes"/>`,
		"indent":    `<xsl:output indent="yes" doctype-system="x.dtd" encoding="US-ASCII"/>`,
		"map":       `<xsl:output use-character-maps="m"/><xsl:character-map name="m"><xsl:output-character character="1" string="&lt;one/&gt;"/></xsl:character-map>`,
		"html":      `<xsl:output method="html"/>`,
		"xhtml":     `<xsl:output method="xhtml"/>`,
		"text":      `<xsl:output method="text"/>`,
		"json tree": `<xsl:output method="json" build-tree="yes"/>`,
		"separator": `<xsl:output item-separator="|"/>`,
	} {
		sheet := mustCompileSheet(t, decl+tree)
		plain := sheet.Transform(TransformRequest{Document: doc})
		only := sheet.Transform(TransformRequest{Document: doc, ResultDocument: true})
		if plain.HasErrors() || only.Document == nil {
			t.Fatalf("%s: %v %v", name, plain.Diagnostics, only.Diagnostics)
		}
		var want strings.Builder
		outline(only.Document.Root(), 0, &want)
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() {
				both := sheet.Transform(TransformRequest{Document: doc, OutputAndDocument: true, ResultDocument: i%2 == 0})
				if both.HasErrors() || both.Document == nil {
					t.Errorf("%s: %+v", name, both)
					return
				}
				if both.Output != plain.Output || both.Method != plain.Method || both.Encoding != plain.Encoding {
					t.Errorf("%s: got %s\nwant %s", name, both.Output, plain.Output)
				}
				var got strings.Builder
				outline(both.Document.Root(), 0, &got)
				if got.String() != want.String() {
					t.Errorf("%s: document\n%s\nwant\n%s", name, got.String(), want.String())
				}
				if name == "default" || name == "xml" {
					var ev strings.Builder
					if g, w := nodeEvents(both.Document.Root(), &ev), events(t, both.Output); g != w {
						t.Errorf("%s: the document is\n%s\nthe text\n%s", name, g, w)
					}
				}
			})
		}
		wg.Wait()

		// TransformTo has no use for either field.
		var sb strings.Builder
		if to := sheet.TransformTo(&sb, TransformRequest{Document: doc, OutputAndDocument: true}); to.HasErrors() || to.Document != nil || to.Output != "" || sb.String() != plain.Output {
			t.Errorf("%s: TransformTo %+v", name, to)
		}

		// The limit: the two forms are one result.
		size := int64(len(plain.Output))
		atDoc := int64(1)
		for ; sheet.Transform(TransformRequest{Document: doc, ResultDocument: true, Limits: Limits{MaxOutputBytes: atDoc}}).HasErrors(); atDoc++ {
		}
		for _, l := range []int64{max(size, atDoc) - 1, max(size, atDoc)} {
			got := sheet.Transform(TransformRequest{Document: doc, OutputAndDocument: true, Limits: Limits{MaxOutputBytes: l}})
			if over := l < max(size, atDoc); got.HasErrors() != over || over && (got.Diagnostics[0].Code != "XPDY0130" || got.Document != nil || got.Output != "") {
				t.Errorf("%s: limit %d (text %d, document %d): %+v", name, l, size, atDoc, got)
			}
		}
	}
}

func TestOutputAndDocumentErrors(t *testing.T) {
	doc := mustParseDocument(t, DocumentRequest{Source: docSource})
	for name, c := range map[string]struct {
		body string
		only bool // the text alone can be had
		code string
	}{
		"json":        {`<xsl:output method="json"/><xsl:template match="/"><xsl:sequence select="map{'a':1}"/></xsl:template>`, true, ""},
		"adaptive":    {`<xsl:output method="adaptive"/><xsl:template match="/"><a/></xsl:template>`, true, ""},
		"not markup":  {`<xsl:template match="/"><a><xsl:value-of select="'&lt;b>'" disable-output-escaping="yes"/></a></xsl:template>`, true, ""},
		"no such":     {`<xsl:template match="/"><a><xsl:sequence select="error(xs:QName('o:bad'), 'x')"/></a></xsl:template>`, false, "bad"},
		"attribute":   {`<xsl:template match="/"><xsl:attribute name="a"/></xsl:template>`, false, "XTDE0420"},
		"unencodable": {`<xsl:output encoding="US-ASCII"/><xsl:template match="/"><xsl:comment>é</xsl:comment></xsl:template>`, false, "SERE0008"},
	} {
		sheet := mustCompileSheet(t, c.body)
		if plain := sheet.Transform(TransformRequest{Document: doc}); plain.HasErrors() == c.only {
			t.Errorf("%s: the text: %+v", name, plain)
		}
		got := sheet.Transform(TransformRequest{Document: doc, OutputAndDocument: true})
		if !got.HasErrors() || got.Output != "" || got.Document != nil || c.code != "" && !strings.Contains(got.Diagnostics[0].Code+got.Diagnostics[0].Message, c.code) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// BenchmarkResultForms compares reading a result back from its text with taking
// text and document from one run.
func BenchmarkResultForms(b *testing.B) {
	var src strings.Builder
	src.WriteString("<l>")
	for i := range 300 {
		fmt.Fprintf(&src, `<i n="%d"><a>text %d</a></i>`, i, i)
	}
	src.WriteString("</l>")
	doc, _ := ParseDocument(DocumentRequest{Source: src.String()})
	sheet, _ := Compile(Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:mode on-no-match="shallow-copy"/></xsl:stylesheet>`})
	count := func(d *Document) (n int) {
		for e := range d.Root().Descendants() {
			if e.Is("", "i") {
				n++
			}
		}
		return n
	}
	b.Run("text+encodingxml", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			dec := xml.NewDecoder(strings.NewReader(sheet.Transform(TransformRequest{Document: doc}).Output))
			for {
				if _, err := dec.Token(); err != nil {
					break
				}
			}
		}
	})
	b.Run("text+parse", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _ := ParseDocument(DocumentRequest{Source: sheet.Transform(TransformRequest{Document: doc}).Output})
			count(d)
		}
	})
	b.Run("both", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			count(sheet.Transform(TransformRequest{Document: doc, OutputAndDocument: true}).Document)
		}
	})
	b.Run("text", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			sheet.Transform(TransformRequest{Document: doc})
		}
	})
}
