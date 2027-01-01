package xsd

import "slices"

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
	u := newUPACheck(c.sch)
	for _, ct := range c.allCTs { // named AND anonymous complex types
		c.sch.poll()
		if err := u.check(c.sch.effectiveParticle(ct)); err != nil {
			if err = locateSchemaError(err, c.madeBy[ct]); !c.goOn(err) {
				return err
			}
		}
	}
	return nil
}

func checkUPA(sch *Schema, root *particle) error { return newUPACheck(sch).check(root) }

// upaCheck checks one content model after the other. What it knows of the names
// (which are numbered) stays, the memory for the positions is used again.
type upaCheck struct {
	sch *Schema

	ids   map[xname]int32
	name  []xname // by number
	seen  []int32 // the set a name was seen in last, by number
	owner []int32 // and the position there that matches it
	set   int32
	decls map[*ElementDecl]span // the numbers of the names a declaration matches,
	match []int32               // a part of match

	nodes  []upaNode
	kids   []int32 // the members of the groups
	lists  []int32 // the lists of positions that follow others
	lasts  []int32 // scratch
	at     []int32 // scratch
	edges  []upaEdge
	order  []int32 // the positions something follows, in the order they were met
	wilds  []int32 // the wildcards of a set that are no lists of namespaces
	spaces map[string]nsOwner
	active map[*modelGroup]int32
	shared map[*particle]int32 // the nodes, when a model is too much to unfold
	budget int
}

type span struct{ lo, hi int32 }

// An nsOwner is the wildcard that lists a namespace in a set of positions.
type nsOwner struct{ set, pos int32 }

// upaNode is a particle of the unfolded model. The nodes of one below it follow
// it, so that the second copy of a group is the first one moved.
type upaNode struct {
	term any
	kids span  // of kids, for a group
	twin int32 // the node this is another copy of, or itself
	null bool  // it can match nothing at all
	none bool  // it can match nothing but that
	loop bool  // its last positions are followed by its first ones
	open bool  // being looked at: a group within itself is not looked at again
	busy bool  // the same for follows
	next int32 // its first edge plus one, last its last one
	last int32
}

// upaEdge says that the positions of list may come after a position.
type upaEdge struct {
	list span
	next int32 // the next edge of the same position plus one
}

func newUPACheck(sch *Schema) *upaCheck {
	return &upaCheck{sch: sch, ids: map[xname]int32{}, decls: map[*ElementDecl]span{}, active: map[*modelGroup]int32{}, spaces: map[string]nsOwner{}}
}

func (c *upaCheck) check(root *particle) error {
	if root == nil {
		return nil
	}
	c.set++
	c.budget = 1 << 17
	wilds := 0
	if c.distinct(root, 0, &wilds) {
		return nil
	}
	c.nodes, c.kids, c.lists, c.edges, c.order = c.nodes[:0], c.kids[:0], c.lists[:0], c.edges[:0], c.order[:0]
	c.budget = 1 << 17
	top := c.unfold(root)
	if c.budget <= 0 {
		// Too much of it: check the shared tree, each particle one node.
		c.nodes, c.kids, c.shared = c.nodes[:0], c.kids[:0], map[*particle]int32{}
		clear(c.active)
		top = c.unfold(root)
		c.shared = nil
	}
	c.follows(top)

	at := int32(len(c.lists))
	c.lists = c.first(top, c.lists)
	c.edges = append(c.edges, upaEdge{list: span{at, int32(len(c.lists))}})
	if err := c.noCollision(int32(len(c.edges))); err != nil {
		return err
	}
	var last int32
	for _, pos := range c.order {
		set := c.nodes[pos].next
		if c.sameLists(set, last) {
			continue // the elements of a repeated choice: one set for all
		}
		if err := c.noCollision(set); err != nil {
			return err
		}
		last = set
	}
	return nil
}

// distinct reports whether no two element particles of the model match a common
// name and it has no wildcards that could compete: such a model, nearly every
// one, is deterministic whatever its groups are. False says nothing.
func (c *upaCheck) distinct(p *particle, depth int, wilds *int) bool {
	if p == nil || p.max == 0 {
		return true
	}
	if c.budget--; c.budget < 0 || depth > 500 {
		return false
	}
	switch t := p.term.(type) {
	case *ElementDecl:
		ids := c.matches(t)
		for _, id := range c.match[ids.lo:ids.hi] {
			if c.seen[id] == c.set {
				return false
			}
			c.seen[id] = c.set
		}
	case *wildcard:
		// (One wildcard and any elements are no competitors in 1.1.)
		*wilds++
		return *wilds == 1 && c.sch != nil && c.sch.version != Version10
	case *modelGroup:
		for _, sub := range t.particles {
			if !c.distinct(sub, depth+1, wilds) {
				return false
			}
		}
	}
	return true
}

// sameLists reports whether the sets of two positions are made of the very same
// lists.
func (c *upaCheck) sameLists(a, b int32) bool {
	for a != 0 && b != 0 {
		ea, eb := &c.edges[a-1], &c.edges[b-1]
		if ea.list != eb.list {
			return false
		}
		a, b = ea.next, eb.next
	}
	return a == b
}

// unfold makes a structurally identical copy of a particle in which every
// particle and model group is a node of its OWN, so that one named model group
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
func (c *upaCheck) unfold(p *particle) int32 {
	at := int32(len(c.nodes))
	if p == nil {
		c.nodes = append(c.nodes, upaNode{twin: at, null: true, none: true})
		return at
	}
	mg, isGroup := p.term.(*modelGroup)
	if c.shared != nil {
		if prev, ok := c.shared[p]; ok {
			return prev
		}
		c.shared[p] = at
	} else if c.budget--; c.budget < 0 {
		return 0
	} else if isGroup {
		if prev, on := c.active[mg]; on {
			return prev // cyclic group reference: keep the cycle
		}
	}
	// A counted particle with min == max never offers a loop-vs-exit CHOICE
	// (unrolled it is deterministic: loop until min, then exit), and the
	// cross-iteration first-set edges are already carried by every edge entering
	// the particle — so adding the loop edge there only manufactures collisions
	// between loop and exit successors that the unrolled model does not have
	// (mgZ005: b{2,2} followed by b{1,1} is valid).
	c.nodes = append(c.nodes, upaNode{term: p.term, twin: at, null: p.min == 0, none: p.max == 0,
		loop: p.max == unbounded || p.max > 1 && p.min != p.max})
	if !isGroup || p.max == 0 {
		return at
	}
	if p.max > 1 && p.min == p.max && c.shared == nil {
		once := &particle{min: 1, max: 1, term: mg}
		c.nodes[at].term = twiceSeq
		lo := c.room(2)
		a := c.unfold(once)
		b := c.unfold(once)
		c.kids[lo], c.kids[lo+1] = a, b
		c.nodes[at].kids = span{lo, lo + 2}
		if n := b - a; int32(len(c.nodes))-b == n {
			for i := a; i < b; i++ {
				c.nodes[i+n].twin = c.nodes[i].twin
			}
		}
		c.nodes[at].null = c.nodes[a].null
		return at
	}
	c.active[mg] = at
	lo := c.room(len(mg.particles))
	// A choice can match nothing as soon as one branch can (an empty one matches
	// nothing, not even ε), a sequence or xs:all when every member can.
	choice := mg.compositor == cChoice
	null := !choice
	for i, sub := range mg.particles {
		k := c.unfold(sub)
		c.kids[lo+int32(i)] = k
		if c.nodes[k].null == choice {
			null = choice
		}
	}
	n := &c.nodes[at]
	n.kids = span{lo, lo + int32(len(mg.particles))}
	n.null = n.null || null
	delete(c.active, mg)
	return at
}

// twiceSeq stands for the sequence of the two copies of a group.
var twiceSeq = &modelGroup{compositor: cSeq}

// room makes room for n members in kids.
func (c *upaCheck) room(n int) int32 {
	at := len(c.kids)
	for range n {
		c.kids = append(c.kids, 0)
	}
	return int32(at)
}

// eachMatch calls fn with every element name position decl can match: its
// own name plus every transitive substitution-group member it permits (without
// the abstract ones in XSD 1.0). Expansion applies only to the GLOBAL declaration a
// head actually is — a local element sharing a head's name is not a head.
func eachMatch(sch *Schema, decl *ElementDecl, fn func(xname)) {
	if sch == nil && !decl.abstract || sch != nil && sch.takesName(decl) {
		fn(decl.name)
	}
	if sch == nil || len(sch.substMembers[decl.name]) == 0 || sch.elements[decl.name] != decl {
		return
	}
	seen := map[xname]bool{decl.name: true}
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
				fn(m.name)
			}
			walk(m.name)
		}
	}
	walk(decl.name)
}

// upaMatchNames is the set of the names eachMatch gives.
func upaMatchNames(sch *Schema, decl *ElementDecl, cache map[*ElementDecl]map[xname]bool) map[xname]bool {
	if m, ok := cache[decl]; ok {
		return m
	}
	names := map[xname]bool{}
	cache[decl] = names
	eachMatch(sch, decl, func(n xname) { names[n] = true })
	return names
}

// matches is the part of c.match with the numbers of the names of d.
func (c *upaCheck) matches(d *ElementDecl) span {
	ids, ok := c.decls[d]
	if !ok {
		ids.lo = int32(len(c.match))
		eachMatch(c.sch, d, func(n xname) {
			id, ok := c.ids[n]
			if !ok {
				id = int32(len(c.name))
				c.ids[n] = id
				c.name = append(c.name, n)
				c.owner = append(c.owner, 0)
				c.seen = append(c.seen, 0)
			}
			c.match = append(c.match, id)
		})
		ids.hi = int32(len(c.match))
		c.decls[d] = ids
	}
	return ids
}

// noCollision fails if two distinct positions of the set made of the lists of an
// edge and those behind it can match the same element: two element positions whose
// match-name sets intersect (substitution groups expanded), or two wildcards whose
// namespace constraints overlap.
func (c *upaCheck) noCollision(edge int32) error {
	c.sch.pollSome()
	c.set++
	c.wilds = c.wilds[:0]
	lists := false // whether there are wildcards that list namespaces
	for e := edge; e != 0; e = c.edges[e-1].next {
		l := c.edges[e-1].list
		for _, pos := range c.lists[l.lo:l.hi] {
			pos = c.nodes[pos].twin
			switch t := c.nodes[pos].term.(type) {
			case *ElementDecl:
				ids := c.matches(t)
				for _, id := range c.match[ids.lo:ids.hi] {
					if c.seen[id] == c.set && c.owner[id] != pos {
						return invalidf("cos-nonambig", "content model is not deterministic (UPA): element %s", c.name[id])
					}
					c.seen[id], c.owner[id] = c.set, pos
				}
			case *wildcard:
				// Wildcard-vs-wildcard competition violates UPA in BOTH versions:
				// XSD 1.1 §3.8.6.4 only made wildcards weak against ELEMENT
				// declarations (wildI009/010/013/014, all243, all305).
				if t.nsMode == "list" && len(t.parts) == 0 {
					// Many of these are compared by namespace, not one with the other.
					for _, ns := range t.namespaces {
						if o := c.spaces[ns]; o.set == c.set && o.pos != pos {
							return overlapping()
						}
						c.spaces[ns] = nsOwner{c.set, pos}
					}
					lists = true
					continue
				}
				for _, other := range c.wilds {
					if other != pos && wildcardsOverlap(c.nodes[other].term.(*wildcard), t) {
						return overlapping()
					}
				}
				if !slices.Contains(c.wilds, pos) {
					c.wilds = append(c.wilds, pos)
				}
			}
		}
	}
	if len(c.wilds) == 0 && !lists {
		return nil
	}
	if lists && len(c.wilds) > 0 {
		for e := edge; e != 0; e = c.edges[e-1].next {
			l := c.edges[e-1].list
			for _, pos := range c.lists[l.lo:l.hi] {
				if w, ok := c.nodes[pos].term.(*wildcard); ok && w.nsMode == "list" {
					for _, other := range c.wilds {
						if wildcardsOverlap(c.nodes[other].term.(*wildcard), w) {
							return overlapping()
						}
					}
				}
			}
		}
	}
	if c.sch.version != Version10 {
		return nil
	}
	// Element-vs-wildcard overlap (cos-nonambig, 1.0 only — in 1.1 the
	// element declaration wins the competition): a wildcard admitting a
	// sibling element position's name competes with it. Match names include
	// substitution members. Safe only now that maxOccurs=0 particles are
	// pruned (particlesJd005/Jf005).
	for e := edge; e != 0; e = c.edges[e-1].next {
		l := c.edges[e-1].list
		for _, pos := range c.lists[l.lo:l.hi] {
			ed, isEl := c.nodes[pos].term.(*ElementDecl)
			if !isEl {
				continue
			}
			ids := c.matches(ed)
			for _, id := range c.match[ids.lo:ids.hi] {
				for _, w := range c.wilds {
					if wildcardMatches(c.nodes[w].term.(*wildcard), c.name[id]) {
						return elementVsWildcard(c.name[id])
					}
				}
				if !lists {
					continue
				}
				if o := c.spaces[c.name[id].Space]; o.set == c.set && wildcardMatches(c.nodes[o.pos].term.(*wildcard), c.name[id]) {
					return elementVsWildcard(c.name[id])
				}
			}
		}
	}
	return nil
}

func overlapping() error {
	return invalidf("cos-nonambig", "content model is not deterministic (UPA): overlapping wildcards")
}

func elementVsWildcard(n xname) error {
	return invalidf("cos-nonambig", "content model is not deterministic (UPA): element %s vs wildcard", n)
}

// first appends the positions n can begin with to out.
func (c *upaCheck) first(n int32, out []int32) []int32 {
	p := &c.nodes[n]
	if p.none || p.open {
		return out // a maxOccurs=0 particle matches nothing (particlesJd005/Jf005)
	}
	g, ok := p.term.(*modelGroup)
	if !ok {
		return append(out, n)
	}
	p.open = true
	for _, k := range c.kids[p.kids.lo:p.kids.hi] {
		out = c.first(k, out)
		if g.compositor == cSeq && !c.nodes[k].null {
			break
		}
	}
	p.open = false
	return out
}

// last appends the positions n can end with to out.
func (c *upaCheck) last(n int32, out []int32) []int32 {
	p := &c.nodes[n]
	if p.none || p.open {
		return out
	}
	g, ok := p.term.(*modelGroup)
	if !ok {
		return append(out, n)
	}
	p.open = true
	kids := c.kids[p.kids.lo:p.kids.hi]
	if g.compositor == cSeq {
		for i := len(kids) - 1; i >= 0; i-- {
			out = c.last(kids[i], out)
			if !c.nodes[kids[i]].null {
				break
			}
		}
	} else {
		for _, k := range kids {
			out = c.last(k, out)
		}
	}
	p.open = false
	return out
}

// follow records that the positions of list may come after each position n can
// end with.
func (c *upaCheck) follow(n int32, list span) {
	if list.lo == list.hi {
		return
	}
	c.lasts = c.last(n, c.lasts[:0])
	for _, l := range c.lasts {
		c.edges = append(c.edges, upaEdge{list: list})
		e, p := int32(len(c.edges)), &c.nodes[l]
		if p.next == 0 {
			p.next = e
			c.order = append(c.order, l)
		} else {
			c.edges[p.last-1].next = e
		}
		p.last = e
	}
}

// follows gathers the follow set of every position below n, as the lists it is
// made of: the first positions of what may come next, a list that all the
// positions it follows share.
func (c *upaCheck) follows(n int32) {
	p := &c.nodes[n]
	if p.none {
		return // a maxOccurs=0 particle contributes no positions
	}
	if g, ok := p.term.(*modelGroup); ok {
		if p.busy {
			return
		}
		p.busy = true
		kids := c.kids[p.kids.lo:p.kids.hi]
		switch g.compositor {
		case cSeq:
			// What may follow member i are the first positions of the members
			// behind it, up to the first that cannot be left out: a part of
			// one list for the whole sequence.
			base := len(c.at)
			for i, k := range kids {
				c.at = append(c.at, int32(len(c.lists))) // where a member's begin
				if i > 0 {
					c.lists = c.first(k, c.lists)
				}
			}
			c.at = append(c.at, int32(len(c.lists)))
			at := c.at[base:]
			end := len(kids) // the member behind the last that may follow
			for i := len(kids) - 1; i >= 0; i-- {
				c.follow(kids[i], span{at[i+1], at[end]})
				if !c.nodes[kids[i]].null {
					end = i + 1
				}
			}
			c.at = c.at[:base]
		case cAll:
			// In an all-group any member may follow any other. Three or more
			// single positions share one list with all of them: that a
			// position is in the set after itself shows no collision that
			// the set after a third one does not have.
			lo := int32(len(c.lists))
			single := true
			for _, k := range kids {
				_, group := c.nodes[k].term.(*modelGroup)
				single = single && !group
				c.lists = c.first(k, c.lists)
			}
			hi := int32(len(c.lists))
			if single && hi-lo > 2 {
				for _, k := range kids {
					c.follow(k, span{lo, hi})
				}
				break
			}
			for i, k := range kids {
				lo := int32(len(c.lists))
				for j, other := range kids {
					if i != j {
						c.lists = c.first(other, c.lists)
					}
				}
				c.follow(k, span{lo, int32(len(c.lists))})
			}
		}
		for _, k := range kids {
			c.follows(k)
		}
		p.busy = false
	}
	if p.loop {
		lo := int32(len(c.lists))
		c.lists = c.first(n, c.lists)
		c.follow(n, span{lo, int32(len(c.lists))})
	}
}

// anyNSOutside reports whether any namespace in list survives the exclusions.
func anyNSOutside(list, excl []string) bool {
	for _, ns := range list {
		if !containsStr(excl, ns) {
			return true
		}
	}
	return false
}

// wildcardsOverlap reports whether two wildcards can admit a common name. It is
// deliberately conservative: only the namespace constraint is considered, and a
// union wildcard (whose parts would need pairwise intersection) counts as
// overlapping nothing.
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
