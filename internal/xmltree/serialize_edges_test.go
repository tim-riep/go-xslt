package xmltree

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestDoctypes(t *testing.T) {
	doc := func(kids ...*Node) *Node {
		d := &Node{Kind: KindDocument}
		for _, k := range kids {
			d.Append(k)
		}
		return d
	}
	el := func(prefix, space, local string) *Node {
		return NewElement(Name{Prefix: prefix, Space: space, Local: local})
	}
	for _, c := range []struct {
		name string
		n    *Node
		opts SerializeOptions
		want string
	}{
		// Serialization 3.1 §5.1.7: the name of the DOCTYPE is the element's.
		{"xml with a prefix", doc(el("p", "u", "a")), SerializeOptions{Method: "xml", DoctypeSystem: "s"}, `<!DOCTYPE p:a SYSTEM "s">`},
		{"xhtml 5 without its prefix", doc(el("h", xhtmlNS, "html")), SerializeOptions{Method: "xhtml", HTMLVersion: "5", DoctypeSystem: "s"}, `<!DOCTYPE html SYSTEM "s">`},
		// §7.4.6: none when text other than white space comes first.
		{"html 5", doc(NewText(" "), el("", "", "html")), SerializeOptions{Method: "html", HTMLVersion: "5"}, "<!DOCTYPE html>"},
		{"html 5 after text", doc(NewText("x"), el("", "", "html")), SerializeOptions{Method: "html", HTMLVersion: "5"}, ""},
		{"html 5 after an item separator", doc(NewText(""), el("", "", "html")), SerializeOptions{Method: "html", HTMLVersion: "5", SeparateItems: true, ItemSeparator: "-"}, ""},
	} {
		c.opts.OmitXMLDeclaration = true
		got := Serialize(c.n, c.opts)
		if c.want == "" && strings.Contains(got, "DOCTYPE") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestDefaultNamespaceDeclarations(t *testing.T) {
	el := func(prefix, space, local string, kids ...*Node) *Node {
		n := NewElement(Name{Prefix: prefix, Space: space, Local: local})
		for _, k := range kids {
			n.Append(k)
		}
		return n
	}
	xml := SerializeOptions{Method: "xml", OmitXMLDeclaration: true}
	// The name of an element says what its default namespace is, whatever its
	// namespace nodes say.
	foreign := el("", "", "a", el("", "urn:2", "b"))
	foreign.AddNS(nsNode("", "urn:1"))
	foreign.Children[0].AddNS(nsNode("", "urn:3"))
	// A declaration in scope is not repeated.
	again := el("p", "urn:p", "a", el("p", "urn:p", "b"))
	again.AddNS(nsNode("p", "urn:p"))
	again.Children[0].AddNS(nsNode("p", "urn:p"))
	// inherit-namespaces="no": the default namespace ends at the element.
	barrier := func(own string) *Node {
		b := el("p", "urn:p", "b", el("", "", "c"))
		b.SetNSBarrier(true)
		if own != "" {
			b.AddNS(nsNode("", own))
		}
		a := el("", "urn:d", "a", b)
		a.AddNS(nsNode("p", "urn:p"))
		return a
	}
	// Taken out of its tree, an element keeps what it inherits.
	inner := el("", "", "c")
	outer := el("", "urn:d", "a", el("p", "urn:p", "b", inner))
	outer.AddNS(nsNode("", "urn:d"), nsNode("q", "urn:q"), nsNode("xml", xmlNS), nsNode("h", xhtmlNS))
	outer.Children[0].AddNS(nsNode("p", "urn:p"), nsNode("q", "urn:q2"))
	for _, c := range []struct {
		name string
		n    *Node
		opts SerializeOptions
		want string
	}{
		{"the name decides", foreign, xml, `<a><b xmlns="urn:2"/></a>`},
		{"declared once", again, xml, `<p:a xmlns:p="urn:p"><p:b/></p:a>`},
		{"undeclared at the barrier", barrier(""), xml, `<a xmlns="urn:d" xmlns:p="urn:p"><p:b xmlns=""><c/></p:b></a>`},
		{"declared again below it", barrier("urn:e"), xml, `<a xmlns="urn:d" xmlns:p="urn:p"><p:b xmlns="urn:e"><c xmlns=""/></p:b></a>`},
		{"inherited", inner, xml, `<c xmlns:p="urn:p" xmlns:q="urn:q2" xmlns:h="` + xhtmlNS + `"/>`},
		{"inherited in html 5", inner, SerializeOptions{Method: "html", HTMLVersion: "5"}, `<c xmlns:p="urn:p" xmlns:q="urn:q2"></c>`},
	} {
		if got := Serialize(c.n, c.opts); canonNS(got) != canonNS(c.want) {
			t.Errorf("%s:\n%s, want\n%s", c.name, got, c.want)
		}
	}
}

func TestEncodingsOfMarkup(t *testing.T) {
	for _, c := range []struct {
		name, src, want string
		opts            SerializeOptions
	}{
		// §5.1.3, §7.4.3: what the encoding lacks is a character reference.
		{"references", "<a k='é€'>é€</a>", `<a k="é&#8364;">é&#8364;</a>`, SerializeOptions{Method: "xml", Encoding: "ISO-8859-1"}},
		{"references in html", "<a k='é€'>é€</a>", `<a k="é&#8364;">é&#8364;</a>`, SerializeOptions{Method: "html", Encoding: "ISO-8859-1"}},
		{"nothing to replace", "<a k='é'>é</a>", `<a k="é">é</a>`, SerializeOptions{Method: "xml", Encoding: "ISO-8859-1", CharacterMap: map[rune]string{'x': "y"}}},
		// §7.3: script and style, their attributes too, are not escaped.
		{"script", "<script><a k='&lt;&amp;'>&lt;</a></script>", `<script><a k="<&"><</a></script>`, SerializeOptions{Method: "html"}},
		// Appendix D: only what is no printable ASCII character is escaped.
		{"URI", "<a href='a b%20c'/>", `<a href="a b%20c"></a>`, SerializeOptions{Method: "html", CharacterMap: map[rune]string{'x': "y"}}},
		{"URI, escaped", "<a href='é'/>", `<a href="%C3%A9"></a>`, SerializeOptions{Method: "html", CharacterMap: map[rune]string{'x': "y"}}},
		// §5.1.4: no white space is added in the elements named.
		{"suppress-indentation", "<a><b><c/></b><d><c/></d></a>", "<a>\n  <b><c/></b>\n  <d>\n    <c/>\n  </d>\n</a>",
			SerializeOptions{Method: "xml", Indent: true, SuppressIndentation: []Name{{Local: "b"}}}},
	} {
		if got := strings.TrimSpace(ser(t, c.src, c.opts)); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	// XML 1.1 writes a control character as a reference (XML 1.1 §2.2).
	a := NewElement(Name{Local: "a"})
	a.SetAttr(Name{Local: "k"}, "x\x01")
	a.Append(NewText("\x02y"))
	if got := Serialize(a, SerializeOptions{Method: "xml", XMLVersion: "1.1", OmitXMLDeclaration: true}); got != `<a k="x&#1;">&#2;y</a>` {
		t.Error(got)
	}
	for in, want := range map[[2]string]string{{"aé€", "ISO-8859-1"}: "aé?", {"aé€", "US-ASCII"}: "a??", {"aé€", ""}: "aé€"} {
		if got := ReplaceUnencodable(in[0], in[1]); got != want {
			t.Errorf("%q in %s: %q, want %q", in[0], in[1], got, want)
		}
	}
}

// Encodings that cannot carry markup as it is written, or that Unicode has
// withdrawn, are not offered.
func TestEncodingsNotSupported(t *testing.T) {
	for name, want := range map[string]bool{"IBM037": false, "UTF-7": false, "UTF-32": false, "IBM850": true, "EUC-JP": true, "none": false} {
		if got := OutputEncodingSupported(name); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	// A character cut off at the end is written as it came, and its error seen.
	var b bytes.Buffer
	w := NewOutputWriter(&b, "", true)
	io.WriteString(w, "a\xe2\x82")
	if err := w.Close(); err != nil || b.String() != "a\xe2\x82" {
		t.Errorf("%q %v", b.String(), err)
	}
	w = NewOutputWriter(&failAfter{1}, "", true)
	if _, err := io.WriteString(w, "a\xe2"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err == nil {
		t.Error("the error of the last write is lost")
	}
}
