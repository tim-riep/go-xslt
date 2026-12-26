package xmltree

import (
	"bytes"
	"errors"
	"sort"
	"strings"
	"testing"
)

const xhtmlNS = "http://www.w3.org/1999/xhtml"

func ser(t *testing.T, src string, opts SerializeOptions) string {
	t.Helper()
	doc, err := Parse(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	opts.OmitXMLDeclaration = true
	out := Serialize(doc, opts)
	// The incremental serializer writes the same.
	var b bytes.Buffer
	if err := WriteTo(&b, doc, opts); err != nil || b.String() != out {
		t.Errorf("%s: WriteTo gives %q %v, Serialize %q", src, b.String(), err, out)
	}
	return out
}

// Serialization 3.1 §7.1.1.4 and §7.2: a boolean attribute whose value is its
// name is written as the name alone, on the elements that have it.
func TestHTMLBooleanAttributes(t *testing.T) {
	for attr, elems := range map[string]string{
		"hidden": "p div", "itemscope": "p", "required": "input select textarea", "open": "details dialog",
		"autoplay": "audio video", "controls": "audio video", "loop": "audio video", "muted": "audio video",
		"autofocus": "button input select textarea", "formnovalidate": "button input", "async": "script",
		"novalidate": "form", "reversed": "ol", "default": "track", "scoped": "style", "sortable": "table",
		"typemustmatch": "object", "allowfullscreen": "iframe", "seamless": "iframe",
		"checked": "input", "selected": "option", "disabled": "button",
	} {
		for _, el := range strings.Fields(elems) {
			got := ser(t, "<"+el+" "+attr+"='"+strings.ToUpper(attr)+"' title='"+attr+"'/>", SerializeOptions{Method: "html"})
			if !strings.HasPrefix(got, "<"+el+" "+attr+` title="`+attr+`">`) {
				t.Errorf("%s on %s: %s", attr, el, got)
			}
		}
		if attr == "hidden" || attr == "itemscope" || attr == "checked" || attr == "selected" || attr == "disabled" {
			continue // on every element
		}
		if got := ser(t, "<p "+attr+"='"+attr+"'/>", SerializeOptions{Method: "html"}); got != "<p "+attr+`="`+attr+`"></p>` {
			t.Errorf("%s on p: %s", attr, got)
		}
	}
	if got := ser(t, "<input checked='yes'/>", SerializeOptions{Method: "html"}); got != `<input checked="yes">` {
		t.Errorf("another value: %s", got)
	}
}

// Serialization 3.1 §7.2 and appendix D (background beyond body, lowsrc and dynsrc
// are ours): the attributes whose value is a URI are
// escaped, by the html and the xhtml method, unless escape-uri-attributes is no.
func TestHTMLURIAttributes(t *testing.T) {
	for attr, elems := range map[string]string{
		"href": "a area link base", "src": "script input frame iframe img video audio embed source track", "cite": "blockquote del ins q",
		"action": "form", "background": "body td", "lowsrc": "img", "dynsrc": "img", "archive": "object", "for": "script", "icon": "command",
		"datasrc": "button div input object select span table textarea", "longdesc": "frame iframe img", "usemap": "img input object",
		"codebase": "object applet", "classid": "object", "data": "object", "profile": "head", "formaction": "button input",
		"poster": "video", "name": "a", "manifest": "html",
	} {
		for _, el := range strings.Fields(elems) {
			src := "<" + el + " " + attr + "='é &amp;~' title='é'/>"
			got := ser(t, src, SerializeOptions{Method: "html"})
			if want := "<" + el + " " + attr + `="%C3%A9 &amp;~" title="é">`; !strings.HasPrefix(got, want) {
				t.Errorf("html: %s, want %s", got, want)
			}
			if got := ser(t, src, SerializeOptions{Method: "html", NoEscapeURIAttributes: true}); !strings.Contains(got, attr+`="é &amp;~"`) {
				t.Errorf("escape-uri-attributes=no: %s", got)
			}
			if got := ser(t, strings.Replace(src, " ", " xmlns='"+xhtmlNS+"' ", 1), SerializeOptions{Method: "xhtml"}); !strings.Contains(got, attr+`="%C3%A9 &amp;~" title="é"`) {
				t.Errorf("xhtml: %s", got)
			}
		}
		if got := ser(t, "<p "+attr+"='é'/>", SerializeOptions{Method: "html"}); got != "<p "+attr+`="é"></p>` {
			t.Errorf("%s on p: %s", attr, got)
		}
	}
}

func TestHTMLContentTypeAndDoctype(t *testing.T) {
	x := func(s string) string { return strings.Replace(s, ">", " xmlns='"+xhtmlNS+"'>", 1) }
	const meta = `<meta http-equiv="Content-Type" content="text/html; charset=UTF-8"`
	for _, c := range []struct {
		name, src, want string
		opts            SerializeOptions
	}{
		{"html", "<html><head/></html>", "<html><head>" + meta + "></head></html>", SerializeOptions{Method: "html", IncludeContentType: true}},
		{"no head, no meta", "<html/>", "<html></html>", SerializeOptions{Method: "html", IncludeContentType: true}},
		{"media type and encoding", "<head/>", `<head><meta http-equiv="Content-Type" content="a/b; charset=ISO-8859-1"></head>`,
			SerializeOptions{Method: "html", IncludeContentType: true, MediaType: "a/b", Encoding: "ISO-8859-1"}},
		{"one that is there is corrected", `<head><meta http-equiv=" CONTENT-type " content="x"/><meta name="n"/></head>`,
			`<head><meta http-equiv=" CONTENT-type " content="text/html; charset=UTF-8"><meta name="n"></head>`, SerializeOptions{Method: "html", IncludeContentType: true}},
		{"other children of head", `<head><title>t</title><meta charset="x"/></head>`,
			`<head>` + meta + `><title>t</title><meta charset="x"></head>`, SerializeOptions{Method: "html", IncludeContentType: true}},
		{"xhtml", x("<html><head/></html>"), "<html xmlns=\"" + xhtmlNS + "\"><head>" + meta + " /></head></html>", SerializeOptions{Method: "xhtml", IncludeContentType: true}},
		{"xhtml, head in no namespace", "<html><head/></html>", "<html><head></head></html>", SerializeOptions{Method: "xhtml", IncludeContentType: true}},
		{"html 5", "<HTML/>", "<!DOCTYPE HTML><HTML></HTML>", SerializeOptions{Method: "html", HTMLVersion: "5"}},
		{"html, public identifier", "<x/>", `<!DOCTYPE html PUBLIC "p"><x></x>`, SerializeOptions{Method: "html", HTMLVersion: "4.0", DoctypePublic: "p"}},
	} {
		if got := ser(t, c.src, c.opts); !strings.EqualFold(got, c.want) {
			t.Errorf("%s:\n%s, want\n%s", c.name, got, c.want)
		}
	}
}

func TestHTMLNodes(t *testing.T) {
	// §7.1: a processing instruction ends with ">"; §7.4.2: text of a script
	// is not escaped.
	if got := ser(t, "<p><?a b?><!--c--><script>a&lt;b&amp;c</script>x&#160;&lt;</p>", SerializeOptions{Method: "html"}); got != "<p><?a b><!--c--><script>a<b&c</script>x&nbsp;&lt;</p>" {
		t.Error(got)
	}
	// disable-output-escaping leaves markup alone, not the no-break space.
	raw := NewText("<b>\u00a0")
	raw.SetRaw(true)
	p := NewElement(Name{Local: "p"})
	p.Append(raw)
	for method, want := range map[string]string{"html": "<p><b>&nbsp;</p>", "xml": "<p><b>\u00a0</p>", "xhtml": "<p><b>\u00a0</p>"} {
		if got := Serialize(p, SerializeOptions{Method: method, OmitXMLDeclaration: true}); got != want {
			t.Errorf("%s: %s, want %s", method, got, want)
		}
	}
	// A character map takes the place of the escaping of its characters.

	opts := SerializeOptions{Method: "html", CharacterMap: map[rune]string{'&': "[&]", 'é': "&eacute;"}}
	if got := ser(t, "<p title='é'>é&amp;&lt;</p>", opts); got != `<p title="&eacute;">&eacute;[&]&lt;</p>` {
		t.Error(got)
	}
	opts.Method = "xml"
	if got := ser(t, "<p title='é'>é&amp;&lt;</p>", opts); got != `<p title="&eacute;">&eacute;[&]&lt;</p>` {
		t.Error(got)
	}
	// Indentation stays out of formatted and inline content (§7.4.3).
	if got, want := ser(t, "<div><p/><pre><i/><u/></pre><p><i/></p><ul><li/></ul></div>", SerializeOptions{Method: "html", Indent: true}),
		"<div>\n  <p></p>\n  <pre><i></i><u></u></pre>\n  <p><i></i></p>\n  <ul>\n    <li></li>\n  </ul>\n</div>"; strings.TrimSpace(got) != want {
		t.Errorf("%s\nwant\n%s", got, want)
	}
}

func TestNormalizationForms(t *testing.T) {
	const src = "<a b='e\u0301 ﬁ'>é ﬁ</a>"
	for form, want := range map[string]string{
		"NFC":  "<a b=\"é ﬁ\">é ﬁ</a>",
		"NFD":  "<a b=\"e\u0301 ﬁ\">e\u0301 ﬁ</a>",
		"NFKC": "<a b=\"é fi\">é fi</a>",
		"NFKD": "<a b=\"e\u0301 fi\">e\u0301 fi</a>",
		"none": "<a b=\"e\u0301 ﬁ\">é ﬁ</a>",
	} {
		if got := ser(t, src, SerializeOptions{Method: "xml", NormalizationForm: form}); got != want {
			t.Errorf("%s: %q, want %q", form, got, want)
		}
	}
}

// Namespace declarations: each name keeps its prefix where it can, no prefix is
// declared twice, and only XML 1.1 can take one back (Serialization 3.1 §5.1.9).
func TestNamespaceDeclarations(t *testing.T) {
	el := func(prefix, space, local string, kids ...*Node) *Node {
		n := NewElement(Name{Prefix: prefix, Space: space, Local: local})
		for _, k := range kids {
			n.Append(k)
		}
		return n
	}
	xml := SerializeOptions{Method: "xml", OmitXMLDeclaration: true}
	html5 := SerializeOptions{Method: "html", HTMLVersion: "5"}
	attr := el("", "", "a")
	attr.SetAttr(Name{Space: "urn:1", Local: "k"}, "v")
	attr.SetAttr(Name{Space: "urn:2", Local: "k"}, "v")
	attr.SetAttr(Name{Space: "urn:2", Local: "l"}, "v")
	clash := el("p", "urn:1", "a", el("p", "urn:2", "b", el("p", "urn:1", "c")))
	clash.Children[0].SetAttr(Name{Prefix: "p", Space: "urn:1", Local: "k"}, "v")
	xmlns := el("", "", "a")
	xmlns.AddNS(nsNode("xml", "http://www.w3.org/XML/1998/namespace"))
	xmlns.AddNS(nsNode("p", "urn:1"))
	undecl := el("p", "urn:1", "a", el("", "", "b"))
	undecl.Children[0].AddNS(nsNode("p", ""))
	undecl.Children[0].AddNS(nsNode("q", ""))
	x11 := xml
	x11.XMLVersion, x11.UndeclarePrefixes = "1.1", true
	html := el("h", xhtmlNS, "p", el("s", "http://www.w3.org/2000/svg", "svg"), el("h", xhtmlNS, "b"))
	html.AddNS(nsNode("h", xhtmlNS))
	inner := el("", "", "in")
	outer := el("", "urn:d", "out", inner)
	outer.AddNS(nsNode("p", "urn:p"))
	outer.AddNS(nsNode("h", xhtmlNS))
	inner.AddNS(nsNode("q", "urn:q"))
	wrap := el("", "", "wrap", outer)
	wrap.AddNS(nsNode("p", "urn:other"))
	wrap.AddNS(nsNode("xml", "http://www.w3.org/XML/1998/namespace"))
	for _, c := range []struct {
		name string
		n    *Node
		opts SerializeOptions
		want string
	}{
		{"attributes without prefixes", attr, xml, `<a xmlns:ns="urn:1" ns:k="v" xmlns:ns_0="urn:2" ns_0:k="v" ns_0:l="v"/>`},
		{"one prefix, two namespaces", clash, xml, `<p:a xmlns:p="urn:1"><p_0:b xmlns:p_0="urn:2" p:k="v"><p:c/></p_0:b></p:a>`},
		{"xml is never declared", xmlns, xml, `<a xmlns:p="urn:1"/>`},
		{"no undeclaration in 1.0", undecl, xml, `<p:a xmlns:p="urn:1"><b/></p:a>`},
		{"undeclaration in 1.1", undecl, x11, `<p:a xmlns:p="urn:1"><b xmlns:p=""/></p:a>`},
		{"prefixes of HTML families go (§7.2)", html, html5, `<p xmlns="` + xhtmlNS + `"><svg xmlns="http://www.w3.org/2000/svg"/><b></b></p>`},
		{"inherited declarations", inner, xml, `<in xmlns:q="urn:q" xmlns:p="urn:p" xmlns:h="` + xhtmlNS + `"/>`},
	} {
		got := Serialize(c.n, c.opts)
		if canonNS(got) != canonNS(c.want) {
			t.Errorf("%s:\n%s, want\n%s", c.name, got, c.want)
		}
	}
}

// canonNS puts the parts of every start tag into one order: where a
// declaration stands among the attributes is the serializer's choice.
func canonNS(s string) string {
	tags := strings.Split(s, "<")
	for i, tag := range tags {
		head, tail, _ := strings.Cut(tag, ">")
		empty := strings.HasSuffix(head, "/")
		parts := strings.Fields(strings.TrimSuffix(head, "/"))
		if len(parts) > 1 {
			sort.Strings(parts[1:])
		}
		tags[i] = strings.Join(parts, " ") + map[bool]string{true: "/"}[empty] + ">" + tail
	}
	return strings.Join(tags, "<")
}

// A text node carrying another node stands for that node.
func TestCarriedNodes(t *testing.T) {
	doc, err := Parse("<a>x<b>y</b></a>")
	if err != nil {
		t.Fatal(err)
	}
	carrier := NewText("ignored")
	carrier.SetRealItem(doc.Children[0])
	if got := carrier.StringValue(); got != "xy" {
		t.Errorf("string value %q", got)
	}
	r := NewElement(Name{Local: "r"})
	r.Append(NewText("1"))
	r.Append(carrier)
	if got := r.StringValue(); got != "1xy" {
		t.Errorf("string value of the parent %q", got)
	}
	if got := Serialize(r, SerializeOptions{Method: "xml", OmitXMLDeclaration: true}); got != "<r>1<a>x<b>y</b></a></r>" {
		t.Error(got)
	}
	for _, indent := range []bool{false, true} {
		in := &Node{Kind: KindDocument}
		for _, c := range []string{"p", "q"} {
			in.Append(NewElement(Name{Local: c}))
		}
		c := NewText("")
		c.SetRealItem(in)
		r := NewElement(Name{Local: "r"})
		r.Append(c)
		if got := strings.Join(strings.Fields(Serialize(r, SerializeOptions{Method: "xml", OmitXMLDeclaration: true, Indent: indent})), ""); got != "<r><p/><q/></r>" {
			t.Errorf("a carried document, indent %v: %s", indent, got)
		}
	}
}

// Results longer than the output buffer: every way out of a tag flushes it.
func TestLongResults(t *testing.T) {
	pad := strings.Repeat("x", outFlushSize/3)
	for _, src := range []string{
		"<a>" + strings.Repeat("<b>"+pad+"</b>", 9) + "</a>",
		"<a>" + strings.Repeat("<b k='"+pad+"'/>", 9) + "</a>",
		"<a>" + strings.Repeat("<b k='"+pad+"'><c/></b>", 9) + "</a>",
		"<a>" + strings.Repeat(pad+"<b/>&lt;", 9) + "</a>",
		"<a>" + strings.Repeat("<p:b xmlns:p='u' p:k='"+pad+"'></p:b>", 9) + "</a>",
	} {
		want := ser(t, src, SerializeOptions{Method: "xml"})
		doc, _ := Parse(want)
		again, _ := Parse(src)
		if doc == nil || doc.StringValue() != again.StringValue() || strings.Count(want, pad) != 9 {
			t.Errorf("a long result lost something: %.60s", src)
		}
		for _, m := range []string{"html", "xhtml"} {
			if got := ser(t, src, SerializeOptions{Method: m}); strings.Count(got, pad) != 9 {
				t.Errorf("%s: a long result lost something: %.60s", m, src)
			}
		}
	}
}

type failAfter struct{ n int }

func (f *failAfter) Write(p []byte) (int, error) {
	if f.n -= len(p); f.n < 0 {
		return 0, errors.New("full")
	}
	return len(p), nil
}

func TestChunkWriterStates(t *testing.T) {
	build := func() (*Node, *Node) {
		root, a := &Node{Kind: KindDocument}, NewElement(Name{Local: "a"})
		root.Append(a)
		return root, a
	}
	add := func(p *Node, s string) *Node {
		n := NewElement(Name{Local: s})
		n.Append(NewText(s))
		p.Append(n)
		return n
	}
	for _, method := range []string{"", "text"} {
		var b bytes.Buffer
		w := NewChunkWriter(&b, SerializeOptions{Method: method, OmitXMLDeclaration: true, ByteOrderMark: true})
		ended := 0
		w.End = func() error { ended++; return nil }
		w.Every = 1
		w.Sync() // nothing is attached yet
		root, a := build()
		w.Attach(root)
		for _, s := range []string{"p", "q", "r"} {
			add(a, s)
			w.Tick()
		}
		root.Append(NewText("end"))
		w.Tick() // a has a following sibling: it is finished
		if err := w.Finish(); err != nil || ended != 1 {
			t.Errorf("%q: %v, End called %d times", method, err, ended)
		}
		want := "\ufeff<a><p>p</p><q>q</q><r>r</r></a>end"
		if method == "text" {
			want = "\ufeffpqrend"
		}
		if b.String() != want {
			t.Errorf("%q: %s, want %s", method, b.String(), want)
		}
		if len(root.Children) != 0 {
			t.Errorf("%q: the tree still holds what was written", method)
		}
	}

	bad := errors.New("bad node")
	for _, method := range []string{"xml", "text"} {
		w := NewChunkWriter(&bytes.Buffer{}, SerializeOptions{Method: method})
		w.Validate = func(*Node) error { return bad }
		root, a := build()
		add(a, "p").Append(NewText("\x01"))
		add(a, "q")
		w.Attach(root)
		w.Sync()
		w.Sync()
		if err := w.Finish(); err != bad {
			t.Errorf("%s: a refused node gives %v", method, err)
		}
	}
	w := NewChunkWriter(&bytes.Buffer{}, SerializeOptions{Method: "xml"})
	root, a := build()
	add(a, "p")
	w.Attach(root)
	w.Sync()
	root.Children = nil
	w.Sync()
	if err := w.Finish(); err == nil || !strings.Contains(err.Error(), "lost track") {
		t.Errorf("a tree changed under the writer: %v", err)
	}

	// An error of the writer or of End is reported, the first one only.
	for n, want := range map[int]string{0: "full", 1 << 20: "late"} {
		w := NewChunkWriter(&failAfter{n}, SerializeOptions{Method: "xml"})
		w.End = func() error { return errors.New("late") }
		root, _ := build()
		w.Attach(root)
		if err := w.Finish(); err == nil || err.Error() != want {
			t.Errorf("room for %d bytes: %v, want %s", n, err, want)
		}
	}
	for opts, want := range map[*SerializeOptions]bool{
		{Method: "xml"}: true, {Method: "text"}: true, {Method: "text", NormalizationForm: "NFC"}: false,
		{Method: "html"}: false, {Method: "xml", Indent: true}: false, {Method: "xml", DoctypeSystem: "s"}: false,
	} {
		if CanChunk(*opts) != want {
			t.Errorf("CanChunk(%+v) = %v", *opts, !want)
		}
	}
}

func nsNode(prefix, uri string) *Node {
	return &Node{Kind: KindNamespace, NameRef: &Name{Local: prefix}, Value: uri}
}
