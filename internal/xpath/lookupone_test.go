package xpath

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The value of one key as it is stored is what gathering the items gives; the same lookup
// in a sequence of two maps, of which one has nothing, is gathered.
func TestLookupOneMatchesGathering(t *testing.T) {
	doc, err := xmltree.Parse(`<r><a k="1"/><b/>text</r>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{
		`()`, `1`, `'a'`, `1 to 9`, `('a', 1, 2.5)`, `//a`, `//*`, `(//a, 1)`, `(1, //a)`, `//@k`, `reverse(//*)`,
		`map{}`, `[]`, `[1, 2]`, `(map{'x': 1}, [2])`, `true()`, `1e0`, `string#1`, `//none`, `//text()`, `parse-xml('<x/>')`,
	} {
		for _, key := range []string{`?k`, `?(1 to 1 ! 'k')`, `?('k')`, `?none`, `?(//none)`, `?(//@k)`} {
			for _, f := range []string{"%s", "count(%s)", "for $i in %s return $i", "(%s)[1]", "exists((%s)[. instance of node()])"} {
				short := fmt.Sprintf(f, `map{'k': `+v+`}`+key)
				long := fmt.Sprintf(f, `(map{'k': `+v+`}, map{})`+key)
				if a, b := lookupText(short, doc), lookupText(long, doc); a != b {
					t.Errorf("%s: %s, gathered %s", short, a, b)
				}
			}
		}
		for _, key := range []string{`?1`, `?(1)`, `?0`, `?2`, `?(1.0)`, `?x`, `?('1')`, `?(//@k)`} {
			short, long := `[`+v+`]`+key, `([`+v+`], map{})`+key
			if a, b := lookupText(short, doc), lookupText(long, doc); a != b {
				t.Errorf("%s: %s, gathered %s", short, a, b)
			}
		}
	}
}

func lookupText(src string, doc *xmltree.Node) string {
	p, err := Parse(src)
	if err != nil {
		return err.Error()
	}
	v, err := p.Eval(&Context{Node: doc, Pos: 1, Size: 1, ArgStack: NewArgStack()})
	if err != nil {
		return "error " + tyErrCode(err)
	}
	var b strings.Builder
	for _, it := range Items(v) {
		switch it := it.(type) {
		case *xmltree.Node:
			fmt.Fprintf(&b, "%v %s %s ", it.Kind, it.Local(), it.StringValue())
		case *Map, *Array, *Function:
			fmt.Fprintf(&b, "%T ", it)
		default:
			a, _ := Atomize(it)
			fmt.Fprintf(&b, "%v %s ", a[0].(*Atomic).T, ToString(it))
		}
	}
	return b.String()
}
