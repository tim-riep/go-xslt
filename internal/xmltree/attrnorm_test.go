package xmltree

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// dumpTree spells out everything a parse produces that a caller can see:
// every node's kind, name, value, position and document order, and an error's
// text and position.
func dumpTree(doc *Node, err error) string {
	if err != nil {
		if pe, ok := err.(*ParseError); ok {
			return fmt.Sprintf("error %d:%d %s", pe.Line, pe.Col, pe.Msg)
		}
		return "error " + err.Error()
	}
	var b strings.Builder
	var walk func(n *Node, depth int)
	walk = func(n *Node, depth int) {
		fmt.Fprintf(&b, "%*s%d %q %q %q %q %d:%d #%d id%d\n", depth, "", n.Kind, n.Space(), n.Prefix(), n.Local(), n.Value, n.Line, n.Col, n.order, n.IDKind())
		for _, ns := range n.NSDecls() {
			fmt.Fprintf(&b, "%*s ns %q %q #%d\n", depth, "", ns.Local(), ns.Value, ns.order)
		}
		for _, a := range n.Attrs {
			walk(a, depth+1)
		}
		for _, c := range n.Children {
			if c.Parent != n {
				fmt.Fprintf(&b, "BAD PARENT\n")
			}
			walk(c, depth+1)
		}
	}
	walk(doc, 0)
	return b.String()
}

// compareAttrNorm compares the values the tokenizer normalizes with those of
// the source normalized before it is parsed, and every element's place with
// the source.
func compareAttrNorm(s string) error {
	if strings.Contains(s, "<!DOCTYPE") || xmlDeclOf(s).encoding != "" {
		return nil // (an entity's text; places in the decoded source)
	}
	doc, err := parseRaw(s, "", nil, nil)
	ref, refErr := parseRaw(normalizeAttrWhitespace(decodeBOM(s)), "", nil, nil)
	if (err == nil) != (refErr == nil) {
		return fmt.Errorf("%v, want %v", err, refErr)
	}
	if err != nil {
		return nil
	}
	if got, want := dumpTree(withoutPlaces(doc), nil), dumpTree(withoutPlaces(ref), nil); got != want {
		return fmt.Errorf("values differ:\n%s\nwant:\n%s", got, want)
	}
	doc, _ = parseRaw(s, "", nil, nil)
	s = decodeBOM(s)
	lines := lineStartOffsets(s)
	var walk func(n *Node) error
	walk = func(n *Node) error {
		if n.Kind == KindElement {
			raw := n.Local()
			if p := n.Prefix(); p != "" {
				raw = p + ":" + raw
			}
			if off := lines[n.Line-1] + int(n.Col) - 1; off > len(s) || !strings.HasPrefix(s[off:], "<"+raw) {
				return fmt.Errorf("<%s> is not at %d:%d", raw, n.Line, n.Col)
			}
		}
		for _, c := range n.Children {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(doc)
}

func withoutPlaces(n *Node) *Node {
	n.Line, n.Col, n.tree = 0, 0, 0
	for _, a := range n.Attrs {
		a.Line, a.Col = 0, 0
	}
	for _, c := range n.Children {
		withoutPlaces(c)
	}
	return n
}

var attrNormSeeds = []string{
	"<a b='x\ny'/>",
	"<a>\n<b c=\"1\"/>\n<b c=\"2\n3\" d='\t'/>\n<b c='4\r\n5'/></a>",
	"<a><b c='&#10;'/><b c='x\ny'/></a>",
	"<a c='&#9;&#13;'>text\n</a>",
	"<?xml version=\"1.1\"?>\n<a>\n<b c='x\ny'/></a>",
	"\xef\xbb\xbf<a>\n<b c='x\ny'/></a>",
	"<a><!x <b c='\n'>><c d='\n'/></a>",
	"<a><!x <b> <c d='\n'>>\n<e/></a>",
	"<a><!x [<b c='\n'>]>\n<c d='e\nf'/></a>",
	"<a>\n<!-- '\n' -->\n<?p q='\n'?>\n<![CDATA[<b c='\n'>]]><b c='\n'/></a>",
	"<a b='x\ny'>\n<c d=\"e\ny\n\"/></x>",
	"<a b='x\ny'>\n<c d='e\ny'></a>",
	"<a>\n<b c='x\ny\n'>\n<c d='e\n",
	"<a xmlns:p='u\nv'><p:b p:c='\n'/></a>",
	"<a b='1'>\n<c d='2'>\n</c>\n<e f='3\n4' g='>'>\n</e></a>\n<!-- after -->",
	"<a>\n<b c='x\ny'/>\n</a>\n<a2/>",
	"<a b='x\ny'",
	"<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?>\n<a b='x\ny'>\xe9</a>",
	"<?xml encoding=\"EUC-JP\"?><a>\xa4\x90\x93\xa2<!0>",
	"<a b='x\n<y'/>",
}

func TestAttrNormMatchesReference(t *testing.T) {
	for _, s := range append(append([]string{}, attrNormSeeds...), tokenizerSeeds...) {
		if err := compareAttrNorm(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
}

// checkParseOrder reports whether the document order parseRaw stamped on the
// nodes as it made them is the numbering assignOrder's walk gives the tree.
func checkParseOrder(s string) error {
	doc, err := parseRaw(s, "", nil, nil)
	if err != nil {
		return nil
	}
	type mark struct {
		order int32
		tree  uint64
	}
	var got []mark
	var nodes []*Node
	var walk func(n *Node)
	walk = func(n *Node) {
		nodes = append(nodes, n)
		nodes = append(nodes, n.NSDecls()...)
		nodes = append(nodes, n.Attrs...)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(doc)
	for _, n := range nodes {
		got = append(got, mark{n.order, n.tree})
	}
	assignOrder(doc)
	for i, n := range nodes {
		if got[i].order != n.order || got[i].tree == 0 || got[i].tree != got[0].tree {
			return fmt.Errorf("node %d (%v %q): stamped order %d tree %d, walk gives %d", i, n.Kind, n.Local(), got[i].order, got[i].tree, n.order)
		}
	}
	return nil
}

func TestParseOrderMatchesAssignOrder(t *testing.T) {
	for _, s := range append(append([]string{}, attrNormSeeds...), tokenizerSeeds...) {
		if err := checkParseOrder(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	if testing.Short() {
		return
	}
	n := 0
	for _, p := range suiteFiles(1 << 62) {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if err := checkParseOrder(string(b)); err != nil {
			if n++; n <= 10 {
				t.Errorf("%s: %v", p, err)
			}
		}
	}
}

// TestAttrNormMatchesReferenceOnSuites parses every W3C suite file both ways.
func TestAttrNormMatchesReferenceOnSuites(t *testing.T) {
	if testing.Short() {
		t.Skip("walks the W3C suites")
	}
	files := suiteFiles(1 << 62)
	if len(files) == 0 {
		t.Skip("W3C suites not present")
	}
	bad := 0
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if err := compareAttrNorm(string(b)); err != nil {
			bad++
			if bad <= 10 {
				t.Errorf("%s: %v", p, err)
			}
		}
	}
	t.Logf("%d files compared, %d differ", len(files), bad)
}

// FuzzAttrNorm compares the normalization of attribute values with the
// reference on arbitrary input.
//
//	go test ./internal/xmltree/ -run '^$' -fuzz FuzzAttrNorm -fuzztime 10m
func FuzzAttrNorm(f *testing.F) {
	for _, s := range attrNormSeeds {
		f.Add(s)
	}
	for _, s := range tokenizerSeeds {
		if len(s) <= 1<<16 {
			f.Add(s)
		}
	}
	if os.Getenv("XMLTREE_FUZZ_SUITES") != "" {
		for _, p := range suiteFiles(256 << 10) {
			if b, err := os.ReadFile(p); err == nil {
				f.Add(string(b))
			}
		}
	}
	f.Fuzz(func(t *testing.T, s string) {
		if err := compareAttrNorm(s); err != nil {
			t.Fatal(err)
		}
	})
}

// normalizeAttrWhitespace is the reference for tokenizer.normAttr: a LITERAL
// tab, LF or CR inside a quoted attribute value becomes a space, a CR LF one
// space (XML 1.0 §2.11, §3.3.3), in the source, before anything else
// reads it. Comments, CDATA sections, processing instructions and the DOCTYPE
// are left alone.
func normalizeAttrWhitespace(src string) string {
	if !strings.ContainsAny(src, "\t\n\r") {
		return src
	}
	var b []byte
	n := len(src)
	i, done := 0, 0
	for i < n {
		if src[i] != '<' {
			i++
			continue
		}
		rest := src[i:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			if j := strings.Index(rest[4:], "-->"); j >= 0 {
				i += 4 + j + 3
			} else {
				i = n
			}
			continue
		case strings.HasPrefix(rest, "<![CDATA["):
			if j := strings.Index(rest[9:], "]]>"); j >= 0 {
				i += 9 + j + 3
			} else {
				i = n
			}
			continue
		case strings.HasPrefix(rest, "<?"):
			if j := strings.Index(rest[2:], "?>"); j >= 0 {
				i += 2 + j + 2
			} else {
				i = n
			}
			continue
		case strings.HasPrefix(rest, "<!"):
			// DOCTYPE (with a possible internal subset in [...]) or any other
			// declaration: skip to its closing '>' outside brackets/quotes.
			depth := 0
			var q byte
			j := i + 2
			for j < n {
				c := src[j]
				if q != 0 {
					if c == q {
						q = 0
					}
				} else if c == '"' || c == '\'' {
					q = c
				} else if c == '[' {
					depth++
				} else if c == ']' {
					depth--
				} else if c == '>' && depth <= 0 {
					break
				}
				j++
			}
			i = j + 1
			continue
		}
		// A start or end tag: whitespace inside quoted attribute values.
		var q byte
		j := i + 1
		for j < n {
			c := src[j]
			if q != 0 {
				if c == q {
					q = 0
				} else if c == '\n' || c == '\t' || c == '\r' {
					if b == nil {
						b = make([]byte, 0, n)
					}
					b = append(b, src[done:j]...)
					if c != '\n' || src[j-1] != '\r' {
						b = append(b, ' ')
					}
					done = j + 1
				}
			} else if c == '"' || c == '\'' {
				q = c
			} else if c == '>' {
				break
			}
			j++
		}
		i = j + 1
	}
	return string(append(b, src[done:]...))
}
