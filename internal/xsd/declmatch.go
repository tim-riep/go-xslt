package xsd

// Which declaration governs a child, where its name does not say.
//
// A content model may declare one name in several particles. Element
// Declarations Consistent (cos-element-consistent) makes them share their type,
// but {nillable}, the value constraint, {disallowed substitutions} and the
// identity constraints are each declaration's own, and the child is validated
// against the declaration of the particle it matched (XSD 1.0 §3.9.4
// cvc-particle clause 2, "the element declaration is the context-determined
// declaration"; 1.1 calls the child attributed to the particle). Unique Particle
// Attribution makes that particle a function of the children up to it.

import "github.com/tim-riep/go-xslt/internal/xmltree"

// interchangeable reports whether it makes no difference to a child of their
// name which of two declarations governs it. Anything that would have to be
// compared further counts as a difference.
func interchangeable(a, b *ElementDecl) bool {
	if a == b {
		return true
	}
	plain := func(d *ElementDecl) bool {
		return !d.hasDefault && !d.hasFixed && len(d.constraints) == 0 && len(d.alternatives) == 0
	}
	if a.typ != b.typ || a.nillable != b.nillable || a.abstract != b.abstract ||
		len(a.blocked) != len(b.blocked) || !plain(a) || !plain(b) {
		return false
	}
	for m, on := range a.blocked {
		if b.blocked[m] != on {
			return false
		}
	}
	return true
}

// splitNames returns the names under which a child of the model p can be
// governed by one of several declarations that are not interchangeable: nil for
// nearly every model.
func (s *Schema) splitNames(p *particle, decls map[xname]*ElementDecl) map[xname]bool {
	var out map[xname]bool
	split := func(nn xname) {
		if out == nil {
			out = map[xname]bool{}
		}
		out[nn] = true
	}
	var walk func(p *particle)
	walk = func(p *particle) {
		if p == nil {
			return
		}
		switch t := p.term.(type) {
		case *ElementDecl:
			if !interchangeable(t, decls[t.name]) {
				split(t.name)
			}
		case *modelGroup:
			for _, sub := range t.particles {
				walk(sub)
			}
		}
	}
	walk(p)
	if len(s.substMembers) == 0 {
		return out
	}
	// A local declaration beside the head of a substitution group with a member
	// of the same name: the member's global declaration may govern too.
	for nn, d := range decls {
		if g := s.elements[nn]; g == nil || interchangeable(d, g) {
			continue
		}
		for hn, h := range decls {
			if hn != nn && s.matchesElementName(h, nn) {
				split(nn)
				break
			}
		}
	}
	return out
}

// attributeDecls fills decls, one slot per child, for the children named in
// cm.split that the counting matcher left open (it did not decide the match, or
// took the child as a member of a substitution group). A slot stays nil where a
// wildcard took the child or its particle cannot be told; the caller then goes
// by the name. It works on children that do not match the model too: those up to
// the defect are attributed.
func (s *Schema) attributeDecls(cm *childModel, kids []*xmltree.Node, decls []*ElementDecl) {
	open := false
	for i, kid := range kids {
		if decls[i] == nil && cm.split[nameOf(kid)] {
			open = true
			break
		}
	}
	if !open {
		return
	}
	if !cm.nfaTried {
		cm.nfaTried = true
		cm.nfa, _ = buildAttributionNFA(cm.p)
	}
	n := cm.nfa
	if n == nil {
		// An xs:all, where a name has one particle (UPA) unless others of the
		// name are prohibited by maxOccurs="0".
		for i, kid := range kids {
			if nn := nameOf(kid); decls[i] == nil && cm.split[nn] {
				decls[i] = soleDecl(cm.p, nn)
			}
		}
		return
	}
	cur := n.closure(map[int]bool{n.start: true})
	for i, kid := range kids {
		nn := nameOf(kid)
		elem, wild := map[int]bool{}, map[int]bool{}
		var by *ElementDecl
		same := true
		for q := range cur {
			for _, e := range n.out[q] {
				if !s.labelMatches(e.lab, nn) {
					continue
				}
				d := e.lab.decl
				if d == nil {
					wild[e.to] = true
					continue
				}
				if d.name != nn {
					d = s.elements[nn] // a member of d's substitution group
				}
				elem[e.to] = true
				same = same && (by == nil || by == d)
				by = d
			}
		}
		switch {
		case len(elem) > 0: // an element particle goes before a wildcard (1.1 §3.8.6.4, note)
			if same && decls[i] == nil {
				decls[i] = by
			}
			cur = n.closure(elem)
		case len(wild) > 0:
			cur = n.closure(wild)
		case cm.oc != nil && cm.oc.wc != nil && wildcardMatches(cm.oc.wc, nn):
			// open content: the model does not move
		default:
			return
		}
	}
}

// soleDecl returns the declaration all particles of p named nn that may occur
// share, or nil.
func soleDecl(p *particle, nn xname) *ElementDecl {
	var found *ElementDecl
	one := true
	var walk func(p *particle)
	walk = func(p *particle) {
		if p == nil || p.max == 0 {
			return
		}
		switch t := p.term.(type) {
		case *ElementDecl:
			if t.name == nn {
				one = one && (found == nil || found == t)
				found = t
			}
		case *modelGroup:
			for _, sub := range t.particles {
				walk(sub)
			}
		}
	}
	walk(p)
	if !one {
		return nil
	}
	return found
}
