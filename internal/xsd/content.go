package xsd

import "math/bits"

import "github.com/tim-riep/go-xslt/internal/xmltree"

// --- effective (post-derivation) content model and attributes ---------------

// A type derived from another by extension or restriction takes part of its
// content model and attributes from its base, so the effective ones are
// computed along the derivation chain; a type that is not derived answers
// at once. Every element validated asks (validateAttributes, the child
// model), so the chain walk must not set anything up for the common
// answer: a map literal, even one that never leaves the stack, draws a hash
// seed from the runtime's random source, which was 2 % of a validation.
// The chain is guarded against a cycle by the list of the types visited
// (ctSeen), which lives on the caller's stack.

// ctSeen is the set of complex types a derivation-chain walk has visited.
// A long chain is no reason to search it for every type: each type of a chain has one
// base, so from the 16th on the type met at the last power of two is enough to find a
// cycle, a little later.
type ctSeen []*ComplexType

func (v ctSeen) has(ct *ComplexType) bool {
	if n := len(v); n >= 16 {
		return v[1<<(bits.Len(uint(n))-1)-1] == ct
	}
	for _, c := range v {
		if c == ct {
			return true
		}
	}
	return false
}

func (s *Schema) effectiveParticle(ct *ComplexType) *particle {
	if ct.derivation != "extension" {
		return ct.particle
	}
	var buf [8]*ComplexType
	return s.effParticle(ct, buf[:0])
}

func (s *Schema) effParticle(ct *ComplexType, seen ctSeen) *particle {
	if s.effParts == nil || ct.derivation != "extension" {
		return s.extendedParticle(ct, seen)
	}
	p, ok := s.effParts[ct]
	if !ok {
		p = s.extendedParticle(ct, seen)
		s.effParts[ct] = p
	}
	return p
}

func (s *Schema) extendedParticle(ct *ComplexType, seen ctSeen) *particle {
	if ct.derivation == "extension" && !seen.has(ct) {
		seen = append(seen, ct)
		if base, ok := ct.baseType.(*ComplexType); ok {
			bp := s.effParticle(base, seen)
			switch {
			case emptyAsWritten(bp):
				return ct.particle
			case emptyAsWritten(ct.particle):
				return bp // <all/> too: it adds nothing, its minOccurs says nothing (§3.4.2.3.3 clauses 2.1.2, 4.2.2)
			default:
				// XSD 1.1: extending an xs:all with an xs:all yields one all group
				// holding the members of both, not a sequence of the two groups
				// (which would impose an order between them).
				if s.version == Version11 {
					if bg, eg := allGroupOf(bp), allGroupOf(ct.particle); bg != nil && eg != nil {
						merged := append(append([]*particle{}, bg.particles...), eg.particles...)
						return &particle{min: ct.particle.min, max: 1, term: &modelGroup{ // the base has the same (cos-ct-extends)
							compositor: cAll, particles: merged}}
					}
				}
				return &particle{min: 1, max: 1, term: &modelGroup{
					compositor: cSeq, particles: []*particle{bp, ct.particle}}}
			}
		}
	}
	return ct.particle
}

// allGroupOf returns the xs:all model group a particle carries, if the particle
// is a plain (non-repeating) reference to one.
func allGroupOf(p *particle) *modelGroup {
	if p == nil || p.max != 1 {
		return nil
	}
	if mg, ok := p.term.(*modelGroup); ok && mg.compositor == cAll {
		return mg
	}
	return nil
}

func (s *Schema) effectiveAttrs(ct *ComplexType) ([]*attrUse, *wildcard) {
	// A type that is not derived (most) answers from its own fields in
	// the inlined test; the rest is a call (check -gcflags=-m: the type
	// assertion alone put the whole function over the budget).
	if ct.derivation == "" {
		return ct.attrUses, ct.attrWildcard
	}
	return s.effAttrsDerived(ct)
}

// effAttrsDerived is effectiveAttrs for a type with a derivation method.
func (s *Schema) effAttrsDerived(ct *ComplexType) ([]*attrUse, *wildcard) {
	if _, ok := ct.baseType.(*ComplexType); !ok {
		return ct.attrUses, ct.attrWildcard
	}
	var buf [8]*ComplexType
	sc := s.scratchSpace()
	if sc == nil {
		return s.effAttrs(ct, buf[:0])
	}
	// Once per type and call: the uses are merged for every element otherwise.
	e, ok := sc.effAttrs[ct]
	if !ok {
		e.uses, e.wc = s.effAttrs(ct, buf[:0])
		if sc.effAttrs == nil {
			sc.effAttrs = map[*ComplexType]effAttrSet{}
		}
		sc.effAttrs[ct] = e
	}
	return e.uses, e.wc
}

// effAttrSet is effectiveAttrs' answer for a derived type.
type effAttrSet struct {
	uses []*attrUse
	wc   *wildcard
}

func (s *Schema) effAttrs(ct *ComplexType, seen ctSeen) ([]*attrUse, *wildcard) {
	base, ok := ct.baseType.(*ComplexType)
	if !ok || ct.derivation == "" || seen.has(ct) {
		return ct.attrUses, ct.attrWildcard
	}
	if s.effMemo != nil {
		if e, ok := s.effMemo[ct]; ok {
			return e.uses, e.wc
		}
	}
	seen = append(seen, ct)
	bu, bw := s.effAttrs(base, seen)
	merged := mergeAttrs(bu, ct.attrUses)
	wc := ct.attrWildcard
	switch {
	case wc == nil:
		// A RESTRICTION without its own anyAttribute has NO attribute wildcard
		// (§3.4.2 complexContent mapping — sunData combined/008 test.10/11:
		// "the wildcard will accept nothing"); only an extension inherits.
		if ct.derivation == "extension" {
			wc = bw
		}
	case bw != nil && ct.derivation == "extension":
		// Extension: the effective attribute wildcard is the union of the base's
		// and the extension's (Schema Component Constraint: "Attribute Wildcard
		// Union"). A restriction, by contrast, replaces with its own (narrower) one.
		wc = &wildcard{process: wc.process, parts: []*wildcard{wc, bw}}
	}
	if s.effMemo != nil {
		s.effMemo[ct] = effAttrSet{merged, wc}
	}
	return merged, wc
}

// mergeAttrs overlays own uses onto base uses by attribute name; a prohibited use
// removes the inherited one.
func mergeAttrs(base, own []*attrUse) []*attrUse {
	if len(own) == 0 {
		return base[:len(base):len(base)]
	}
	out := make([]*attrUse, 0, len(base)+len(own))
	// own is usually a handful of uses: a scan of it per base use, instead
	// of a map built per call (see ctSeen on the hash seed a map costs);
	// many own uses take the map.
	var skip map[xname]bool
	if len(own) > 16 {
		skip = make(map[xname]bool, len(own))
		for _, u := range own {
			skip[u.decl.name] = true
		}
	}
	for _, u := range base {
		skipped := false
		if skip != nil {
			skipped = skip[u.decl.name]
		} else {
			for _, o := range own {
				if o.decl.name == u.decl.name {
					skipped = true
					break
				}
			}
		}
		if !skipped {
			out = append(out, u)
		}
	}
	for _, u := range own {
		if !u.prohibited {
			out = append(out, u)
		}
	}
	return out
}

// contentMatches reports whether kids satisfy p. ok is false when the matcher's
// step budget was exhausted (a pathological/huge content model), meaning the
// verdict is undetermined rather than "does not match".
// effectiveOpenContent walks the derivation chain for the nearest {open
// content}; an explicit mode "none" shadows any inherited one.
func (s *Schema) effectiveOpenContent(ct *ComplexType) *openContent {
	// The chain guard is a list on the stack, like effAttrs': this runs for
	// every element of empty content type, and a map costs an allocation
	// and a hash seed each time.
	var buf [8]*ComplexType
	seen := ctSeen(buf[:0])
	for cur := ct; cur != nil && !seen.has(cur); {
		seen = append(seen, cur)
		if cur.openContent != nil {
			if cur.openContent.mode == "none" {
				// §3.4.2.5.2: on an EXTENSION step mode="none" merely adds
				// nothing of its own — the base's open content survives
				// (open031.v4); on a restriction it shuts open content off.
				if cur.derivation != "extension" {
					return nil
				}
			} else {
				oc := cur.openContent
				if cur.derivation == "extension" {
					// An extension's own open content UNIONS with the base's
					// (open047: the base namespace stays admitted alongside the
					// extension's negated wildcard).
					if b, ok := cur.baseType.(*ComplexType); ok {
						if bEff := s.effectiveOpenContent(b); bEff != nil && bEff.wc != nil && oc.wc != nil {
							return &openContent{mode: oc.mode, wc: &wildcard{
								process: oc.wc.process,
								parts:   []*wildcard{oc.wc, bEff.wc}}}
						}
					}
				}
				return oc
			}
		}
		if cur.derivation == "restriction" {
			// A restriction without its own xs:openContent has NONE — open
			// content is inherited across extension only (open014.n1).
			return nil
		}
		b, ok := cur.baseType.(*ComplexType)
		if !ok {
			return nil
		}
		cur = b
	}
	return nil
}

// contentMatchesOpen is contentMatches with 1.1 open content: interleave lets
// wildcard-admitted children appear anywhere, suffix only after a complete
// match of the model.
func (s *Schema) contentMatchesOpen(p *particle, kids []*xmltree.Node, oc *openContent) (matched, ok bool) {
	if oc == nil || oc.wc == nil {
		return s.contentMatches(p, kids)
	}
	return s.autoMatch(p, kids, oc)
}

func (s *Schema) contentMatches(p *particle, kids []*xmltree.Node) (matched, ok bool) {
	if p == nil {
		return len(kids) == 0, true
	}
	// A name-deterministic model goes to the counting matcher first. Only its
	// POSITIVE verdict is taken — that is a witness parse — while a negative
	// one is the general matcher's.
	if s.particleDeterministic(p) {
		r := &bigRun{s: s, kids: kids, decls: s.matchDeclsFor(kids)}
		if pos, ok := r.particle(p, 0); ok && pos == len(kids) {
			return true, true
		}
		clear(r.decls) // records of a run that failed say nothing
	}
	return s.autoMatch(p, kids, nil)
}

func partNullable(p *particle, seen map[*modelGroup]bool) bool {
	if p.min == 0 {
		return true
	}
	if mg, ok := p.term.(*modelGroup); ok {
		return groupNullable(mg, seen)
	}
	return false
}

// groupNullable reports whether mg can match zero child elements: a choice
// with a nullable branch, or a sequence/all whose every member is nullable.
// Cyclic group references are treated as non-nullable to break the recursion.
func groupNullable(mg *modelGroup, seen map[*modelGroup]bool) bool {
	if seen[mg] {
		return false
	}
	seen[mg] = true
	defer delete(seen, mg)
	if mg.compositor == cChoice {
		for _, sub := range mg.particles {
			if partNullable(sub, seen) {
				return true
			}
		}
		// An empty choice matches NOTHING — not even the empty sequence — so a
		// required empty choice is unsatisfiable (complex022).
		return false
	}
	for _, sub := range mg.particles { // sequence / all
		if !partNullable(sub, seen) {
			return false
		}
	}
	return true
}

// allMembers flattens the member particles of an xs:all: a 1..1 reference to a
// named group holding another xs:all contributes that group's members directly
// (XSD 1.1 allows such a reference; the wrapper particle carries no occurrence
// of its own).
func allMembers(mg *modelGroup) []*particle {
	return allMembersSeen(mg, map[*modelGroup]bool{})
}

func allMembersSeen(mg *modelGroup, seen map[*modelGroup]bool) []*particle {
	if seen[mg] {
		return nil // cyclic group reference: stop rather than recurse forever
	}
	seen[mg] = true
	defer delete(seen, mg)
	var out []*particle
	for _, sub := range mg.particles {
		if inner, ok := sub.term.(*modelGroup); ok && inner.compositor == cAll && sub.min == 1 && sub.max == 1 {
			out = append(out, allMembersSeen(inner, seen)...)
			continue
		}
		out = append(out, sub)
	}
	return out
}

// takesName reports whether a particle takes the elements that have d's name. An
// abstract declaration takes none in XSD 1.0 (Part 1 §3.9.4 clause 2.3). In 1.1
// it does (§3.9.4.3 clause 2.3), and the element is then not valid (cvc-elt.2):
// no wildcard beside the particle gets it.
func (s *Schema) takesName(d *ElementDecl) bool {
	return !d.abstract || s.version == Version11
}

// matchesElementName reports whether an instance element named nn is governed by
// element declaration decl — directly or via decl's substitution group.
func (s *Schema) matchesElementName(decl *ElementDecl, nn xname) bool {
	if nn == decl.name && s.takesName(decl) {
		return true
	}
	// Substitution groups expand only from the GLOBAL head declaration — a
	// local element that happens to share a head's name has no members
	// (elemZ021b/f, elemZ023; mirrors the upaMatchNames guard).
	if len(s.substMembers) == 0 || s.elements[decl.name] != decl {
		return false
	}
	if len(s.substMembers[decl.name]) == 0 {
		return false
	}
	// From the element up to its heads, one or a few, not from the head down
	// to all its members.
	m := s.elements[nn]
	return m != nil && s.takesName(m) && s.affiliated(m, decl.name, len(s.elements)) && s.substitutionAllowed(decl, m)
}

// affiliated reports whether head is reached from m by substitution group
// affiliations, at most steps of them (a schema's are not circular).
func (s *Schema) affiliated(m *ElementDecl, head xname, steps int) bool {
	for _, h := range m.substGroups {
		if h == head {
			return true
		}
		if hd := s.elements[h]; hd != nil && steps > 0 && s.affiliated(hd, head, steps-1) {
			return true
		}
	}
	return false
}

// substitutionAllowed reports whether m may stand in for head in a content
// model. The head's {disallowed substitutions} — its own @block plus the
// @block of its declared type — bars substitution outright when it contains
// "substitution", and otherwise bars any member whose type reaches the head's
// type through a blocked derivation method.
func (s *Schema) substitutionAllowed(head, m *ElementDecl) bool {
	blocked := head.blocked
	if ht, ok := head.typ.(*ComplexType); ok && len(ht.block) > 0 {
		merged := make(map[string]bool, len(blocked)+len(ht.block))
		for k := range blocked {
			merged[k] = true
		}
		for k := range ht.block {
			merged[k] = true
		}
		blocked = merged
	}
	if len(blocked) == 0 {
		return !blockedBetween(head, m)
	}
	if blocked["substitution"] {
		return false
	}
	if head.typ == nil || m.typ == nil || m.typ == head.typ {
		return true
	}
	methods := derivationMethodsTo(m.typ, head.typ)
	for meth := range methods {
		if blocked[meth] {
			return false
		}
	}
	return !blockedBetween(head, m)
}

// blockedBetween reports whether a type between that of m and that of head blocks a
// method used in the derivation (Substitution Group OK (Transitive), clause 2.3).
func blockedBetween(head, m *ElementDecl) bool {
	if len(m.substGroups) == 0 || head.typ == nil {
		return false
	}
	ct, _ := m.typ.(*ComplexType)
	var methods map[string]bool
	for n := 0; ct != nil && n < maxDerivation; n++ {
		ct, _ = ct.baseType.(*ComplexType)
		if ct == nil || typeIdentityEqual(ct, head.typ) {
			break
		}
		if len(ct.block) == 0 {
			continue
		}
		if methods == nil {
			methods = derivationMethodsTo(m.typ, head.typ)
		}
		for meth := range ct.block {
			if methods[meth] {
				return true
			}
		}
	}
	return false
}

func wildcardMatches(w *wildcard, nn xname) bool { return wildcardAdmits(w, nn, true) }

// excludesDefined reports whether ##defined is among a wildcard's disallowed
// names. In a union it is only where every operand has it (1.1 §3.10.6.3).
func excludesDefined(w *wildcard) bool {
	for _, p := range w.parts {
		if !excludesDefined(p) {
			return false
		}
	}
	return w.notDefined || len(w.parts) > 0
}

func wildcardAdmits(w *wildcard, nn xname, useDefined bool) bool {
	if len(w.parts) > 0 {
		// A union admits a name unless every operand excludes it.
		useDefined = useDefined && excludesDefined(w)
		for _, p := range w.parts {
			if wildcardAdmits(p, nn, useDefined) {
				return true
			}
		}
		return false
	}
	ns := nn.Space
	// XSD 1.1 negations narrow whatever the positive constraint admits.
	for _, x := range w.notNS {
		if x == ns {
			return false
		}
	}
	for _, x := range w.notNames {
		if x == nn {
			return false
		}
	}
	if useDefined {
		for _, x := range w.notDefNames {
			if x == nn {
				return false
			}
		}
	}
	switch w.nsMode {
	case "any":
		return true
	case "other":
		return ns != w.targetNS && ns != ""
	case "list":
		for _, a := range w.namespaces {
			if a == ns {
				return true
			}
		}
	}
	return false
}

// --- name → declaration binding (for recursive child type validation) -------

// contentDecls collects, from a particle tree, a map of element name → decl.
// Of several particles of one name the last is kept: they share their type
// (cos-element-consistent); see childModel.split for the rest.
func (s *Schema) contentDecls(p *particle, out map[xname]*ElementDecl) {
	if p == nil {
		return
	}
	switch t := p.term.(type) {
	case *ElementDecl:
		out[t.name] = t
	case *modelGroup:
		for _, sub := range t.particles {
			s.contentDecls(sub, out)
		}
	}
}

// matchDeclsFor is the region a counting run over kids records the matched
// declarations in (bigRun.decls): the one validateChildrenIn set for these
// children, nil for any other run.
func (s *Schema) matchDeclsFor(kids []*xmltree.Node) []*ElementDecl {
	if sc := s.scratchSpace(); sc != nil && len(sc.matchDecls) == len(kids) {
		return sc.matchDecls
	}
	return nil
}

func nameOf(n *xmltree.Node) xname { return xname{n.Space(), n.Local()} }
