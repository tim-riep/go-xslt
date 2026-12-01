package xmltree

import (
	"math/rand"
	"testing"
)

// lineColRef is lineColAt one byte at a time.
func lineColRef(src string, off int) (int, int) {
	if off > len(src) {
		off = len(src)
	}
	line, lineStart := 1, 0
	for i := 0; i < off; i++ {
		if src[i] == '\n' {
			line++
			lineStart = i + 1
		}
	}
	return line, off - lineStart + 1
}

func TestLineColAtMatchesReference(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for trial := 0; trial < 2000; trial++ {
		b := make([]byte, r.Intn(200))
		for i := range b {
			b[i] = "ab\n\r<"[r.Intn(5)]
		}
		src := string(b)
		for k := 0; k < 10; k++ {
			o := r.Intn(len(src) + 5)
			l1, c1 := lineColAt(src, o)
			l2, c2 := lineColRef(src, o)
			if l1 != l2 || c1 != c2 {
				t.Fatalf("%q at %d: (%d,%d), want (%d,%d)", src, o, l1, c1, l2, c2)
			}
		}
	}
}

// TestParsePositionsMatchScan checks a parsed tree's lines and columns, which
// come from the tokenizer's running line count, against a scan of the source
// for the node's own text.
func TestParsePositionsMatchScan(t *testing.T) {
	src := "<?xml version=\"1.0\"?>\n<!-- a\ncomment -->\n<r a=\"1\"\n   b='x\ny'>\n  <a>t&amp;x\r\nmore</a><?pi\ndata?>\n  <b\n>\n<![CDATA[c\nd]]></b>\n  <c/>\r\n</r>\n"
	doc, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	// Positions are those of the source with its attribute values
	// normalized (a line feed in b's value is a space there), as before.
	src = normalizeAttrWhitespace(src)
	// Every element, comment and PI starts at a '<' of the normalized source
	// (CR LF is one line break there, as the tokenizer counts only the LF).
	var walk func(n *Node)
	walk = func(n *Node) {
		if n.Kind == KindElement || n.Kind == KindComment || n.Kind == KindPI {
			// Find the n-th '<' that opens this construct by matching the position.
			found := false
			for i := 0; i < len(src); i++ {
				if src[i] != '<' {
					continue
				}
				l, c := lineColRef(src, i)
				if int32(l) == n.Line && int32(c) == n.Col {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%v %q at (%d,%d): no '<' there", n.Kind, n.Name.Local, n.Line, n.Col)
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(doc)
	// The element <c/> is on line 13, column 3 (the value b='x\ny' is one
	// line in the normalized source).
	r := doc.Children[1]
	if r.Line != 4 || r.Col != 1 {
		t.Errorf("r at (%d,%d), want (4,1)", r.Line, r.Col)
	}
	var c *Node
	for _, ch := range r.Children {
		if ch.Kind == KindElement && ch.Name.Local == "c" {
			c = ch
		}
	}
	if c == nil || c.Line != 13 || c.Col != 3 {
		t.Errorf("c at %v, want (13,3)", c)
	}
}
