package xslt

import (
	"fmt"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// A function or a named template that calls itself as the last thing it does —
// the usual way to write a loop —
//
//	<xsl:when test="$list">
//	  <xsl:call-template name="next">
//	    <xsl:with-param name="list" select="tail($list)"/> …
//
// is run again in place, with the new values of its parameters, once the call
// it was made from has been left: such a recursion ends when its condition
// says so and not at Limits.MaxDepth. What runs is still counted, instruction
// by instruction (Limits.MaxSteps), so one that never ends is stopped.
//
// An xsl:apply-templates in that place whose select is made for one node, as in
// following-sibling::*[1], goes the same way, whichever rule the node has.
//
// The compiler marks the calls (markTailCalls). A marked one is made this way
// only if the function or template it stands in was entered through the loops
// below and is itself the callee: tail holds the function or template entered
// last, and the depth (engine.depth) it was entered at, from which the call is
// as many instructions away as the compiler counted. In whatever other way it
// is reached it is an ordinary call.

// tailState is what a call in tail position tells the loop it returns to.
type tailState struct {
	fd    *FuncDef
	tmpl  *Template
	depth int

	args     []xpath.Object // the function's arguments: call it again
	argBuf   []xpath.Object // the array for them
	again    bool           // the template: with supplied and tunnel
	apply    *Template      // the rule to go on with instead, for node in mode
	node     *xmltree.Node
	mode     string
	supplied []suppliedParam // read before the body runs, so used again
	tunnel   map[string]xpath.Object
	spare    []suppliedParam // an array for supplied, empty and free
}

// disableTailCalls makes every call an ordinary one, for the tests.
var disableTailCalls bool

// markTailCalls marks the functions and named templates that call themselves
// in tail position, and those calls.
func markTailCalls(ss *Stylesheet) {
	for _, fd := range ss.functions {
		if fd.memoize || !fd.valued && !(len(fd.body) == 1 && isSequenceSelect(fd.body[0])) {
			continue
		}
		level := 0
		if fd.valued {
			level = 1
		}
		markTail(fd.body, level, func(in instruction, level int) {
			n, ok := in.(*sequenceInstr)
			if !ok || n.sel == nil {
				return
			}
			if n.sel.MarkTailCalls(func(prefix, local string, arity int) bool {
				uri, ok := n.el.LookupPrefix(prefix)
				if !ok {
					uri = prefix // Q{uri}local(), see callFunc
				}
				return local == fd.name.Local && uri == fd.name.Space && arity == len(fd.params)
			}) {
				n.tail, fd.tail = level+1, true
			}
		})
	}
	for _, t := range ss.templates {
		if t.ctxItem != nil {
			continue
		}
		key := ""
		if t.name != "" {
			key = clarkName(resolveQName(t.el, t.name))
		}
		markTail(t.body, 1, func(in instruction, level int) {
			switch n := in.(type) {
			case *callTemplate:
				if key != "" && n.key == key {
					n.tail, t.tail, t.keeps = level, true, true
				}
			case *applyTemplates:
				if t.as == "" && ss.NoNextMatch && len(n.sorts) == 0 && n.sel != nil && n.sel.SelectsFirst() {
					n.owner = t.el
					n.tail, t.tail, t.keeps = level, true, true
				}
			}
		})
	}
}

// markTail calls mark with every instruction in tail position in body and how
// many instructions it is away from the body's owner.
func markTail(body []instruction, level int, mark func(in instruction, level int)) {
	if len(body) == 0 {
		return
	}
	switch n := body[len(body)-1].(type) {
	case *ifInstr:
		markTail(n.body, level+1, mark)
	case *chooseInstr:
		for _, w := range n.whens {
			markTail(w.body, level+1, mark)
		}
		markTail(n.otherwise, level+1, mark)
	default:
		mark(n, level)
	}
}

// evalTailBody is evalFuncBody for a function that calls itself in tail
// position.
func (eng *engine) evalTailBody(fd *FuncDef, r rt, st *userCallState) (xpath.Object, error) {
	t := &eng.patState().tail
	outer := *t
	t.argBuf = nil
	for {
		t.fd, t.tmpl, t.depth, t.args = fd, nil, eng.depth, nil
		v, err := eng.evalFuncBody(fd, r)
		args := t.args
		if err != nil || args == nil {
			*t = outer
			return v, err
		}
		// The body's frame serves the next call, as in callUserFunc.
		eng.recycleFrame(eng.scopes[0], st.gen)
		st.gen = eng.captureGen
		eng.scopes = eng.scopes[:0]
		eng.pushScope()
		if err := eng.bindArgs(fd, args); err != nil {
			*t = outer
			return nil, err
		}
		clear(args)
		t.argBuf = args[:0]
		if err := eng.enterInstr(); err != nil {
			*t = outer
			return nil, err
		}
	}
}

// evalTailSequence evaluates a select with a marked call: the value, or none
// when that call is to be made by evalTailBody, whose tailState has the
// arguments.
func (eng *engine) evalTailSequence(n *sequenceInstr, r rt) (xpath.Object, error) {
	t := &eng.patState().tail
	fd := t.fd
	if fd == nil || t.args != nil || eng.depth != t.depth+n.tail-1 || disableTailCalls {
		return eng.eval(n.sel, n.el, r)
	}
	if now, ok := eng.userFunc(n.el, fd.name.Space, fd.name.Local, len(fd.params)); !ok || now != fd {
		return eng.eval(n.sel, n.el, r) // overridden in another package
	}
	v, args, err := eng.evalTail(n.sel, n.el, r, t)
	if args != nil && err == nil {
		t.args = args
		return xpath.EmptySequence, nil
	}
	return v, err
}

// evalTail is eval (evalWithNodes, on the plain path) with xpath's EvalTail.
func (eng *engine) evalTail(p *xpath.Parsed, el *xmltree.Node, r rt, t *tailState) (v xpath.Object, args []xpath.Object, err error) {
	eng.depth++
	sc := eng.checkoutEvalScratch()
	if !sc.args.Enter(p) || eng.tooDeep() {
		eng.depth--
		sc.args.Leave(p)
		eng.releaseEvalScratch(sc)
		return nil, nil, fmt.Errorf("err:XPDY0130: evaluation recursion too deep (possible non-terminating stylesheet)")
	}
	sc.env = evalEnv{eng: eng, el: el, current: r.node, snapScopes: true}
	ctx := &sc.ctx
	if sc.el != el {
		eng.setStaticContext(sc, el, evalOverride{})
	}
	sc.env.ns = &sc.ns
	item := r.item
	if item == nil {
		item = realItemOf(r.node)
	}
	ctx.Node, ctx.CtxItem, ctx.Pos, ctx.Size, ctx.NoFocus = r.node, item, r.pos, r.size, r.noFocus
	ctx.ClearEvaluationState()
	v, args, err = p.EvalTail(ctx, t.argBuf)
	if err != nil && eng.errEl == nil {
		eng.errEl = el
	}
	eng.depth--
	sc.args.Leave(p)
	eng.releaseEvalScratch(sc)
	if eng.pendingErr != nil {
		err, eng.pendingErr = eng.pendingErr, nil
		return nil, nil, err
	}
	return v, args, err
}

// runTailTemplate is runTemplate for a template that calls itself in tail
// position; its scopes are its own (invokeTemplateBody).
func (eng *engine) runTailTemplate(tmpl *Template, r rt, out *xmltree.Node, supplied []suppliedParam) (xpath.Object, error) {
	t := &eng.patState().tail
	outer, mode := *t, eng.curMode
	t.supplied = nil
	for {
		gen := eng.captureGen
		t.fd, t.tmpl, t.depth, t.args, t.again = nil, tmpl, eng.depth, nil, false
		v, err := eng.runTemplate(tmpl, r, out, supplied)
		if err != nil || !t.again {
			spare := t.supplied
			clear(spare)
			*t, eng.curMode = outer, mode
			if cap(spare) > cap(t.spare) {
				t.spare = spare
			}
			return v, err
		}
		supplied = t.supplied
		if t.apply != nil {
			tmpl, r, eng.curMode = t.apply, rt{node: t.node, pos: 1, size: 1}, t.mode
			t.apply = nil
		}
		if t.tunnel != nil {
			eng.tunnel = t.tunnel
		}
		if len(eng.scopes) > 0 {
			eng.recycleFrame(eng.scopes[0], gen)
			eng.scopes = eng.scopes[:0]
		}
	}
}

// callInTail reports whether the marked call n of tmpl is left to
// runTailTemplate, and hands it the parameters then.
func (eng *engine) callInTail(n *callTemplate, tmpl *Template, tunnelIn map[string]xpath.Object, w *withParams) (bool, error) {
	t := &eng.patState().tail
	if t.tmpl != tmpl || t.again || eng.depth != t.depth+n.tail || eng.inMerge || eng.inStreamable || disableTailCalls {
		return false, nil
	}
	return true, eng.supplyTail(t, tmpl, w, tunnelIn)
}

func (eng *engine) supplyTail(t *tailState, tmpl *Template, w *withParams, tunnelIn map[string]xpath.Object) error {
	var supplied []suppliedParam
	if w != nil {
		if supplied = t.supplied; len(supplied) != len(tmpl.params) {
			if k := len(tmpl.params); cap(t.spare) >= k {
				supplied, t.spare = t.spare[:k], nil
			} else {
				supplied = make([]suppliedParam, k)
			}
		}
		clear(supplied)
		if err := eng.supplyParams(tmpl, w, supplied); err != nil {
			return err
		}
	}
	t.again, t.supplied, t.tunnel = true, supplied, tunnelIn
	return nil
}

// applyInTail is callInTail for a marked xsl:apply-templates: it is left to
// runTailTemplate if it selects one node, for which there is a rule, in a mode
// that asks nothing special.
func (eng *engine) applyInTail(n *applyTemplates, r rt) (bool, error) {
	t := &eng.patState().tail
	if t.tmpl == nil || t.again || eng.depth != t.depth+n.tail || t.tmpl.el != n.owner ||
		eng.inMerge || eng.inStreamable || disableTailCalls {
		return false, nil
	}
	mode := eng.resolveMode(n.mode)
	if _, declared := eng.sheet.modes[mode]; declared {
		return false, nil
	}
	nodes, _, isNodes, err := eng.evalNodes(n.sel, n.el, r)
	if err != nil {
		return true, err
	}
	if isNodes && len(nodes) == 0 {
		return true, nil
	}
	if !isNodes || len(nodes) != 1 || nodes[0].RealItem() != nil {
		return false, nil // evaluated again: it changes nothing
	}
	node := nodes[0]
	cands := eng.matchingTemplates(node, mode)
	if len(cands) == 0 {
		return false, nil
	}
	tmpl := cands[0]
	if tmpl.ctxItem != nil || !tmpl.versionOK {
		return false, nil
	}
	var w *withParams
	if len(n.params) > 0 {
		w = &withParams{defs: n.params, r: r}
	}
	tunnelIn, err := eng.tunnelFrom(w)
	if err != nil {
		return true, err
	}
	if err := eng.supplyTail(t, tmpl, w, tunnelIn); err != nil {
		return true, err
	}
	t.apply, t.node, t.mode = tmpl, node, mode
	return true, nil
}
