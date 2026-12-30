package xslt

import (
	"sort"

	"maps"
	"slices"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// Bounded-memory accumulator evaluation over a streamed document.
//
// acc2ensure's own walk (instr_accumulator.go) is already in the right ORDER —
// one recursive document-order pass, start-phase rules pre-order, end-phase
// rules post-order — but at the wrong TIME: it runs when a value is first
// asked for, over a tree that by then holds only the record currently attached.
// What this file does is run that same rule application AS the reader advances,
// so each node's before/after value is computed at the one moment the node is
// live, and cached only for as long as the node is.
//
// WHY THIS IS BOUNDED. Two things could have grown with the document and do
// not. (1) The value cache: an entry is written when a node is entered/left and
// dropped when the node is, so what is held is the ancestor spine plus the
// record in hand — the same working set the executor already keeps. (2) The
// traversal: a streamed run normally SKIPS every subtree off the record path
// without building it, which an accumulator cannot allow (it must see every
// node). With accumulators live the driver walks those subtrees instead of
// skipping them, but still drops each node the instant it completes, so the
// retained set is O(depth), not O(subtree).
//
// WHY THE END-PHASE RULE MAY READ NOTHING BUT THE NODE ITSELF. Dropping a
// child as it completes would break an end-phase rule that read the node's
// content — but XSLT 3.0 §18.2.8 requires every rule of a streamable
// accumulator (both phases) to be grounded and MOTIONLESS, so no conforming
// streamable rule can. A NON-streamable accumulator is still refused outright
// (acc2ensure), exactly as before.
//
// All private names here are prefixed "strbAcc".

// strbAccSet is the live accumulator state of one streamed source-document:
// one running value per accumulator the body may read.
type strbAccSet struct {
	defs []*acc2Def
	cur  []xpath.Object
	eng  *engine
	// trees holds the values, by the live nodes: dropping a node drops its
	// values too.
	trees []*accTree
	// byNode: records are kept beyond the next one (a group), so the values are
	// filed by node; else they are a stack, accTree.spans.
	byNode bool
}

// strbAccStart evaluates every accumulator's initial value and marks each one
// as already-evaluated for this root, so acc2ensure hands lookups straight to
// the cache this file maintains instead of trying to walk the tree.
func strbAccStart(eng *engine, defs []*acc2Def, root *xmltree.Node, byNode bool) (*strbAccSet, error) {
	if len(defs) == 0 {
		return nil, nil
	}
	s := &strbAccSet{defs: defs, cur: make([]xpath.Object, len(defs)), eng: eng, byNode: byNode}
	for i, def := range defs {
		t := eng.accTreeOf(accKey{def, root})
		if *t = (accTree{done: true}); byNode {
			t.byNode = map[*xmltree.Node]accPair{}
		}
		s.trees = append(s.trees, t)
		s.cur[i] = eng.acc2initial(def, root)
	}
	// The document node itself is entered before any token is read, so its
	// before-value is the initial value unless a rule matches the document node
	// itself. Its after-value is written at end of stream.
	if err := s.enter(root); err != nil {
		return nil, err
	}
	return s, nil
}

// enter applies the start-phase rules for a node and records its before-value.
func (s *strbAccSet) enter(n *xmltree.Node) error {
	for i, def := range s.defs {
		v, changed, err := s.eng.acc2step(def, n, s.cur[i], false)
		if err != nil {
			return err
		}
		s.cur[i] = v
		t := s.trees[i]
		if s.byNode {
			t.byNode[n] = accPair{before: v}
			continue
		}
		if changed || len(t.values) == 0 {
			t.values = append(t.values, v)
		}
		t.spans = append(t.spans, accSpan{order: int32(n.Order()), before: int32(len(t.values) - 1), after: -1})
	}
	return nil
}

// exit applies the end-phase rules for a node and records its after-value.
func (s *strbAccSet) exit(n *xmltree.Node) error {
	for i, def := range s.defs {
		v, changed, err := s.eng.acc2step(def, n, s.cur[i], true)
		if err != nil {
			return err
		}
		s.cur[i] = v
		t := s.trees[i]
		if s.byNode {
			p := t.byNode[n]
			p.after, p.left = v, true
			t.byNode[n] = p
			continue
		}
		if changed {
			t.values = append(t.values, v)
		}
		if at := t.spanOf(n); at >= 0 {
			t.spans[at].after = int32(len(t.values) - 1)
		}
	}
	return nil
}

// spanOf is the place of n in the spans, which are in document order, or -1.
func (t *accTree) spanOf(n *xmltree.Node) int {
	o := int32(n.Order())
	if k := len(t.spans) - 1; k >= 0 && t.spans[k].order == o {
		return k
	}
	k := sort.Search(len(t.spans), func(k int) bool { return t.spans[k].order >= o })
	if k < len(t.spans) && t.spans[k].order == o {
		return k
	}
	return -1
}

// forget releases the cached values of a node and its whole subtree. It is
// called at the moment the driver drops the node, which is what keeps the cache
// the size of the live working set rather than the size of the document.
func (s *strbAccSet) forget(n *xmltree.Node) {
	if s == nil || n == nil {
		return
	}
	if !s.byNode {
		// What is dropped is read to its end and nothing after it has begun, so its
		// spans are the last ones, and those before belong to its ancestors.
		for i, t := range s.trees {
			at := t.spanOf(n)
			if at < 0 {
				continue
			}
			t.spans = t.spans[:at]
			keep := 0
			if at > 0 {
				keep = int(t.spans[at-1].before) + 1
			}
			if last := len(t.values) - 1; keep <= last {
				clear(t.values[keep:])
				t.values = append(t.values[:keep], s.cur[i])
			}
		}
		return
	}
	for _, t := range s.trees {
		delete(t.byNode, n)
	}
	for _, c := range n.Children {
		s.forget(c)
	}
}

// accsNeeded collects the accumulators a streamed body may read, given the names
// its expressions mention, and those their rules read in turn, each after the ones
// it reads: on every node the rules of the ones it reads have fired already
// (XSLT 3.0 §18.2.2 lets them refer to each other as long as there is no cycle).
// An accumulator that is not declared streamable is rejected here rather than at
// the point of use: §18.2 makes reading one over a streamed document XTDE3362, and
// this executor would otherwise have to evaluate it to find that out. So is one
// that is declared streamable but is not (§18.2.8), for its rules read what the
// driver has not built yet or has dropped: the buffered path gives its value.
func (sc *strbScan) accsNeeded() ([]*acc2Def, bool) {
	if len(sc.accNames) == 0 {
		return nil, true
	}
	var out []*acc2Def
	state := map[string]int{} // 1: being looked at, 2: in out
	var need func(names map[string]bool) bool
	need = func(names map[string]bool) bool {
		for _, n := range slices.Sorted(maps.Keys(names)) { // sorted: the same error in every run
			switch state[n] {
			case 1:
				return false
			case 2:
				continue
			}
			state[n] = 1
			def := sc.eng.acc2find(n)
			if def == nil || !def.streamable || strmCheckAccumulator(sc.eng.sheet, def, nil) != nil {
				return false
			}
			in := &strbScan{eng: sc.eng, seen: map[any]bool{}, accNames: map[string]bool{}}
			for _, r := range def.rules {
				if !r.match.Unplaced() || !in.sel(r.sel) || !in.grounded(r.body) {
					return false
				}
			}
			if !need(in.accNames) {
				return false
			}
			state[n] = 2
			out = append(out, def)
		}
		return true
	}
	ok := need(sc.accNames)
	return out, ok
}
