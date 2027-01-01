package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// A sequence constructor copies the nodes it is given (XSLT 3.0 §5.7.1). Where the
// original is an element a function or a typed template has just made, and nobody else
// can have it, that copy is all that is ever seen of it: the element itself is put into
// the content instead (graft). A function that builds a tree by calling itself copied
// every node once for each level above it.

// disableGraft makes a copy every time, for the tests.
var disableGraft bool

// noteGraft counts them, for the tests.
var noteGraft func()

// makesNew reports whether every element body gives is one it has just made, which no
// expression can have seen.
func makesNew(body []instruction) bool {
	for _, in := range body {
		switch n := in.(type) {
		case *litElement, *elemInstr, *copyInstr, *attrInstr, *commentInstr, *piInstr, *litText, *textInstr, *valueOf, *localVar:
		case *ifInstr:
			if !makesNew(n.body) {
				return false
			}
		case *chooseInstr:
			for _, w := range n.whens {
				if !makesNew(w.body) {
					return false
				}
			}
			if !makesNew(n.otherwise) {
				return false
			}
		case *forEach:
			if !makesNew(n.body) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// markNewNodes finds the xsl:sequence instructions whose nodes all come from functions
// that make them new for each call. (Which function a name means is less plain where
// packages take part.)
func markNewNodes(ss *Stylesheet, seqs []*sequenceInstr) {
	if ss.pkgs != nil || ss.usesDOE {
		return
	}
	for _, n := range seqs {
		n.fresh = n.sel.OnlyCalls(func(prefix, local string, arity int) bool {
			uri, ok := n.el.LookupPrefix(prefix)
			if !ok {
				uri = prefix // Q{uri}local(), see callFunc
			}
			fd := ss.functions[funcKey(uri, local, arity)]
			return fd != nil && !fd.memoize && fd.visibility != "abstract" && len(fd.body) > 0 && makesNew(fd.body)
		})
	}
}

// emitNew is emitSequenceValueOpts, by reference, for a value whose elements nobody else
// has: with from only those whose parent it is, the collector they were made in.
func (eng *engine) emitNew(v xpath.Object, out *xmltree.Node, keepRaw bool, from *xmltree.Node) error {
	ns, ok := v.(xpath.NodeSet)
	if ok && from != nil && !disableGraft && !eng.sheet.usesDOE && out.Kind == xmltree.KindDocument && out.NoAtomicMerge() && out.KeepDocItems() {
		return eng.emitOn(ns, out, keepRaw, from)
	}
	if !ok || disableGraft || eng.sheet.usesDOE || out.NoAtomicMerge() || out.KeepDocItems() || hasCarrier(ns) {
		return eng.emitSequenceValueOpts(v, out, keepRaw, true)
	}
	for _, nd := range ns {
		if nd.Kind == xmltree.KindElement && nd.Parent != nil && nd.Parent.Kind == xmltree.KindDocument && nd.Parent.Ephemeral() &&
			(from == nil || from == nd.Parent) && !nd.NSBarrier() && !nd.NSAbove() && !nd.NoAtomicMerge() {
			eng.graft(nd, out)
			continue
		}
		if err := eng.emitNode(nd, out, keepRaw, true); err != nil {
			return err
		}
	}
	return nil
}

// emitOn puts the nodes of a value made in the collector from into the collector of a
// sequence: those nobody else has are its own from now on, as if they had been made there,
// the others go in by reference.
func (eng *engine) emitOn(ns xpath.NodeSet, out *xmltree.Node, keepRaw bool, from *xmltree.Node) error {
	for _, nd := range ns {
		if nd.Parent == from && nd.RealItem() == nil {
			switch {
			case nd.Kind == xmltree.KindElement && !nd.NSBarrier() && !nd.NSAbove() && !nd.NoAtomicMerge():
				if noteGraft != nil {
					noteGraft()
				}
				out.Append(nd)
				continue
			case nd.Kind == xmltree.KindAttribute:
				nd.Parent = out
				nd.SetSeqIndex(len(out.Children))
				out.Attrs = append(out.Attrs, nd)
				continue
			}
		}
		if err := eng.emitNode(nd, out, keepRaw, true); err != nil {
			return err
		}
	}
	return nil
}

// graft puts the element nd into out in the state emitNode's copy would have.
func (eng *engine) graft(nd, out *xmltree.Node) {
	var ns *scopeNS
	if len(nd.NSDecls()) > 0 {
		ns = eng.copiedScope(nd, nd)
	}
	if noteGraft != nil {
		noteGraft()
	}
	eng.patState().copied = copiedScopes{} // it goes into another scope now
	if nd.Base() != "" {
		nd.SetBase("")
	}
	out.Append(nd)
	if ns != nil && len(ns.binds) > 0 {
		shareScope(nd, out, ns, true)
	}
}
