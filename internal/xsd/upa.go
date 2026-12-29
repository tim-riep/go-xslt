package xsd

// Unique Particle Attribution (UPA): a content model must be deterministic — at
// any point, an element must be attributable to a single particle without
// lookahead. This is checked with a Glushkov position automaton: each element/
// wildcard particle is a "position"; the model is UPA-valid iff no reachable
// decision set (the model's first set, or any position's follow set) contains two
// distinct element positions with the same expanded name.
//
// The check is deliberately conservative: it flags collisions between element
// positions whose MATCH NAME SETS overlap (the declaration's own name plus its
// transitive substitution-group members, honoring abstract and blocking) and,
// in 1.0, overlapping wildcard pairs — element-vs-wildcard overlap stays
// unchecked, so it never rejects the schemas the suite holds valid there.

func (c *compiler) checkAllUPA() error {
	for _, ct := range c.allCTs { // named AND anonymous complex types
		if err := checkUPA(c.sch, c.sch.effectiveParticle(ct)); err != nil {
			return locateSchemaError(err, c.madeBy[ct])
		}
	}
	return nil
}

func checkUPA(sch *Schema, root *particle) error {
	if root == nil {
		return nil
	}
	root, twins := upaUnfold(root)
	f := &upaFollows{upaSets: newUPASets(), sets: map[*particle][][]*particle{}}
	f.add(root, map[*modelGroup]bool{})

	var first []*particle
	f.first(root, &first, map[*modelGroup]bool{})
	c := &upaCheck{sch: sch, twins: twins, names: map[*ElementDecl]map[xname]bool{}, ids: map[xname]int{}, decls: map[*ElementDecl][]int{}}
	if err := c.noCollision([][]*particle{first}); err != nil {
		return err
	}
	var last [][]*particle
	for _, pos := range f.order {
		set := f.sets[pos]
		if sameLists(set, last) {
			continue // the elements of a repeated choice: one set for all
		}
		if err := c.noCollision(set); err != nil {
			return err
		}
		last = set
	}
	return nil
}

// sameLists reports whether a and b are made of the very same lists.
func sameLists(a, b [][]*particle) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i]) != len(b[i]) || len(a[i]) > 0 && &a[i][0] != &b[i][0] {
			return false
		}
	}
	return true
}

// upaUnfold returns a structurally identical copy of root in which every
// particle and model group is a FRESH object, so that one named model group
// reached through two different xs:group references contributes two DISTINCT
// sets of Glushkov positions.
//
// The component model deliberately shares a single *modelGroup between every
// reference to the same named group (structure.go's "group" case returns
// &particle{term: g} for the one compiled g). That sharing is right for
// validation, but wrong for a position automaton keyed by particle pointer:
// two occurrences of the group collapse into ONE position whose follow set is
// the UNION of both occurrences' successors, manufacturing collisions the
// unfolded model does not have. The W3C's own XHTML 1.0 schema is the standard
// victim — its `head` model references head.misc five times around two
// mutually exclusive branches, one starting with `title` and one with `base`,
// and without unfolding the shared head.misc position is followed by BOTH
// `base` positions at once, so a perfectly deterministic (and normative)
// content model is rejected for element `base`.
//
// Only the particle/group spine is duplicated: element and wildcard TERMS stay
// shared, since name matching compares declarations, not positions.
//
// A cyclic group reference (which XSD forbids, but which the compiler may
// still have built before the cycle check runs) keeps its cycle rather than
// unfolding forever: a group already being expanded on this path is reused,
// exactly reproducing the pre-existing behaviour, and every traversal below
// carries its own *modelGroup cycle guard. A pathological schema whose group
// references nest deeply enough to unfold exponentially falls back to the
// shared tree once the node budget is spent — the same conservative answer the
// check gave before this function existed.
//
// A group that occurs a fixed number of times, more than once, is written out
// twice: what follows its last child is another round of it, or what comes after
// the group, and the number of rounds read says which, so the two are not
// competitors. In the second copy each particle is the TWIN of its original,
// which is one particle of the schema, no competitor either.
func upaUnfold(root *particle) (*particle, map[*particle]*particle) {
	u := upaUnfolder{budget: 1 << 17, active: map[*modelGroup]*particle{}}
	out := u.unfold(root)
	if u.budget <= 0 {
		return root, nil // budget exhausted: check the shared tree, as before
	}
	return out, u.twins
}

type upaUnfolder struct {
	budget int
	active map[*modelGroup]*particle
	twins  map[*particle]*particle // nil when no group was written out twice
}

// pair records the particles of b, a copy of a, as the twins of a's.
func (u *upaUnfolder) pair(a, b *particle, open map[*modelGroup]bool) {
	if first := u.twins[a]; first != nil {
		a = first
	}
	u.twins[b] = a
	ga, _ := a.term.(*modelGroup)
	gb, _ := b.term.(*modelGroup)
	if ga == nil || gb == nil || open[gb] {
		return
	}
	open[gb] = true
	for i := range min(len(ga.particles), len(gb.particles)) {
		u.pair(ga.particles[i], gb.particles[i], open)
	}
}

func (u *upaUnfolder) unfold(p *particle) *particle {
	if p == nil {
		return nil
	}
	if mg, ok := p.term.(*modelGroup); ok && p.max > 1 && p.min == p.max && u.active[mg] == nil {
		once := &particle{min: 1, max: 1, term: mg}
		a, b := u.unfold(once), u.unfold(once)
		if u.budget > 0 {
			if u.twins == nil {
				u.twins = map[*particle]*particle{}
			}
			u.pair(a, b, map[*modelGroup]bool{})
		}
		return &particle{min: 1, max: 1, term: &modelGroup{compositor: cSeq, particles: []*particle{a, b}}}
	}
	if u.budget <= 0 {
		return p
	}
	u.budget--
	np := &particle{min: p.min, max: p.max, term: p.term}
	mg, ok := p.term.(*modelGroup)
	if !ok {
		return np
	}
	if prev, on := u.active[mg]; on {
		return prev // cyclic group reference: keep the cycle
	}
	u.active[mg] = np
	defer delete(u.active, mg)
	nmg := &modelGroup{compositor: mg.compositor, particles: make([]*particle, 0, len(mg.particles))}
	np.term = nmg
	for _, sub := range mg.particles {
		nmg.particles = append(nmg.particles, u.unfold(sub))
	}
	return np
}

// upaMatchNames returns the set of element names position decl can match: its
// own name plus every transitive substitution-group member it permits (without
// the abstract ones in XSD 1.0). Expansion applies only to the GLOBAL declaration a
// head actually is — a local element sharing a head's name is not a head.
func upaMatchNames(sch *Schema, decl *ElementDecl, cache map[*ElementDecl]map[xname]bool) map[xname]bool {
	if m, ok := cache[decl]; ok {
		return m
	}
	names := map[xname]bool{}
	cache[decl] = names
	if sch == nil && !decl.abstract || sch != nil && sch.takesName(decl) {
		names[decl.name] = true
	}
	if sch == nil || sch.elements[decl.name] != decl {
		return names
	}
	seen := map[xname]bool{}
	var walk func(h xname)
	walk = func(h xname) {
		for _, m := range sch.substMembers[h] {
			if seen[m.name] {
				continue
			}
			seen[m.name] = true
			// 1.1 counts ABSTRACT members for schema-time UPA too (bug 4337,
			// wg upa.xsd); 1.0 keeps the M25 exclusion (elemZ028 family).
			if sch.takesName(m) && sch.substitutionAllowed(decl, m) {
				names[m.name] = true
			}
			walk(m.name)
		}
	}
	walk(decl.name)
	return names
}

// upaCheck compares the names the positions of a decision set match. The
// names are numbered, so that a set costs a few steps per name and no map.
type upaCheck struct {
	sch   *Schema
	twins map[*particle]*particle // see upaUnfold
	names map[*ElementDecl]map[xname]bool
	ids   map[xname]int
	decls map[*ElementDecl][]int // the numbers of the names a declaration matches
	name  []xname                // by number
	owner []*particle            // the position that matches a name, in the
	seen  []int                  // set numbered seen
	set   int
}

func (c *upaCheck) matches(d *ElementDecl) []int {
	ids, ok := c.decls[d]
	if !ok {
		names := upaMatchNames(c.sch, d, c.names)
		ids = make([]int, 0, len(names))
		for n := range names {
			id, ok := c.ids[n]
			if !ok {
				id = len(c.name)
				c.ids[n] = id
				c.name = append(c.name, n)
				c.owner = append(c.owner, nil)
				c.seen = append(c.seen, 0)
			}
			ids = append(ids, id)
		}
		c.decls[d] = ids
	}
	return ids
}

// noCollision fails if two distinct positions of the set made of lists can
// match the same element: two element positions whose match-name sets
// intersect (substitution groups expanded), or two wildcards whose namespace
// constraints overlap.
func (c *upaCheck) noCollision(lists [][]*particle) error {
	c.set++
	var wilds []*particle
	for _, list := range lists {
		for _, pos := range list {
			if first := c.twins[pos]; first != nil {
				pos = first
			}
			switch t := pos.term.(type) {
			case *ElementDecl:
				for _, id := range c.matches(t) {
					if c.seen[id] == c.set && c.owner[id] != pos {
						return invalidf("cos-nonambig", "content model is not deterministic (UPA): element %s", c.name[id])
					}
					c.seen[id], c.owner[id] = c.set, pos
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
						return invalidf("cos-nonambig", "content model is not deterministic (UPA): overlapping wildcards")
					}
				}
				wilds = append(wilds, pos)
			}
		}
	}
	if c.sch.version != Version10 || len(wilds) == 0 {
		return nil
	}
	// Element-vs-wildcard overlap (cos-nonambig, 1.0 only — in 1.1 the
	// element declaration wins the competition): a wildcard admitting a
	// sibling element position's name competes with it. Match names include
	// substitution members. Safe only now that maxOccurs=0 particles are
	// pruned (particlesJd005/Jf005).
	for _, list := range lists {
		for _, pos := range list {
			ed, isEl := pos.term.(*ElementDecl)
			if !isEl {
				continue
			}
			for _, w := range wilds {
				for _, id := range c.matches(ed) {
					if wildcardMatches(w.term.(*wildcard), c.name[id]) {
						return invalidf("cos-nonambig", "content model is not deterministic (UPA): element %s vs wildcard", c.name[id])
					}
				}
			}
		}
	}
	return nil
}

// wildcardsOverlap reports whether two wildcards can admit a common name. It is
// deliberately conservative: only the namespace constraint is considered, and a
// union wildcard (whose parts would need pairwise intersection) counts as
// overlapping nothing.
// anyNSOutside reports whether any namespace in list survives the exclusions.
func anyNSOutside(list, excl []string) bool {
	for _, ns := range list {
		if !containsStr(excl, ns) {
			return true
		}
	}
	return false
}

func wildcardsOverlap(a, b *wildcard) bool {
	if len(a.parts) > 0 || len(b.parts) > 0 {
		return false
	}
	if a.nsMode == "any" || b.nsMode == "any" {
		// Refinement for 1.1 @notNamespace: an ##any wildcard excluding a finite
		// namespace list still shares infinitely many namespaces with anything
		// except another finite list — only there must a listed namespace
		// survive the exclusions.
		if a.nsMode == "any" && b.nsMode == "list" {
			return anyNSOutside(b.namespaces, a.notNS)
		}
		if b.nsMode == "any" && a.nsMode == "list" {
			return anyNSOutside(a.namespaces, b.notNS)
		}
		return true
	}
	switch {
	case a.nsMode == "list" && b.nsMode == "list":
		for _, ns := range a.namespaces {
			if containsStr(b.namespaces, ns) {
				return true
			}
		}
		return false
	case a.nsMode == "other" && b.nsMode == "other":
		return true
	case a.nsMode == "other":
		for _, ns := range b.namespaces {
			if ns != a.targetNS && ns != "" {
				return true
			}
		}
		return false
	default: // b is "other", a is "list"
		for _, ns := range a.namespaces {
			if ns != b.targetNS && ns != "" {
				return true
			}
		}
		return false
	}
}

// upaSets works out the sets of positions the check needs. Whether a group
// matches nothing at all is found out once per group: asked at every level of
// groups lying in one another it took time that grew with the cube of the
// depth.
type upaSets struct {
	null map[*modelGroup]bool
	open map[*modelGroup]bool // the groups being looked at
	cut  bool                 // one of them was met again: the answer is good for its place only
}

func newUPASets() *upaSets {
	return &upaSets{null: map[*modelGroup]bool{}, open: map[*modelGroup]bool{}}
}

func upaNullable(p *particle) bool {
	if g, ok := groupOf(p); !ok || p.min == 0 || len(g.particles) == 0 {
		return p == nil || p.min == 0 || ok && g.compositor != cChoice
	}
	return newUPASets().nullable(p)
}

func groupOf(p *particle) (*modelGroup, bool) {
	if p == nil {
		return nil, false
	}
	g, ok := p.term.(*modelGroup)
	return g, ok
}

func (u *upaSets) nullable(p *particle) bool {
	if p == nil || p.min == 0 {
		return true
	}
	t, ok := p.term.(*modelGroup)
	if !ok {
		return false
	}
	if known, ok := u.null[t]; ok {
		return known
	}
	if u.open[t] {
		u.cut = true
		return false // a cyclic model group is not finitely nullable; break the recursion
	}
	u.open[t] = true
	// A choice is as soon as one branch is (an empty one matches nothing, not
	// even ε), a sequence or xs:all when every member is.
	any := t.compositor == cChoice
	null := !any
	for _, sub := range t.particles {
		if u.nullable(sub) == any {
			null = any
			break
		}
	}
	delete(u.open, t)
	if !u.cut {
		u.null[t] = null
	} else if len(u.open) == 0 {
		u.cut = false
	}
	return null
}

func (u *upaSets) first(p *particle, out *[]*particle, seen map[*modelGroup]bool) {
	if p == nil || p.max == 0 {
		return // a maxOccurs=0 particle matches nothing (particlesJd005/Jf005)
	}
	switch t := p.term.(type) {
	case *ElementDecl, *wildcard:
		*out = append(*out, p)
	case *modelGroup:
		if seen[t] {
			return
		}
		seen[t] = true
		for _, sub := range t.particles {
			u.first(sub, out, seen)
			if t.compositor == cSeq && !u.nullable(sub) {
				break
			}
		}
		delete(seen, t)
	}
}

func (u *upaSets) last(p *particle, out *[]*particle, seen map[*modelGroup]bool) {
	if p == nil || p.max == 0 {
		return // a maxOccurs=0 particle matches nothing
	}
	switch t := p.term.(type) {
	case *ElementDecl, *wildcard:
		*out = append(*out, p)
	case *modelGroup:
		if seen[t] {
			return
		}
		seen[t] = true
		if t.compositor == cSeq {
			for i := len(t.particles) - 1; i >= 0; i-- {
				u.last(t.particles[i], out, seen)
				if !u.nullable(t.particles[i]) {
					break
				}
			}
		} else {
			for _, sub := range t.particles {
				u.last(sub, out, seen)
			}
		}
		delete(seen, t)
	}
}

// upaFollows gathers the follow set of every position, as the lists it is
// made of: the first positions of what may come next, a list that all the
// positions it follows share.
type upaFollows struct {
	*upaSets
	sets  map[*particle][][]*particle
	order []*particle // the positions in the order they were met
}

func (f *upaFollows) follow(l *particle, next []*particle) {
	if len(next) == 0 {
		return
	}
	set, ok := f.sets[l]
	if !ok {
		f.order = append(f.order, l)
	}
	f.sets[l] = append(set, next)
}

func (f *upaFollows) add(p *particle, seen map[*modelGroup]bool) {
	if p == nil || p.max == 0 {
		return // a maxOccurs=0 particle contributes no positions
	}
	if t, ok := p.term.(*modelGroup); ok {
		if seen[t] {
			return
		}
		seen[t] = true
		defer delete(seen, t)
		switch t.compositor {
		case cSeq:
			// What may follow member i are the first positions of the members
			// behind it, up to the first that cannot be left out: a part of
			// one list for the whole sequence.
			var firsts []*particle
			at := make([]int, len(t.particles)+1) // where a member's begin
			for i, sub := range t.particles {
				at[i] = len(firsts)
				if i > 0 {
					f.first(sub, &firsts, map[*modelGroup]bool{})
				}
			}
			n := len(t.particles)
			at[n] = len(firsts)
			end := n // the member behind the last that may follow
			for i := n - 1; i >= 0; i-- {
				if next := firsts[at[min(i+1, n)]:at[end]]; len(next) > 0 {
					var lastI []*particle
					f.last(t.particles[i], &lastI, map[*modelGroup]bool{})
					for _, l := range lastI {
						f.follow(l, next)
					}
				}
				if !f.nullable(t.particles[i]) {
					end = i + 1
				}
			}
		case cAll:
			// In an all-group any member may follow any other. Three or more
			// single positions share one list with all of them: that a
			// position is in the set after itself shows no collision that
			// the set after a third one does not have.
			var all []*particle
			single := true
			for _, sub := range t.particles {
				_, group := sub.term.(*modelGroup)
				single = single && !group
				f.first(sub, &all, map[*modelGroup]bool{})
			}
			if single && len(all) > 2 {
				for _, l := range all {
					f.follow(l, all)
				}
				break
			}
			for i := range t.particles {
				var lastI, others []*particle
				f.last(t.particles[i], &lastI, map[*modelGroup]bool{})
				for j := range t.particles {
					if i != j {
						f.first(t.particles[j], &others, map[*modelGroup]bool{})
					}
				}
				for _, l := range lastI {
					f.follow(l, others)
				}
			}
		}
		for _, sub := range t.particles {
			f.add(sub, seen)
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
		f.first(p, &fp, map[*modelGroup]bool{})
		f.last(p, &lp, map[*modelGroup]bool{})
		for _, l := range lp {
			f.follow(l, fp)
		}
	}
}
