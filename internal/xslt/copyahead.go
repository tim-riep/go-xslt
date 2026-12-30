package xslt

import (
	"slices"
	"sort"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The identity template — copy the node, apply templates to its attributes and
// children — is what most stylesheets that change a document are made of, with a
// few rules for what they change. Below an element where no other rule can match
// anything it makes a deep copy, one node after the other. copiesWhole finds such
// an element, by the names of the nodes below it, and applyToNodes copies it.

// disableCopyAhead turns it off for the differential tests.
var disableCopyAhead = false

// copyRules says what a mode does with a node no rule asks for by name: it is nil
// unless every element is copied in the way of the identity template.
type copyRules struct {
	leaves uint8 // the kinds of attributes, text nodes, … that are copied, as bits 1<<Kind
	attrs  bool  // the attributes are given to the rules, too
	// The elements and attributes other rules may match, by their local names.
	elemNames, attrNames nameSet
}

// nameSet is a set of local names; bits rules most others out.
type nameSet struct {
	bits  uint64
	names map[string]bool
}

func nameBit(s string) uint64 {
	if s == "" {
		return 1
	}
	return 1 << ((uint(len(s)) + 5*uint(s[0]) + 11*uint(s[len(s)-1])) & 63)
}

func (n *nameSet) add(s string) {
	if n.names == nil {
		n.names = map[string]bool{}
	}
	n.names[s] = true
	n.bits |= nameBit(s)
}

func (n *nameSet) has(s string) bool { return n.bits&nameBit(s) != 0 && n.names[s] }

// makeCopyRules works out the copyRules of mode from its rules.
func (eng *engine) makeCopyRules(mode string, all []*Template) *copyRules {
	md := eng.sheet.modeDef(mode)
	if disableCopyAhead || eng.sheet.feat.SchemaAware || eng.sheet.pkgs != nil || md.attrs["on-multiple-match"] == "fail" || modeTypedKind(md) != "" {
		return nil
	}
	builtin := md.onNoMatch == "shallow-copy"
	if len(all) == 0 && !builtin {
		return nil
	}
	rules := slices.Clone(all)
	slices.SortStableFunc(rules, func(a, b *Template) int {
		switch {
		case a.before(b):
			return -1
		case b.before(a):
			return 1
		}
		return 0
	})
	cr := &copyRules{}
	// winner is the rule for the nodes of a kind that no better rule asks for by
	// name; known is false if one may match some of them whatever their name.
	winner := func(kind xmltree.Kind, names *nameSet) (w *Template, known bool) {
		for _, t := range rules {
			if t.pattern.MayKinds()&(1<<kind) == 0 {
				continue
			}
			if _, only := t.pattern.KindMask(); only {
				return t, true
			}
			if names == nil || !t.pattern.LastNames(func(k xmltree.Kind, local string) {
				if k == kind {
					names.add(local)
				}
			}) {
				return nil, false
			}
		}
		return nil, true
	}
	w, known := winner(xmltree.KindElement, &cr.elemNames)
	switch {
	case !known:
		return nil
	case w == nil:
		if !builtin {
			return nil
		}
		cr.attrs = true
	default:
		parts, byRule, ok := copyBody(w, mode)
		if !ok || parts != xpath.ContentAttrs|xpath.ContentChildren {
			return nil
		}
		cr.attrs = byRule
	}
	for _, kind := range []xmltree.Kind{xmltree.KindAttribute, xmltree.KindText, xmltree.KindComment, xmltree.KindPI} {
		var names *nameSet
		if kind == xmltree.KindAttribute {
			if !cr.attrs {
				cr.leaves |= 1 << kind
				continue
			}
			names = &cr.attrNames
		}
		w, known := winner(kind, names)
		if !known {
			continue
		}
		copied := builtin || kind == xmltree.KindText && (md.onNoMatch == "" || md.onNoMatch == "text-only-copy")
		if w != nil {
			_, _, copied = copyBody(w, mode)
		}
		if copied {
			cr.leaves |= 1 << kind
		}
	}
	return cr
}

// copyBody reports whether t is a rule that makes a copy of its node and, in it,
// applies the rules of mode to parts of its content, or copies them; byRule says
// that its attributes are given to the rules.
func copyBody(t *Template, mode string) (parts xpath.ContentPart, byRule, ok bool) {
	if len(t.params) > 0 || t.ctxItem != nil || t.as != "" || !t.versionOK || len(t.body) != 1 {
		return 0, false, false
	}
	c, isCopy := t.body[0].(*copyInstr)
	if !isCopy || c.sel != nil || len(c.useSets) > 0 || c.noInheritNS || c.noCopyNS || c.val != nil {
		return 0, false, false
	}
	for _, in := range c.body {
		var p xpath.ContentPart
		switch in := in.(type) {
		case *applyTemplates:
			if len(in.sorts) > 0 || len(in.params) > 0 {
				return 0, false, false
			}
			switch in.mode {
			case "#current", mode:
			case "", "#default", "#unnamed":
				if mode != "" {
					return 0, false, false
				}
			default:
				return 0, false, false
			}
			if p = xpath.ContentChildren; in.sel != nil {
				p = in.sel.ContentOf()
			}
			byRule = byRule || p&xpath.ContentAttrs != 0
		case *copyOf:
			if in.copyAccumulators || in.noCopyNS || in.val != nil {
				return 0, false, false
			}
			if p = in.sel.ContentOf(); p != xpath.ContentAttrs {
				return 0, false, false
			}
		}
		if p == 0 || parts&p != 0 || parts&xpath.ContentChildren != 0 {
			return 0, false, false
		}
		parts |= p
	}
	return parts, byRule, true
}

// rulesOf is what the stylesheet has of mode.
func (eng *engine) rulesOf(mode string) *modeRules {
	p := eng.patState()
	mk := &p.unnamed
	if mode != "" {
		mk = p.namedKinds(mode)
	}
	if !mk.decided {
		mk.decide(eng, mode)
	}
	return mk.shared
}

// copyAhead is what a run knows of the nodes ahead.
type copyAhead struct {
	rules *copyRules
	tree  uint64
	// from is the order of the element the last search began at and path the node
	// it ended at, with that node's ancestors below from, the innermost first: what
	// lies between from and path[0] and is not in path is copied whole.
	from int
	path []*xmltree.Node
	left int // the nodes the search may still look at
	// wasted counts the nodes looked at that were not copied for it, saved those
	// that were copied.
	wasted, saved int
}

const (
	copyAheadMost = 1 << 15 // the nodes copied at once
	copyAheadSink = 1 << 9  // the same for copies in a result written during the run
	// A search costs a hundredth of what applying the rules does. It is given up
	// where it finds next to nothing.
	copyAheadWaste = 1 << 10
)

// copiesWhole reports whether el and everything below it is copied by the rules of
// the mode cr is of.
func (s *copyAhead) copiesWhole(cr *copyRules, el *xmltree.Node, most int) bool {
	if s.wasted > copyAheadWaste+16*s.saved {
		return false
	}
	order := el.Order()
	if s.rules == cr && s.tree == el.Tree() && s.tree != 0 && len(s.path) > 0 && order >= s.from && order <= s.path[0].Order() {
		i := sort.Search(len(s.path), func(i int) bool { return s.path[i].Order() <= order })
		if i < len(s.path) && s.path[i] == el {
			return false
		}
		s.saved++
		return true
	}
	s.rules, s.tree, s.from, s.left = cr, el.Tree(), order, most
	clear(s.path)
	s.path = s.path[:0]
	if s.look(cr, el, true) {
		s.saved += most - s.left
		return true
	}
	s.wasted += len(s.path)
	return false
}

// look reports whether everything from el on down is copied. If not, path is the
// first node that is not and the elements around it, up to el. An element whose
// namespaces are not declared in the order of their prefixes, or that undeclares
// one, starts a copy of its own (top): a rule declares what is in scope in that
// order, and what the source undeclares is inherited from the new parent.
func (s *copyAhead) look(cr *copyRules, el *xmltree.Node, top bool) bool {
	if s.left--; s.left < 0 || cr.elemNames.has(el.Local()) || !el.Bare() && (el.NSBarrier() || el.NoAtomicMerge() || !top && !ordered(el.NSDecls())) {
		s.path = append(s.path, el)
		return false
	}
	if cr.attrs && len(el.Attrs) > 0 {
		if cr.leaves&(1<<xmltree.KindAttribute) == 0 {
			s.path = append(s.path, el)
			return false
		}
		if cr.attrNames.bits != 0 {
			for _, a := range el.Attrs {
				if cr.attrNames.has(a.Local()) {
					s.path = append(s.path, el)
					return false
				}
			}
		}
	}
	for _, c := range el.Children {
		if c.Kind == xmltree.KindElement {
			if !s.look(cr, c, false) {
				s.path = append(s.path, el)
				return false
			}
			continue
		}
		if s.left--; cr.leaves&(1<<c.Kind) == 0 || c.Atomic() || c.RealItem() != nil {
			s.path = append(s.path, c, el)
			return false
		}
	}
	return true
}

// ordered reports whether decls come by prefix, with no undeclaration among them.
func ordered(decls []*xmltree.Node) bool {
	for i, d := range decls {
		if d.Value == "" || i > 0 && d.Local() < decls[i-1].Local() {
			return false
		}
	}
	return true
}

// copyWhole copies el with all below it to out, as the rules would have done, and
// counts the instructions that saves.
func (eng *engine) copyWhole(el, out *xmltree.Node) error {
	last := el
	for len(last.Children) > 0 {
		last = last.Children[len(last.Children)-1]
	}
	if n := int64(last.Order() - el.Order()); n > 0 && eng.budget != nil {
		b := eng.budget
		before := b.steps
		b.steps += 2 * n
		if b.ctx != nil && before>>10 != b.steps>>10 && b.ctx.Err() != nil {
			return stopped(b.ctx)
		}
		if stepProbe != nil && stepProbeEvery > 0 && before/stepProbeEvery != b.steps/stepProbeEvery {
			stepProbe()
		}
	}
	if err := eng.enterInstr(); err != nil {
		return err
	}
	return eng.emitNode(el, out, false, false)
}
