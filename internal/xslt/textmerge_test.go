package xslt

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestTextAcrossComments: comments and processing instructions of a stylesheet do
// not divide a text; an instruction, or a child the caller left out, does.
func TestTextAcrossComments(t *testing.T) {
	doc, err := xmltree.Parse(`<t>a<!--1-->b<?p?><!--2-->c<x/>d<!--3--><param/><!--4-->e<!--5-->` + strings.Repeat("x<!--6-->", 400) + `<x/><!--7-->f</t>`)
	if err != nil {
		t.Fatal(err)
	}
	el := doc.Children[0]
	before := len(el.Children)
	var got []string
	for _, n := range mergeTextAcrossComments(childNodesForBody(el)) {
		if n.Kind == xmltree.KindText {
			got = append(got, n.Value)
		} else {
			got = append(got, "<"+n.Local()+">")
		}
	}
	// (<param/> is no xsl:param, so it stays.)
	want := "abc|<x>|d|<param>|e" + strings.Repeat("x", 400) + "|<x>|f"
	if strings.Join(got, "|") != want {
		t.Errorf("got %s", strings.Join(got, "|"))
	}
	var rest []*xmltree.Node
	for _, n := range el.Children {
		if n.Local() != "param" {
			rest = append(rest, n)
		}
	}
	if n := mergeTextAcrossComments(rest); n[2].Value != "d" || !strings.HasPrefix(n[3].Value, "ex") {
		t.Errorf("merged across a child left out: %q %q", n[2].Value, n[3].Value)
	}
	if len(el.Children) != before || el.Children[0].Value != "a" {
		t.Error("the stylesheet itself was changed")
	}
}
