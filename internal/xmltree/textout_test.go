package xmltree

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// A text gathered in pieces that serve the next one (textOut) is the text written
// straight to a writer, whatever its length and whatever was written before.
func TestSerializeInPiecesMatchesWriteTo(t *testing.T) {
	text := func(n int) string { return strings.Repeat("a&\u00e4", n/4+1)[:n] }
	var docs []*Node
	for i, n := range []int{0, 1, 5, 2000, 2047, 2048, 2049, textPiece - 20, textPiece, textPiece + 1, 3*textPiece + 77, 70 * textPiece, 3} {
		s := strings.ToValidUTF8(text(n), "")
		doc := &Node{Kind: KindDocument}
		el, attr := NewElementFor(&Name{Space: fmt.Sprint("urn:", i%3), Local: "e", Prefix: "p"}, i%8, i%2 == 0)
		el.AddNS(&Node{Kind: KindNamespace, NameRef: &Name{Local: "p"}, Value: fmt.Sprint("urn:", i%3), Parent: el})
		for k := range i % 8 {
			a := NewAttributeIn(attr, k, &Name{Local: fmt.Sprint("a", k)}, fmt.Sprint(i, "<", k))
			a.Parent = el
			el.Attrs = append(el.Attrs, a)
		}
		doc.Append(el)
		if s != "" {
			el.Append(NewText(s))
		}
		for k := range i {
			c := NewElement(Name{Space: fmt.Sprint("urn:", i%3), Local: []string{"x", "y", "zz"}[k%3], Prefix: "p"})
			el.Append(c)
		}
		if len(el.Attrs) != i%8 || el.Kind != KindElement || el.Local() != "e" {
			t.Fatalf("element %d: %d attributes", i, len(el.Attrs))
		}
		docs = append(docs, doc)
	}
	for _, method := range []string{"xml", "html", "text", "xhtml"} {
		opts := SerializeOptions{Method: method, Encoding: "UTF-8"}
		for round := range 2 {
			for i, d := range docs {
				var b bytes.Buffer
				if err := WriteTo(&b, d, opts); err != nil {
					t.Fatal(err)
				}
				if got := Serialize(d, opts); got != b.String() {
					t.Fatalf("%s, round %d, document %d: %d bytes, want %d", method, round, i, len(got), b.Len())
				}
			}
		}
	}
	if s := Serialize(docs[4], SerializeOptions{Method: "xml", OmitXMLDeclaration: true}); !strings.HasPrefix(s, `<p:e xmlns:p="urn:1" a0="4&lt;0" a1="4&lt;1" a2="4&lt;2" a3="4&lt;3">a&amp;`) || !strings.HasSuffix(s, `<p:x/><p:y/><p:zz/><p:x/></p:e>`) {
		t.Errorf("%.200s … %s", s, s[len(s)-40:])
	}
}

func TestQNames(t *testing.T) {
	var c QNames
	for i := range 2000 {
		n := &Name{Prefix: []string{"p", "q", "pp"}[i%3], Local: []string{"a", "b", "ab", "ba", "Amount", "ä"}[i%6]}
		if i%5 == 0 {
			n.Local += "x"
		}
		for range 2 {
			if got := c.Of(n); got != n.Prefix+":"+n.Local {
				t.Fatalf("%q for %v", got, *n)
			}
		}
	}
}
