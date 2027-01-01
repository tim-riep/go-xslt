package xslt

import (
	"errors"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// XSLT 3.0 xsl:iterate and its companion instructions xsl:next-iteration,
// xsl:break and xsl:on-completion.
//
// xsl:iterate iterates over the sequence given by @select. Leading xsl:param
// children declare iteration variables with initial values; the rest of the
// children form the body (an optional xsl:on-completion child runs once the
// sequence is exhausted). Within the body, xsl:next-iteration supplies the
// values of the iteration parameters for the next item, and xsl:break
// terminates the loop early (optionally producing a final result).
//
// next-iteration/break are implemented with sentinel error types returned from
// their exec methods; the iterate loop recovers them with errors.As so no
// shared engine state is required.

func init() {
	instrRegistry["iterate"] = itrCompileIterate
	instrRegistry["next-iteration"] = itrCompileNext
	instrRegistry["break"] = itrCompileBreak
	// xsl:on-completion is consumed by its parent xsl:iterate at compile time.
	// Should one appear standalone in a sequence constructor it is a no-op.
	instrRegistry["on-completion"] = func(c *compiler, el *xmltree.Node) (instruction, error) {
		return nil, nil
	}
}

// itrIterate is the compiled xsl:iterate instruction.
type itrIterate struct {
	sel          *xpath.Parsed
	params       []*VarDef     // leading xsl:param children (iteration variables)
	body         []instruction // body sequence constructor (minus params/on-completion)
	onCompletion []instruction // xsl:on-completion body (may be nil)
	keys         []string      // the names of params as xsl:next-iteration gives them
	shape        listShape     // of body and onCompletion together
	el           *xmltree.Node
}

func (*itrIterate) instr() {}

// itrNextInstr is the compiled xsl:next-iteration instruction.
type itrNextInstr struct {
	params []*VarDef // xsl:with-param children
	keys   []string  // params' clark names, computed once
	el     *xmltree.Node
}

func (*itrNextInstr) instr() {}

// itrBreakInstr is the compiled xsl:break instruction.
type itrBreakInstr struct {
	sel  *xpath.Parsed // optional @select producing the final result
	body []instruction // optional body producing the final result
	el   *xmltree.Node
}

func (*itrBreakInstr) instr() {}

// itrNext is the sentinel signalling xsl:next-iteration. It carries the new
// values for the iteration parameters: vals[i] is the value of the
// with-param named keys[i] (a clark name; keys is the instruction's own list,
// shared by every iteration). A map per iteration was one allocation more,
// hashed every name on both sides and made the value uncomparable. It
// travels as a pointer, which boxes into the error without an allocation,
// and holds the values of up to two parameters itself (small), so a
// next-iteration is one allocation.
type itrNext struct {
	keys  []string
	vals  []xpath.Object
	small [2]xpath.Object // vals' array for up to two parameters
}

func (*itrNext) Error() string { return "xsl:next-iteration" }

// value returns the new value supplied for the parameter named key.
func (nx *itrNext) value(key string) (xpath.Object, bool) {
	for i, k := range nx.keys {
		if k == key {
			return nx.vals[i], true
		}
	}
	return nil, false
}

// itrBreak is the sentinel signalling xsl:break. The break's result, if any,
// has already been written to the output by the time this propagates.
type itrBreak struct{}

func (itrBreak) Error() string { return "xsl:break" }

func itrCompileIterate(c *compiler, el *xmltree.Node) (instruction, error) {
	sel, err := c.requireExpr(el, "select")
	if err != nil {
		return nil, err
	}
	it := &itrIterate{sel: sel, el: el}
	for _, ch := range elementChildren(el) {
		if ch.Space() == NS && ch.Local() == "param" {
			vd, err := c.compileVarDef(ch, true)
			if err != nil {
				return nil, err
			}
			if vd.requiredParam {
				return nil, errAt(ch, "err:XTSE3520: parameter $%s of xsl:iterate has neither a value to begin with nor a type that allows the empty sequence", vd.name.Local)
			}
			it.params = append(it.params, vd)
			continue
		}
		if ch.Space() == NS && ch.Local() == "on-completion" {
			if v, ok := ch.AttrLocal("select"); ok {
				sel, err := c.parseXPathFor(ch, v)
				if err != nil {
					return nil, errAt(ch, "bad select %q: %v", v, err)
				}
				it.onCompletion = []instruction{&sequenceInstr{sel: sel, el: ch}}
				continue
			}
			ocBody, err := c.compileSequence(childNodesForBody(ch))
			if err != nil {
				return nil, err
			}
			it.onCompletion = ocBody
		}
	}
	if err := checkIterateTailPositions(itrBodyChildren(el), true); err != nil {
		return nil, err
	}
	body, err := c.compileSequence(itrBodyChildren(el))
	if err != nil {
		return nil, err
	}
	it.body, it.shape = body, shapeOf(body).and(shapeOf(it.onCompletion))
	for _, p := range it.params {
		it.keys = append(it.keys, clark(p.name.Space, p.name.Local))
	}
	return it, nil
}

// checkIterateTailPositions is XTSE3120: an xsl:break or xsl:next-iteration
// may appear only in TAIL POSITION within the sequence constructor forming
// the body of xsl:iterate — the last thing that executes along the path
// reaching it, not followed by any sibling instruction (error-3120a: an
// xsl:break nested in an xsl:if that is itself followed by more content is a
// STATIC error, regardless of what actually happens at runtime). nodes is
// one sequence-constructor SCOPE (the iterate body itself, or the body of an
// xsl:if/xsl:when/xsl:otherwise reached while recursing into it); parentTail
// is whether the CONTAINING construct (if any) is itself in tail position —
// a break at the tail of an xsl:if's own body is only truly tail position
// when the xsl:if itself is (error-3120a's exact shape: xsl:break is the
// tail of its enclosing xsl:if, but that xsl:if is followed by more content,
// so parentTail is false there and the break is correctly still rejected).
// This does not attempt full xsl:try/xsl:catch coverage — a narrower,
// well-scoped check for the shapes this engine's own tests exercise, not a
// claim of exhaustive XTSE3120 conformance.
func checkIterateTailPositions(nodes []*xmltree.Node, parentTail bool) error {
	var elems []*xmltree.Node
	for _, n := range nodes {
		if n.Kind != xmltree.KindElement {
			continue
		}
		// xsl:fallback is dead code here: xsl:iterate/xsl:choose/xsl:when/
		// xsl:otherwise are all CORE instructions this engine always
		// supports, so a sibling xsl:fallback's content never executes and
		// must not count as "something after" for tail-position purposes
		// (iterate-016/017: xsl:choose containing a tail xsl:next-iteration,
		// immediately followed by a sibling xsl:fallback, is still valid).
		if n.Space() == NS && n.Local() == "fallback" {
			continue
		}
		elems = append(elems, n)
	}
	for i, el := range elems {
		tail := parentTail && i == len(elems)-1
		if el.Space() != NS {
			continue
		}
		switch el.Local() {
		case "break", "next-iteration":
			if !tail {
				return errAt(el, "err:XTSE3120: xsl:%s is not in tail position within xsl:iterate", el.Local())
			}
		case "if":
			if err := checkIterateTailPositions(childNodesForBody(el), tail); err != nil {
				return err
			}
		case "choose":
			for _, ch := range elementChildren(el) {
				if ch.Space() == NS && (ch.Local() == "when" || ch.Local() == "otherwise") {
					if err := checkIterateTailPositions(childNodesForBody(ch), tail); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// itrBodyChildren returns the body children of xsl:iterate: text + elements,
// excluding the leading xsl:param declarations and the xsl:on-completion child.
func itrBodyChildren(el *xmltree.Node) []*xmltree.Node {
	var out []*xmltree.Node
	for _, c := range el.Children {
		if c.Kind == xmltree.KindElement && c.Space() == NS {
			switch c.Local() {
			case "param", "on-completion":
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func itrCompileNext(c *compiler, el *xmltree.Node) (instruction, error) {
	n := &itrNextInstr{el: el}
	for _, ch := range elementChildren(el) {
		if ch.Space() == NS && ch.Local() == "with-param" {
			vd, err := c.compileVarDef(ch, false)
			if err != nil {
				return nil, err
			}
			n.params = append(n.params, vd)
			n.keys = append(n.keys, clark(vd.name.Space, vd.name.Local))
		}
	}
	return n, nil
}

func itrCompileBreak(c *compiler, el *xmltree.Node) (instruction, error) {
	b := &itrBreakInstr{el: el}
	if sel, ok := el.AttrLocal("select"); ok {
		p, err := c.parseXPathFor(el, sel)
		if err != nil {
			return nil, errAt(el, "bad select %q: %v", sel, err)
		}
		b.sel = p
	}
	body, err := c.compileSequence(childNodesForBody(el))
	if err != nil {
		return nil, err
	}
	b.body = body
	return b, nil
}

// carry sets the parameters in cur to the values of the xsl:next-iteration nx;
// one it does not name keeps its value (XSLT 3.0 §7.2). A value supplied is
// converted to the type of the parameter by the function conversion rules
// (§9.2.1): for as="xs:string" a tree is atomized (iterate-042).
func (n *itrIterate) carry(eng *engine, cur []xpath.Object, nx *itrNext) error {
	for i, p := range n.params {
		v, ok := nx.value(n.keys[i])
		if !ok {
			continue
		}
		if p.as != "" {
			if v, ok = eng.coerceAs(p.as, v, p.el); !ok {
				return errAt(p.el, "err:XTTE0590: supplied value of parameter $%s does not match declared type %q", p.name.Local, p.as)
			}
		}
		cur[i] = v
	}
	return nil
}

func (n *itrIterate) exec(eng *engine, r rt, out *xmltree.Node) error {
	return n.carryOut(eng, r, out, nil)
}

// carryOut is exec; with value, what the iterations give goes there and nothing to out.
func (n *itrIterate) carryOut(eng *engine, r rt, out *xmltree.Node, value *valueList) error {
	rule := eng.applyStack // no current template rule in here (§6.7)
	eng.applyStack = nil
	err := n.run(eng, r, out, value)
	eng.applyStack = rule
	return err
}

// initial gives the parameters their first values. Each is visible in the
// declarations of those that follow it (§9.9).
func (n *itrIterate) initial(eng *engine, r rt) ([]xpath.Object, error) {
	cur := make([]xpath.Object, len(n.params))
	scoped := len(n.params) > 1
	if scoped {
		eng.pushScope()
	}
	for i, p := range n.params {
		if p.requiredParam {
			// xsl:iterate's own xsl:param declares a purely local iteration
			// variable — there is no caller to supply a with-param override,
			// so an implicitly-required param (an @as with no select/content
			// whose declared type does not admit the empty-sequence default —
			// compileVarDef) can never be initialized: it is unconditionally
			// XTDE0700 (iterate-902).
			if scoped {
				eng.popScope()
			}
			return nil, errAt(p.el, "err:XTDE0700: required parameter $%s was not supplied", p.name.Local)
		}
		val, err := eng.evalVarDef(p, r)
		if err != nil {
			if scoped {
				eng.popScope()
			}
			return nil, err
		}
		cur[i] = val
		if scoped {
			eng.bindVar(p.name, val)
		}
	}
	if scoped {
		eng.popScope()
	}
	return cur, nil
}

func (n *itrIterate) run(eng *engine, r rt, out *xmltree.Node, value *valueList) error {
	v, err := eng.eval(n.sel, n.el, r)
	if err != nil {
		return err
	}
	items := xpath.Items(v)
	size := len(items)
	var ctx loopNode

	// Establish the initial iteration-parameter values once, evaluated in the
	// outer context (before any item is current).
	cur, err := n.initial(eng, r)
	if err != nil {
		return err
	}

	if value != nil {
		value.room = size
	}
	outer := eng.patState().iter
	defer func() { eng.patState().iter = outer }()
	eng.patState().iter = n.params
	for i, it := range items {
		ir := rt{node: ctx.of(eng, it), pos: i + 1, size: size}
		// The iteration's frame (the parameters and the body's locals) is
		// kept for the next iteration when no function item can be holding
		// it, as a function call keeps its frame (recycleFrame).
		gen := eng.captureGen
		eng.pushScope()
		for k, p := range n.params {
			eng.bindVar(p.name, cur[k])
		}
		var err error
		if value != nil {
			err = eng.gather(n.body, ir, value)
		} else {
			err = eng.execSequence(n.body, ir, out)
		}
		frame := eng.scopes[len(eng.scopes)-1]
		eng.popScope()
		eng.recycleFrame(frame, gen)
		if err == nil {
			continue
		}
		// (The sentinel is the error itself; errors.As, whose target
		// escapes to the heap, only for a wrapped one.)
		nx, isNext := err.(*itrNext)
		plain := isNext
		if !isNext {
			var wrapped *itrNext
			if errors.As(err, &wrapped) {
				nx, isNext = wrapped, true
			}
		}
		if isNext {
			// Carry forward updated params; any param not mentioned keeps its
			// current value.
			if err := n.carry(eng, cur, nx); err != nil {
				return err
			}
			if plain { // nobody else has it
				clear(nx.vals)
				eng.patState().next = nx
			}
			continue
		}
		var br itrBreak
		if errors.As(err, &br) {
			// Break's result was already written to out by its exec.
			return nil
		}
		return err
	}

	// Sequence exhausted normally: run xsl:on-completion (if present) with the
	// final iteration-parameter values in scope.
	if len(n.onCompletion) > 0 {
		eng.pushScope()
		for k, p := range n.params {
			eng.bindVar(p.name, cur[k])
		}
		// xsl:on-completion runs with NO context item — the sequence just
		// finished, it is not positioned "at" any particular member of it
		// (number-1004: a bare xsl:number inside xsl:on-completion, with no
		// context item to default to, is XTTE0990; "."/position()/last()
		// there are likewise XPDY0002) — unlike the loop body above, which
		// correctly runs WITH a focus (the current item, r unchanged).
		var err error
		if value != nil {
			err = eng.gather(n.onCompletion, rt{noFocus: true}, value)
		} else {
			err = eng.execSequence(n.onCompletion, rt{noFocus: true}, out)
		}
		eng.popScope()
		return err
	}
	return nil
}

func (n *itrNextInstr) exec(eng *engine, r rt, out *xmltree.Node) error {
	pat := eng.patState()
	nx := pat.next
	pat.next = nil
	if nx == nil {
		nx = &itrNext{}
	}
	nx.keys = n.keys
	if len(n.params) <= len(nx.small) {
		nx.vals = nx.small[:len(n.params)]
	} else if len(n.params) <= cap(nx.vals) {
		nx.vals = nx.vals[:len(n.params)]
	} else {
		nx.vals = make([]xpath.Object, len(n.params))
	}
	for i, p := range n.params {
		var v xpath.Object
		var err error
		if p.sel != nil && p.sel.IsSequence() {
			if k := paramIndex(pat.iter, p.name); k >= 0 {
				v, err = eng.evalSupplied(p, pat.iter[k], r)
			} else {
				v, err = eng.evalVarDef(p, r)
			}
		} else {
			v, err = eng.evalVarDef(p, r)
		}
		if err != nil {
			return err
		}
		nx.vals[i] = v
	}
	return nx
}

func (n *itrBreakInstr) exec(eng *engine, r rt, out *xmltree.Node) error {
	if n.sel != nil {
		v, err := eng.eval(n.sel, n.el, r)
		if err != nil {
			return err
		}
		// §8.3: xsl:break/@select delivers the value of the expression as the
		// result of the whole xsl:iterate, exactly as xsl:sequence/@select
		// delivers one — which is why the sibling xsl:on-completion/@select is
		// COMPILED INTO a sequenceInstr (see itrCompile) rather than given its
		// own emitter. This branch used to flatten anything that was not a
		// node-set to its string value, so an xsl:iterate that broke early
		// with a map or array returned text: `as="map(*)"` on the enclosing
		// variable then raised XTTE0570 (si-iterate-037), while the identical
		// stylesheet running to completion worked. Share xsl:sequence's
		// emitter so both exits of the same instruction agree.
		if err := eng.checkSerializableItems(v, out); err != nil {
			return err
		}
		if err := eng.emitSequenceValueRef(v, out); err != nil {
			return err
		}
	} else if len(n.body) > 0 {
		if err := eng.execSequence(n.body, r, out); err != nil {
			return err
		}
	}
	return itrBreak{}
}

// evalSupplied is evalVarDef(vd, r) for a value that is going to be the parameter p's.
func (eng *engine) evalSupplied(vd, p *VarDef, r rt) (xpath.Object, error) {
	if vd.sel == nil || vd.as != "" || p.as == "" || !eng.growInto(vd.sel, p.as, p.el) {
		return eng.evalVarDef(vd, r)
	}
	v, err := eng.evalVarDef(vd, r)
	eng.argStack.GrowAs(nil, nil, nil, nil)
	return v, err
}

// growInto leaves the hint that the value of sel, evaluated next, is going to be converted to
// the type as written on el.
func (eng *engine) growInto(sel *xpath.Parsed, as string, el *xmltree.Node) bool {
	if !sel.IsSequence() || eng.argStack == nil {
		return false
	}
	d := eng.asDecls[el] // (nil before the first value was bound)
	if d == nil || d.st == nil || d.as != as {
		return false
	}
	return eng.argStack.GrowAs(sel, d.st, &d.known, func() *xpath.Context { return d.matchCtx(el) })
}
