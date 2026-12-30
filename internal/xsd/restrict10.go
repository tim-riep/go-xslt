package xsd

// Particle Valid (Restriction) as XSD 1.0 defines it (Structures 1.0 §3.9.6): a
// table of the kinds of the two particles, applied after what the clause calls
// pointless groups is taken away and an element with a substitution group is made
// a choice of its members (clause 2).

// particleRestricts reports whether r is a valid restriction of b, as far as the
// particles tell. In 1.1 that is only asked where what the two match cannot be
// compared (contentRestricts).
func (rc *restrictionChecker) particleRestricts(r, b *particle) bool {
	if rc.sch.version == Version10 {
		return rc.particleRestricts10(r, b)
	}
	return rc.particleRestrictsOK(r, b)
}

// particleRestricts10 reports whether r is a valid restriction of b.
//
// Clause 2 does not say in which order its two parts are applied, nor whether a
// group that is among the members of its like only once a pointless one between
// them is gone is pointless as well: every reading is taken.
func (rc *restrictionChecker) particleRestricts10(r, b *particle) bool {
	rc.sch.pollSome()
	for _, how := range []reading10{{}, {written: true}, {members: true}} {
		if rc.restricts10(rc.essential10(r, how), rc.essential10(b, how)) {
			return true
		}
	}
	// A choice without members that is not pointless is a particle like any other,
	// and a restriction of every choice (RecurseLax: there is nothing to map). The
	// schemas of DITA redefine groups as such a choice. The base is left with the
	// choices of more than one member that it is written with.
	how := reading10{nothing: true}
	if n := rc.essential10(r, how); rc.memberless {
		return rc.restricts10(n, rc.essential10(b, how))
	}
	return false
}

// reading10 says how pointless groups are found.
type reading10 struct {
	written bool // a group is a member of its like only where the schema has it so
	members bool // the choice that stands for an element may be pointless too
	// a choice without members stays, unless it is optional, and so does one that
	// has a single member only because others are pointless
	nothing bool
}

// essential10 returns p without the pointless groups in it (clause 2.2), nil for
// one that is pointless and empty. A choice left without members, which matches
// nothing, counts as such unless how.nothing.
func (rc *restrictionChecker) essential10(p *particle, how reading10) *particle {
	if p == nil || p.max == 0 {
		return nil
	}
	mg, ok := p.term.(*modelGroup)
	if !ok {
		return p
	}
	members := rc.members10(nil, mg, mg.compositor, how)
	switch {
	case len(members) == 0:
		if how.nothing && mg.compositor == cChoice && p.min > 0 {
			rc.memberless = true
			return &particle{min: p.min, max: p.max, term: &modelGroup{compositor: cChoice}}
		}
		return nil
	case len(members) == 1 && (!how.nothing || len(mg.particles) == 1) && p.min == 1 && p.max == 1 && emptiable(p) == rc.emptiable10(members[0]):
		return members[0]
	}
	e := &particle{min: p.min, max: p.max, term: &modelGroup{compositor: mg.compositor, particles: members}}
	if emptiable(p) && !emptiable(e) {
		if rc.optional == nil {
			rc.optional = map[*particle]bool{}
		}
		rc.optional[e] = true
	}
	return e
}

// members10 appends to out the members of g, for a group of kind in. A sequence
// in a sequence and a choice in a choice, once: its members stand for it.
func (rc *restrictionChecker) members10(out []*particle, g *modelGroup, in compositor, how reading10) []*particle {
	like := func(p *particle) *modelGroup {
		if m, ok := p.term.(*modelGroup); ok && p.min == 1 && p.max == 1 && m.compositor == in && in != cAll {
			return m
		}
		return nil
	}
	for _, m := range g.particles {
		if how.written {
			if l := like(m); l != nil {
				out = rc.members10(out, l, in, how)
				continue
			}
		}
		e := rc.essential10(m, how)
		if e != nil && how.members && in == cChoice {
			e = rc.substChoice10(e)
		}
		if e == nil {
			continue
		}
		if l := like(e); l != nil && !how.written {
			out = append(out, l.particles...)
			continue
		}
		out = append(out, e)
	}
	return out
}

// emptiable10 reports whether p, made by essential10, stands for a particle that
// can be empty: a choice whose empty member was left out can.
func (rc *restrictionChecker) emptiable10(p *particle) bool {
	return rc.optional[p] || emptiable(p)
}

// substChoice10 returns the choice that stands for a reference to an element with
// a substitution group (clause 2.1), else p.
func (rc *restrictionChecker) substChoice10(p *particle) *particle {
	head, ok := p.term.(*ElementDecl)
	if !ok || rc.single[p] || len(rc.sch.substMembers[head.name]) == 0 || rc.sch.elements[head.name] != head {
		return p
	}
	var members []*particle
	add := func(m *ElementDecl) {
		one := &particle{min: 1, max: 1, term: m}
		if rc.single == nil {
			rc.single = map[*particle]bool{}
		}
		rc.single[one] = true
		members = append(members, one)
	}
	if rc.sch.takesName(head) {
		add(head)
	}
	seen := map[xname]bool{head.name: true}
	others := false
	var walk func(h xname)
	walk = func(h xname) {
		for _, m := range rc.sch.substMembers[h] {
			if seen[m.name] {
				continue
			}
			seen[m.name] = true
			if rc.sch.matchesElementName(head, m.name) {
				add(m)
				others = true
			}
			walk(m.name)
		}
	}
	walk(head.name)
	if !others {
		return p
	}
	return &particle{min: p.min, max: p.max, term: &modelGroup{compositor: cChoice, particles: members}}
}

func (rc *restrictionChecker) restricts10(r, b *particle) bool {
	rc.sch.pollSome()
	if r == nil {
		return b == nil || rc.emptiable10(b)
	}
	if b == nil {
		return matchesOnlyEmpty(r)
	}
	if _, ok := b.term.(*wildcard); ok {
		return rc.particleRestrictsOKRaw(r, b) // NSCompat, NSSubset, NSRecurseCheckCardinality
	}
	re, rElem := r.term.(*ElementDecl)
	be, bElem := b.term.(*ElementDecl)
	if rElem && bElem && re.name == be.name {
		// NameAndTypeOK; of two references to one declaration nothing more is
		// asked (clause 3.1).
		return occursOK(r, b) && (re == be || rc.elementRestrictsElement(re, be))
	}
	b = rc.substChoice10(b)
	if all := rc.substChoice10(r); all != r {
		// The element with its group in the place of one of the base, or each of
		// its members in a place of its own.
		if rc.restrictsGroup10(all, b) {
			return true
		}
	}
	return rc.restrictsGroup10(r, b)
}

func (rc *restrictionChecker) restrictsGroup10(r, b *particle) bool {
	bg, ok := b.term.(*modelGroup)
	if !ok {
		return false // an element is restricted by an element of its name only
	}
	rg, ok := r.term.(*modelGroup)
	if !ok {
		if _, elem := r.term.(*ElementDecl); !elem {
			return false
		}
		// RecurseAsIfGroup. The clause gives the group around the element an
		// occurrence of 1, and the element keeps its own. The suite has
		// particlesZ001 valid, where that says no: below a base that repeats
		// without bound the group may take the occurrence of the element.
		if b.max == unbounded && occursOK(r, b) {
			one := *r
			one.min, one.max = 1, 1
			if rc.single[r] {
				rc.single[&one] = true
			}
			if rc.anyRestricted10(&one, bg.particles) && (bg.compositor == cChoice || len(bg.particles) == 1) {
				return true
			}
		}
		rg = &modelGroup{compositor: bg.compositor, particles: []*particle{r}}
		r = &particle{min: 1, max: 1, term: rg}
	}
	switch {
	case rg.compositor == cSeq && bg.compositor == cChoice: // MapAndSum
		if !sumOccursOK(r, rg, b) {
			return false
		}
		for _, m := range rg.particles {
			if !rc.anyRestricted10(m, bg.particles) {
				return false
			}
		}
		return true
	case !occursOK(r, b):
		return false
	case rg.compositor == bg.compositor: // Recurse, RecurseLax
		return rc.mapped10(rg.particles, bg.particles, bg.compositor == cChoice)
	case rg.compositor == cSeq && bg.compositor == cAll: // RecurseUnordered
		return rc.mappedUnordered10(rg.particles, bg.particles)
	}
	return false
}

func (rc *restrictionChecker) anyRestricted10(r *particle, bs []*particle) bool {
	for _, b := range bs {
		if rc.restricts10(r, b) {
			return true
		}
	}
	return false
}

// mapped10 looks for a complete order-preserving functional mapping of rs to bs;
// unless lax, what nothing is mapped to must be emptiable.
func (rc *restrictionChecker) mapped10(rs, bs []*particle, lax bool) bool {
	// at[j]: the members of rs so far can be mapped to members before bs[j], all
	// that is left out there being emptiable.
	at := make([]bool, len(bs)+1)
	at[0] = true
	skip := func(at []bool) {
		for j, b := range bs {
			at[j+1] = at[j+1] || at[j] && (lax || rc.emptiable10(b))
		}
	}
	skip(at)
	for _, r := range rs {
		next := make([]bool, len(bs)+1)
		for j, b := range bs {
			next[j+1] = at[j] && rc.restricts10(r, b)
		}
		skip(next)
		at = next
	}
	return at[len(bs)]
}

// mappedUnordered10 looks for a mapping of rs to different members of bs in any
// order that leaves out emptiable ones only.
func (rc *restrictionChecker) mappedUnordered10(rs, bs []*particle) bool {
	to := make([]int, len(bs)) // the member of rs mapped to each, -1 for none
	for i := range to {
		to[i] = -1
	}
	var place func(i int, seen []bool) bool
	place = func(i int, seen []bool) bool {
		for j, b := range bs {
			if !seen[j] && rc.restricts10(rs[i], b) {
				seen[j] = true
				if to[j] < 0 || place(to[j], seen) {
					to[j] = i
					return true
				}
			}
		}
		return false
	}
	for i := range rs {
		if !place(i, make([]bool, len(bs))) {
			return false
		}
	}
	for j, b := range bs {
		if to[j] < 0 && !rc.emptiable10(b) {
			return false
		}
	}
	return true
}
