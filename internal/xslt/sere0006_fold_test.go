package xslt

import (
	"errors"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestSerializeCheckingCoversIllegalScan pins xmltree.SerializeChecking to
// xmltree.IllegalXML10Char: whenever the walk finds a character XML 1.0 cannot
// carry, the serializer's report must be true (it may be true for more),
// under every xml-method option set the serializer takes a different path
// for, and its output must be Serialize's; WriteToChecking must report the
// same, and a ChunkWriter draining the tree must call its Validate hook on a
// node the walk rejects. finishRun and outSink rely on this to spare the
// walk for a result that has no such character.
func TestSerializeCheckingCoversIllegalScan(t *testing.T) {
	rng := rand.New(rand.NewSource(20))
	optSets := []xmltree.SerializeOptions{
		{Method: "xml"},
		{Method: "xml", Indent: true},
		{Method: "xml", CDATAElements: []xmltree.Name{{Local: "c"}}},
		{Method: "xml", CharacterMap: map[rune]string{'x': "y", 0x1: "one"}},
		{Method: "xml", Encoding: "US-ASCII"},
		{Method: "xml", NormalizationForm: "NFC"},
		{Method: "xml", XMLVersion: "1.1"},
		{Method: "xhtml"},
	}
	bad, clean := 0, 0
	for i := 0; i < 4000; i++ {
		root := randomC0Tree(rng)
		_, isBad := xmltree.IllegalXML10Char(root)
		if isBad {
			bad++
		} else {
			clean++
		}
		for _, so := range optSets {
			out, c0 := xmltree.SerializeChecking(root, so)
			if isBad && !c0 && so.Method == "xml" { // the xhtml method never scans
				t.Fatalf("tree %d, options %+v: the walk finds an illegal character, the serializer reports none:\n%s", i, so, xmltree.Serialize(root, xmltree.SerializeOptions{Method: "xml", Indent: true}))
			}
			if want := xmltree.Serialize(root, so); out != want {
				t.Fatalf("tree %d, options %+v: SerializeChecking's output differs from Serialize's", i, so)
			}
			var sb strings.Builder
			wc0, err := xmltree.WriteToChecking(&sb, root, so)
			if err != nil || wc0 != c0 || sb.String() != out {
				t.Fatalf("tree %d, options %+v: WriteToChecking gave %v, %v and %d bytes; SerializeChecking %v and %d bytes", i, so, wc0, err, sb.Len(), c0, len(out))
			}
			if !xmltree.CanChunk(so) || so.Method != "xml" {
				continue
			}
			// The ChunkWriter: Validate decides for a flagged node; the
			// walk's verdict must come out as the error.
			errBad := errors.New("bad")
			cw := xmltree.NewChunkWriter(&sb, so)
			cw.Validate = func(n *xmltree.Node) error {
				if _, b := xmltree.IllegalXML10Char(n); b {
					return errBad
				}
				return nil
			}
			cw.Attach(randomC0TreeCopy(root))
			cw.Sync()
			if err := cw.Finish(); (err == errBad) != isBad || err != nil && err != errBad {
				t.Fatalf("tree %d, options %+v: ChunkWriter.Finish = %v, the walk says bad=%v", i, so, err, isBad)
			}
		}
	}
	if bad < 500 || clean < 500 {
		t.Fatalf("the generator gave %d trees with an illegal character and %d without; both must be common", bad, clean)
	}
}

// randomC0TreeCopy copies a tree of randomC0Tree's shapes (elements,
// attributes, leaves, carriers), since the ChunkWriter consumes the tree it
// drains.
func randomC0TreeCopy(n *xmltree.Node) *xmltree.Node {
	c := &xmltree.Node{Kind: n.Kind, NameRef: n.NameRef, Value: n.Value}
	if n.Raw() {
		c.SetRaw(true)
	}
	if ri, ok := n.RealItem().(*xmltree.Node); ok {
		c.SetRealItem(randomC0TreeCopy(ri))
	}
	for _, a := range n.Attrs {
		c.SetAttrRef(a.NameRef, a.Value)
	}
	for _, ch := range n.Children {
		c.Append(randomC0TreeCopy(ch))
	}
	return c
}

// randomC0Tree builds a small result tree with a C0 control in some of its
// values: text (plain and raw), attributes, comments, PIs, text under a
// cdata-section element, and a carrier text node for an element or a text
// node.
func randomC0Tree(rng *rand.Rand) *xmltree.Node {
	pieces := []string{"a", "bc", "<", "&", ">", "\"", "\r", "\t", "\n", "\x00", "\x01", "\x1f", "\x0b", "\x7f", "é", "]]>", "x", " "}
	str := func() string {
		s := ""
		for n := rng.Intn(4); n > 0; n-- {
			// An illegal byte in about one value of ten.
			if rng.Intn(10) == 0 {
				s += pieces[10+rng.Intn(3)]
			} else {
				s += pieces[rng.Intn(len(pieces))]
			}
		}
		return s
	}
	names := []string{"a", "b", "c"}
	var elem func(depth int) *xmltree.Node
	leaf := func() *xmltree.Node {
		switch rng.Intn(6) {
		case 0:
			return &xmltree.Node{Kind: xmltree.KindComment, Value: str()}
		case 1:
			return &xmltree.Node{Kind: xmltree.KindPI, NameRef: &xmltree.Name{Local: "pi"}, Value: str()}
		case 2:
			return xmltree.NewRawText(str())
		default:
			return xmltree.NewText(str())
		}
	}
	elem = func(depth int) *xmltree.Node {
		e := xmltree.NewElement(xmltree.Name{Local: names[rng.Intn(len(names))]})
		for n := rng.Intn(3); n > 0; n-- {
			e.SetAttr(xmltree.Name{Local: names[rng.Intn(len(names))] + "t"}, str())
		}
		for n := rng.Intn(4); n > 0; n-- {
			var c *xmltree.Node
			switch {
			case depth < 3 && rng.Intn(3) == 0:
				c = elem(depth + 1)
			case rng.Intn(8) == 0:
				// A carrier: its own value is what the walk reads, the
				// carried node is what the serializer writes.
				c = xmltree.NewText(str())
				if rng.Intn(2) == 0 {
					c.SetRealItem(elem(depth + 1))
				} else {
					c.SetRealItem(xmltree.NewText(str()))
				}
			default:
				c = leaf()
			}
			e.Append(c)
		}
		return e
	}
	doc := &xmltree.Node{Kind: xmltree.KindDocument}
	if rng.Intn(4) == 0 {
		doc.Append(leaf())
	}
	doc.Append(elem(0))
	xmltree.AssignOrder(doc)
	return doc
}
