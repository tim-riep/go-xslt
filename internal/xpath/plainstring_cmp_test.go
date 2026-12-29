package xpath

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// plainStringGeneral answers = and != between plain nodes and one string
// from the nodes' strings; this checks its answer, or its refusal, against
// the general path (atomizeNodes + Atomize + generalComparisonItems) over
// sets of elements, attributes, text nodes, comments and PIs with assorted
// strings, against a plain string, an xs:string, an xs:untypedAtomic, a
// sequence of one, and the shapes it must decline (a number, an xs:anyURI,
// two items, an annotated node, a nilled element, a carrier), with and
// without a default collation, under both operand orders.
func TestPlainStringGeneralMatchesGeneral(t *testing.T) {
	strs := []string{"items", "customer", "", " items", "ITEMS", "ítems", "a\tb", "x", "items "}
	doc, err := xmltree.Parse(`<r><v a="items">items</v><v a="customer">customer</v><v a="">text<!--items--><?pi items?></v><v a="x">ítems</v></r>`)
	if err != nil {
		t.Fatal(err)
	}
	var pool NodeSet
	for _, c := range doc.Children[0].Children {
		pool = append(pool, c, c.Attrs[0])
		pool = append(pool, c.Children...)
	}
	annotated := xmltree.NewText("items")
	annotated.SetTypeAnno(int32(XSstring))
	nilled := xmltree.NewElement(xmltree.Name{Local: "n"})
	nilled.SetNilled(true)
	carrier := xmltree.NewText("items")
	carrier.SetRealItem(NewString("items"))
	odd := NodeSet{annotated, nilled, carrier}
	others := []Object{"items", "customer", "", NewString("items"), NewUntyped("items"), Sequence{"items"}, Sequence{NewString("x")},
		NewDouble(1), NewAnyURI("items"), Sequence{"items", "x"}, Sequence{NewString("customer"), NewUntyped("items"), "x"}, Sequence{"x", NewInteger(1)}, Sequence{"", "ITEMS"}, Sequence{}, nil, NewBool(true)}
	colls := []func(a, b string) int{nil, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }}
	rnd := rand.New(rand.NewSource(3))
	general := func(op string, l, r *operand, ctx *Context) (Object, error) {
		var la, ra []Item
		var err error
		if l.isNodes {
			la, err = atomizeNodes(l.nodes)
		} else {
			la, err = Atomize(l.v)
		}
		if err != nil {
			return nil, err
		}
		if r.isNodes {
			ra, err = atomizeNodes(r.nodes)
		} else {
			ra, err = Atomize(r.v)
		}
		if err != nil {
			return nil, err
		}
		return generalComparisonItems(op, la, ra, ctx)
	}
	checked := 0
	for trial := 0; trial < 4000; trial++ {
		var ns NodeSet
		for i := rnd.Intn(4); i > 0; i-- {
			ns = append(ns, pool[rnd.Intn(len(pool))])
		}
		if rnd.Intn(6) == 0 {
			ns = append(ns, odd[rnd.Intn(len(odd))])
		}
		other := others[rnd.Intn(len(others))]
		if rnd.Intn(4) == 0 {
			other = strs[rnd.Intn(len(strs))]
		}
		if rnd.Intn(4) == 0 { // another set of nodes, a variable's
			var two NodeSet
			for i := rnd.Intn(3); i >= 0; i-- {
				two = append(two, pool[rnd.Intn(len(pool))])
			}
			if rnd.Intn(8) == 0 {
				two = append(two, odd[rnd.Intn(len(odd))])
			}
			other = two
		}
		ctx := &Context{DefaultCollation: colls[rnd.Intn(len(colls))]}
		for _, op := range []string{"=", "!="} {
			for _, swap := range []bool{false, true} {
				l := operand{nodes: ns, isNodes: true}
				r := operand{v: other}
				if trial%3 == 0 {
					l = operand{v: others[trial/3%len(others)]} // no nodes at all
				}
				if swap {
					l, r = r, l
				}
				got, ok := plainStringGeneral(op, &l, &r, ctx)
				if !ok {
					continue
				}
				checked++
				want, err := general(op, &l, &r, ctx)
				if err != nil || got != want {
					t.Fatalf("%d nodes %s %#v (swap %v): fast %v, general %v %v", len(ns), op, other, swap, got, want, err)
				}
			}
		}
	}
	if checked < 2000 {
		t.Fatalf("only %d comparisons taken", checked)
	}
	// The shapes that must be declined.
	for _, c := range []struct {
		ns    NodeSet
		other Object
	}{
		{NodeSet{pool[0]}, NewDouble(1)}, {NodeSet{pool[0]}, NewAnyURI("items")}, {NodeSet{pool[0]}, Sequence{NewInteger(1), "b"}},
		{NodeSet{annotated}, "items"}, {NodeSet{nilled}, "items"}, {NodeSet{carrier}, "items"}, {NodeSet{pool[0], nil}, "items"},
	} {
		l := operand{nodes: c.ns, isNodes: true}
		r := operand{v: c.other}
		if _, ok := plainStringGeneral("=", &l, &r, nil); ok {
			t.Errorf("accepted %v = %#v", c.ns, c.other)
		}
		l2 := operand{v: c.ns}
		if _, ok := plainStringGeneral("=", &l2, &r, nil); ok {
			t.Errorf("accepted a boxed set")
		}
	}
	if _, ok := plainStringGeneral("<", &operand{nodes: pool, isNodes: true}, &operand{v: "x"}, nil); ok {
		t.Error("accepted <")
	}
}
