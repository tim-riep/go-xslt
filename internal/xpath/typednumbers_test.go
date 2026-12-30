package xpath

import (
	"fmt"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// typedNumbers must answer as the comparison of the atoms does.
func TestTypedNumbersMatchAtoms(t *testing.T) {
	texts := []string{"5", " 5 ", "+5", "-5", "0", "-0", "0.0", "1.5", "1.50", ".5", "5.", "007", "300", "-129", "4294967296",
		"999999999999999999", "9223372036854775807", "9223372036854775808", "123456789012345678901", "0.000000000000000001",
		"123456789.123456789", "x", "", "1e3", "INF", "\t2\n"}
	types := []AtomType{0, XSinteger, XSdecimal, XSbyte, XSint, XSlong, XSunsignedByte, XSpositiveInteger, XSnonNegativeInteger, XSnegativeInteger, XSdouble, XSfloat, XSstring, XSboolean}
	var nodes []*xmltree.Node
	for _, ty := range types {
		for _, s := range texts {
			n := xmltree.NewAttribute(xmltree.Name{Local: "a"}, s)
			n.SetTypeAnno(int32(ty))
			nodes = append(nodes, n)
		}
	}
	var ops []operand
	for _, n := range nodes {
		ops = append(ops, operand{isNodes: true, nodes: NodeSet{n}})
	}
	ops = append(ops, operand{isNodes: true}, operand{isNodes: true, nodes: NodeSet{nodes[30], nodes[31]}})
	for _, src := range []string{"5", "1.5", "0", "-5", "2.50", "300", "0.000000000000000001", "123456789012345678901", "999999999999999999", "1e0", "'5'", "true()", "()", "(1, 5)", "1 div 3", "xs:byte('5')", "xs:float('1.5')"} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Eval(&Context{})
		if err != nil {
			t.Fatal(src, err)
		}
		ops = append(ops, operand{v: v})
	}
	atoms := func(o *operand) ([]Item, error) {
		if o.isNodes {
			return atomizeNodes(o.nodes)
		}
		return Atomize(o.v)
	}
	answered := 0
	for i := range ops {
		for j := range ops {
			for _, op := range []string{"=", "!=", "<", "<=", ">", ">=", "eq", "ne", "lt", "le", "gt", "ge"} {
				l, r := ops[i], ops[j]
				got, ok := typedNumbers(op, &l, &r)
				if !ok {
					continue
				}
				answered++
				la, err1 := atoms(&l)
				ra, err2 := atoms(&r)
				if err1 != nil || err2 != nil {
					t.Fatalf("%v %s %v: answered %v, atoms give %v %v", l, op, r, got, err1, err2)
				}
				var want Object
				var err error
				if op[0] >= 'a' {
					var a, b Item
					if len(la) > 0 {
						a = la[0]
					}
					if len(ra) > 0 {
						b = ra[0]
					}
					want, err = valueComparisonAtoms(op, a, len(la), b, len(ra), &Context{})
				} else {
					want, err = generalComparisonItems(op, la, ra, &Context{})
				}
				if err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("%v %s %v: %v, atoms give %v %v", la, op, ra, got, want, err)
				}
			}
		}
	}
	t.Log("answered", answered)
	if answered < 10000 {
		t.Fatal("hardly anything was answered")
	}
}
