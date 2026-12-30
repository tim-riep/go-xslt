package xsd

import (
	"sync/atomic"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The counting matcher: a linear greedy interpreter with occurrence counters
// for name-DETERMINISTIC models, where the name of a child says which particle
// takes it. A static pre-scan DECLINES anything it cannot prove so (xs:all,
// cyclic group refs, overlapping choice branches, wildcard-vs-element
// competition). A match it finds is a witness parse; where it finds none
// another allocation of children to iterations might still be one (a repeated
// group of e{1,2} may leave a child to its next iteration), so the general
// matcher (modelauto.go) has the last word.

// bigRun is one greedy counting run.
type bigRun struct {
	s    *Schema
	kids []*xmltree.Node
	// decls, when not nil, has one slot per child: a child matched by an
	// element particle under its own name (not as a substitution-group
	// member) has that particle's declaration recorded in its slot, which
	// is what childModel.decl answers for the name when the model's names
	// are unique (uniqueDecls), whether this run or the general matcher then decides
	// the match; a slot left nil is looked up as before.
	decls []*ElementDecl
}

// bigParticle consumes kids[pos:] greedily for particle p: while another
// iteration of the term can START with the current child's name (and the
// counter allows), run it; a started iteration that fails is a definitive
// mismatch — deterministic models commit on the first symbol.
func (r *bigRun) particle(p *particle, pos int) (int, bool) {
	if p == nil || p.max == 0 {
		return pos, true // a maxOccurs=0 particle matches nothing (ε)
	}
	count := 0
	for {
		if p.max != unbounded && count >= p.max {
			break
		}
		if pos >= len(r.kids) {
			break
		}
		nn := nameOf(r.kids[pos])
		if ed, isElem := p.term.(*ElementDecl); isElem {
			// For an element particle, firstAcceptsTerm and term ask the
			// same question — does this child's name match the declaration
			// — and one comparison answers both: matchesElementName's
			// first test (the name itself) here, the rest (substitution)
			// in the call.
			if nn == ed.name && r.s.takesName(ed) {
				if r.decls != nil {
					r.decls[pos] = ed
				}
			} else if !r.s.matchesElementName(ed, nn) {
				break
			}
			pos++
			count++
			continue
		}
		np, ok, starts := r.start(p.term, nn, pos)
		if !starts {
			break
		}
		if !ok {
			return pos, false
		}
		if np == pos {
			break // a nullable term consumed nothing; more iterations are pointless
		}
		pos = np
		count++
	}
	if count < p.min && !bigNullableTerm(p.term) {
		return pos, false // minOccurs unsatisfied and no vacuous iterations possible
	}
	return pos, true
}

// start is term for a child named nn if an iteration can start with it (starts, the
// answer of firstAcceptsTerm). Of a choice both ask for the same branch.
func (r *bigRun) start(t term, nn xname, pos int) (np int, ok, starts bool) {
	if mg, _ := t.(*modelGroup); mg != nil && mg.compositor == cChoice {
		br := r.s.branchFor(mg, nn)
		if br == nil {
			return pos, true, false
		}
		np, ok = r.particle(br, pos)
		return np, ok, true
	}
	if !r.s.firstAcceptsTerm(t, nn) {
		return pos, true, false
	}
	np, ok = r.term(t, pos)
	return np, ok, true
}

// term runs ONE iteration of a term at pos.
func (r *bigRun) term(t term, pos int) (int, bool) {
	switch v := t.(type) {
	case *ElementDecl:
		if pos < len(r.kids) && r.s.matchesElementName(v, nameOf(r.kids[pos])) {
			return pos + 1, true
		}
		return pos, false
	case *wildcard:
		if pos < len(r.kids) && wildcardMatches(v, nameOf(r.kids[pos])) {
			return pos + 1, true
		}
		return pos, false
	case *modelGroup:
		switch v.compositor {
		case cChoice:
			// The pre-scan guarantees at most one branch can start with the
			// current name.
			if pos < len(r.kids) {
				nn := nameOf(r.kids[pos])
				if br := r.s.branchFor(v, nn); br != nil {
					return r.particle(br, pos)
				}
			}
			// No branch starts here: the choice matches ε iff some branch can.
			for _, br := range v.particles {
				if br.min == 0 || (br.max != 0 && bigNullableTerm(br.term)) {
					return pos, true
				}
			}
			return pos, false
		default: // cSeq (cAll is declined by the pre-scan)
			for _, sub := range v.particles {
				np, ok := r.particle(sub, pos)
				if !ok {
					return pos, false
				}
				pos = np
			}
			return pos, true
		}
	}
	return pos, false
}

// choiceIndex is a long choice by the names its branches start with: own holds
// the first branch that is an element of the name, others the places of the
// branches that may start with other names too (groups, wildcards, heads of
// substitution groups).
type choiceIndex struct {
	own    map[xname]int
	others []int
}

// choiceIndexMin is the number of branches from which a choice is indexed.
const choiceIndexMin = 8

// indexChoice makes the index of a long choice, once the elements and their
// substitution groups are final.
func (s *Schema) indexChoice(mg *modelGroup) {
	if mg.compositor != cChoice || len(mg.particles) < choiceIndexMin || mg.byName != nil {
		return
	}
	x := &choiceIndex{own: make(map[xname]int, len(mg.particles))}
	for i, br := range mg.particles {
		if br.max == 0 {
			continue
		}
		ed, isElem := br.term.(*ElementDecl)
		if isElem && s.takesName(ed) {
			if _, taken := x.own[ed.name]; !taken {
				x.own[ed.name] = i
			}
		}
		if !isElem || len(s.substMembers[ed.name]) > 0 {
			x.others = append(x.others, i)
		}
	}
	mg.byName = x
}

// branchFor returns the first branch of a choice that can start with an
// element named nn, or nil.
func (s *Schema) branchFor(mg *modelGroup, nn xname) *particle {
	x := mg.byName
	if x == nil {
		for _, br := range mg.particles {
			if br.max != 0 && s.firstAcceptsTerm(br.term, nn) {
				return br
			}
		}
		return nil
	}
	at, found := x.own[nn]
	for _, i := range x.others {
		if found && i >= at {
			break
		}
		if s.firstAcceptsTerm(mg.particles[i].term, nn) {
			return mg.particles[i]
		}
	}
	if found {
		return mg.particles[at]
	}
	return nil
}

// firstAcceptsTerm reports whether an iteration of t can START by consuming
// an element named nn.
func (s *Schema) firstAcceptsTerm(t term, nn xname) bool {
	switch v := t.(type) {
	case *ElementDecl:
		return s.matchesElementName(v, nn)
	case *wildcard:
		return wildcardMatches(v, nn)
	case *modelGroup:
		if v.compositor == cChoice {
			return s.branchFor(v, nn) != nil
		}
		for _, sub := range v.particles { // cSeq: the nullable prefix
			if sub.max == 0 {
				continue
			}
			if s.firstAcceptsTerm(sub.term, nn) {
				return true
			}
			if !upaNullable(sub) {
				return false
			}
		}
		return false
	}
	return false
}

// bigNullableTerm reports whether one iteration of t can match ε.
func bigNullableTerm(t term) bool {
	return upaNullable(&particle{min: 1, max: 1, term: t})
}

// particleDeterministic is bigDeterministic memoized on the particle (its
// answer depends only on the particle tree and the compiled schema's
// substitution groups, both immutable after Compile).
func (s *Schema) particleDeterministic(p *particle) bool {
	switch atomic.LoadInt32(&p.det) {
	case 1:
		return true
	case 2:
		return false
	}
	d := s.bigDeterministic(p)
	v := int32(2)
	if d {
		v = 1
	}
	atomic.StoreInt32(&p.det, v)
	return d
}

// bigDeterministic is the static pre-scan: it accepts only models the greedy
// interpreter is provably exact on. Declines: xs:all; cyclic group refs; a
// choice whose branches' first-name sets overlap (name-vs-name via the
// substitution-expanded match sets, any wildcard-vs-wildcard, and
// wildcard-vs-name); and any wildcard in the model that admits the name of
// any element in the model (competition — mirroring upa.go's conservative
// element-vs-wildcard gap in 1.1).
func (s *Schema) bigDeterministic(p *particle) bool {
	var elems []*ElementDecl
	var wilds []*wildcard
	cache := map[*ElementDecl]map[xname]bool{}
	seen := map[*modelGroup]bool{}
	ok := true
	var walk func(pp *particle)
	walk = func(pp *particle) {
		if pp == nil || pp.max == 0 || !ok {
			return
		}
		switch t := pp.term.(type) {
		case *ElementDecl:
			elems = append(elems, t)
		case *wildcard:
			wilds = append(wilds, t)
		case *modelGroup:
			if t.compositor == cAll {
				ok = false
				return
			}
			if seen[t] {
				ok = false // cyclic group reference: not provably deterministic
				return
			}
			seen[t] = true
			if t.compositor == cChoice && !s.choiceBranchesDisjoint(t, cache) {
				ok = false
				return
			}
			for _, sub := range t.particles {
				walk(sub)
			}
			delete(seen, t)
		}
	}
	walk(p)
	if !ok {
		return false
	}
	for _, w := range wilds {
		for _, e := range elems {
			for n := range upaMatchNames(s, e, cache) {
				if wildcardMatches(w, n) {
					return false // element-vs-wildcard competition: decline
				}
			}
		}
	}
	return true
}

// choiceBranchesDisjoint reports whether the branches of a choice have
// pairwise-disjoint first sets, so the branch pick is name-deterministic.
func (s *Schema) choiceBranchesDisjoint(mg *modelGroup, cache map[*ElementDecl]map[xname]bool) bool {
	owner := map[xname]int{} // the branch a name starts
	wild := -1               // the branch that may start with a wildcard
	var wilds []*wildcard
	for i, br := range mg.particles {
		names := map[xname]bool{}
		var ws []*wildcard
		collectFirst(s, br, &names, &ws, cache, map[*modelGroup]bool{})
		for n := range names {
			if _, taken := owner[n]; taken {
				return false
			}
			owner[n] = i
		}
		if len(ws) > 0 {
			if wild >= 0 {
				return false // wildcard-vs-wildcard first overlap: stay conservative
			}
			wild, wilds = i, ws
		}
	}
	for _, w := range wilds {
		for n, i := range owner {
			if i != wild && wildcardMatches(w, n) {
				return false
			}
		}
	}
	return true
}

// collectFirst gathers the names/wildcards an iteration of p can start with.
func collectFirst(s *Schema, p *particle, names *map[xname]bool, wilds *[]*wildcard, cache map[*ElementDecl]map[xname]bool, seen map[*modelGroup]bool) {
	if p == nil || p.max == 0 {
		return
	}
	switch t := p.term.(type) {
	case *ElementDecl:
		for n := range upaMatchNames(s, t, cache) {
			(*names)[n] = true
		}
	case *wildcard:
		*wilds = append(*wilds, t)
	case *modelGroup:
		if seen[t] {
			return
		}
		seen[t] = true
		defer delete(seen, t)
		if t.compositor == cChoice {
			for _, br := range t.particles {
				collectFirst(s, br, names, wilds, cache, seen)
			}
			return
		}
		for _, sub := range t.particles { // cSeq nullable prefix
			collectFirst(s, sub, names, wilds, cache, seen)
			if !upaNullable(sub) {
				return
			}
		}
	}
}
