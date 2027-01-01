package xpath

import (
	"math"
	"math/big"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestPlainNumberGeneralMatchesGeneral compares the short way for "nodes and a
// number" with the general comparison of the same operands.
func TestPlainNumberGeneralMatchesGeneral(t *testing.T) {
	doc, err := xmltree.Parse(`<r><v a="5">5.0</v><v a=" 7 ">-3</v><v a="NaN">INF</v><v a="0.1">1e2</v><v a="x">9007199254740993</v><v a=""><!--5--><?p 5?></v></r>`)
	if err != nil {
		t.Fatal(err)
	}
	var pool NodeSet
	for _, c := range doc.Children[0].Children {
		pool = append(append(pool, c, c.Attrs[0]), c.Children...)
	}
	typed := xmltree.NewText("5")
	typed.SetTypeAnno(int32(XSinteger))
	pool = append(pool, typed)
	third, _ := new(big.Rat).SetString("1/3")
	numbers := []Object{5.0, NewInteger(5), NewDouble(math.NaN()), NewDouble(math.Inf(1)), NewDecimal(third), NewInteger(-3),
		NewInteger(9007199254740993), NewString("5"), NewBool(true)}
	sets := []NodeSet{nil}
	for i := range pool {
		for j := range pool {
			sets = append(sets, NodeSet{pool[i], pool[j]})
		}
		sets = append(sets, NodeSet{pool[i]})
	}
	answered := 0
	for _, ns := range sets {
		for _, num := range numbers {
			for _, op := range []string{"=", "!=", "<", "<=", ">", ">="} {
				for _, swap := range []bool{false, true} {
					l, r := operand{nodes: ns, isNodes: true}, operand{v: num}
					la, _ := atomizeNodes(ns)
					ra, _ := Atomize(num)
					if swap {
						l, r, la, ra = r, l, ra, la
					}
					got, ok := plainNumberGeneral(op, &l, &r)
					if !ok {
						continue
					}
					answered++
					want, err := generalComparisonItems(op, la, ra, &Context{})
					if err != nil || got != want {
						t.Fatalf("%v %s %v (swapped %v): %v, generally %v %v", la, op, ra, swap, got, want, err)
					}
				}
			}
		}
	}
	if answered < 3000 {
		t.Fatalf("answered only %d comparisons", answered)
	}
}

// TestPlainBoolGeneralMatchesGeneral does the same for nodes and a boolean.
func TestPlainBoolGeneralMatchesGeneral(t *testing.T) {
	doc, err := xmltree.Parse(`<r><v a="true">false</v><v a=" 1 ">0</v><v a="TRUE">x</v><v a=""><!--true--><?p 1?></v></r>`)
	if err != nil {
		t.Fatal(err)
	}
	var pool NodeSet
	for _, c := range doc.Children[0].Children {
		pool = append(append(pool, c, c.Attrs[0]), c.Children...)
	}
	typed := xmltree.NewText("true")
	typed.SetTypeAnno(int32(XSboolean))
	pool = append(pool, typed)
	sets := []NodeSet{nil}
	for i := range pool {
		for j := range pool {
			sets = append(sets, NodeSet{pool[i], pool[j]})
		}
		sets = append(sets, NodeSet{pool[i]})
	}
	answered := 0
	for _, ns := range sets {
		for _, b := range []Object{true, false, "true", nil} {
			for _, op := range []string{"=", "!=", "<", ">="} {
				for _, swap := range []bool{false, true} {
					l, r := operand{nodes: ns, isNodes: true}, operand{v: b}
					la, _ := atomizeNodes(ns)
					ra, _ := Atomize(b)
					if swap {
						l, r, la, ra = r, l, ra, la
					}
					got, ok := plainBoolGeneral(op, &l, &r)
					if !ok {
						continue
					}
					answered++
					want, err := generalComparisonItems(op, la, ra, &Context{})
					if err != nil || got != want {
						t.Fatalf("%v %s %v (swapped %v): %v, generally %v %v", la, op, ra, swap, got, want, err)
					}
				}
			}
		}
	}
	if answered < 150 {
		t.Fatalf("answered only %d comparisons", answered)
	}
}
