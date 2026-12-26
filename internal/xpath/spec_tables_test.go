package xpath

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// specDoc is the document the tables of results are evaluated on; the focus is
// its root element.
const specDoc = `<r xmlns:p="urn:p" xml:lang="en"><a k="1">x</a><a k="2">y<!--c--><?pi d?></a><p:b k="3"/>t</r>`

// specCase is an expression and what it gives: the items as formText writes
// them, or "!" and an error code.
type specCase struct{ expr, want string }

// specEval evaluates src on specDoc with the namespaces of formNS and an
// ArgStack, as a host does; mode "1.0" asks for backwards compatible behavior
// (XPath 3.1 §2.1.1). A static error counts like a dynamic one.
func specEval(t *testing.T, src string, bc10 bool) string {
	t.Helper()
	p, err := Parse(src)
	if err != nil {
		return "!" + tyErrCode(err)
	}
	doc, err := xmltree.Parse(specDoc)
	if err != nil {
		t.Fatal(err)
	}
	v, err := p.Eval(&Context{Node: doc.Children[0], Pos: 1, Size: 1, NS: formNS, ArgStack: NewArgStack(), BC10: bc10})
	if err != nil {
		return "!" + tyErrCode(err)
	}
	return formText(v)
}

func specCheck(t *testing.T, bc10 bool, cases []specCase) {
	t.Helper()
	for _, c := range cases {
		if got := specEval(t, c.expr, bc10); got != c.want {
			t.Errorf("%s\n\tgot  %q\n\twant %q", strings.TrimSpace(c.expr), got, c.want)
		}
	}
}
