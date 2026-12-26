package xsd

// The memoized position-set matcher that decided every content model before
// modelauto.go, kept as the reference its tests compare with.

import "github.com/tim-riep/go-xslt/internal/xmltree"

// --- grammar matcher: does the child-element sequence satisfy the particle? ---
//
// The matcher is a pure function of (particle, start position) over a fixed
// child list, so results are memoized — this turns the otherwise-exponential
// backtracking over nested/repeating groups into polynomial time. A step budget
// is a final backstop against pathological models.

type matcher struct {
	s         *Schema
	ch        []*xmltree.Node
	memo      map[mkey]map[int]bool
	active    map[mkey]bool // recursion stack, to break cyclic group references
	budget    int
	exhausted bool // budget ran out ⇒ the verdict is undetermined
	// open, when set, is an INTERLEAVE open-content wildcard (1.1): at any
	// position, children it admits may be skipped over (the closure below).
	open *wildcard
	// noOpenAt, when ≥ 0, bars the open wildcard from absorbing that child —
	// the probe for element-beats-wildcard attribution (open025 vs open047).
	noOpenAt int
	// forceOpen/forceModel pin an attribution per child index during the
	// greedy left-to-right assignment (see greedyOpenAttribution).
	forceOpen  map[int]bool
	forceModel map[int]bool
}

// clo returns pos plus every position reachable by skipping open-content
// children; a no-op when no interleave wildcard is active.
func (m *matcher) clo(pos int) map[int]bool {
	out := map[int]bool{pos: true}
	for i := pos; m.open != nil && i < len(m.ch) &&
		i != m.noOpenAt && !m.forceModel[i] && wildcardMatches(m.open, nameOf(m.ch[i])); i++ {
		out[i+1] = true
	}
	return out
}

func (m *matcher) cloSet(ps map[int]bool) map[int]bool {
	if m.open == nil {
		return ps
	}
	out := map[int]bool{}
	for p := range ps {
		for e := range m.clo(p) {
			out[e] = true
		}
	}
	return out
}

type mkey struct {
	p     *particle
	start int
}

// contentMatchesOpen is contentMatches with 1.1 open content: interleave lets
// wildcard-admitted children appear anywhere (position closure), suffix only
// after a complete match of the model.
func (s *Schema) refMatchesOpen(p *particle, kids []*xmltree.Node, oc *openContent) (matched, ok bool) {
	if oc == nil || oc.wc == nil {
		return s.refMatches(p, kids)
	}
	m := &matcher{s: s, ch: kids, memo: map[mkey]map[int]bool{}, active: map[mkey]bool{}, budget: 120_000, noOpenAt: -1}
	if oc.mode == "interleave" {
		m.open = oc.wc
	}
	var ends map[int]bool
	if p == nil {
		ends = m.cloSet(map[int]bool{0: true})
	} else {
		ends = m.particle(p, 0)
	}
	if ends[len(kids)] {
		return true, !m.exhausted
	}
	if oc.mode == "suffix" {
		for e := range ends {
			all := true
			for _, kid := range kids[e:] {
				if !wildcardMatches(oc.wc, nameOf(kid)) {
					all = false
					break
				}
			}
			if all {
				return true, !m.exhausted
			}
		}
	}
	return false, !m.exhausted
}

// greedyOpenAttribution decides, LEFT TO RIGHT, which children the model takes
// and which fall to the interleave open wildcard: at each index the model
// consumes the child if a full parse with all earlier pins still exists
// (open025: a repeatable model element takes the repeat; open047: an earlier
// same-named child pinned to the model leaves the later one to the wildcard).
// Returns the open-attributed index set (nil when not applicable).
func (s *Schema) greedyOpenAttribution(p *particle, kids []*xmltree.Node, oc *openContent) map[int]bool {
	if oc == nil || oc.wc == nil || oc.mode != "interleave" || p == nil {
		return nil
	}
	forceOpen := map[int]bool{}
	forceModel := map[int]bool{}
	try := func() bool {
		m := &matcher{s: s, ch: kids, memo: map[mkey]map[int]bool{}, active: map[mkey]bool{},
			budget: 120_000, noOpenAt: -1, open: oc.wc,
			forceOpen: forceOpen, forceModel: forceModel}
		return m.particle(p, 0)[len(kids)]
	}
	open := map[int]bool{}
	for i := range kids {
		forceModel[i] = true
		if try() {
			continue // the model takes it
		}
		delete(forceModel, i)
		forceOpen[i] = true
		if !try() {
			// Neither pin completes a parse — leave the rest unpinned; the
			// caller's overall match already decided validity.
			delete(forceOpen, i)
			break
		}
		open[i] = true
	}
	return open
}

func (s *Schema) refMatches(p *particle, kids []*xmltree.Node) (matched, ok bool) {
	if p == nil {
		return len(kids) == 0, true
	}
	m := &matcher{s: s, ch: kids, memo: map[mkey]map[int]bool{}, active: map[mkey]bool{}, budget: 120_000, noOpenAt: -1}
	res := m.particle(p, 0)[len(kids)]
	return res, !m.exhausted
}

func (m *matcher) particle(p *particle, start int) map[int]bool {
	k := mkey{p, start}
	if r, ok := m.memo[k]; ok {
		return r
	}
	if m.active[k] {
		// A cyclic (invalid) group reference: treat as no match.
		return map[int]bool{}
	}
	if m.budget <= 0 {
		m.exhausted = true
		return map[int]bool{}
	}
	m.active[k] = true
	m.budget--

	// A nullable term (e.g. an xs:all / group whose members are all optional) can
	// satisfy an occurrence with zero-width, so min required occurrences can all
	// be padded with empty matches. Such a particle therefore behaves like min=0
	// for the purpose of reachable end positions.
	termNull := m.nullable(p.term)
	ends := map[int]bool{}
	if p.min == 0 || termNull {
		for e := range m.clo(start) {
			ends[e] = true
		}
	}
	positions := m.clo(start)
	for reps := 1; ; reps++ {
		if p.max != unbounded && reps > p.max {
			break
		}
		if reps > len(m.ch)+1 {
			break // only advancing matches count, so this bounds repetition
		}
		next := map[int]bool{}
		for pos := range positions {
			for e := range m.termOnce(p.term, pos) {
				if e > pos {
					next[e] = true
				}
			}
		}
		if len(next) == 0 {
			break
		}
		positions = m.cloSet(next)
		if reps >= p.min || termNull {
			for e := range positions {
				ends[e] = true
			}
		}
	}
	delete(m.active, k)
	m.memo[k] = ends
	return ends
}

// nullable reports whether term t can match zero child elements. Element and
// wildcard terms always consume one child; a model group is nullable when its
// structure permits an empty match (a choice with a nullable branch, or a
// sequence/all whose every member is nullable). Cyclic group references are
// treated as non-nullable to break the recursion.
func (m *matcher) nullable(t term) bool {
	mg, ok := t.(*modelGroup)
	if !ok {
		return false
	}
	return m.groupNullable(mg, map[*modelGroup]bool{})
}

func (m *matcher) partNullable(p *particle, seen map[*modelGroup]bool) bool {
	if p.min == 0 {
		return true
	}
	if mg, ok := p.term.(*modelGroup); ok {
		return m.groupNullable(mg, seen)
	}
	return false
}

func (m *matcher) groupNullable(mg *modelGroup, seen map[*modelGroup]bool) bool {
	if seen[mg] {
		return false
	}
	seen[mg] = true
	defer delete(seen, mg)
	if mg.compositor == cChoice {
		for _, sub := range mg.particles {
			if m.partNullable(sub, seen) {
				return true
			}
		}
		// An empty choice matches NOTHING — not even the empty sequence — so a
		// required empty choice is unsatisfiable (complex022).
		return false
	}
	for _, sub := range mg.particles { // sequence / all
		if !m.partNullable(sub, seen) {
			return false
		}
	}
	return true
}

func (m *matcher) termOnce(t term, pos int) map[int]bool {
	switch term := t.(type) {
	case *ElementDecl:
		if pos < len(m.ch) && !m.forceOpen[pos] && m.s.matchesElementName(term, nameOf(m.ch[pos])) {
			return map[int]bool{pos + 1: true}
		}
	case *wildcard:
		if pos < len(m.ch) && !m.forceOpen[pos] && wildcardMatches(term, nameOf(m.ch[pos])) {
			return map[int]bool{pos + 1: true}
		}
	case *modelGroup:
		return m.group(term, pos)
	}
	return map[int]bool{}
}

func (m *matcher) group(mg *modelGroup, pos int) map[int]bool {
	switch mg.compositor {
	case cChoice:
		out := map[int]bool{}
		for _, sub := range mg.particles {
			for e := range m.particle(sub, pos) {
				out[e] = true
			}
		}
		return out
	case cAll:
		return m.all(mg, pos)
	default: // cSeq
		cur := map[int]bool{pos: true}
		for _, sub := range mg.particles {
			next := map[int]bool{}
			for p := range cur {
				for e := range m.particle(sub, p) {
					next[e] = true
				}
			}
			if len(next) == 0 {
				return map[int]bool{}
			}
			cur = next
		}
		return cur
	}
}

// all matches an xs:all group: each member may appear in any order, up to its
// own occurrence limits (1.0 caps every member at 0..1; 1.1 allows any bounds,
// wildcard members, and a group reference to another xs:all). Members are
// distinguished by name, so a greedy assignment — most specific member first —
// is enough.
func (m *matcher) all(mg *modelGroup, pos int) map[int]bool {
	members := allMembers(mg)
	counts := make([]int, len(members))
	p := pos
	for p < len(m.ch) {
		matched := m.allPick(members, counts, nameOf(m.ch[p]))
		if matched < 0 {
			// Interleave open content admits extra children between the all's
			// members (open008: interleave inside xs:all).
			if m.open != nil && wildcardMatches(m.open, nameOf(m.ch[p])) {
				p++
				continue
			}
			break
		}
		counts[matched]++
		p++
	}
	for i, sub := range members {
		if counts[i] < sub.min {
			return map[int]bool{}
		}
	}
	return map[int]bool{p: true}
}

// allPick returns the index of the member that should consume a child named nn,
// or -1. Element members are preferred over wildcards, so a wildcard alongside
// named members only picks up what the names do not cover.
func (m *matcher) allPick(members []*particle, counts []int, nn xname) int {
	room := func(i int) bool {
		max := members[i].max
		return max == unbounded || counts[i] < max
	}
	for i, sub := range members {
		ed, ok := sub.term.(*ElementDecl)
		if ok && room(i) && m.s.matchesElementName(ed, nn) {
			return i
		}
	}
	for i, sub := range members {
		w, ok := sub.term.(*wildcard)
		if ok && room(i) && wildcardMatches(w, nn) {
			return i
		}
	}
	return -1
}
