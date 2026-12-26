package xsd

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Random content models and children: the automaton gives the verdict of the
// matcher it replaced, which counts every way of matching (anyPath); taking only
// the validation-path it finds no match where there is none, and what the counting
// matcher finds is one. MODEL_GEN and MODEL_SEED set the number of models and the
// seed.
func TestModelAutomatonMatchesReference(t *testing.T) {
	rounds, seed := 4000, int64(1)
	if v, err := strconv.Atoi(os.Getenv("MODEL_GEN")); err == nil {
		rounds = v
	}
	if v, err := strconv.ParseInt(os.Getenv("MODEL_SEED"), 10, 64); err == nil {
		seed = v
	}
	g := newModelGen(seed)
	r, s, names := g.r, g.s, g.names
	matches, seen, pathless := 0, 0, 0
	for round := 0; round < rounds; round++ {
		p, oc := g.model(), g.open()
		s.childModels, s.autos = map[*ComplexType]*childModel{}, nil // keep the automaton
		auto := s.autoOf(p)
		for k := 0; k < 12; k++ {
			var kids []*xmltree.Node
			var text []string
			for i := r.Intn(9); i > 0; i-- {
				n := names[r.Intn(len(names))]
				kids = append(kids, xmltree.NewElement(xmltree.Name{Space: n.Space, Local: n.Local}))
				text = append(text, n.Space+":"+n.Local)
			}
			say := func(what string, got, want any) {
				t.Fatalf("round %d: %s, open content %+v, children %s: %s: %v, reference %v", round, showModel(p), oc, strings.Join(text, " "), what, got, want)
			}
			want, _ := s.refMatchesOpen(p, kids, oc)
			auto.anyPath = true
			got, ok := s.autoMatch(p, kids, oc)
			if !ok || got != want {
				say("match", got, want)
			}
			if verdict, _ := s.contentMatchesOpen(p, kids, oc); verdict && !want {
				say("match without a path", verdict, want)
			}
			strict := &Schema{elements: s.elements, substMembers: s.substMembers}
			path, _ := strict.autoMatch(p, kids, oc)
			if path && !want {
				say("validation-path", path, want)
			}
			if oc == nil && s.particleDeterministic(p) {
				if got, _ := strict.contentMatches(p, kids); got != path {
					say("counting", got, path)
				}
			}
			if path != want {
				pathless++
			}
			for i, by := range strict.takers(p, oc, kids) {
				if path && by == nil {
					say("taker", i, by)
				}
			}
			seen++
			if !want {
				continue
			}
			matches++
		}
	}
	t.Logf("%d of %d matched, %d of them without a validation-path", matches, seen, pathless)
	if pathless == 0 {
		t.Error("no case where the validation-path matters")
	}
	if matches < seen/20 {
		t.Errorf("only %d of %d cases matched", matches, seen)
	}
}

// modelGen makes random content models of a few names, of which m may stand for
// the global a.
type modelGen struct {
	r     *rand.Rand
	s     *Schema
	names []xname
	decls map[xname]*ElementDecl
}

func newModelGen(seed int64) *modelGen {
	g := &modelGen{
		r:     rand.New(rand.NewSource(seed)),
		names: []xname{{Local: "a"}, {Local: "b"}, {Local: "c"}, {Local: "m"}, {Space: "u", Local: "x"}, {Space: "u", Local: "a"}},
		s:     &Schema{elements: map[xname]*ElementDecl{}, substMembers: map[xname][]*ElementDecl{}},
		decls: map[xname]*ElementDecl{},
	}
	for _, n := range g.names {
		g.decls[n] = &ElementDecl{name: n}
	}
	a, m := g.names[0], g.names[3]
	g.s.elements[a] = g.decls[a]
	g.s.elements[m] = &ElementDecl{name: m, substGroups: []xname{a}}
	g.s.substMembers[a] = []*ElementDecl{g.s.elements[m]}
	return g
}

func (g *modelGen) wild() *wildcard {
	w := &wildcard{process: "skip", nsMode: []string{"any", "other", "list"}[g.r.Intn(3)], namespaces: []string{""}}
	if g.r.Intn(3) == 0 {
		w.notNames = []xname{g.names[g.r.Intn(len(g.names))]}
	}
	return w
}

func (g *modelGen) bounds(p *particle) *particle {
	p.min = []int{0, 1, 1, 1, 2, 3}[g.r.Intn(6)]
	p.max = p.min + g.r.Intn(3)
	if g.r.Intn(3) == 0 {
		p.max = unbounded
	}
	return p
}

func (g *modelGen) part(depth int) *particle {
	switch k := g.r.Intn(10); {
	case k < 4 && depth > 0:
		return g.bounds(&particle{term: g.group(depth - 1)})
	case k == 4:
		return g.bounds(&particle{term: g.wild()})
	}
	return g.bounds(&particle{term: g.decls[g.names[g.r.Intn(4)]]})
}

func (g *modelGen) group(depth int) *modelGroup {
	mg := &modelGroup{compositor: []compositor{cSeq, cSeq, cChoice}[g.r.Intn(3)]}
	for i := g.r.Intn(4); i >= 0; i-- {
		mg.particles = append(mg.particles, g.part(depth))
	}
	return mg
}

func (g *modelGen) model() *particle {
	if g.r.Intn(4) != 0 {
		return g.bounds(&particle{term: g.group(2)})
	}
	mg := &modelGroup{compositor: cAll}
	for i := g.r.Intn(4); i >= 0; i-- {
		mg.particles = append(mg.particles, g.part(0))
	}
	return &particle{min: g.r.Intn(2), max: 1, term: mg}
}

func (g *modelGen) open() *openContent {
	if g.r.Intn(2) != 0 {
		return nil
	}
	return &openContent{mode: []string{"interleave", "suffix"}[g.r.Intn(2)], wc: g.wild()}
}

// loosen returns a copy of p with a bound, a group or a member changed, mostly
// so that it matches more.
func (g *modelGen) loosen(p *particle) *particle {
	q := *p
	if mg, ok := p.term.(*modelGroup); ok && len(mg.particles) > 0 && g.r.Intn(3) != 0 {
		ng := *mg
		ng.particles = append([]*particle(nil), mg.particles...)
		if i := g.r.Intn(len(ng.particles)); g.r.Intn(6) == 0 {
			ng.particles = append(ng.particles[:i], ng.particles[i+1:]...)
		} else {
			ng.particles[i] = g.loosen(ng.particles[i])
		}
		q.term = &ng
		return &q
	}
	switch g.r.Intn(6) {
	case 0:
		q.min = 0
	case 1:
		q.max = unbounded
	case 2:
		q.min, q.max = max(q.min-1, 0), q.max+1
	case 3:
		return &particle{min: 1, max: 1, term: &modelGroup{compositor: cChoice, particles: []*particle{p, g.part(1)}}}
	case 4:
		return &particle{min: 1, max: 1, term: &modelGroup{compositor: cSeq, particles: []*particle{p, {min: 0, max: 1, term: g.decls[g.names[g.r.Intn(4)]]}}}}
	case 5:
		if _, ok := q.term.(*ElementDecl); ok {
			q.term = &wildcard{process: "skip", nsMode: "any"}
		}
	}
	if q.max < q.min && q.max != unbounded {
		q.max = q.min
	}
	return &q
}

// TestContentSubsetMatchesWords compares contentSubset with what the two models
// say of every short sequence of children.
func TestContentSubsetMatchesWords(t *testing.T) {
	rounds, seed := 600, int64(1)
	if v, err := strconv.Atoi(os.Getenv("MODEL_GEN")); err == nil {
		rounds = v
	}
	if v, err := strconv.ParseInt(os.Getenv("MODEL_SEED"), 10, 64); err == nil {
		seed = v
	}
	g := newModelGen(seed)
	names := []xname{g.names[0], g.names[1], g.names[2], g.names[3], g.names[4], g.names[5], {Space: "v", Local: "y"}, {Local: "y"}}
	var count [3]int
	for round := 0; round < rounds; round++ {
		r, ro := g.model(), g.open()
		b, bo := r, ro
		for i := g.r.Intn(4); i >= 0; i-- {
			b = g.loosen(b)
		}
		if g.r.Intn(4) == 0 {
			bo = g.open()
		}
		s := &Schema{elements: g.s.elements, substMembers: g.s.substMembers, version: Version11}
		rc := &restrictionChecker{sch: s}
		verdict := rc.contentSubset(r, ro, b, bo)
		count[verdict]++
		// A walk over the sequences r may still accept: nil, or one b refuses.
		rr, br := s.runOf(r, ro, 0), s.runOf(b, bo, 0)
		steps := 20_000
		var find func(rs, bs parseState, word []xname, limit int) []xname
		find = func(rs, bs parseState, word []xname, limit int) []xname {
			if rr.accepts(rs) && (bs.dead() || !br.accepts(bs)) {
				return append(word, xname{})
			}
			for _, n := range names {
				if steps--; len(word) == limit || steps < 0 {
					return nil
				}
				if next, _ := rr.step(rs, n, nil); !next.dead() {
					nb := parseState{}
					if !bs.dead() {
						nb, _ = br.step(bs, n, nil)
					}
					if w := find(next, nb, append(word, n), limit); w != nil {
						return w
					}
				}
			}
			return nil
		}
		var word []xname
		for limit := 0; limit < 14 && word == nil && steps > 0; limit++ {
			rr.a.work, br.a.work = autoWork, autoWork
			word = find(rr.start(), br.start(), nil, limit)
		}
		switch {
		case word != nil && verdict == subsetYes:
			t.Fatalf("round %d: %s %+v within %s %+v: verdict %d, but the base refuses %v", round, showModel(r), ro, showModel(b), bo, verdict, word[:len(word)-1])
		case word != nil && verdict == subsetNo && len(word)-1 != len(rc.refused):
			t.Fatalf("round %d: %s %+v within %s %+v: %v refused, not the shorter %v", round, showModel(r), ro, showModel(b), bo, rc.refused, word[:len(word)-1])
		case verdict == subsetNo:
			var kids []*xmltree.Node
			for _, n := range rc.refused {
				kids = append(kids, xmltree.NewElement(xmltree.Name{Space: n.Space, Local: n.Local}))
			}
			mr, _ := s.autoMatch(r, kids, ro)
			mb, _ := s.autoMatch(b, kids, bo)
			if !mr || mb {
				t.Fatalf("round %d: %s %+v within %s %+v: %v is no example: %v %v", round, showModel(r), ro, showModel(b), bo, rc.refused, mr, mb)
			}
		}
	}
	t.Logf("%d unknown, %d no, %d yes", count[subsetUnknown], count[subsetNo], count[subsetYes])
	if count[subsetYes] < rounds/10 || count[subsetNo] < rounds/10 {
		t.Error("the models say too little")
	}
}

func showModel(p *particle) string {
	occ := fmt.Sprintf("{%d,%d}", p.min, p.max)
	switch t := p.term.(type) {
	case *ElementDecl:
		return t.name.Local + occ
	case *wildcard:
		return fmt.Sprintf("any(%s not %v)%s", t.nsMode, t.notNames, occ)
	case *modelGroup:
		var parts []string
		for _, sub := range t.particles {
			parts = append(parts, showModel(sub))
		}
		return []string{"seq", "choice", "all"}[t.compositor] + "(" + strings.Join(parts, " ") + ")" + occ
	}
	return "?"
}

// Large content that had no verdict before: xs:all with repeated members,
// wildcards competing with elements, open content, counters in counters.
func TestLargeContentAnyModel(t *testing.T) {
	rep := strings.Repeat
	for _, c := range []struct {
		name, model, kids string
		valid             bool
	}{
		{"all", `<xs:all><xs:element name="a" maxOccurs="unbounded"/><xs:element name="b" minOccurs="0" maxOccurs="2000"/></xs:all>`, rep("<a/><b/>", 2000), true},
		{"all-too-many", `<xs:all><xs:element name="a" maxOccurs="unbounded"/><xs:element name="b" minOccurs="0" maxOccurs="2000"/></xs:all>`, rep("<a/><b/>", 2001), false},
		{"all-missing", `<xs:all><xs:element name="a" maxOccurs="unbounded"/><xs:element name="b"/></xs:all>`, rep("<a/>", 2001), false},
		{"extension-point", `<xs:sequence><xs:element name="a" maxOccurs="unbounded"/><xs:any processContents="lax" minOccurs="0" maxOccurs="unbounded"/></xs:sequence>`, rep("<a/>", 1500) + rep("<z/><a/>", 1500), true},
		{"extension-point-first", `<xs:sequence><xs:element name="a" maxOccurs="unbounded"/><xs:any processContents="lax" minOccurs="0" maxOccurs="unbounded"/></xs:sequence>`, "<z/>" + rep("<a/>", 1500), false},
		{"interleave", `<xs:openContent><xs:any processContents="lax"/></xs:openContent><xs:sequence><xs:element name="i" maxOccurs="unbounded"/></xs:sequence>`, rep("<i/><z/>", 3000), true},
		{"interleave-none", `<xs:openContent><xs:any processContents="lax"/></xs:openContent><xs:sequence><xs:element name="i" maxOccurs="unbounded"/></xs:sequence>`, rep("<z/>", 3000), false},
		{"suffix", `<xs:openContent mode="suffix"><xs:any processContents="lax"/></xs:openContent><xs:sequence><xs:element name="i" maxOccurs="unbounded"/></xs:sequence>`, rep("<i/>", 3000) + rep("<z/><i/>", 1000), true},
		{"skip-errors", `<xs:openContent><xs:any processContents="skip"/></xs:openContent><xs:sequence><xs:element name="n" type="xs:int" minOccurs="0"/></xs:sequence>`, "<n>1</n>" + rep("<n>x</n>", 3000), true},
		{"counters", `<xs:sequence minOccurs="2" maxOccurs="900"><xs:element name="e" maxOccurs="2"/></xs:sequence>`, rep("<e/>", 1800), true},
		{"counters-over", `<xs:sequence minOccurs="2" maxOccurs="900"><xs:element name="e" maxOccurs="2"/></xs:sequence>`, rep("<e/>", 1801), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="doc"><xs:complexType>` + c.model + `</xs:complexType></xs:element></xs:schema>`}, "", Version11)
			if err != nil {
				t.Fatal(err)
			}
			res, err := s.Validate("<doc>" + c.kids + "</doc>")
			if err != nil {
				t.Fatal(err)
			}
			if res.Valid != c.valid {
				t.Fatalf("valid=%v, want %v: %v", res.Valid, c.valid, res.Errors)
			}
		})
	}
}
