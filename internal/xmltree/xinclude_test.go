package xmltree

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// included is the document src, standing in the directory /d of a file system with the
// given files, after its inclusions, without the declaration of xi; or the error.
func included(files map[string]string, src string) (*Node, string) {
	m := fstest.MapFS{}
	for name, text := range files {
		m[name] = &fstest.MapFile{Data: []byte(text)}
	}
	g := fsaccess.New("/").WithFileSystem(m).WithXInclude()
	doc, err := ParseLenient11WithBaseFS(src, "/d", g)
	if err == nil {
		err = Include(doc, src, "file:///d/main.xml", "", g)
	}
	if err != nil {
		return nil, "error: " + err.Error()
	}
	out := Serialize(doc, SerializeOptions{Method: "xml", OmitXMLDeclaration: true})
	return doc, strings.ReplaceAll(out, ` xmlns:xi="`+xiNS+`"`, "")
}

func TestXInclude(t *testing.T) {
	files := map[string]string{
		"d/a.xml":         `<?xml version="1.0"?><!--c--><a><b>1</b></a><?p i?>`,
		"d/t.txt":         "x < y & z\n",
		"d/latin.txt":     "gr\xfc\xdfe",
		"d/nul.txt":       "a\x01b",
		"d/bad.xml":       "<a><b></a>",
		"d/empty.xml":     "",
		"d/sub/chain.xml": `<c xmlns:xi="` + xiNS + `"><xi:include href="leaf.xml"/><xi:include href="../a.xml"/></c>`,
		"d/sub/leaf.xml":  `<leaf/>`,
		"d/based.xml":     `<a xml:base="other/"><b/></a>`,
		"d/lang.xml":      `<a xml:lang="de"><b/><c xml:lang="fr"/></a>`,
		"d/nolang.xml":    `<a><b/></a>`,
		"d/ids.xml":       `<!DOCTYPE r [<!ATTLIST s k ID #IMPLIED>]><r xmlns:q="urn:q" xmlns="urn:d"><s k="one" q:z="1"><u/></s><s xml:id="two">2</s></r>`,
		"d/loop1.xml":     `<l xmlns:xi="` + xiNS + `"><xi:include href="loop2.xml"/></l>`,
		"d/loop2.xml":     `<l xmlns:xi="` + xiNS + `"><xi:include href="loop1.xml"/></l>`,
		"d/back.xml":      `<l xmlns:xi="` + xiNS + `"><xi:include href="main.xml" parse="text"/></l>`,
		"d/back2.xml":     `<l xmlns:xi="` + xiNS + `"><xi:include href="main.xml" xpointer="here"/></l>`,
		"d/main.xml":      `<m><n xml:id="here"/></m>`,
		"d/inner.xml":     `<l xmlns:xi="` + xiNS + `"><xi:include href="none.xml"/></l>`,
		"d/a b.xml":       `<space/>`,
		"d/decl.xml":      "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><\xfc/>",
		"d/enc.xml":       `<?xml version="1.0" encoding="x-none"?><a>` + "\xfc</a>",
		"d/ent.xml":       `<!DOCTYPE e [<!NOTATION n SYSTEM "n"><!ENTITY pic SYSTEM "p.gif" NDATA n><!ENTITY g "G">]><e>&g;</e>`,
	}
	const from = `xml:base="file:///d/`
	for _, c := range []struct{ name, in, want string }{
		{"document", `<xi:include href="a.xml"/>`, `<!--c--><a ` + from + `a.xml"><b>1</b></a><?p i?>`},
		{"parse=xml", `<xi:include href="a.xml" parse="xml"/>`, `<!--c--><a ` + from + `a.xml"><b>1</b></a><?p i?>`},
		{"unknown attributes are ignored", `<xi:include href="a.xml" x="1" y:z="2" xmlns:y="y"><other/></xi:include>`, `<!--c--><a ` + from + `a.xml"><b>1</b></a><?p i?>`},
		{"text", `1<xi:include href="t.txt" parse="text"/>2`, "1x &lt; y &amp; z\n2"},
		{"two texts", `<xi:include href="t.txt" parse="text"/><xi:include href="t.txt" parse="text"/>`, "x &lt; y &amp; z\nx &lt; y &amp; z\n"},
		{"encoding", `<xi:include href="latin.txt" parse="text" encoding="ISO-8859-1"/>`, "grüße"},
		{"encoding of the declaration", `<xi:include href="decl.xml" parse="text" encoding="utf-8"/>`, "&lt;?xml version=\"1.0\" encoding=\"ISO-8859-1\"?&gt;&lt;ü/&gt;"},
		{"wrong encoding", `<xi:include href="latin.txt" parse="text"><xi:fallback>f</xi:fallback></xi:include>`, "error: octets"},
		{"unknown encoding of a document", `<xi:include href="enc.xml"><xi:fallback>f</xi:fallback></xi:include>`, "f"},
		{"unknown encoding", `<xi:include href="t.txt" parse="text" encoding="none"><xi:fallback>f</xi:fallback></xi:include>`, "f"},
		{"escaped name", `<xi:include href="a%20b.xml"/>`, `<space ` + from + `a%20b.xml"/>`},
		{"nested", `<xi:include href="sub/chain.xml"/>`, `<c ` + from + `sub/chain.xml"><leaf ` + from + `sub/leaf.xml"/><!--c--><a ` + from + `a.xml"><b>1</b></a><?p i?></c>`},
		{"xml:base decides", `<s xml:base="sub/"><xi:include href="leaf.xml"/></s>`, `<s xml:base="sub/"><leaf ` + from + `sub/leaf.xml"/></s>`},
		{"xml:base of the include", `<xi:include xml:base="sub/" href="leaf.xml"/>`, `<leaf ` + from + `sub/leaf.xml"/>`},
		{"xml:base is replaced", `<xi:include href="based.xml"/>`, `<a ` + from + `other/"><b/></a>`},
		{"xml:lang stays", `<w xml:lang="en"><xi:include href="lang.xml"/></w>`, `<w xml:lang="en"><a xml:lang="de" ` + from + `lang.xml"><b/><c xml:lang="fr"/></a></w>`},
		{"xml:lang is none", `<w xml:lang="en"><xi:include href="nolang.xml"/></w>`, `<w xml:lang="en"><a ` + from + `nolang.xml" xml:lang=""><b/></a></w>`},
		{"xml:lang of an ancestor", `<w xml:lang="en"><xi:include href="lang.xml" xpointer="element(/1/1)"/></w>`, `<w xml:lang="en"><b ` + from + `lang.xml" xml:lang="de"/></w>`},
		{"xml:lang is the same", `<w xml:lang="DE"><xi:include href="lang.xml" xpointer="element(/1/1)"/></w>`, `<w xml:lang="DE"><b ` + from + `lang.xml"/></w>`},
		{"ID of the DTD", `<xi:include href="ids.xml" xpointer="one"/>`, `<s xmlns="urn:d" xmlns:q="urn:q" k="one" q:z="1" ` + from + `ids.xml"><u/></s>`},
		{"xml:id", `<xi:include href="ids.xml" xpointer="two"/>`, `<s xmlns="urn:d" xmlns:q="urn:q" xml:id="two" ` + from + `ids.xml">2</s>`},
		{"element()", `<xi:include href="ids.xml" xpointer="element(one/1)"/>`, `<u xmlns="urn:d" xmlns:q="urn:q" ` + from + `ids.xml"/>`},
		{"several parts", `<xi:include href="ids.xml" xpointer="xmlns(d=urn:d) xpointer(id('one')/d:u[(1)]) element(none) element(/1/2)"/>`, `<s xmlns="urn:d" xmlns:q="urn:q" xml:id="two" ` + from + `ids.xml">2</s>`},
		{"this document", `<k xml:id="k">1</k><xi:include xpointer="k"/>`, `<k xml:id="k">1</k><k xml:id="k">1</k>`},
		{"this document by its name", `<k xml:id="k">1</k><xi:include href="main.xml" xpointer="k"/>`, `<k xml:id="k">1</k><k xml:id="k">1</k>`},
		{"this document, with inclusions", `<k xml:id="k"><xi:include href="sub/leaf.xml"/></k><xi:include xpointer="k"/>`, `<k xml:id="k"><leaf ` + from + `sub/leaf.xml"/></k><k xml:id="k"><leaf ` + from + `sub/leaf.xml"/></k>`},
		{"this document as text", `<xi:include href="back.xml"/>`, `<l ` + from + `back.xml">$SELF</l>`},
		// (§4.2: that one is included with its own inclusions, this one among them.)
		{"part of the one that includes", `<n xml:id="here"/><xi:include href="back2.xml"/>`, `error: includes itself`},
		{"fallback", `<xi:include href="none.xml"><!--x--><xi:fallback>no <b/></xi:fallback></xi:include>`, `no <b/>`},
		{"empty fallback", `a<xi:include href="none.xml"><xi:fallback/></xi:include>b`, `ab`},
		{"fallback includes", `<xi:include href="none.xml"><xi:fallback><xi:include href="none2.xml"><xi:fallback><x><xi:include href="sub/leaf.xml"/></x></xi:fallback></xi:include></xi:fallback></xi:include>`, `<x><leaf ` + from + `sub/leaf.xml"/></x>`},
		{"fallback for a pointer", `<xi:include href="ids.xml" xpointer="three"><xi:fallback>f</xi:fallback></xi:include>`, `f`},
		{"fallback for a child that is not there", `<xi:include href="ids.xml" xpointer="element(/1/3)"><xi:fallback>f</xi:fallback></xi:include>`, `f`},
		{"fallback for a wrong pointer", `<xi:include href="ids.xml" xpointer="element(/0)"><xi:fallback>f</xi:fallback></xi:include>`, `f`},
		{"fallback for a pointer that is none", `<xi:include href="ids.xml" xpointer="a("><xi:fallback>f</xi:fallback></xi:include>`, `f`},
		{"fallback with xml:base", `<xi:include xml:base="sub/" href="none.xml"><xi:fallback><b/></xi:fallback></xi:include>`, `<b ` + from + `sub/"/>`},
		{"unused fallback is not looked at", `<xi:include href="sub/leaf.xml"><xi:fallback><xi:include href="none.xml"/></xi:fallback></xi:include>`, `<leaf ` + from + `sub/leaf.xml"/>`},
		{"entities", `<xi:include href="ent.xml"/>`, `<e ` + from + `ent.xml">G</e>`},
		{"an element of xi that is nothing", `<xi:other><xi:include href="sub/leaf.xml"/></xi:other>`, `<xi:other><leaf ` + from + `sub/leaf.xml"/></xi:other>`},
		{"another namespace", `<include href="a.xml"/>`, `<include href="a.xml"/>`},

		{"missing", `<xi:include href="none.xml"/>`, `error: XInclude: "none.xml" cannot be included, and there is no fallback: no such file`},
		{"missing further down", `<xi:include href="inner.xml"><xi:fallback>f</xi:fallback></xi:include>`, `error: inner.xml (line 1,`},
		{"not well-formed", `<xi:include href="bad.xml"><xi:fallback>f</xi:fallback></xi:include>`, `error: bad.xml (line 1,`},
		{"empty", `<xi:include href="empty.xml"><xi:fallback>f</xi:fallback></xi:include>`, `error: no root element`},
		{"no XML character", `<xi:include href="nul.txt" parse="text"><xi:fallback>f</xi:fallback></xi:include>`, `error: #x1`},
		{"loop", `<xi:include href="loop1.xml"/>`, `error: includes itself`},
		{"itself", `<xi:include href="main.xml"/>`, `error: includes itself`},
		{"itself, by nothing", `<xi:include href=""/>`, `error: includes itself`},
		{"its own ancestor", `<k xml:id="k"><xi:include xpointer="k"/></k>`, `error: includes itself`},
		{"fragment", `<xi:include href="a.xml#b"/>`, `error: fragment`},
		{"parse", `<xi:include href="a.xml" parse="html"/>`, `error: parse is "html"`},
		{"nothing", `<xi:include/>`, `error: needs href or xpointer`},
		{"text of nothing", `<xi:include parse="text"/>`, `error: needs href or xpointer`},
		{"pointer into text", `<xi:include href="t.txt" parse="text" xpointer="a"/>`, `error: xpointer is not allowed`},
		{"two fallbacks", `<xi:include href="a.xml"><xi:fallback/><xi:fallback/></xi:include>`, `error: one fallback`},
		{"include in include", `<xi:include href="a.xml"><xi:include href="a.xml"/></xi:include>`, `error: xi:include is not allowed in an include`},
		{"other in include", `<xi:include href="a.xml"><xi:x/></xi:include>`, `error: xi:x is not allowed in an include`},
		{"fallback alone", `<xi:fallback/>`, `error: outside an include`},
		{"accept", `<xi:include href="a.xml" accept="text/ä"/>`, `error: accept has a character`},
	} {
		src := `<d xmlns:xi="` + xiNS + `">` + c.in + `</d>`
		files["d/main.xml"] = src
		_, got := included(files, src)
		if text, isErr := strings.CutPrefix(c.want, "error: "); isErr {
			if !strings.HasPrefix(got, "error: ") || !strings.Contains(got, text) {
				t.Errorf("%s: %s, want an error with %q", c.name, got, text)
			}
			continue
		}
		want := "<d>" + strings.Replace(c.want, "$SELF", escText(strings.Replace(src, ` xmlns:xi="`+xiNS+`"`, "", 1)), 1) + "</d>"
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, want)
		}
	}
}

func escText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// What takes the place of the document element is one element (§4.5).
func TestXIncludeDocumentElement(t *testing.T) {
	files := map[string]string{"d/a.xml": `<!--c--><a/>`, "d/t.txt": "t"}
	for in, want := range map[string]string{
		`href="a.xml"/>`:                                            `<!--c--><a xml:base="file:///d/a.xml"/>`,
		`href="t.txt" parse="text"/>`:                               `error: text takes the place`,
		`href="n"><xi:fallback/></xi:include>`:                      `error: 0 elements`,
		`href="n"><xi:fallback><a/><b/></xi:fallback></xi:include>`: `error: 2 elements`,
		`href="n"><xi:fallback><a/></xi:fallback></xi:include>`:     `<a/>`,
	} {
		_, got := included(files, `<xi:include xmlns:xi="`+xiNS+`" `+in)
		if text, isErr := strings.CutPrefix(want, "error: "); isErr {
			if !strings.Contains(got, "error") || !strings.Contains(got, text) {
				t.Errorf("%s: %s", in, got)
			}
		} else if got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// The tree that comes out is one like any other: numbered in document order, every node
// below its parent, no two text nodes side by side.
func TestXIncludeTree(t *testing.T) {
	files := map[string]string{
		"d/a.xml": `<!DOCTYPE a [<!NOTATION n SYSTEM "n"><!ENTITY pic SYSTEM "p.gif" NDATA n>]><a xmlns:xsi="` + XSINS + `" xsi:nil="true">x<b/>y</a>`,
		"d/t.txt": "t",
	}
	doc, got := included(files, `<d xmlns:xi="`+xiNS+`">1<xi:include href="t.txt" parse="text"/>2<xi:include href="a.xml"/><xi:include href="a.xml" xpointer="element(/1/1)"/>3</d>`)
	if doc == nil {
		t.Fatal(got)
	}
	if doc.BindsNoXSI() || doc.Unparsed()["pic"].SystemID == "" {
		t.Error("the document does not know what was included")
	}
	last := -1
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.Order() <= last || n.Root() != doc {
			t.Errorf("%s: order %d after %d, root %p", n.QName(), n.Order(), last, n.Root())
		}
		last = n.Order()
		for _, a := range n.Attrs {
			if a.Parent != n || a.Order() <= last {
				t.Errorf("attribute %s out of place", a.QName())
			}
			last = a.Order()
		}
		for i, c := range n.Children {
			if c.Parent != n || i > 0 && c.Kind == KindText && n.Children[i-1].Kind == KindText {
				t.Errorf("child %d of %s out of place", i, n.QName())
			}
			walk(c)
		}
	}
	walk(doc)
}

// Off, xi:include is an element like any other; without inclusions nothing is changed.
func TestXIncludeOff(t *testing.T) {
	src := `<d xmlns:xi="` + xiNS + `"><xi:include href="a.xml"/></d>`
	doc, _ := ParseLenient11WithBaseFS(src, "/d", nil)
	if err := Include(doc, src, "file:///d/main.xml", "", nil); err != nil || len(doc.Children[0].Children) != 1 || doc.Children[0].Children[0].Local() != "include" {
		t.Errorf("%v %s", err, Serialize(doc, SerializeOptions{Method: "xml"}))
	}
}

// A document without a URI: only what has a place of its own can be included.
func TestXIncludeNoBase(t *testing.T) {
	g := fsaccess.New("/").WithFileSystem(fstest.MapFS{"a.xml": {Data: []byte("<a/>")}}).WithXInclude()
	for href, want := range map[string]string{"a.xml": "<d>f</d>", "file:///a.xml": `<d><a xml:base="file:///a.xml"/></d>`, "http://x/a.xml": "<d>f</d>"} {
		src := `<d xmlns:xi="` + xiNS + `"><xi:include href="` + href + `"><xi:fallback>f</xi:fallback></xi:include></d>`
		doc, _ := ParseLenient11WithBaseFS(src, "", g)
		err := Include(doc, src, "", "", g)
		if got := strings.ReplaceAll(Serialize(doc, SerializeOptions{Method: "xml", OmitXMLDeclaration: true}), ` xmlns:xi="`+xiNS+`"`, ""); err != nil || got != want {
			t.Errorf("%s: %s %v", href, got, err)
		}
	}
}

// An error has the place of the include element it is about, in the document itself.
func TestXIncludeErrorPlace(t *testing.T) {
	src := "<d xmlns:xi=\"" + xiNS + "\">\n  <xi:include href=\"none.xml\"/></d>"
	g := fsaccess.New("/").WithFileSystem(fstest.MapFS{}).WithXInclude()
	doc, _ := ParseLenient11WithBaseFS(src, "/", g)
	err, ok := Include(doc, src, "file:///main.xml", "", g).(*ParseError)
	if !ok || err.Line != 2 || err.Col != 3 {
		t.Errorf("%+v", err)
	}
}

// Few inclusions can make a document of any size: each of these names the next one twice.
func TestXIncludeIsBounded(t *testing.T) {
	files := map[string]string{}
	const n = 40
	for i := range n {
		files[fmt.Sprintf("d/f%d.xml", i)] = fmt.Sprintf(`<x xmlns:xi="%s"><xi:include href="f%d.xml"/><xi:include href="f%d.xml"/></x>`, xiNS, i+1, i+1)
	}
	files[fmt.Sprintf("d/f%d.xml", n)] = "<y/>"
	if _, got := included(files, files["d/f0.xml"]); !strings.Contains(got, "expand the document") {
		t.Errorf("%.200s", got)
	}
	// And a long chain is refused at some length.
	files = map[string]string{}
	for i := range maxIncludes + 10 {
		files[fmt.Sprintf("d/f%d.xml", i)] = fmt.Sprintf(`<x xmlns:xi="%s"><xi:include href="f%d.xml"/></x>`, xiNS, i+1)
	}
	if _, got := included(files, files["d/f0.xml"]); !strings.Contains(got, "within each other") {
		t.Errorf("%.200s", got)
	}
	// Entities of a document included again and again.
	files = map[string]string{"d/e.xml": `<!DOCTYPE e [<!ENTITY a "` + strings.Repeat("x", 1000) + `"><!ENTITY b "` + strings.Repeat("&a;", 1000) + `">]><e>&b;</e>`}
	if _, got := included(files, `<d xmlns:xi="`+xiNS+`">`+strings.Repeat(`<xi:include href="e.xml"/>`, 100)+`</d>`); !strings.Contains(got, "expand") {
		t.Errorf("%.200s", got)
	}
}
