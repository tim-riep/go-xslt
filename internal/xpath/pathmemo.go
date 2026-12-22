package xpath

import (
	"sync/atomic"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A path whose value depends on the tree it starts in and on nothing else —
// //item/@ref in a predicate, count(//item) in a template, $config//rule —
// selects the same nodes every time it is evaluated from there, yet walked the
// document for each: //item[@id = //item/@ref] was quadratic. A run
// remembers, per path expression, the start it was evaluated from last; the
// second evaluation from the same start keeps the set it built, and the later
// ones hand it out.
//
// What a path selects is a function of the start alone when its predicates
// are focusOnly, and a tree does not change once an expression can reach it
// (a streamed document's does, and an XSD assertion tree's nodes are used
// again for the next: neither is remembered). The set is shared by all who
// get it, as a variable's value or a key's node list is: it is never written
// to, and its capacity is cut so that an append copies it.

// pathMemo is what an ArgStack remembers for one path expression.
type pathMemo struct {
	node  *xmltree.Node // the one node started from, or
	nodes NodeSet       // the set (a variable's value), compared by its array
	dns   string        // the default element namespace then
	lim   int           // evalPathInto's lim for set
	seen  bool          // evaluated from this start before
	kept  bool          // set, or v, holds the value
	set   NodeSet
	size  int
	v     Object // the value when it is no node set (evalPathNodes)
}

// maxMemoNodes bounds the items all of an ArgStack's kept values hold.
const maxMemoNodes = 1 << 21

// memoLargeSet is the size of a start set from which evaluating even a cheap
// path again (memoLargeSets) costs more than remembering it.
const memoLargeSet = 16

// maxMemoExprs bounds the expressions an ArgStack remembers something for:
// xsl:evaluate and fn:transform parse new ones for as long as a run lasts.
const maxMemoExprs = 1024

// What pathMemoUse decides, once per PathExpr.
const (
	memoNever     = 1 // undecided is 0
	memoAlways    = 2
	memoLargeSets = 3 // worth it only from a start set of some size
	memoRuns      = 4 // a part of an axisRun from each single node
	memoLookup    = 5 // candidates picked by a compared value (lookupPlan)

	// memoPrefix is added when a step's name test is written with a prefix
	// or a namespace, whose checks evalPathInto makes on every evaluation.
	memoPrefix = 8
)

// memoSlot is embedded in PathExpr: its pathMemoUse, once decided.
type memoSlot struct {
	use  atomic.Uint32
	look atomic.Pointer[lookupPlan] // set before use says memoLookup
}

// pathMemoUse says whether the value of n may be remembered.
func (n *PathExpr) pathMemoUse(ctx *Context) uint32 {
	u := n.memoUseOf(ctx)
	for _, s := range n.Steps {
		if s.Test.Prefix != "" || s.Test.Braced {
			u |= memoPrefix
			break
		}
	}
	n.memo.use.Store(u)
	return u
}

func (n *PathExpr) memoUseOf(ctx *Context) uint32 {
	u := uint32(memoNever)
	costly := n.Absolute
	ok := len(n.Steps) > 0
	if ok && !n.Absolute && n.isAxisRun(ctx) {
		return memoRuns
	}
	switch st := n.Start.(type) {
	case nil:
		ok = ok && n.Absolute
	case *VarRef:
	case *FuncCall:
		ok = ok && st.Prefix == "" && (st.Local == "doc" || st.Local == "document" || st.Local == "root")
	default:
		ok = false
	}
	for _, s := range n.Steps {
		if s.Postfix != nil {
			ok = ok && valueOnly(s.Postfix, ctx)
			continue
		}
		switch s.Axis {
		case "descendant", "descendant-or-self", "following", "preceding":
			costly = true
		}
		for _, p := range s.Preds {
			if _, lit := p.(*LiteralExpr); lit {
				continue
			}
			costly = true
			ok = ok && valueOnly(p, ctx)
		}
	}
	if ok {
		if u = memoLargeSets; costly {
			u = memoAlways
		}
	} else if p := lookupPlanOf(n, ctx); p != nil {
		n.memo.look.Store(p)
		u = memoLookup
	}
	return u
}

// rememberedPath answers path n, evaluated from one or current, from what the
// run remembers (pathMemo, axisRunPart); done is false when it has to be
// evaluated.
func rememberedPath(n *PathExpr, use uint32, ctx *Context, one *xmltree.Node, current NodeSet, lim int) (ns NodeSet, v Object, done bool, err error) {
	if ctx == nil || ctx.ArgStack == nil {
		return nil, nil, false, nil
	}
	if one == nil && len(current) == 1 {
		one, current = current[0], nil
	}
	switch use &^ memoPrefix {
	case memoRuns:
		if one != nil {
			ns, done = ctx.ArgStack.axisRunPart(n, ctx, one, lim)
		}
		return ns, nil, done, nil
	case memoAlways:
		return ctx.ArgStack.pathMemo(n, ctx, one, current, lim)
	case memoLargeSets:
		if len(current) >= memoLargeSet {
			return ctx.ArgStack.pathMemo(n, ctx, one, current, lim)
		}
	}
	return nil, nil, false, nil
}

// valueOnly is focusOnly admitting the constructors of the XML Schema types
// too, whose prefix the static context ctx resolves.
func valueOnly(e Expr, ctx *Context) bool {
	return !walkExprs(e, func(x Expr) bool {
		if v, call := x.(*FuncCall); call && v.Prefix != "" {
			return !isSchemaConstructor(v, ctx)
		}
		return notFocusOnly(x)
	})
}

// isSchemaConstructor reports whether v calls the constructor of an XML
// Schema type whose result is a function of the argument alone.
func isSchemaConstructor(v *FuncCall, ctx *Context) bool {
	uri, err := resolvePrefix(ctx, v.Prefix)
	return err == nil && uri == nsXS && v.Local != "QName" && v.Local != "NOTATION"
}

// pathMemo answers path n from its memo: done reports that ns, v or err is
// the path's value, as evalPathInto's. one or current is the start it is evaluated from.
func (s *ArgStack) pathMemo(n *PathExpr, ctx *Context, one *xmltree.Node, current NodeSet, lim int) (ns NodeSet, v Object, done bool, err error) {
	if s.treesReused || s.memoBusy == n || disableLazy || ctx.PatternTop != nil {
		return nil, nil, false, nil
	}
	if one == nil {
		if _, isVar := n.Start.(*VarRef); !isVar || len(current) < memoLargeSet {
			return nil, nil, false, nil
		}
	}
	m := s.paths[n]
	if m == nil {
		if s.paths == nil || len(s.paths) >= maxMemoExprs {
			s.paths, s.memoNodes = map[*PathExpr]*pathMemo{}, 0
		}
		m = new(pathMemo)
		s.paths[n] = m
	}
	same := m.seen && m.node == one && len(m.nodes) == len(current) && (one != nil || &m.nodes[0] == &current[0]) && m.dns == ctx.DefaultElemNS
	if !same {
		s.memoNodes -= m.size
		*m = pathMemo{node: one, nodes: current, dns: ctx.DefaultElemNS, seen: true}
		return nil, nil, false, nil
	}
	if m.kept {
		if m.lim == 0 || m.lim == lim {
			return m.set, m.v, true, nil
		}
		return nil, nil, false, nil
	}
	if s.memoNodes >= maxMemoNodes || (one != nil && unfinishedTree(one)) || (one == nil && unfinishedTree(current[0])) {
		return nil, nil, false, nil
	}
	busy := s.memoBusy
	s.memoBusy = n
	ns, v, _, err = evalPathInto(n, ctx, nil, lim)
	s.memoBusy = busy
	if err != nil {
		return nil, nil, true, err
	}
	m.kept, m.set, m.v, m.lim = true, ns[:len(ns):len(ns)], v, lim
	m.size = len(ns)
	if seq, isSeq := v.(Sequence); isSeq {
		m.size = len(seq)
	}
	s.memoNodes += m.size
	return m.set, v, true, nil
}

// unfinishedTree reports whether n's tree may still change: a streamed
// document, or the collector a sequence is gathered under.
func unfinishedTree(n *xmltree.Node) bool {
	root := n.Root()
	return root.Streamed() || root.NoAtomicMerge()
}
