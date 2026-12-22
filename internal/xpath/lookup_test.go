package xpath

import (
	"fmt"
	"math/rand"
	"regexp"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Paths and filters that pick nodes by a compared value, for one reference
// after the other, against the ordinary evaluation.
func TestLookupsMatchWalk(t *testing.T) {
	keys := []string{"@t", "@id", "a", "text()", "string(@t)", "number(@t)", "@t + 1", "name()", "local-name()", ".", "b/@t", "xs:integer(@t)", "string-length(@id)", "count(*)", "(@t, @id)", "@zz", "xs:date('2020-01-01')", "(@t = '1')", "upper-case(@id)", "concat(@t, '-', @id)"}
	others := []string{"$x", "$x/@t", "string($x/@t)", "number($x/@t)", "$n", "$n + 1", "$many", "$nums", "$mixed", "()", "'1'", "1", "1.0", "1e0", "xs:float(1)", "xs:date('2020-01-01')", "$x/a", "name($x)", "true()", "$x/@t/number()", "xs:untypedAtomic('2')", "xs:decimal('0.1')", "$x/@*"}
	forms := []string{"//*[%s = %s]", "//a[%s = %s]/@id", "$all[%s = %s]", "$all[%s eq %s]", "/*/*[%s = %s]", "//b[%s eq %s]", "//*[%s = %s][1]", "//*[%s = %s and @t]", "//*[%s = %s][@id][*]/..", "$all[%s = %s][last()]", "$y/preceding-sibling::*[%s = %s]", "$y/following-sibling::a[%s = %s]/@t", "$y/preceding-sibling::*[%s = %s][1]", "$y/preceding::*[%s = %s][2]", "$y/following::a[%s = %s]", "count($y/preceding-sibling::*[%s = %s])", "exists(//a[%s = %s])", "(//*[%s = %s])[1]", "not($y/following-sibling::*[%s = %s])", "$y/*[%s = %s]", "/descendant::*[%s = %s][2]", "//*[%s = %s][position() < 3]"}
	r := rand.New(rand.NewSource(9))
	flat := "<r>"
	for i := 0; i < 90; i++ {
		flat += fmt.Sprintf(`<%s t="%s" id="%d">%d<a>%d</a></%[1]s>`, []string{"a", "b"}[r.Intn(2)], []string{"1", "2", "01", " 1", "x", "3", "1.0", "NaN", ""}[r.Intn(9)], r.Intn(20), r.Intn(4), r.Intn(3))
	}
	doc, err := xmltree.Parse(flat + "</r>")
	if err != nil {
		t.Fatal(err)
	}
	nested := lazyTrees(t, r, 120)[0]
	typed := []*xmltree.Node{
		typedTree(t, flat+"</r>", map[string]AtomType{"t": XSinteger, "id": XSinteger}), // @t of some only
		typedTree(t, regexp.MustCompile(`t="(x|1.0|NaN|)"`).ReplaceAllString(flat, `t="7"`)+"</r>", map[string]AtomType{"t": XSinteger, "id": XSstring, "a": XSdecimal}),
		typedTree(t, regexp.MustCompile(`t="(x|)"`).ReplaceAllString(flat, `t="7"`)+"</r>", map[string]AtomType{"t": XSdouble, "id": XSfloat, "b": XSstring}),
	}
	compared := 0
	for _, root := range append(typed, doc, lazyUnnumbered(doc), nested) {
		nodes := lazyAllNodes(root)
		var elems NodeSet
		for _, n := range nodes {
			if n.Kind == xmltree.KindElement {
				elems = append(elems, n)
			}
		}
		for _, f := range forms {
			for _, k := range keys {
				for oi := 0; oi < 4; oi++ {
					o := others[r.Intn(len(others))]
					src := fmt.Sprintf(f, k, o)
					if r.Intn(3) == 0 {
						src = fmt.Sprintf(f, o, k)
					}
					p, err := Parse(src)
					if err != nil {
						t.Fatalf("%s: %v", src, err)
					}
					stack := NewArgStack()
					for i := 0; i < 12; i++ {
						vars := mapVars{"x": NodeSet{elems[r.Intn(len(elems))]}, "y": NodeSet{elems[r.Intn(len(elems))]}, "all": elems, "n": NewInteger(int64(r.Intn(4))),
							"many": elems[:3:3], "nums": Sequence{NewInteger(1), NewDouble(2.5), 3.0}, "mixed": Sequence{NewInteger(1), "x", NewUntyped("01")}}
						ev := func(s *ArgStack) string {
							v, err := p.Eval(&Context{Node: elems[0], CtxItem: elems[0], Pos: 1, Size: 1, ArgStack: s, Vars: vars})
							return growErr(v, err)
						}
						got := ev(stack)
						disableLazy, disableEqIndex = true, true
						want := ev(NewArgStack())
						disableLazy, disableEqIndex = false, false
						if stops := regexp.MustCompile(`\)?\]\)?\[(1|2|position.*)\]$|^(exists|not)`); got != want && strings.HasPrefix(want, "err:") && stops.MatchString(src) {
							continue // the walk ended before the node with the error
						}
						if got != want {
							t.Fatalf("%s, evaluation %d: looked up %.300s, walked %.300s", src, i, got, want)
						}
						compared++
					}
				}
			}
		}
	}
	t.Log(compared, "compared")
}

// typedTree parses src and annotates the attributes and elements of the names
// in types whose values the type has.
func typedTree(t *testing.T, src string, types map[string]AtomType) *xmltree.Node {
	t.Helper()
	doc, err := xmltree.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range lazyAllNodes(doc) {
		for _, x := range append([]*xmltree.Node{n}, n.Attrs...) {
			if ty, ok := types[x.Name.Local]; ok {
				if _, err := CastTo(NewUntyped(x.StringValue()), ty); err == nil {
					x.SetTypeAnno(int32(ty))
				}
			}
		}
	}
	return doc
}
