package xsd

import (
	"slices"
	"strconv"
)

// Content Type Restricts (Structures 1.1 §3.4.6.4) says what a restriction is
// by what the two content models match: every sequence of elements the derived
// one takes is one the base takes (clause 1), and what the base binds each of
// them to subsumes what the derived one binds it to (clause 2). contentSubset
// answers it that way, from the automata of the two models (modelauto.go), read
// side by side. XSD 1.0 compares the particles instead (§3.9.6; restriction.go).

// unmentioned is a name or a namespace that no schema has.
const unmentioned = "\x00"

const (
	subsetMaxPairs = 4_000  // pairs of states
	subsetMaxSteps = 60_000 // pairs times names
)

type subsetAnswer uint8

const (
	subsetUnknown subsetAnswer = iota // too much work, or clause 2 is not plain
	subsetNo                          // the base refuses a sequence the derived one takes
	subsetYes
)

// contentSubset compares the model r with the open content ro of a restriction
// with b and bo of its base. After subsetNo, rc.refused is a shortest sequence that
// the base refuses. Clause 2 is left out with rc.sequences.
func (rc *restrictionChecker) contentSubset(r *particle, ro *openContent, b *particle, bo *openContent) subsetAnswer {
	names, ok := rc.subsetNames(r, ro, b, bo)
	if !ok {
		return subsetUnknown
	}
	rr, br := rc.sch.runOf(r, ro, 0), rc.sch.runOf(b, bo, 0)
	type pair struct {
		r, b parseState
		from []int // the pairs that lead here
		by   xname // the child that led here first, from from[0]
		live bool  // the derived model can be finished from here
	}
	ids := map[*cont]int{}
	key := func(k []byte, st parseState) []byte {
		var buf [16]int
		set := buf[:0]
		for _, c := range st.set {
			id, ok := ids[c]
			if !ok {
				id = len(ids)
				ids[c] = id
			}
			set = append(set, id)
		}
		slices.Sort(set)
		for _, id := range set {
			k = append(strconv.AppendInt(k, int64(id), 36), ' ')
		}
		if st.tail {
			k = append(k, '+')
		}
		return append(k, '|')
	}
	pairs := []pair{{r: rr.start(), b: br.start()}}
	known := map[string]int{string(key(key(nil, pairs[0].r), pairs[0].b)): 0}
	type binding struct {
		at, to int
		plain  bool // a wildcard that is not skip against a declaration that does not subsume
	}
	var doubtful []binding // steps that clause 2 may not allow
	steps := 0
	var kb []byte
	for i := 0; i < len(pairs); i++ {
		p := pairs[i]
		for _, nn := range names {
			if steps++; steps > subsetMaxSteps {
				return subsetUnknown
			}
			nr, rby := rr.step(p.r, nn, nil)
			if nr.dead() {
				continue
			}
			nb, bby := parseState{}, term(nil)
			if !p.b.dead() {
				nb, bby = br.step(p.b, nn, nil)
			}
			if rr.a.failed || br.a.failed {
				return subsetUnknown
			}
			if nb.dead() {
				nb = parseState{}
			}
			kb = key(key(kb[:0], nr), nb)
			to, ok := known[string(kb)]
			if !ok {
				if to = len(pairs); to == subsetMaxPairs {
					return subsetUnknown
				}
				known[string(kb)] = to
				pairs = append(pairs, pair{r: nr, b: nb, by: nn})
			}
			pairs[to].from = append(pairs[to].from, i)
			if !rc.sequences && !nb.dead() && !rc.bindingSubsumes(bby, rby, nn) {
				doubtful = append(doubtful, binding{i, to, rc.breaksGlobal(bby, rby, nn)})
			}
		}
	}
	// A pair counts only if the derived model can be finished from it.
	var todo []int
	for i := range pairs {
		if rr.accepts(pairs[i].r) {
			if pairs[i].b.dead() || !br.accepts(pairs[i].b) {
				rc.refused = []xname{}
				for ; i > 0; i = pairs[i].from[0] {
					rc.refused = append(rc.refused, pairs[i].by)
				}
				slices.Reverse(rc.refused)
				return subsetNo
			}
			pairs[i].live = true
			todo = append(todo, i)
		}
	}
	for len(todo) > 0 {
		i := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, j := range pairs[i].from {
			if !pairs[j].live {
				pairs[j].live = true
				todo = append(todo, j)
			}
		}
	}
	unknown := false
	for _, d := range doubtful {
		if pairs[d.to].live {
			if d.plain {
				return subsetNo
			}
			unknown = true
		}
	}
	if unknown {
		return subsetUnknown
	}
	return subsetYes
}

// bindingSubsumes reports whether what the base takes a child named nn with
// subsumes what the derived model takes it with (§3.4.6.4 clause 2).
func (rc *restrictionChecker) bindingSubsumes(b, r term, nn xname) bool {
	switch bt := b.(type) {
	case *wildcard:
		if bt.process == "skip" {
			return true
		}
		rw, ok := r.(*wildcard)
		if ok {
			return wcProcessRank(rw.process) >= wcProcessRank(bt.process)
		}
		g := rc.sch.elements[nn]
		if g == nil {
			return bt.process == "lax"
		}
		return rc.declSubsumes(g, r.(*ElementDecl), nn)
	case *ElementDecl:
		re, ok := r.(*ElementDecl)
		return ok && rc.declSubsumes(bt, re, nn)
	}
	return false
}

// breaksGlobal reports whether the base takes nn with a wildcard for which its global
// declaration counts, and the derived model with a declaration that this one does not
// subsume (§3.4.6.4, clause 4 of "subsumes").
func (rc *restrictionChecker) breaksGlobal(b, r term, nn xname) bool {
	w, ok := b.(*wildcard)
	d, isDecl := r.(*ElementDecl)
	return ok && isDecl && w.process != "skip" && rc.sch.elements[nn] != nil && !typeRestrictsFromStrict(d.typ, rc.sch.elements[nn].typ)
}

// declSubsumes compares the declarations that govern an element named nn: for a
// member of a substitution group its own.
func (rc *restrictionChecker) declSubsumes(b, r *ElementDecl, nn xname) bool {
	if b.name != nn {
		b = rc.sch.elements[nn]
	}
	if r.name != nn {
		r = rc.sch.elements[nn]
	}
	return b != nil && r != nil && (b == r || rc.elementRestrictsElement(r, b))
}

// subsetNames returns names that stand for all there are: each name a model
// mentions, and for wildcards one that nobody mentions of every namespace
// mentioned and of one that is not. ok is false for too many.
func (rc *restrictionChecker) subsetNames(r *particle, ro *openContent, b *particle, bo *openContent) (names []xname, ok bool) {
	seen := map[xname]bool{}
	add := func(n xname) {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	wild := false
	var addWildcard func(w *wildcard)
	addWildcard = func(w *wildcard) {
		for _, p := range w.parts {
			addWildcard(p)
		}
		for _, l := range [][]xname{w.notNames, w.notDefNames} {
			for _, n := range l {
				add(n)
			}
		}
		for _, l := range [][]string{w.namespaces, w.notNS, {w.targetNS, "", unmentioned}} {
			for _, ns := range l {
				add(xname{ns, unmentioned})
			}
		}
	}
	groups := map[*modelGroup]bool{}
	var walk func(p *particle)
	walk = func(p *particle) {
		if p == nil || p.max == 0 {
			return
		}
		switch t := p.term.(type) {
		case *ElementDecl:
			add(t.name)
			if rc.sch.elements[t.name] == t {
				rc.addMembers(t.name, add, seen)
			}
		case *wildcard:
			wild = true
			addWildcard(t)
		case *modelGroup:
			if !groups[t] {
				groups[t] = true
				for _, sub := range t.particles {
					walk(sub)
				}
			}
		}
	}
	walk(r)
	if ro != nil && ro.wc != nil {
		wild = true
		addWildcard(ro.wc)
	}
	if wild { // otherwise the derived model takes no name but its own
		walk(b)
		if bo != nil && bo.wc != nil {
			addWildcard(bo.wc)
		}
	}
	return names, len(names) <= 400
}

func (rc *restrictionChecker) addMembers(head xname, add func(xname), seen map[xname]bool) {
	for _, m := range rc.sch.substMembers[head] {
		if !seen[m.name] {
			add(m.name)
			rc.addMembers(m.name, add, seen)
		}
	}
}
