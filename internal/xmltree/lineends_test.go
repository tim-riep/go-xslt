package xmltree

import (
	"strings"
	"testing"
)

// A CR LF pair, or a CR by itself, is one line feed wherever it stands in a
// document (XML 1.0 §2.11), so one space in an attribute value (§3.3.3); a
// character reference stays what it names. An empty CDATA section leaves no
// text node behind (XDM 3.1 §6.7:
// its content is never zero-length in a document).
func TestLineEndsAndEmptyCDATA(t *testing.T) {
	const src = "<r a=\"1\r\n2\r3\n4\r\r\n5&#13;&#10;6\"><!--c\r\nd\re\r\r\n--><?p x\r\ny\rz?>t\r\nu\rv&#13;\n<b><![CDATA[]]></b><b><![CDATA[]]><c/></b><b><![CDATA[\r\n]]></b></r>"
	check := func(t *testing.T, r *Node) {
		t.Helper()
		b := r.Children[3:]
		for _, c := range []struct{ what, got, want string }{
			{"attribute", r.Attrs[0].Value, "1 2 3 4  5\r\n6"},
			{"comment", r.Children[0].Value, "c\nd\ne\n\n"},
			{"processing instruction", r.Children[1].Value, "x\ny\nz"},
			{"text", r.Children[2].Value, "t\nu\nv\r\n"},
			{"CDATA section", b[2].Children[0].Value, "\n"},
		} {
			if c.got != c.want {
				t.Errorf("%s: %q, want %q", c.what, c.got, c.want)
			}
		}
		if n := len(b[0].Children); n != 0 {
			t.Errorf("an empty CDATA section gives %d nodes", n)
		}
		if n := len(b[1].Children); n != 1 {
			t.Errorf("an empty CDATA section before an element gives %d nodes", n-1)
		}
	}
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	check(t, doc.Children[0])
	for _, chunk := range []int{1, 2, 3, 5, 64} {
		r, err := newStreamReaderChunk(strings.NewReader(src), chunk)
		if err != nil {
			t.Fatal(err)
		}
		var last *Node
		for {
			ev, err := r.Advance()
			if err != nil {
				t.Fatal(err)
			}
			if ev.Kind == StreamEOF {
				break
			}
			last = ev.Node
		}
		for last.Parent != nil && last.Parent.Kind != KindDocument {
			last = last.Parent
		}
		check(t, last)
	}
}
