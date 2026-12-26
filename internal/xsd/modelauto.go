package xsd

import "github.com/tim-riep/go-xslt/internal/xmltree"

// The general content-model matcher: a state is what is left to do.
//
// A cont (continuation) says what a content model still wants after the
// children read so far: which occurrence of which particle is being read and
// what follows it. The children are read one after the other, and the set of
// conts after each is all there is to know about the ways of matching the
// children up to it, so a match takes one pass whatever the model: xs:all,
// counters, wildcards competing with elements, open content. Equal conts are
// one object and what a cont becomes under a name is remembered, so for the
// repeated children of a document the pass is a walk through a table.
//
// Where an element particle and a wildcard compete for a child the element takes
// it, whatever becomes of the children after it: that is the validation-path of
// Structures 1.1 §3.8.4.1, and the one path there is under Unique Particle
// Attribution in both versions. So <a/><a/> does not match (any?, a). Open content
// takes only what the model has no path for (§3.4.4.3 clauses 2.3 and 3.3).
//
// It decides cvc-particle and cvc-model-group (Structures 1.1 §3.8.4 and
// §3.9.4) with cvc-complex-content (§3.4.4.3) for open content. The counting
// matcher (bigmatch.go) goes before it, being cheaper where a name says which
// particle takes a child.

type contKind uint8

const (
	contRep contKind = iota // n occurrences of p are read
	contSeq                 // the members of g from n on are left
	contAll                 // members of g are read as often as counts says
)

type cont struct {
	kind   contKind
	p      *particle
	g      *modelGroup
	n      int
	counts []int32
	next   *cont // what follows; nil is the end of the model

	mark   uint64 // the last set it was put in (modelAuto.set)
	listed uint64 // the last list (modelAuto.list)
	accept int8   // 0 unknown, 1 nothing more is needed, 2 something is
	memo   []contStep
}

type contStep struct {
	name xname
	to   []*cont
	by   term // the particle's term that took the child
}

type contKey struct {
	p      *particle
	g      *modelGroup
	n      int
	counts string
	next   *cont
}

const (
	contMemoMax = 24      // names remembered per cont
	autoMaxCont = 200_000 // conts kept by one automaton
	autoWork    = 20_000_000
	autoDepth   = 10_000 // of nested groups: a group that holds itself
)

// modelAuto is the automaton of one content model, built as it is used. It
// belongs to one validation.
type modelAuto struct {
	s       *Schema
	p       *particle
	conts   map[contKey]*cont
	nulls   map[*modelGroup]bool
	members map[*modelGroup][]*particle
	set     uint64 // the set step is making: a new number for each
	list    uint64 // the list read is making
	work    int
	depth   int
	failed  bool // the work or the depth was exhausted: no verdict
	wild    bool // read looks at the wildcards, not the elements
	by      term // what read found
	// anyPath has every way of matching count, not only the validation-path:
	// for the comparison with the reference matcher.
	anyPath bool
	key     []byte
}

// autoOf returns the automaton of p, from the call's own ones when there are.
func (s *Schema) autoOf(p *particle) *modelAuto {
	if a := s.autos[p]; a != nil && len(a.conts) < autoMaxCont {
		return a
	}
	a := &modelAuto{s: s, p: p, conts: map[contKey]*cont{}, nulls: map[*modelGroup]bool{}, members: map[*modelGroup][]*particle{}}
	if s.childModels != nil { // the copy of the Schema made for one validation
		if s.autos == nil {
			s.autos = map[*particle]*modelAuto{}
		}
		s.autos[p] = a
	}
	return a
}

func (a *modelAuto) intern(k contKey, counts []int32) *cont {
	c := a.conts[k]
	if c == nil {
		c = &cont{p: k.p, g: k.g, n: k.n, counts: counts, next: k.next}
		switch {
		case counts != nil:
			c.kind = contAll
		case k.g != nil:
			c.kind = contSeq
		}
		a.conts[k] = c
	}
	return c
}

// rep is the cont after n occurrences of p; how many more than necessary were
// read does not matter where there is no upper bound.
func (a *modelAuto) rep(p *particle, n int, next *cont) *cont {
	if p.max == unbounded && n > p.min {
		n = p.min
	}
	if n == 1 && p.max == 1 {
		return next // read, and all there can be
	}
	return a.intern(contKey{p: p, n: n, next: next}, nil)
}

func (a *modelAuto) seq(g *modelGroup, i int, next *cont) *cont {
	if i == len(g.particles) {
		return next
	}
	return a.intern(contKey{g: g, n: i, next: next}, nil)
}

func (a *modelAuto) all(g *modelGroup, counts []int32, next *cont) *cont {
	a.key = a.key[:0]
	for _, n := range counts {
		a.key = append(a.key, byte(n), byte(n>>8), byte(n>>16), byte(n>>24))
	}
	return a.intern(contKey{g: g, n: -1, counts: string(a.key), next: next}, counts)
}

// nullable reports whether t can be satisfied by no child at all. An
// occurrence of such a term can be empty, so minOccurs asks nothing of it.
func (a *modelAuto) nullable(t term) bool {
	g, ok := t.(*modelGroup)
	if !ok {
		return false
	}
	null, known := a.nulls[g]
	if !known {
		null = groupNullable(g, map[*modelGroup]bool{})
		a.nulls[g] = null
	}
	return null
}

func (a *modelAuto) optional(p *particle) bool { return p.min == 0 || a.nullable(p.term) }

func (a *modelAuto) allMembers(g *modelGroup) []*particle {
	m, ok := a.members[g]
	if !ok {
		m = allMembers(g)
		a.members[g] = m
	}
	return m
}

// end is the object that stands for the end of the model in a set.
func (a *modelAuto) end() *cont { return a.intern(contKey{n: -2}, nil) }

func (c *cont) isEnd() bool { return c.p == nil && c.g == nil }

// put adds c, nil for the end of the model, to the list read is making.
func (a *modelAuto) put(list []*cont, c *cont) []*cont {
	if c == nil {
		c = a.end()
	}
	if c.listed == a.list {
		return list
	}
	c.listed = a.list
	return append(list, c)
}

// add adds c to the set step is making.
func (a *modelAuto) add(set []*cont, c *cont) []*cont {
	if c.mark == a.set {
		return set
	}
	c.mark = a.set
	return append(set, c)
}

// after returns the conts c can become by reading a child named nn, and the
// element or the wildcard that takes it.
func (a *modelAuto) after(c *cont, nn xname) ([]*cont, term) {
	for i := range c.memo {
		if c.memo[i].name == nn {
			return c.memo[i].to, c.memo[i].by
		}
	}
	a.list++
	a.wild, a.by = false, nil
	to := a.read(nil, c, nn)
	if len(to) == 0 || a.anyPath {
		a.wild = true
		to = a.read(to, c, nn)
	}
	if len(c.memo) < contMemoMax && !a.failed {
		c.memo = append(c.memo, contStep{nn, to, a.by})
	}
	return to, a.by
}

func (a *modelAuto) read(set []*cont, c *cont, nn xname) []*cont {
	for ; c != nil && !c.isEnd(); c = c.next {
		if a.spend() {
			return set
		}
		switch c.kind {
		case contRep:
			if c.p.max == unbounded || c.n < c.p.max {
				set = a.start(set, c.p.term, a.rep(c.p, c.n+1, c.next), nn)
			}
			if c.n < c.p.min && !a.nullable(c.p.term) {
				return set
			}
		case contSeq:
			for i := c.n; i < len(c.g.particles); i++ {
				sub := c.g.particles[i]
				if a.begins(sub, nn) {
					set = a.first(set, sub, a.seq(c.g, i+1, c.next), nn)
				}
				if !a.optional(sub) {
					return set
				}
			}
		case contAll:
			if next := a.pick(c.g, c.counts, c.next, nn); next != nil {
				return a.put(set, next)
			}
			if !a.allDone(c) {
				return set
			}
		}
	}
	return set
}

func (a *modelAuto) spend() bool {
	if a.work--; a.work < 0 {
		a.failed = true
	}
	return a.failed
}

// begins is false for an element particle of another name, the most common
// case, before anything is made for what follows it.
func (a *modelAuto) begins(p *particle, nn xname) bool {
	ed, ok := p.term.(*ElementDecl)
	return !ok || ed.name == nn || len(a.s.substMembers) > 0
}

// first reads the child as the beginning of p, which next follows.
func (a *modelAuto) first(set []*cont, p *particle, next *cont, nn xname) []*cont {
	if p.max == 0 {
		return set
	}
	return a.start(set, p.term, a.rep(p, 1, next), nn)
}

// start reads the child as the beginning of one occurrence of t. An occurrence
// that reads nothing is none (nullable says where it counts all the same).
func (a *modelAuto) start(set []*cont, t term, next *cont, nn xname) []*cont {
	if a.spend() {
		return set
	}
	switch t := t.(type) {
	case *ElementDecl:
		if !a.wild && a.s.matchesElementName(t, nn) {
			a.by = t
			return a.put(set, next)
		}
	case *wildcard:
		if a.wild && wildcardMatches(t, nn) {
			a.by = t
			return a.put(set, next)
		}
	case *modelGroup:
		if a.depth++; a.depth > autoDepth {
			a.failed = true
			return set
		}
		switch t.compositor {
		case cChoice:
			for _, sub := range t.particles {
				if a.begins(sub, nn) {
					set = a.first(set, sub, next, nn)
				}
			}
		case cAll:
			if to := a.pick(t, make([]int32, len(a.allMembers(t))), next, nn); to != nil {
				set = a.put(set, to)
			}
		default:
			for i, sub := range t.particles {
				if a.begins(sub, nn) {
					set = a.first(set, sub, a.seq(t, i+1, next), nn)
				}
				if !a.optional(sub) {
					break
				}
			}
		}
		a.depth--
	}
	return set
}

// pick reads the child as a member of an xs:all, each up to its own number of
// occurrences: an element goes before a wildcard, the first of either that has
// room before the others. nil: none has, or it is a wildcard and read looks for
// an element, or the reverse.
func (a *modelAuto) pick(g *modelGroup, counts []int32, next *cont, nn xname) *cont {
	members := a.allMembers(g)
	at := -1
	for i, sub := range members {
		if sub.max != unbounded && int(counts[i]) >= sub.max {
			continue
		}
		switch t := sub.term.(type) {
		case *ElementDecl:
			if a.s.matchesElementName(t, nn) {
				at = i
			}
		case *wildcard:
			if at < 0 && wildcardMatches(t, nn) {
				at = i
			}
			continue
		}
		if at == i {
			break
		}
	}
	if at < 0 {
		return nil
	}
	if _, wild := members[at].term.(*wildcard); wild != a.wild {
		return nil
	}
	a.by = members[at].term
	now := append([]int32(nil), counts...)
	if sub := members[at]; sub.max != unbounded || int(now[at]) < max(sub.min, 1) {
		now[at]++
	}
	return a.all(g, now, next)
}

func (a *modelAuto) allDone(c *cont) bool {
	for i, sub := range a.allMembers(c.g) {
		if int(c.counts[i]) < sub.min {
			return false
		}
	}
	return true
}

// done reports whether c needs no further child.
func (a *modelAuto) done(c *cont) bool {
	if c.accept == 0 {
		c.accept = 1
		for k := c; k != nil && !k.isEnd(); k = k.next {
			ok := true
			switch k.kind {
			case contRep:
				ok = k.n >= k.p.min || a.nullable(k.p.term)
			case contSeq:
				for _, sub := range k.g.particles[k.n:] {
					ok = ok && a.optional(sub)
				}
			case contAll:
				ok = a.allDone(k)
			}
			if !ok {
				c.accept = 2
				break
			}
		}
	}
	return c.accept == 1
}

// parseState is where the matching of some children can have led: the conts,
// and whether the model can be finished with the children after it all taken
// by open content of mode "suffix".
type parseState struct {
	set  []*cont
	tail bool
}

// modelRun matches the children of one element.
type modelRun struct {
	a      *modelAuto
	open   *wildcard // open content of mode "interleave"
	suffix *wildcard // … of mode "suffix"
}

func (s *Schema) runOf(p *particle, oc *openContent, kids int) *modelRun {
	r := &modelRun{a: s.autoOf(p)}
	r.a.work, r.a.failed, r.a.depth = autoWork+64*kids, false, 0
	if oc != nil && oc.wc != nil {
		if oc.mode == "interleave" {
			r.open = oc.wc
		} else {
			r.suffix = oc.wc
		}
	}
	return r
}

func (r *modelRun) start() parseState {
	if r.a.p == nil {
		return parseState{set: []*cont{r.a.end()}}
	}
	return parseState{set: []*cont{r.a.intern(contKey{p: r.a.p}, nil)}}
}

// step reads one child and says what takes it. buf is an array for the new set.
func (r *modelRun) step(st parseState, nn xname, buf []*cont) (parseState, term) {
	a := r.a
	a.set++
	out := parseState{set: buf[:0]}
	var by term
	open := r.open != nil && wildcardMatches(r.open, nn)
	for _, c := range st.set {
		if a.spend() {
			return parseState{}, nil
		}
		to, t := a.after(c, nn)
		if len(to) > 0 {
			if by == nil {
				by = t
			} else if _, wild := t.(*wildcard); !a.anyPath {
				if _, had := by.(*wildcard); had && !wild { // the element goes first
					a.set++
					out.set, by = out.set[:0], t
				} else if wild && !had {
					continue
				}
			}
		}
		for _, t := range to {
			out.set = a.add(out.set, t)
		}
		if a.anyPath && open && !(c.kind == contAll && len(to) > 0) {
			out.set = a.add(out.set, c)
		}
	}
	if len(out.set) > 0 && !a.anyPath {
		return out, by
	}
	if open && !a.anyPath {
		out.set = append(out.set, st.set...)
		return out, r.open
	}
	if r.suffix != nil && r.accepts(st) && wildcardMatches(r.suffix, nn) {
		out.tail = true
		return out, r.suffix
	}
	return out, by
}

func (r *modelRun) accepts(st parseState) bool {
	if st.tail {
		return true
	}
	for _, c := range st.set {
		if r.a.done(c) {
			return true
		}
	}
	return false
}

func (st parseState) dead() bool { return len(st.set) == 0 && !st.tail }

// autoMatch reports whether kids satisfy the model; decided is false when that
// took more work than autoWork allows.
func (s *Schema) autoMatch(p *particle, kids []*xmltree.Node, oc *openContent) (matched, decided bool) {
	r := s.runOf(p, oc, len(kids))
	var bufs [2][4]*cont
	st, spare := r.start(), bufs[1][:0]
	st.set = append(bufs[0][:0], st.set...)
	for _, kid := range kids {
		next, _ := r.step(st, nameOf(kid), spare)
		if next.dead() {
			return false, !r.a.failed
		}
		spare, st = st.set, next
	}
	return r.accepts(st), !r.a.failed
}

// takers returns what takes each of the children of an element that match its
// model: the *ElementDecl of a particle (for a member of its substitution group
// too) or the *wildcard, of the model or open content. A child after the first
// that nothing takes has nil.
func (s *Schema) takers(p *particle, oc *openContent, kids []*xmltree.Node) []term {
	r := s.runOf(p, oc, len(kids))
	out := make([]term, len(kids))
	var bufs [2][4]*cont
	st, spare := r.start(), bufs[1][:0]
	st.set = append(bufs[0][:0], st.set...)
	for i, kid := range kids {
		next, by := r.step(st, nameOf(kid), spare)
		if next.dead() {
			break
		}
		out[i] = by
		spare, st = st.set, next
	}
	return out
}
