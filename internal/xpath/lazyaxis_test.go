package xpath

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

type lazyVars map[string]Object

func (v lazyVars) ResolveVar(_, local string) (Object, bool) { o, ok := v[local]; return o, ok }

// lazyRandomXML writes a random document of a few element names, text,
// comments and attributes, with IDs and references among them.
func lazyRandomXML(r *rand.Rand, size int) string {
	var b strings.Builder
	id := 0
	var elem func(depth int)
	elem = func(depth int) {
		name := []string{"a", "b", "c"}[r.Intn(3)]
		id++
		fmt.Fprintf(&b, `<%s id="n%d"`, name, id)
		if r.Intn(2) == 0 {
			fmt.Fprintf(&b, ` t="%d"`, r.Intn(3))
		}
		b.WriteString(">")
		for k := r.Intn(6); k > 0 && id < size; k-- {
			switch r.Intn(8) {
			case 0:
				b.WriteString("<!--c-->")
			case 1, 2:
				fmt.Fprintf(&b, "x%d", r.Intn(4))
			default:
				if depth < 7 {
					elem(depth + 1)
				}
			}
		}
		fmt.Fprintf(&b, "</%s>", name)
	}
	b.WriteString("<r>")
	for id < size {
		elem(0)
	}
	b.WriteString("</r>")
	return b.String()
}

// lazyUnnumbered copies a tree node for node without numbering it, as one
// built at run time is before anything numbers it.
func lazyUnnumbered(n *xmltree.Node) *xmltree.Node {
	c := &xmltree.Node{Kind: n.Kind, NameRef: n.NameRef, Value: n.Value}
	for _, a := range n.Attrs {
		c.Attrs = append(c.Attrs, &xmltree.Node{Kind: a.Kind, NameRef: a.NameRef, Value: a.Value, Parent: c})
	}
	for _, k := range n.Children {
		kc := lazyUnnumbered(k)
		kc.Parent = c
		c.Children = append(c.Children, kc)
	}
	return c
}

// lazyTrees is every kind of tree the axes meet: a parsed one, one without
// document order numbers, and the items of a sequence under a collector.
func lazyTrees(t testing.TB, r *rand.Rand, size int) []*xmltree.Node {
	t.Helper()
	doc, err := xmltree.Parse(lazyRandomXML(r, size))
	if err != nil {
		t.Fatal(err)
	}
	forest := lazyUnnumbered(doc.Children[0])
	forest.Kind, forest.NameRef, forest.Attrs = xmltree.KindDocument, nil, nil
	forest.SetNoAtomicMerge(true)
	return []*xmltree.Node{doc, lazyUnnumbered(doc), forest}
}

func lazyAllNodes(root *xmltree.Node) NodeSet {
	out := NodeSet{root}
	out = append(out, root.Attrs...)
	for _, c := range root.Children {
		out = append(out, lazyAllNodes(c)...)
	}
	return out
}

func lazyShow(v Object, err error) string {
	if err != nil {
		return "error " + err.Error()
	}
	var b strings.Builder
	for _, it := range Items(v) {
		if n, ok := it.(*xmltree.Node); ok {
			fmt.Fprintf(&b, "%p ", n)
		} else {
			fmt.Fprintf(&b, "%T:%s ", it, ToString(it))
		}
	}
	return b.String()
}

// lazyBoth evaluates f with the shortcuts and without them.
func lazyBoth(f func() string) (with, without string) {
	with = f()
	disableLazy = true
	defer func() { disableLazy = false }()
	return with, f()
}

// TestFollowingPrecedingWalks compares the following and preceding axes with
// their definition: the nodes of the tree after (before) the context node in
// document order that are not its descendants (ancestors).
func TestFollowingPrecedingWalks(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for round := 0; round < 12; round++ {
		for ti, root := range lazyTrees(t, r, 40) {
			for _, n := range lazyAllNodes(root) {
				if n.NoAtomicMerge() {
					continue // the collector is no node of the sequence
				}
				anchor := n
				if n.Kind == xmltree.KindAttribute {
					anchor = n.Parent
				}
				all := NodeSet{effectiveRoot(anchor)}
				collectDescendants(all[0], &all)
				at := -1
				for i, c := range all {
					if c == anchor {
						at = i
					}
				}
				var fol, prec NodeSet
				for i, c := range all {
					switch {
					case at < 0:
					case i > at && !isAncestorOf(n, c):
						fol = append(fol, c)
					case i < at && !isAncestorOf(c, n):
						prec = append(NodeSet{c}, prec...)
					}
				}
				if got, want := lazyShow(followingNodes(n), nil), lazyShow(fol, nil); got != want {
					t.Fatalf("tree %d: following of %v:\n got %s\nwant %s", ti, n.QName(), got, want)
				}
				if got, want := lazyShow(precedingNodes(n), nil), lazyShow(prec, nil); got != want {
					t.Fatalf("tree %d: preceding of %v:\n got %s\nwant %s", ti, n.QName(), got, want)
				}
			}
		}
	}
}

// TestLazyStepsMatchGeneral evaluates steps on every axis with every
// positional predicate shape, existence tests and steps over many context
// nodes both ways, from every node of random trees.
func TestLazyStepsMatchGeneral(t *testing.T) {
	axes := []string{"child", "attribute", "descendant", "descendant-or-self", "following-sibling",
		"preceding-sibling", "following", "preceding", "ancestor", "ancestor-or-self", "self", "parent"}
	tests := []string{"*", "a", "node()", "text()", "comment()"}
	preds := []string{"", "[1]", "[2]", "[last()]", "[last()-1]", "[position()=2]", "[position()<3]", "[position()>=2]",
		"[position()!=1]", "[2<position()]", "[position()<last()]", "[position()=last()]", "[position()=$two]", "[$two]",
		"[$half]", "[position()<$half]", "[$none]", "[$yes]", "[$node]", "[$str]", "[1][1]", "[2][self::a]", "[self::a][1]", "[@t][last()]",
		"[position()=(1,3)]", "[@t='1'][1]", "[@t][2]", "[@t=1][2][1]", "[@t][1][self::a]", "[position()=(1,2)][2]", "[number(@t)]", "[(position()=2, 1)[1]]", "[count(../*)>1][1]", "[0]", "[-1]", "[1.0]", "[$two+1]", "[position() le $two]", "[position()=$dec]", "[last()>1]", "[$seq]",
		"[position()=(1 to 2)]", "[position()=(2 to 1)]", "[position()=($two to last())]", "[(0 to $two)=position()]", "[position()=($two to $none)]", "[position()=($half to 3)]", "[position()=(-3 to 99999999999)]", "[position()>1 and position()<4]",
		"[position() ge $two and position() lt last()]", "[position()>9 and position()<$str]", "[position()<$node]", "[position()=$num]", "[position()>=$num and $two>=position()]", "[position()>1 and position()!=2]", "[position()<=count($seq)]", "[position()=string-length('ab')]", "[position()>1 and @t]"}
	var exprs []string
	for _, a := range axes {
		for _, n := range tests {
			for _, p := range preds {
				exprs = append(exprs, a+"::"+n+p)
			}
			step := a + "::" + n
			exprs = append(exprs, "exists("+step+")", "empty("+step+"[@t])", "exists("+step+"[@t='1'])", "boolean("+step+"[number(@t)])", "*["+step+"[@t]]", "("+step+"[@t])[2]", "(//"+n+"[@t])[2]", "exists("+step+"[position()=last()])", "not("+step+")", "boolean("+step+")", "*["+step+"]",
				"count("+step+")", "../*/"+step, "(.|../*|../*/*)/"+step, "("+step+")[2]", "("+step+")[1][self::a]", "("+step+")[position()<$two]",
				"//b/"+step, "(//b/"+step+")[3]", "if ("+step+") then 1 else 2")
		}
	}
	parsed := make([]*Parsed, len(exprs))
	for i, e := range exprs {
		p, err := Parse(e)
		if err != nil {
			t.Fatalf("%s: %v", e, err)
		}
		parsed[i] = p
	}
	num := &xmltree.Node{Kind: xmltree.KindAttribute, Value: "2"}
	r := rand.New(rand.NewSource(2))
	for round := 0; round < 2; round++ {
		for ti, root := range lazyTrees(t, r, 16) {
			vars := lazyVars{"two": NewInteger(2), "half": NewDouble(2.5), "none": Sequence(nil), "yes": true, "node": NodeSet{root},
				"str": "", "num": NodeSet{num}, "dec": lazyDecimal(t, "2.0"), "seq": Sequence{NewInteger(1), NewInteger(2)}}
			for ni, n := range lazyAllNodes(root) {
				if ni%2 == 1 && round == 0 {
					continue
				}
				for i, p := range parsed {
					with, without := lazyBoth(func() string {
						ctx := &Context{Node: n, Pos: 1, Size: 1, Vars: vars, ArgStack: NewArgStack()}
						v, err := p.Eval(ctx)
						return lazyShow(v, err)
					})
					if with != without {
						t.Fatalf("tree %d, node %d %v: %s\n got %s\nwant %s", ti, ni, n.QName(), exprs[i], with, without)
					}
				}
			}
		}
	}
}

// lazyDecimal is a decimal test value.
func lazyDecimal(t testing.TB, s string) *Atomic {
	t.Helper()
	a, err := CastTo(NewString(s), XSdecimal)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TestPatternMemosMatchGeneral matches every node of random trees, in
// document order, backwards and shuffled, with one ArgStack kept over all of
// them, against patterns whose predicates and leading expressions the
// matcher remembers something for.
func TestPatternMemosMatchGeneral(t *testing.T) {
	pats := []string{"a[1]", "a[2]", "a[last()]", "a[position() mod 2 = 1]", "a[position()!=last()]", "a[@t='1']",
		"a[@t='1'][2]", "*[self::a][position()=2]", "a[@t][last()]", "node()[2]", "text()[1]", "a[$two]", "a[position()<$two][1]",
		"b/a[1]", "b//a[position()>1]", "a[number(@t)]", "a[count(../*)]", "a[.='x1']", "a[some $x in . satisfies position()=2]",
		"a[let $p := position() return $p=2]", "@t", "@*[1]", "a except a[@t='1']", "(a|b) except b[1]", "//a intersect //*[@t]",
		"descendant::a except child::a", "$nodes", "$nodes/a", "$nodes//b", "id('n3')", "id('n3 n5')/*", "element-with-id('n4')", "a[(position()=1, 2)[1]]"}
	r := rand.New(rand.NewSource(3))
	for round := 0; round < 6; round++ {
		for ti, root := range lazyTrees(t, r, 60) {
			nodes := lazyAllNodes(root)
			var some NodeSet
			for i, n := range nodes {
				if i%3 == 0 && n.Kind == xmltree.KindElement {
					some = append(some, n)
				}
			}
			vars := lazyVars{"two": NewInteger(2), "nodes": some}
			order := append(NodeSet{}, nodes...)
			switch round % 3 {
			case 1:
				reverseNodes(order)
			case 2:
				r.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
			}
			for _, src := range pats {
				p, err := ParsePattern(src)
				if err != nil {
					t.Fatalf("%s: %v", src, err)
				}
				with, without := lazyBoth(func() string {
					var b strings.Builder
					args := NewArgStack()
					for i, n := range order {
						ok, err := p.Match(n, &Context{Node: n, Pos: 1, Size: 1, Vars: vars, ArgStack: args})
						fmt.Fprintf(&b, "%d:%v %v ", i, ok, err)
					}
					return b.String()
				})
				if with != without {
					t.Fatalf("round %d tree %d: %s:\n got %s\nwant %s", round, ti, src, with, without)
				}
			}
		}
	}
}

// TestIDIndexMatchesWalk compares fn:id, fn:element-with-id and fn:idref
// answered from the index with the walk, on trees with DTD-typed and
// schema-typed IDs and on ones without numbers.
func TestIDIndexMatchesWalk(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	for ti, root := range lazyTrees(t, r, 80) {
		for i, n := range lazyAllNodes(root) {
			switch {
			case n.Kind == xmltree.KindAttribute && n.Local() == "t":
				n.SetIDKind(xmltree.IDKindIDREFS)
				n.Value = fmt.Sprintf("n%d n%d", r.Intn(80), r.Intn(9))
			case n.Kind == xmltree.KindElement && i%7 == 0:
				n.SetIDKind(xmltree.IDKindID) // an element whose value is an ID
			}
		}
		args := NewArgStack()
		for q := 0; q < 300; q++ {
			f := []string{"id", "element-with-id", "idref"}[q%3]
			arg := []string{"'n%d'", "'n%d n%d x1'", "('n%d','n%d','x2x1')", "' n%d '"}[r.Intn(4)]
			switch strings.Count(arg, "%d") {
			case 1:
				arg = fmt.Sprintf(arg, r.Intn(80))
			case 2:
				arg = fmt.Sprintf(arg, r.Intn(80), r.Intn(9))
			}
			p, err := Parse(f + "(" + arg + ")")
			if err != nil {
				t.Fatal(err)
			}
			with, without := lazyBoth(func() string {
				v, err := p.Eval(&Context{Node: root, Pos: 1, Size: 1, ArgStack: args})
				return lazyShow(v, err)
			})
			if with != without {
				t.Fatalf("tree %d: %s(%s):\n got %s\nwant %s", ti, f, arg, with, without)
			}
		}
		if args.ids == nil || !args.ids.ents[0].built {
			t.Fatal("the index was never used")
		}
	}
}
