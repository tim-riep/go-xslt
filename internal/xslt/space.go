package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// spaceRules are the xsl:strip-space and xsl:preserve-space declarations of
// one package: they decide about the source trees that package reads and about
// no other's (XSLT 3.0 §4.4; the "available documents" of §5.3.3 may
// therefore vary from one package to another).
type spaceRules struct {
	strip    []spaceTest // xsl:strip-space element name-tests
	preserve []spaceTest // xsl:preserve-space element name-tests

	// For a long list: the tests that can match by local name, the wildcards
	// left. Made by checkConflict, when every declaration is read; nil for a
	// short list, and for rules made another way, which are searched.
	stripIdx, preserveIdx *spaceIndex
}

// spaceIndexMin is the length of a list from which looking a name up is
// faster than comparing it with every test.
const spaceIndexMin = 9

// spaceIndex files the name tests of one list.
type spaceIndex struct {
	byLocal map[string][]spaceTest // "p:local" and "*:local"
	wild    []spaceTest            // "*" and "p:*"
}

func indexSpace(set []spaceTest) *spaceIndex {
	if len(set) < spaceIndexMin {
		return nil
	}
	x := &spaceIndex{byLocal: make(map[string][]spaceTest, len(set))}
	for _, t := range set {
		if t.kind == 2 || t.kind == 1 && t.anyNS {
			x.byLocal[t.local] = append(x.byLocal[t.local], t)
		} else {
			x.wild = append(x.wild, t)
		}
	}
	return x
}

// bestOf is spaceMatchBest(set, name), by way of the index where there is one.
func (x *spaceIndex) bestOf(set []spaceTest, name xmltree.Name) (prec, rank int, ok bool) {
	if x == nil {
		return spaceMatchBest(set, name)
	}
	prec, rank, ok = spaceMatchBest(x.byLocal[name.Local], name)
	if len(x.wild) > 0 {
		// A wildcard is less specific than a name, but not than "*:local".
		if p, r, k := spaceMatchBest(x.wild, name); k && (!ok || p > prec || p == prec && r > rank) {
			return p, r, true
		}
	}
	return prec, rank, ok
}

// keepAllSpace are the rules of a package without such declarations.
var keepAllSpace = &spaceRules{}

// spaceRulesFor is the set a declaration goes into.
func (c *compiler) spaceRulesFor(ss *Stylesheet, decl *xmltree.Node) *spaceRules {
	if c.pkgKey(decl) == "" {
		return &ss.space
	}
	pk := c.pkgKey(decl)
	r := ss.spacePkg[pk]
	if r == nil {
		if ss.spacePkg == nil {
			ss.spacePkg = map[string]*spaceRules{}
		}
		r = &spaceRules{}
		ss.spacePkg[pk] = r
	}
	return r
}

// stripsSpace reports whether any package strips anything.
func (ss *Stylesheet) stripsSpace() bool {
	return len(ss.space.strip) > 0 || len(ss.spacePkg) > 0
}

// spaceRulesAt are the rules of the package el is written in.
func (ss *Stylesheet) spaceRulesAt(el *xmltree.Node) *spaceRules {
	if ss.pkgs == nil || el == nil || ss.inPrincipal(el) {
		return &ss.space
	}
	if r := ss.spacePkg[ss.pkgKey(el)]; r != nil {
		return r
	}
	return keepAllSpace
}

// resolverAt is the resolver whose documents have the white space the package
// of el wants. It is the run's own but where packages differ about it.
func (eng *engine) resolverAt(el *xmltree.Node) xpath.ResourceResolver {
	if eng.sheet == nil || eng.sheet.pkgs == nil || !eng.sheet.stripsSpace() {
		return eng.resolver
	}
	if fr, ok := eng.resolver.(*fileResolver); ok {
		return fr.withSpace(eng.sheet.spaceRulesAt(el))
	}
	return eng.resolver
}

// moduleRoot is the outermost element of a stylesheet module.
func moduleRoot(mod *xmltree.Node) *xmltree.Node {
	if mod.Kind == xmltree.KindElement {
		return mod
	}
	for _, c := range mod.Children {
		if c.Kind == xmltree.KindElement {
			return c
		}
	}
	return nil
}

// apply removes whitespace-only text children of source elements
// matched by xsl:strip-space, unless xsl:preserve-space or an ancestor
// xml:space="preserve" overrides.
func (s *spaceRules) apply(doc *xmltree.Node) {
	if doc == nil || len(s.strip) == 0 {
		return
	}
	s.walk(doc, false)
}

// hook builds the xmltree.StripSpaceHook a source-document parse
// can consult to skip allocating a whitespace-only text node it already
// knows apply would remove a moment later — s.stripped IS
// exactly that decision (strip-space vs preserve-space, by import precedence
// and specificity), bound as a method value, so no wrapping is needed. nil
// when there is nothing to strip (len(s.strip)==0, apply's own
// early-out) or when this run is schema-aware: simpleContentTyped's
// exemption (§4.4: simple-content elements keep their whitespace regardless
// of xsl:strip-space) needs a type annotation that validation — which runs
// AFTER parsing — hasn't produced yet, so a schema-aware run must see every
// candidate node and make that call itself, in apply, same as
// today. The hook only ever answers the stylesheet-rule half of the
// decision; the xml:space="preserve" half is tracked independently by the
// parser itself, and apply still runs afterward regardless of this
// hook's answers, as a safety net.
func (s *spaceRules) hook(schemaAware bool) xmltree.StripSpaceHook {
	if len(s.strip) == 0 || schemaAware {
		return nil
	}
	return s.stripped
}

func (s *spaceRules) walk(n *xmltree.Node, preserve bool) {
	if n.Kind == xmltree.KindElement {
		if v, ok := n.Attr("http://www.w3.org/XML/1998/namespace", "space"); ok {
			preserve = v == "preserve"
		}
		if !preserve && s.stripped(n.QName()) && !simpleContentTyped(n) {
			kept := n.Children[:0:0]
			for _, c := range n.Children {
				if c.Kind == xmltree.KindText && xmltree.TrimSpace(c.Value) == "" {
					continue
				}
				kept = append(kept, c)
			}
			n.Children = kept
		}
	}
	for _, c := range n.Children {
		if c.Kind == xmltree.KindElement {
			s.walk(c, preserve)
		}
	}
}

// simpleContentTyped reports whether a source element's type annotation is a
// simple type, or a complex type with SIMPLE content — the one case XSLT 3.0
// §4.4 exempts from xsl:strip-space outright: "If an element in a source
// document has a type annotation that is a simple type or a complex type with
// simple content, then any whitespace text nodes among its children are
// preserved, regardless of any xsl:strip-space declarations. The reason for
// this is that stripping a whitespace text node from an element with simple
// content could make the element invalid: for example, it could cause the
// minLength facet to be violated."
//
// Simple content is exactly what leaves a TYPED VALUE on the element, so the
// annotation itself is the test — an element-only, mixed or empty complex type
// has no typed value and carries TypeAnno 0 (see xsd's typeAnnoFor). Inert on
// an unannotated node, which is every node in a non-schema-aware run, and
// correctly inert after input-type-annotations="strip", which the same section
// says runs first ("Stripping of type annotations happens before stripping of
// whitespace text nodes, so this situation will not occur").
func simpleContentTyped(n *xmltree.Node) bool {
	return xpath.IsTypeAnnotated(n) || n.ListTyped()
}

// spaceStripped decides strip vs preserve for an element name: the more
// specific of the two lists wins (exact name > pre:* > *); preserve wins ties.
func (s *spaceRules) stripped(name xmltree.Name) bool {
	sPrec, sRank, sOK := s.stripIdx.bestOf(s.strip, name)
	pPrec, pRank, pOK := s.preserveIdx.bestOf(s.preserve, name)
	switch {
	case !sOK:
		return false
	case !pOK:
		return true
	case sPrec != pPrec:
		// Import precedence decides FIRST, regardless of which pattern is
		// more specific (strip-space-020: a higher-precedence module's
		// strip-space "abc:*" beats a lower-precedence module's exact
		// preserve-space "abc:x").
		return sPrec > pPrec
	default:
		// Same precedence: the more specific pattern wins; preserve wins a
		// genuine tie.
		return sRank > pRank
	}
}

// spaceMatchBest finds the matching spaceTest in set with the highest import
// precedence, breaking ties by specificity (exact name > pfx:*/*:local > *).
func spaceMatchBest(set []spaceTest, name xmltree.Name) (prec, rank int, ok bool) {
	rank = -1
	for _, t := range set {
		r := -1
		switch t.kind {
		case 0: // "*" — every element
			r = 0
		case 1: // wildcard: "pfx:*" (namespace match) or "*:local" (local match)
			if t.anyNS {
				if t.local == name.Local {
					r = 1
				}
			} else if t.space == name.Space {
				r = 1
			}
		case 2: // exact expanded-QName match (namespace URI + local)
			if t.space == name.Space && t.local == name.Local {
				r = 2
			}
		}
		if r < 0 {
			continue
		}
		if !ok || t.importPrec > prec || (t.importPrec == prec && r > rank) {
			prec, rank, ok = t.importPrec, r, true
		}
	}
	return prec, rank, ok
}
