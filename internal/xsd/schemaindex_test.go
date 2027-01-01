package xsd

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The checks of round 27 against the walks they replaced, kept here.

func scanUPA(sch *Schema, root *particle) error {
	if root == nil {
		return nil
	}
	root, _ = upaUnfold(root)
	follow := map[*particle][]*particle{}
	scanFollow(root, follow, map[*modelGroup]bool{})

	var first []*particle
	newUPASets().first(root, &first, map[*modelGroup]bool{})
	names := map[*ElementDecl]map[xname]bool{}
	if err := scanNoCollision(sch, first, names); err != nil {
		return err
	}
	for _, set := range follow {
		if err := scanNoCollision(sch, set, names); err != nil {
			return err
		}
	}
	return nil
}

func scanNoCollision(sch *Schema, set []*particle, cache map[*ElementDecl]map[xname]bool) error {
	byName := map[xname]*particle{}
	var wilds []*particle
	for _, pos := range set {
		switch t := pos.term.(type) {
		case *ElementDecl:
			for n := range upaMatchNames(sch, t, cache) {
				if prev, exists := byName[n]; exists && prev != pos {
					return invalidf("", "content model is not deterministic (UPA): element %s", n)
				}
				byName[n] = pos
			}
		case *wildcard:
			// Wildcard-vs-wildcard competition violates UPA in BOTH versions:
			// XSD 1.1 §3.8.6.4 only made wildcards weak against ELEMENT
			// declarations (wildI009/010/013/014, all243, all305).
			for _, other := range wilds {
				if other == pos {
					continue
				}
				if wildcardsOverlap(other.term.(*wildcard), t) {
					return invalidf("", "content model is not deterministic (UPA): overlapping wildcards")
				}
			}
			if sch.version == Version10 {
				// Element-vs-wildcard overlap (cos-nonambig, 1.0 only — in 1.1
				// the element declaration wins the competition): a wildcard
				// admitting a sibling element position's name competes with it.
				// Match names include substitution members. Safe only now that
				// maxOccurs=0 particles are pruned (particlesJd005/Jf005).
				for _, epos := range set {
					ed, isEl := epos.term.(*ElementDecl)
					if !isEl || epos == pos {
						continue
					}
					for n := range upaMatchNames(sch, ed, cache) {
						if wildcardMatches(t, n) {
							return invalidf("", "content model is not deterministic (UPA): element %s vs wildcard", n)
						}
					}
				}
			}
			wilds = append(wilds, pos)
		}
	}
	return nil
}

func scanFollow(p *particle, follow map[*particle][]*particle, seen map[*modelGroup]bool) {
	if p != nil && p.max == 0 {
		return // a maxOccurs=0 particle contributes no positions
	}
	if p == nil {
		return
	}
	if t, ok := p.term.(*modelGroup); ok {
		if seen[t] {
			return
		}
		seen[t] = true
		defer delete(seen, t)
		switch t.compositor {
		case cSeq:
			for i := range t.particles {
				var lastI []*particle
				newUPASets().last(t.particles[i], &lastI, map[*modelGroup]bool{})
				var firstNext []*particle
				for j := i + 1; j < len(t.particles); j++ {
					newUPASets().first(t.particles[j], &firstNext, map[*modelGroup]bool{})
					if !upaNullable(t.particles[j]) {
						break
					}
				}
				for _, l := range lastI {
					follow[l] = append(follow[l], firstNext...)
				}
			}
		case cAll:
			// In an all-group any member may follow any other.
			for i := range t.particles {
				var lastI []*particle
				newUPASets().last(t.particles[i], &lastI, map[*modelGroup]bool{})
				for j := range t.particles {
					if i == j {
						continue
					}
					var firstJ []*particle
					newUPASets().first(t.particles[j], &firstJ, map[*modelGroup]bool{})
					for _, l := range lastI {
						follow[l] = append(follow[l], firstJ...)
					}
				}
			}
		}
		for _, sub := range t.particles {
			scanFollow(sub, follow, seen)
		}
	}
	// A repeatable particle can loop: its last positions are followed by its
	// first. A counted particle with min == max never offers a loop-vs-exit
	// CHOICE (unrolled it is deterministic: loop until min, then exit), and the
	// cross-iteration first-set edges are already carried by every edge entering
	// the particle — so adding the loop edge there only manufactures collisions
	// between loop and exit successors that the unrolled model does not have
	// (mgZ005: b{2,2} followed by b{1,1} is valid).
	if p.max == unbounded || (p.max > 1 && p.min != p.max) {
		var fp, lp []*particle
		newUPASets().first(p, &fp, map[*modelGroup]bool{})
		newUPASets().last(p, &lp, map[*modelGroup]bool{})
		for _, l := range lp {
			follow[l] = append(follow[l], fp...)
		}
	}
}

func (s *Schema) scanElementName(decl *ElementDecl, nn xname) bool {
	if nn == decl.name && s.takesName(decl) {
		return true
	}
	// Substitution groups expand only from the GLOBAL head declaration — a
	// local element that happens to share a head's name has no members
	// (elemZ021b/f, elemZ023; mirrors the upaMatchNames guard).
	if s.elements[decl.name] != decl {
		return false
	}
	seen := map[xname]bool{}
	var walk func(h xname) bool
	walk = func(h xname) bool {
		for _, m := range s.substMembers[h] {
			if seen[m.name] {
				continue
			}
			seen[m.name] = true
			if m.name == nn && s.takesName(m) && s.substitutionAllowed(decl, m) {
				return true
			}
			if walk(m.name) {
				return true
			}
		}
		return false
	}
	return walk(decl.name)
}

func (s *Schema) scanBranchesDisjoint(mg *modelGroup, cache map[*ElementDecl]map[xname]bool) bool {
	type first struct {
		names map[xname]bool
		wilds []*wildcard
	}
	firsts := make([]first, 0, len(mg.particles))
	for _, br := range mg.particles {
		f := first{names: map[xname]bool{}}
		collectFirst(s, br, &f.names, &f.wilds, cache, map[*modelGroup]bool{})
		firsts = append(firsts, f)
	}
	for i := range firsts {
		for j := i + 1; j < len(firsts); j++ {
			for n := range firsts[i].names {
				if firsts[j].names[n] {
					return false
				}
			}
			if len(firsts[i].wilds) > 0 && len(firsts[j].wilds) > 0 {
				return false // wildcard-vs-wildcard first overlap: stay conservative
			}
			for _, w := range firsts[i].wilds {
				for n := range firsts[j].names {
					if wildcardMatches(w, n) {
						return false
					}
				}
			}
			for _, w := range firsts[j].wilds {
				for n := range firsts[i].names {
					if wildcardMatches(w, n) {
						return false
					}
				}
			}
		}
	}
	return true
}

// TestSchemaChecksMatchScans builds random content models over elements with
// substitution groups and compares the determinism check, the membership test
// and the disjointness of a choice's branches with the walks.
func TestSchemaChecksMatchScans(t *testing.T) {
	r := rand.New(rand.NewSource(26))
	bad, members, joint := 0, 0, 0
	const rounds = 60000
	for i := 0; i < rounds; i++ {
		s := &Schema{version: []Version{Version10, Version11}[i%2], elements: map[xname]*ElementDecl{}, substMembers: map[xname][]*ElementDecl{}}
		var decls []*ElementDecl
		for j := 0; j < 8; j++ {
			d := &ElementDecl{name: xname{Local: fmt.Sprintf("e%d", j)}, abstract: r.Intn(6) == 0}
			for k := 0; k < j; k++ {
				if r.Intn(9) == 0 && (len(d.substGroups) == 0 || s.version == Version11) {
					d.substGroups = append(d.substGroups, decls[k].name)
				}
			}
			if r.Intn(8) == 0 {
				d.blocked = map[string]bool{"substitution": true}
			}
			s.elements[d.name] = d
			decls = append(decls, d)
		}
		(&compiler{sch: s, globals: decls}).buildSubstitutionGroups()
		// Local declarations of the same names.
		for j := 0; j < 3; j++ {
			decls = append(decls, &ElementDecl{name: xname{Local: fmt.Sprintf("e%d", j)}})
		}
		for _, d := range decls {
			for j := 0; j < 9; j++ {
				n := xname{Local: fmt.Sprintf("e%d", j)}
				if got, want := s.matchesElementName(d, n), s.scanElementName(d, n); got != want {
					t.Fatalf("round %d: %s under %s: %v, want %v", i, n, d.name, got, want)
				} else if want && n != d.name {
					members++
				}
			}
		}
		var model func(depth int) *particle
		model = func(depth int) *particle {
			p := &particle{min: r.Intn(2), max: []int{1, 1, 1, 0, 2, unbounded}[r.Intn(6)]}
			if p.max != unbounded && p.min > p.max {
				p.min = p.max
			}
			switch {
			case depth > 0 && (depth == 3 || r.Intn(2) == 0):
				mg := &modelGroup{compositor: []compositor{cSeq, cChoice, cAll}[r.Intn(3)]}
				for j := r.Intn(4); j >= 0; j-- {
					mg.particles = append(mg.particles, model(depth-1))
				}
				p.term = mg
			case r.Intn(12) == 0:
				p.term = &wildcard{nsMode: []string{"any", "other"}[r.Intn(2)], targetNS: []string{"", "t"}[r.Intn(2)]}
			default:
				p.term = decls[r.Intn(len(decls))]
			}
			return p
		}
		p := model(1 + r.Intn(3))
		got, want := checkUPA(s, p), scanUPA(s, p)
		if (got == nil) != (want == nil) {
			t.Fatalf("round %d: %v, want %v", i, got, want)
		}
		if want != nil {
			bad++
		}
		ch := &modelGroup{compositor: cChoice}
		for j := 0; j < choiceIndexMin+r.Intn(8); j++ {
			ch.particles = append(ch.particles, model(r.Intn(2)))
		}
		if s.indexChoice(ch); ch.byName == nil {
			t.Fatal("a long choice without an index")
		}
		for j := 0; j < 9; j++ {
			n := xname{Local: fmt.Sprintf("e%d", j)}
			var want *particle
			for _, br := range ch.particles {
				if br.max != 0 && s.firstAcceptsTerm(br.term, n) {
					want = br
					break
				}
			}
			if got := s.branchFor(ch, n); got != want {
				t.Fatalf("round %d: %s: another branch of the choice", i, n)
			}
		}
		if mg, ok := p.term.(*modelGroup); ok {
			g := s.choiceBranchesDisjoint(mg, map[*ElementDecl]map[xname]bool{})
			if w := s.scanBranchesDisjoint(mg, map[*ElementDecl]map[xname]bool{}); g != w {
				t.Fatalf("round %d: branches disjoint %v, want %v", i, g, w)
			} else if !w {
				joint++
			}
		}
	}
	t.Log(rounds, "models,", bad, "not deterministic,", joint, "with branches in common,", members, "substitutions")
	if bad < rounds/20 || bad > rounds*19/20 || members == 0 {
		t.Error("one-sided")
	}
}

// TestEnumIndexMatchesScan compares a prepared enumeration with the scan.
func TestEnumIndexMatchesScan(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	pools := map[xpath.AtomType]string{
		xpath.XSstring:   "a b ab A 1 01 1.0 x-y é ß",
		xpath.XSdecimal:  "1 01 1.0 +1 -0 0 2.50 2.5 99999999999999999999 99999999999999999999.0 x",
		xpath.XSdouble:   "1 1e0 NaN INF -INF 0 -0 1.5 15e-1 x",
		xpath.XSdate:     "2024-01-01 2024-01-01Z 2024-01-01+00:00 2024-01-02 2024-01-01-14:00 x",
		xpath.XSdateTime: "2024-01-01T00:00:00 2023-12-31T24:00:00 2024-01-01T00:00:00Z 2024-01-01T01:00:00+01:00",
		xpath.XSduration: "P1Y P12M P1D PT24H P0D PT0S P30D P1M",
		xpath.XSboolean:  "true 1 false 0 x",
		xpath.XSanyURI:   "a b A http://x",
	}
	found, missing := 0, 0
	for prim, pool := range pools {
		words := strings.Fields(pool)
		for i := 0; i < 300; i++ {
			f := &facetSet{hasEnum: true}
			for j := 0; j < enumIndexMin+r.Intn(4); j++ {
				f.enumeration = append(f.enumeration, words[r.Intn(len(words))])
			}
			x := *f
			x.indexEnum(prim)
			if x.enum == nil {
				t.Fatal("not prepared")
			}
			for _, v := range words {
				got, want := x.checkPatternEnumIn(v, prim, nil), f.checkPatternEnumIn(v, prim, nil)
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("%v %q in %q: %v, want %v", prim, v, f.enumeration, got, want)
				}
				if want == nil {
					found++
				} else {
					missing++
				}
			}
		}
	}
	t.Log(found, "found,", missing, "not")
}

// TestCollectorPathsMatchElementPath asks for the paths of the elements of a
// tree in document order, twice each, and in no order.
func TestCollectorPathsMatchElementPath(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	var b strings.Builder
	b.WriteString("<r>")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&b, "<%[1]s>x<c/><d/><c/></%[1]s>text", []string{"a", "b"}[r.Intn(2)])
	}
	b.WriteString("<big>" + strings.Repeat("<c/><d/>", 50) + "</big></r>")
	doc, err := xmltree.Parse(b.String())
	if err != nil {
		t.Fatal(err)
	}
	var all []*xmltree.Node
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		for _, k := range n.Children {
			if k.Kind == xmltree.KindElement {
				all = append(all, k, k)
				walk(k)
			}
		}
	}
	walk(doc)
	c := &collector{}
	for round := 0; round < 3; round++ {
		for _, n := range all {
			if got, want := c.path(n), elementPath(n); got != want {
				t.Fatalf("round %d: %s, want %s", round, got, want)
			}
		}
		r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	}
}

// TestAssertionsWithOwnStack evaluates assertions over typed trees with the
// stack large trees get and with the shared one.
func TestAssertionsWithOwnStack(t *testing.T) {
	r := rand.New(rand.NewSource(6))
	defer func(n int) { assertStackMin = n }(assertStackMin)
	tests := []string{"every $i in i satisfies count(i[@k = $i/@k]) = 1", "not(i[@k = preceding-sibling::i/@k])", "not(i[@s = following-sibling::i/@s])",
		"every $i in i satisfies exists(i[@k = $i/@k + 1]) or $i/@k = max(i/@k)", "every $i in i satisfies i[@s = $i/@s][1]/@k le $i/@k", "count(distinct-values(i/@k)) = count(i)",
		"every $n in 2 to count(i) satisfies i[$n]/@k ge i[$n - 1]/@k", "i/@k = i/@m", "every $i in i satisfies sum($i/preceding-sibling::i/@k) lt 9000", "some $i in i satisfies i[@d = $i/@d][2]"}
	outcomes := map[bool]int{}
	for ti, test := range tests {
		sch, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="r"><xs:complexType><xs:sequence><xs:element name="i" maxOccurs="unbounded"><xs:complexType>` +
			`<xs:attribute name="k" type="xs:integer"/><xs:attribute name="s" type="xs:string"/><xs:attribute name="d" type="xs:date"/><xs:attribute name="m" type="xs:double"/></xs:complexType></xs:element></xs:sequence><xs:assert test="` + test + `"/></xs:complexType></xs:element></xs:schema>`}, "", Version11)
		if err != nil {
			t.Fatalf("%s: %v", test, err)
		}
		for round := 0; round < 30; round++ {
			var b strings.Builder
			n := 2 + r.Intn(60)
			for i := 0; i < n; i++ {
				k := i
				if r.Intn(60) == 0 {
					k = r.Intn(60)
				}
				fmt.Fprintf(&b, `<i k="%d" s="s%d" d="2024-01-%02d" m="%d.0"/>`, k, []int{i, k}[r.Intn(2)], 1+r.Intn(28), 100+r.Intn(200))
			}
			inst := "<r>" + b.String() + "</r>"
			assertStackMin = 0
			own, err1 := sch.Validate(inst)
			assertStackMin = 1 << 30
			shared, err2 := sch.Validate(inst)
			if fmt.Sprintf("%+v %v", own, err1) != fmt.Sprintf("%+v %v", shared, err2) {
				t.Fatalf("test %d, %s: %v with its own stack, %v with the shared one", ti, inst, own, shared)
			}
			outcomes[own.Valid]++
		}
	}
	t.Log(outcomes)
	if outcomes[true] < 30 || outcomes[false] < 30 {
		t.Error("one-sided")
	}
}

// Schemas whose checks once took time that grew with the cube of their size: a chain of
// extensions, and many wildcards of one namespace each.
func TestLongChainsAndManyWildcards(t *testing.T) {
	const n = 1200
	var chain, wild strings.Builder
	chain.WriteString(`<xs:complexType name="t0"/>`)
	for i := range n {
		fmt.Fprintf(&chain, `<xs:complexType name="t%d"><xs:complexContent><xs:extension base="t%d"><xs:sequence><xs:element name="e%[2]d"/></xs:sequence><xs:attribute name="a%[2]d"/></xs:extension></xs:complexContent></xs:complexType>`, i+1, i)
		fmt.Fprintf(&wild, `<xs:any namespace="u%d" minOccurs="0"/>`, i)
	}
	for _, v := range []Version{Version10, Version11} {
		for _, c := range []struct{ schema, want string }{
			{chain.String(), ""},
			{chain.String() + fmt.Sprintf(`<xs:complexType name="d"><xs:complexContent><xs:extension base="t%d"><xs:attribute name="a7"/></xs:extension></xs:complexContent></xs:complexType>`, n), "a7"},
			{`<xs:complexType name="w"><xs:sequence>` + wild.String() + `</xs:sequence></xs:complexType>`, ""},
			{`<xs:complexType name="w"><xs:sequence>` + wild.String() + `<xs:any namespace="x u5"/></xs:sequence></xs:complexType>`, "overlapping wildcards"},
			{`<xs:complexType name="w"><xs:sequence>` + wild.String() + `<xs:any namespace="##other"/></xs:sequence></xs:complexType>`, "overlapping wildcards"},
			{`<xs:complexType name="w"><xs:sequence>` + wild.String() + `<xs:element name="e"/></xs:sequence></xs:complexType>`, ""},
		} {
			_, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">` + c.schema + `</xs:schema>`}, "", v)
			if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
				t.Errorf("version %v, %.80s…: %v, want %q", v, c.schema, err, c.want)
			}
		}
	}
	// In 1.0 an element competes with a wildcard that lists its namespace.
	const own = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="u" elementFormDefault="qualified"><xs:complexType name="w"><xs:sequence><xs:any namespace="v" minOccurs="0"/><xs:any namespace="##targetNamespace" minOccurs="0"/><xs:element name="e"/></xs:sequence></xs:complexType></xs:schema>`
	if _, err := Compile([]string{own}, "", Version10); err == nil || !strings.Contains(err.Error(), "vs wildcard") {
		t.Errorf("1.0: %v", err)
	}
	if _, err := Compile([]string{own}, "", Version11); err != nil {
		t.Errorf("1.1: %v", err)
	}
}
