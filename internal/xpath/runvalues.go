package xpath

import (
	"strings"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What is computed from a part of an axisRun goes on the run (see
// axisruns.go): a running total sum(preceding-sibling::x/(@qty * @price)), a
// high-water mark max(preceding-sibling::x/@n), the values seen so far
// distinct-values(preceding-sibling::x/@k), the path so far
// string-join(preceding-sibling::x/@name, '/').

// runValues are the values a path's last step, an expression, has on the
// nodes of a run: preceding-sibling::x/number(@n) is a part of items.
type runValues struct {
	step  *Step
	items []Item  // nil: they are not to be had
	off   []int32 // those of nodes[i] are items[off[i]:off[i+1]]
	folds []runFold
}

// runFold holds the sums, minima or maxima of a list's parts: from its start
// to every place or, from the end, from every place to its end.
type runFold struct {
	op   string
	tail bool
	vals []Object // as far as they are to be had
}

// valuesOf returns the values of step on r's nodes.
func (r *axisRun) valuesOf(step *Step, ctx *Context) *runValues {
	for _, v := range r.vals {
		if v.step == step {
			return v
		}
	}
	v := &runValues{step: step}
	if len(r.vals) == 4 {
		r.vals = r.vals[1:]
	}
	r.vals = append(r.vals, v)
	nodes := r.nodes
	sub := scratchCtx(ctx)
	sub.copyOf(ctx)
	defer ctx.ArgStack.giveCtx(sub)
	items, off := make([]Item, 0, len(nodes)), make([]int32, 1, len(nodes)+1)
	for _, nd := range nodes {
		sub.captured = false
		sub.Node, sub.CtxItem, sub.Pos, sub.Size = nd, nd, 1, 1
		pv, err := evalExpr(step.Postfix, sub)
		if err != nil || sub.captured {
			return v
		}
		at := len(items)
		items = appendItems(items, pv)
		for _, it := range items[at:] {
			if _, isAtom := it.(*Atomic); !isAtom {
				switch it.(type) {
				case string, float64, bool:
				default:
					return v // (nodes are put in order and made a set of)
				}
			}
		}
		off = append(off, int32(len(items)))
	}
	v.items, v.off = items, off
	return v
}

// runValuesPart answers a path in two (splitPath), a run and an expression,
// from the node one.
func (s *ArgStack) runValuesPart(sp *splitPath, ctx *Context, one *xmltree.Node, lim int) (v Object, done bool) {
	part, ok := s.axisRunPart(sp.head, ctx, one, lim)
	if !ok || len(part) == 0 {
		return nil, ok
	}
	r, at := s.runOf(part)
	if r == nil {
		return nil, false
	}
	vals := r.valuesOf(sp.tail.Steps[0], ctx)
	if vals.items == nil {
		return nil, false
	}
	lo, hi := vals.off[at], vals.off[at+len(part)]
	if lo == hi {
		return nil, true
	}
	return FromItems(vals.items[lo:hi:hi]), true
}

// valuesRunOf returns the values seq is a part of, and where it begins.
func (s *ArgStack) valuesRunOf(seq Sequence) (*runValues, int) {
	if s.cut.kept() {
		if at, ok := itemsPart(s.cut.vals.items, seq); ok {
			return &s.cut.vals, at
		}
	}
	if s.runs == nil {
		return nil, 0
	}
	for i := range s.runs.ents {
		if s.runs.ents[i].usable {
			for _, v := range s.runs.ents[i].vals {
				if at, ok := itemsPart(v.items, seq); ok {
					return v, at
				}
			}
		}
	}
	return nil, 0
}

// cutMemo is the sequence parts were cut from last: a running total
// sum(subsequence($amounts, 1, $i)), avg($xs[position() <= $i]). From the
// cutMin-th part on what is computed from the parts is kept as a run's is.
type cutMemo struct {
	n    int
	vals runValues
}

const cutMin = 8

func (m *cutMemo) kept() bool { return m.n >= cutMin }

// noteCut notes that a part of all is handed out; kept reports that all is
// held anyway, so that a small part of it need not be copied.
func (ctx *Context) noteCut(all []Item) (kept bool) {
	if len(all) < callMemoMin || ctx == nil || ctx.ArgStack == nil || disableLazy {
		return false
	}
	m := &ctx.ArgStack.cut
	if held := m.vals.items; len(held) != len(all) || &held[0] != &all[0] {
		*m = cutMemo{vals: runValues{items: all}}
	}
	m.n++
	return m.kept()
}

// itemsPart reports whether part is a part of the array of whole, and from
// where on.
func itemsPart(whole, part []Item) (at int, ok bool) {
	if len(part) > len(whole) || len(part) == 0 {
		return 0, false
	}
	off := uintptr(unsafe.Pointer(&part[0])) - uintptr(unsafe.Pointer(&whole[0]))
	at = int(off / unsafe.Sizeof(whole[0])) // (huge when part begins before whole)
	return at, off < uintptr(len(whole))*unsafe.Sizeof(whole[0]) && at+len(part) <= len(whole)
}

// runResult is what the function name gives for arg, a part of a run, with
// the separator sep; ok is false when the function has to be called.
func (s *ArgStack) runResult(name string, arg Object, sep string, ctx *Context) (v Object, ok bool) {
	switch a := arg.(type) {
	case NodeSet:
		r, at := s.runOf(a)
		if r == nil {
			return nil, false
		}
		switch name {
		case "min", "max":
			return foldPart(&r.folds, name, len(r.nodes), at, len(a), func(i int) Item {
				if NodeAtomizesUntyped(r.nodes[i]) {
					return r.nodes[i]
				}
				return nil
			})
		case "sum", "avg":
			total, ok := s.runningSum(a)
			if ok && name == "avg" {
				total /= float64(len(a))
			}
			return NewDouble(total), ok
		case "string-join":
			return r.joined(at, len(a), sep)
		case "distinct-values":
			if at == 0 {
				return r.distinct(len(a))
			}
		}
	case Sequence:
		vals, at := s.valuesRunOf(a)
		if vals == nil {
			return nil, false
		}
		switch name {
		case "sum", "min", "max", "avg":
			op := name
			if name == "avg" {
				op = "sum"
			}
			var class AtomType
			v, ok := foldPart(&vals.folds, op, len(vals.items), at, len(a), func(i int) Item {
				// (Of one type: numbers of several are added as the widest.)
				t := XSdouble
				if x, isAtom := vals.items[i].(*Atomic); isAtom {
					t = x.T
				} else if _, isNum := vals.items[i].(float64); !isNum {
					return nil
				}
				if class == 0 {
					class = t
				}
				if t != class || t == XSfloat || op == "sum" && t != XSinteger && t != XSdecimal && (at > 0 || t != XSdouble) {
					return nil
				}
				return vals.items[i]
			})
			if ok && name == "avg" {
				total, isAtom := itemAt(v, 0).(*Atomic)
				if !isAtom {
					total = NewDouble(ToNumber(v))
				}
				return averageOf(total, int64(len(a))), true
			}
			return v, ok
		}
	}
	return nil, false
}

// foldPart is op over n values from place at of a list of size, when that is
// a part from its start or to its end. value returns the i-th, nil when it
// cannot take part.
func foldPart(folds *[]runFold, op string, size, at, n int, value func(i int) Item) (Object, bool) {
	tail := at > 0
	if tail && at+n != size {
		return nil, false
	}
	var f *runFold
	for i := range *folds {
		if (*folds)[i].op == op && (*folds)[i].tail == tail {
			f = &(*folds)[i]
		}
	}
	if f == nil {
		*folds = append(*folds, runFold{op: op, tail: tail, vals: make([]Object, 0, size)})
		f = &(*folds)[len(*folds)-1]
		for i := range size {
			var next Item
			if tail {
				next = value(size - 1 - i)
			} else {
				next = value(i)
			}
			if next == nil {
				break
			}
			seq := Sequence{next}
			if i > 0 && tail {
				seq = Sequence{next, itemAt(f.vals[i-1], 0)}
			} else if i > 0 {
				seq = Sequence{itemAt(f.vals[i-1], 0), next}
			}
			v, err := aggregateGeneral(seq, op, nil, nil)
			if err != nil || itemCount(v) != 1 {
				break
			}
			f.vals = append(f.vals, v)
		}
	}
	if n > len(f.vals) {
		return nil, false
	}
	return f.vals[n-1], true
}

// maxRunText bounds the text joined for a run.
const maxRunText = 1 << 26

// joined is string-join of n nodes from place at on.
func (r *axisRun) joined(at, n int, sep string) (Object, bool) {
	if r.ends == nil || r.sep != sep {
		r.sep, r.text = sep, ""
		r.ends = make([]int32, 0, len(r.nodes))
		var b strings.Builder
		for i, nd := range r.nodes {
			if !plainNode(nd) || b.Len() > maxRunText {
				break
			}
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(nd.StringValue())
			r.ends = append(r.ends, int32(b.Len()))
		}
		r.text = b.String()
	}
	if at+n > len(r.ends) {
		return nil, false
	}
	from := 0
	if at > 0 {
		from = int(r.ends[at-1]) + len(sep)
	}
	return r.text[from:r.ends[at+n-1]], true
}

// distinct is distinct-values of the first n nodes.
func (r *axisRun) distinct(n int) (Object, bool) {
	if r.upTo == nil {
		r.upTo = make([]int32, 0, len(r.nodes))
		seen := make(map[string]struct{}, 16)
		for _, nd := range r.nodes {
			if !NodeAtomizesUntyped(nd) {
				break
			}
			v := nd.StringValue()
			if _, has := seen[v]; !has {
				seen[v] = struct{}{}
				r.distincts = append(r.distincts, NewUntyped(v))
			}
			r.upTo = append(r.upTo, int32(len(r.distincts)))
		}
	}
	if n > len(r.upTo) {
		return nil, false
	}
	k := r.upTo[n-1]
	return FromItems(r.distincts[:k:k]), true
}

var noStep = new(Step)

// ofRun answers nodes ! e, the nodes being a part of a run and e a function of
// each of them alone.
func (n *SimpleMapExpr) ofRun(ns NodeSet, ctx *Context) (Object, bool) {
	if len(n.Steps) != 2 || ctx == nil || ctx.ArgStack == nil || ctx.ArgStack.runs == nil || disableLazy || ctx.ArgStack.treesReused || ctx.PatternTop != nil {
		return nil, false
	}
	step := n.each.Load()
	if step == nil {
		step = noStep
		if e := n.Steps[1]; valueOnly(e, ctx) && exprPosUse(e)&(posReads|posLast) == 0 {
			step = &Step{Postfix: e}
		}
		if !n.each.CompareAndSwap(nil, step) {
			step = n.each.Load()
		}
	}
	if step == noStep {
		return nil, false
	}
	return ctx.ArgStack.valuesOnRun(step, ns, ctx)
}

// valuesOnRun is what the expression of step gives on the nodes of part, where
// that is a part of a run.
func (s *ArgStack) valuesOnRun(step *Step, part NodeSet, ctx *Context) (Object, bool) {
	r, at := s.runOf(part)
	if r == nil || r.dns != ctx.DefaultElemNS {
		return nil, false
	}
	vals := r.valuesOf(step, ctx)
	if vals.items == nil {
		return nil, false
	}
	lo, hi := vals.off[at], vals.off[at+len(part)]
	return FromItems(vals.items[lo:hi:hi]), true
}
