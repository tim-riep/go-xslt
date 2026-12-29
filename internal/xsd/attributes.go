package xsd

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// validateAttributes checks an element's attributes against a complex type's
// (effective) attribute uses and attribute wildcard.
func (s *Schema) validateAttributes(ct *ComplexType, el *xmltree.Node) error {
	uses, wc := s.effectiveAttrs(ct)
	if len(el.Attrs) == 0 && len(uses) == 0 {
		return nil // nothing to check and no use to find absent: both loops below are empty
	}
	ix := newAttrUseIndex(uses)
	nID := 0
	for _, a := range el.Attrs {
		an := xname{a.Space(), a.Local()}
		u, ui, ok := ix.lookup(an)
		// The four attributes of the instance namespace are permitted everywhere
		// (cvc-complex-type clause 3, 1.1: clause 2), those of the XML namespace are
		// not: they need a use or a wildcard as any other. A declared one (ref=
		// "xsi:type" with a fixed value) is checked like every use.
		if !ok && isInstanceAttr(an.Space, an.Local) {
			continue
		}
		if ok && u.prohibited {
			// A prohibited attribute use denotes absence, not an active ban: the
			// attribute is simply not a named use, so it must instead be permitted
			// by the attribute wildcard (XSD 1.0 cvc-complex-type.3.2). Fall through.
			ok = false
		}
		if !ok {
			if wc == nil || !wildcardMatches(wc, an) {
				if err := s.attrError(errAttrNotAllowed(an, uses), el); err != nil {
					return err
				}
				continue
			}
			// Permitted by the wildcard — but a strict/lax wildcard still has the
			// attribute ASSESSED against its global declaration, which is how an
			// ID arriving through xs:anyAttribute gets counted and bound.
			if wc.process == "skip" {
				continue
			}
			gd, found := s.attributes[an]
			if !found {
				// A strict wildcard demands assessment, but only where we actually
				// hold components for the namespace: matching one we never loaded a
				// schema for is routine and must not be an error (attgD034, ctL021,
				// ns5_1, tns5).
				if wc.process == "strict" {
					if err := s.attrError(invalidf("cvc-assess-attr", "attribute %s has no declaration to assess it against", an), el); err != nil {
						return err
					}
					continue
				}
				continue
			}
			if gd.typ != nil {
				if err := s.yearZeroOKSimple(gd.typ, a.Value); err != nil {
					if err := s.attrError(ofAttr(an, err), el); err != nil {
						return err
					}
					continue
				}
				if err := gd.typ.validateIn(a.Value, a); err != nil {
					if err := s.attrError(ofAttr(an, err), el); err != nil {
						return err
					}
					continue
				}
				if err := s.noteIDValues(gd.typ, a.Value, el, a); err != nil {
					if err := s.attrError(ofAttr(an, err), el); err != nil {
						return err
					}
					continue
				}
				s.annotateAssertType(a, gd.typ)
				s.noteNodeType(a, gd.typ) // wildcard-assessed: the global declaration governs
				if s.version == Version10 && gd.typ.resolvePrim() == xpath.XSid {
					if nID++; nID > 1 {
						if err := s.attrError(invalidf("cvc-complex-type.5.1", "an element may carry at most one ID-typed attribute"), el); err != nil {
							return err
						}
						continue
					}
				}
			}
			if gd.hasFixed && !fixedAttrEqual(gd.typ, a.Value, gd.fixed, el, gd.vcScope) {
				if err := s.attrError(errFixedAttr(an, gd.fixed), el); err != nil {
					return err
				}
				continue
			}
			continue
		}
		ix.markPresent(an, ui)
		if u.decl.typ != nil {
			if err := s.yearZeroOKSimple(u.decl.typ, a.Value); err != nil {
				if err := s.attrError(ofAttr(an, err), el); err != nil {
					return err
				}
				continue
			}
			if err := u.decl.typ.validateIn(a.Value, a); err != nil {
				if err := s.attrError(ofAttr(an, err), el); err != nil {
					return err
				}
				continue
			}
			if err := s.noteIDValues(u.decl.typ, a.Value, el, a); err != nil {
				if err := s.attrError(ofAttr(an, err), el); err != nil {
					return err
				}
				continue
			}
			s.annotateAssertType(a, u.decl.typ)
			s.noteNodeType(a, u.decl.typ) // a named attribute use governs
			// XSD 1.0 permits at most one ID-typed attribute per element; 1.1
			// dropped the restriction (see noteIDValues, where one element may
			// bind several ID values).
			if s.version == Version10 && u.decl.typ.resolvePrim() == xpath.XSid {
				if nID++; nID > 1 {
					if err := s.attrError(invalidf("cvc-complex-type.5.1", "an element may carry at most one ID-typed attribute"), el); err != nil {
						return err
					}
					continue
				}
			}
		}
		if u.hasFixed && !fixedAttrEqual(u.decl.typ, a.Value, u.fixed, el, u.vcScope) {
			if err := s.attrError(errFixedAttr(an, u.fixed), el); err != nil {
				return err
			}
			continue
		}
	}
	for i, u := range uses {
		// Whether the use's own attribute was present is asked twice below
		// (required, then defaulted): once, by the use's position, where a
		// lookup by name scanned every use for every use of every element.
		present := ix.presentAt(i, u.decl.name)
		if u.required && !present {
			e := invalidf("cvc-complex-type.4", "required attribute %s is missing", u.decl.name)
			// own wording: the xs:attribute's appinfo (the use's, else the
			// referenced declaration's), msg:message on="missing" or unspecified
			for _, ms := range [][]assertMsg{u.msgs, u.decl.msgs} {
				for _, m := range ms {
					if m.on == "" || m.on == "missing" {
						e.msgs = append(e.msgs, m)
					}
				}
				if len(e.msgs) > 0 {
					break
				}
			}
			if s.coll == nil {
				return e
			}
			// collecting: every missing attribute is reported, not only the first
			if cont, ret := s.soft(e, el); !cont {
				return ret
			}
			continue
		}
		// An absent attribute with a value constraint contributes that value to
		// the instance, so an ID default still binds (and an IDREF default still
		// has to resolve).
		if !present && !u.prohibited && u.decl.typ != nil {
			switch {
			case u.hasDefault:
				if err := s.noteIDValues(u.decl.typ, u.def, el, el); err != nil {
					return err
				}
				s.noteDefaultAttr(el, u.decl.name, u.def, u.decl.typ)
			case u.hasFixed:
				if err := s.noteIDValues(u.decl.typ, u.fixed, el, el); err != nil {
					return err
				}
				s.noteDefaultAttr(el, u.decl.name, u.fixed, u.decl.typ)
			}
		}
	}
	return nil
}

// attrError records what is wrong with one attribute of el. The others are still
// looked at when it returns nil.
func (s *Schema) attrError(err error, el *xmltree.Node) error {
	if cont, ret := s.soft(err, el); !cont {
		return ret
	}
	return nil
}

// fixedAttrEqual reports whether the value of an attribute of el equals the fixed
// one (Attribute Locally Valid, clause 4), be that of its use or of the global
// declaration a wildcard finds. It compares in the governing type's value space —
// no blanket collapse: a preserve-whiteSpace string keeps its spacing significant
// (attO008 vs attO007).
func fixedAttrEqual(typ *SimpleType, v, fixed string, el, scope *xmltree.Node) bool {
	if typ == nil {
		return lexEqualCollapsed(v, fixed)
	}
	return typ.fixedEqual(v, fixed, el, scope)
}

func errFixedAttr(n xname, fixed string) error {
	return invalidf("cvc-attribute.4", "attribute %s must equal the fixed value %q", n, fixed)
}

// attrUseIndex answers validateAttributes' two questions about an element's
// attribute uses — which use a name denotes (the LAST one of that name, as a
// map filled in order would hold) and whether an attribute of a use's name
// was present. A complex type has a handful of uses, so for up to 64 of them
// a linear scan and a bit set do that without the two maps the function
// built for every element it validated; more fall back to the maps.
type attrUseIndex struct {
	uses    []*attrUse
	next    int    // the use lookup compares first (the one after its last find)
	seen    uint64 // bit i: an attribute named like uses[i] was present
	byName  map[xname]*attrUse
	seenMap map[xname]bool
}

func newAttrUseIndex(uses []*attrUse) attrUseIndex {
	ix := attrUseIndex{uses: uses}
	if len(uses) > 64 {
		ix.byName = make(map[xname]*attrUse, len(uses))
		for _, u := range uses {
			ix.byName[u.decl.name] = u
		}
		ix.seenMap = map[xname]bool{}
	}
	return ix
}

// lookup finds the use named n, with its position in uses (for
// markPresent; meaningless when the index is a map). The uses of a type
// have distinct names (ct-props-correct.4 is checked as they are gathered
// and mergeAttrs overlays by name), so the scan may start anywhere: it
// starts after the use found last, since an instance mostly writes its
// attributes in the order the type declares them, and the first comparison
// then answers.
func (ix *attrUseIndex) lookup(n xname) (*attrUse, int, bool) {
	if ix.byName != nil {
		u, ok := ix.byName[n]
		return u, -1, ok
	}
	uses := ix.uses
	i := ix.next
	if i >= len(uses) {
		i = 0
	}
	for range uses {
		if u := uses[i]; u.decl.name == n {
			ix.next = i + 1
			return u, i, true
		}
		if i++; i == len(uses) {
			i = 0
		}
	}
	return nil, -1, false
}

// markPresent records that the use lookup found at position i (named n)
// was present.
func (ix *attrUseIndex) markPresent(n xname, i int) {
	if ix.seenMap != nil {
		ix.seenMap[n] = true
		return
	}
	ix.seen |= 1 << uint(i)
}

// presentAt is present(n) for the use at position i, which is named n: its
// own bit answers at once, and only an unset bit falls back to the scan
// (another use of the same name may have been the one marked).
func (ix *attrUseIndex) presentAt(i int, n xname) bool {
	if ix.seenMap == nil && ix.seen&(1<<uint(i)) != 0 {
		return true
	}
	return ix.present(n)
}

func (ix *attrUseIndex) present(n xname) bool {
	if ix.seenMap != nil {
		return ix.seenMap[n]
	}
	for i, u := range ix.uses {
		if u.decl.name == n && ix.seen&(1<<uint(i)) != 0 {
			return true
		}
	}
	return false
}

// sameFixed reports whether two fixed value constraints are the same value of
// the type st, each read with the namespaces of its element; without a type the
// texts are compared.
func sameFixed(st *SimpleType, a, b string, sa, sb *xmltree.Node) bool {
	if st == nil {
		return lexEqualCollapsed(a, b)
	}
	return st.fixedEqual(a, b, sa, sb)
}

func lexEqualCollapsed(a, b string) bool {
	return applyWhiteSpace("collapse", a) == applyWhiteSpace("collapse", b)
}

// isInstanceAttr reports whether a name is that of one of the attributes which any
// element may have: xsi:type, xsi:nil, xsi:schemaLocation and
// xsi:noNamespaceSchemaLocation (Structures §3.4.4, §3.3.4 clause 3.1.1).
func isInstanceAttr(space, local string) bool {
	if space != xsiNS {
		return false
	}
	switch local {
	case "type", "nil", "schemaLocation", "noNamespaceSchemaLocation":
		return true
	}
	return false
}
