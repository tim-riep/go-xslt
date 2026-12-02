package xslt

import (
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestPlainKeyNameIsItsExpandedName checks the shortcut callFunc's key()
// takes: a name plainKeyName accepts expands to itself through
// clarkName(resolveQName(el, lex)) whatever namespaces el declares.
func TestPlainKeyNameIsItsExpandedName(t *testing.T) {
	doc, err := xmltree.Parse(`<r xmlns="urn:default" xmlns:p="urn:p"><e xmlns:q="urn:q"/></r>`)
	if err != nil {
		t.Fatal(err)
	}
	els := []*xmltree.Node{doc.Children[0], doc.Children[0].Children[0]}
	for _, lex := range []string{"by-id", "a", "k1", "p:by-id", "Q{urn:x}k", "Q{}k", " by-id", "by-id ", "\tk", "k\n", "", "x:y:z", " k", "k ", "ü", "kü", "Q", "Q{", ":", "k:"} {
		for _, el := range els {
			want := clarkName(resolveQName(el, lex))
			if plainKeyName(lex) && want != lex {
				t.Errorf("plainKeyName(%q) is true, but the name expands to %q at %s", lex, want, el.Name.Local)
			}
		}
	}
}
