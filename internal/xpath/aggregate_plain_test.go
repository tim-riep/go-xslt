package xpath

import (
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// aggregate reads the doubles of a plain node set from the strings
// (aggregatePlainNodes); this checks its answer, or its refusal, against
// aggregateGeneral's over sets of nodes whose strings are numbers in every
// lexical form, the special values, white space, and strings that are not
// doubles, for sum, avg, min and max.
func TestAggregatePlainNodesMatchesGeneral(t *testing.T) {
	lexicals := []string{"1", "2.5", "-3", " 4 ", "1e3", "-0", "0", "NaN", "INF", "-INF", "+INF", "Inf", "abc", "",
		"0x10", "1_000", "9007199254740993", "1.7976931348623157e308", "4.9e-324", ".5", "5.", "+7", "1e400"}
	rnd := rand.New(rand.NewSource(7))
	same := func(what string, x Object, e1 error, y Object, e2 error) {
		if (e1 == nil) != (e2 == nil) {
			t.Errorf("%s: err %v vs %v", what, e1, e2)
			return
		}
		if e1 != nil {
			return
		}
		xa, ya := x.(*Atomic), y.(*Atomic)
		if xa.T != ya.T || xa.Lexical() != ya.Lexical() || math.IsNaN(xa.f) != math.IsNaN(ya.f) || !math.IsNaN(xa.f) && math.Signbit(xa.f) != math.Signbit(ya.f) {
			t.Errorf("%s: %s %s vs %s %s", what, xa.T, xa.Lexical(), ya.T, ya.Lexical())
		}
	}
	for trial := 0; trial < 3000; trial++ {
		n := rnd.Intn(5) + 1
		var sb strings.Builder
		sb.WriteString("<r>")
		var words []string
		for i := 0; i < n; i++ {
			l := lexicals[rnd.Intn(len(lexicals))]
			words = append(words, l)
			sb.WriteString("<v a=\"" + l + "\">" + l + "</v>")
		}
		sb.WriteString("</r>")
		doc, err := xmltree.Parse(sb.String())
		if err != nil {
			t.Fatal(err)
		}
		var elems, attrs NodeSet
		for _, c := range doc.Children[0].Children {
			elems = append(elems, c)
			attrs = append(attrs, c.Attrs[0])
		}
		for _, op := range []string{"sum", "avg", "min", "max"} {
			for _, ns := range []NodeSet{elems, attrs} {
				x, e1 := aggregate(ns, op, nil, nil)
				y, e2 := aggregateGeneral(ns, op, nil, nil)
				same(op+"("+strings.Join(words, ",")+")", x, e1, y, e2)
			}
			x, e1 := aggregate(elems[0], op, nil, nil)
			y, e2 := aggregateGeneral(elems[0], op, nil, nil)
			same(op+"(one node "+words[0]+")", x, e1, y, e2)
		}
	}
	// A set with a comment node, a typed node or an empty set is declined.
	doc, _ := xmltree.Parse("<r><v>1</v><!--c--></r>")
	if _, ok := aggregatePlainNodes(NodeSet{doc.Children[0].Children[0], doc.Children[0].Children[1]}, "sum"); ok {
		t.Error("a comment node was not declined")
	}
	if _, ok := aggregatePlainNodes(nil, "sum"); ok {
		t.Error("the empty set was not declined")
	}
	if r, ok := aggregatePlainNodes(NodeSet{doc.Children[0].Children[0]}, "sum"); !ok || r.(*Atomic).Lexical() != "1" {
		t.Errorf("sum of one plain node: %v %v", r, ok)
	}
}
