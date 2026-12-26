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
// matcher it replaced, and its answers about single children those of the
// probes that were made for each. MODEL_GEN and MODEL_SEED set the number of
// models and the seed.
func TestModelAutomatonMatchesReference(t *testing.T) {
	rounds, seed := 4000, int64(1)
	if v, err := strconv.Atoi(os.Getenv("MODEL_GEN")); err == nil {
		rounds = v
	}
	if v, err := strconv.ParseInt(os.Getenv("MODEL_SEED"), 10, 64); err == nil {
		seed = v
	}
	r := rand.New(rand.NewSource(seed))
	names := []xname{{Local: "a"}, {Local: "b"}, {Local: "c"}, {Local: "m"}, {Space: "u", Local: "x"}, {Space: "u", Local: "a"}}
	s := &Schema{elements: map[xname]*ElementDecl{}, substMembers: map[xname][]*ElementDecl{}}
	decls := map[xname]*ElementDecl{}
	for _, n := range names {
		decls[n] = &ElementDecl{name: n}
	}
	// m may stand for the global a.
	s.elements[names[0]] = decls[names[0]]
	s.elements[names[3]] = &ElementDecl{name: names[3], substGroups: []xname{names[0]}}
	s.substMembers[names[0]] = []*ElementDecl{s.elements[names[3]]}
	wild := func() *wildcard {
		w := &wildcard{process: "skip", nsMode: []string{"##any", "##other", "##local"}[r.Intn(3)]}
		if r.Intn(3) == 0 {
			w.notNames = []xname{names[r.Intn(len(names))]}
		}
		return w
	}
	bounds := func(p *particle) *particle {
		p.min = []int{0, 1, 1, 1, 2, 3}[r.Intn(6)]
		p.max = p.min + r.Intn(3)
		if r.Intn(3) == 0 {
			p.max = unbounded
		}
		return p
	}
	var group func(depth int) *modelGroup
	part := func(depth int) *particle {
		switch k := r.Intn(10); {
		case k < 4 && depth > 0:
			return bounds(&particle{term: group(depth - 1)})
		case k == 4:
			return bounds(&particle{term: wild()})
		}
		return bounds(&particle{term: decls[names[r.Intn(4)]]})
	}
	group = func(depth int) *modelGroup {
		g := &modelGroup{compositor: []compositor{cSeq, cSeq, cChoice}[r.Intn(3)]}
		for i := r.Intn(4); i >= 0; i-- {
			g.particles = append(g.particles, part(depth))
		}
		return g
	}
	matches, seen := 0, 0
	for round := 0; round < rounds; round++ {
		var p *particle
		if r.Intn(4) == 0 {
			g := &modelGroup{compositor: cAll}
			for i := r.Intn(4); i >= 0; i-- {
				g.particles = append(g.particles, part(0))
			}
			p = &particle{min: r.Intn(2), max: 1, term: g}
		} else {
			p = bounds(&particle{term: group(2)})
		}
		var oc *openContent
		if r.Intn(2) == 0 {
			oc = &openContent{mode: []string{"interleave", "suffix"}[r.Intn(2)], wc: wild()}
		}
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
			got, ok := s.contentMatchesOpen(p, kids, oc)
			if !ok || got != want {
				say("match", got, want)
			}
			seen++
			if !want {
				continue
			}
			matches++
			ways := s.parsesOf(p, oc, kids)
			opened := s.greedyOpenAttribution(p, kids, oc)
			pinned := append([]*xmltree.Node(nil), kids...)
			probe := func(kids []*xmltree.Node, i int) []*xmltree.Node {
				cp := append([]*xmltree.Node(nil), kids...)
				n := kids[i].QName()
				n.Local = "\x00wildcard-probe"
				cp[i] = xmltree.NewElement(n)
				return cp
			}
			for i := range kids {
				if w, _ := s.refMatchesOpen(p, probe(kids, i), oc); ways.byWildcard(i) != w {
					say(fmt.Sprintf("child %d by a wildcard", i+1), !w, w)
				}
				if opened != nil && ways.openTaken(i) != opened[i] {
					say(fmt.Sprintf("child %d by open content", i+1), !opened[i], opened[i])
				}
				if r.Intn(2) == 0 {
					w, _ := s.refMatchesOpen(p, probe(pinned, i), oc)
					if ways.pinnable(i) != w {
						say(fmt.Sprintf("child %d pinned to a wildcard", i+1), !w, w)
					}
					if w {
						ways.pinTo(i)
						pinned = probe(pinned, i)
					}
				}
			}
		}
	}
	t.Logf("%d of %d matched", matches, seen)
	if matches < seen/20 {
		t.Errorf("only %d of %d cases matched", matches, seen)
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
