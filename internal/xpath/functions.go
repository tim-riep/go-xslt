package xpath

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// evalFunc evaluates a function call. If any argument is an ArgumentPlaceholder
// "?", it produces a partially-applied function instead of calling.
func evalFunc(n *FuncCall, ctx *Context, slot *Atomic) (Object, error) {
	// A LEXICAL fn: prefix (this is the only place one is spelled by the
	// expression author; dynamic lookups synthesize the prefix from a URI)
	// must be bound by the host when it predeclares none (namespace-6202).
	if n.Prefix == "fn" && ctx != nil && ctx.NS != nil && ctx.HostPrefixesOnly {
		if _, ok := ctx.NS.ResolveNS("fn"); !ok {
			return nil, fmt.Errorf("err:XPST0081: prefix \"fn\" has no namespace binding")
		}
	}
	// Partial application?
	if holes := n.Holes; holes > 0 {
		template := make([]Object, len(n.Args))
		isHole := make([]bool, len(n.Args))
		for i, a := range n.Args {
			if _, ok := a.(*Placeholder); ok {
				isHole[i] = true
				continue
			}
			v, err := evalExpr(a, ctx)
			if err != nil {
				return nil, err
			}
			template[i] = v
		}
		prefix, local := n.Prefix, n.Local
		ctx.capture() // the partial application keeps ctx (its focus)
		held := ctx.forItem(local)
		return partialFunc(calledFunc(prefix, local, len(template), ctx), template, isHole, holes, ctx, func(filled []Object) (Object, error) {
			return dispatchFunc(prefix, local, filled, held)
		})
	}

	// A built-in's argument written as a path expression is evaluated to its
	// node set and converted to the declared atomic type here, without first
	// boxing the set into an Object (the allocation every such argument
	// cost); fn:count and the other node-set tests of one argument are
	// answered from the set itself. Everything else is as before: the
	// conversion is exactly argSpec.convert's, done before dispatchFunc
	// repeats the check (which then finds the argument matching), and any
	// value it does not handle is passed on for that check to decide.
	var fuse uint32 // bit i: argument i is a path to convert here
	var args []Object
	var stack *ArgStack // the arguments' stack, when they live on one
	bc := ctx != nil && ctx.BC10
	if plan := n.plan.Load(); plan != planDecided {
		// (A call that can do nothing of this is one load and one test.)
		if plan == 0 {
			plan = n.fnPlan(ctx)
		}
		if plan&planSetFunc != 0 {
			return fusedSetFunc(n.Prefix, n.Local, n.Args[0], ctx)
		}
		if plan&(planJoin|planMemoCall|planBareArg|planKeyCall|planMade) != 0 {
			if plan&planMade != 0 && ctx != nil && ctx.XSDVersion != "1.0" {
				return n.evalMade(ctx)
			}
			if plan&(planJoin|planMemoCall) == planJoin && ctx != nil && ctx.ArgStack != nil && !bc {
				return n.evalJoin(ctx, slot)
			}
			if plan&planMemoCall != 0 {
				if v, ok, err := n.evalMemoCall(ctx, plan&planStackArgs != 0, plan>>planArgShift&1 != 0, slot); ok {
					return v, err
				}
			}
			if plan&planBareArg != 0 {
				if v, ok, err := n.evalBareArgCall(ctx, slot); ok {
					return v, err
				}
			}
			if plan&planKeyCall != 0 && ctx != nil && ctx.ArgStack != nil {
				return n.evalKeyCall(ctx)
			}
		}
		if plan&planFuseArgs != 0 {
			// (1.0 compatibility passes every argument as it is, a string
			// parameter's one plain node included — as the bare node.)
			fuse = plan >> planArgShift
		}
		if plan&planStackArgs != 0 && ctx != nil && ctx.ArgStack != nil {
			stack = ctx.ArgStack
			args = stack.push(len(n.Args))
		} else if plan&planHostArgs != 0 && hostArgsOnStack(n, ctx) {
			return n.evalHostCall(ctx)
		}
	}
	if stack == nil {
		args = make([]Object, len(n.Args))
	}
	for i, a := range n.Args {
		if fuse&(1<<i) != 0 {
			// (In its own function: the plain argument loop here is the
			// hottest path of every call, and the variables of the fused
			// case in this frame cost it spills — cachegrind showed 8 %
			// more instructions in evalFunc on a workload with no fused
			// path at all.)
			v, err := n.evalFusedArg(i, a, ctx, bc)
			if err != nil {
				if stack != nil {
					stack.pop(len(n.Args))
				}
				return nil, err
			}
			args[i] = v
			continue
		}
		v, err := evalExpr(a, ctx)
		if err != nil {
			if stack != nil {
				stack.pop(len(n.Args))
			}
			return nil, err
		}
		args[i] = v
	}
	var v Object
	var err error
	if sig := n.sig.Load(); n.Prefix == "" && sig != nil && sig != &noFnSig {
		// A call with no prefix of a catalogued fn: function: exactly what
		// dispatchFunc does for it (callBuiltin — the check, then the
		// implementation), without the prefix handling and the catalogue
		// lookup repeated on every call. The signature was looked up when
		// the call was planned (fnSig), and never changes. The arguments
		// are first tested against their parameters in place (argsPass:
		// the test checkSig's convert makes first for each); checkSig
		// runs only for a call one of whose arguments did not pass, or
		// whose arity has no form — the rare call that converts an
		// argument or reports an error, decided as before. A literal
		// argument whose value passed when the call was planned (n.pass)
		// is not tested again. (A fused argument's converted value would
		// pass too, but reporting that from evalFusedArg — a result more,
		// a word carried across the loop — cost every call more than the
		// test it saved: sort read 0.25 % more.) Under 1.0 compatibility
		// checkSig has rules of its own (compat10), for an argument that
		// does not pass.
		if f := sig.form(len(n.Args)); f == nil || !(f.allSkip || len(args) == 0 || bc && f.self10 || f.argsPass(args, n.pass.Load())) {
			args, err = checkSig(sig, nsFn, n.Local, args, ctx)
		}
		if err == nil {
			if slot == nil || !sig.str {
				v, err = sig.fn(ctx, args)
			} else {
				v, err = sig.callToSlot(ctx, args, slot)
			}
		}
	} else if slot != nil && n.Prefix == "" && n.Local == "regex-group" {
		ctx.ArgStack.out = slot // (it evaluates nothing before it takes the slot)
		v, err = dispatchFunc("", n.Local, args, ctx)
		ctx.ArgStack.out = nil
	} else {
		v, err = dispatchFunc(n.Prefix, n.Local, args, ctx)
	}
	if stack != nil {
		stack.pop(len(n.Args))
	}
	return v, err
}

// evalFusedArg evaluates argument i of the call, a path written for an
// atomic parameter (planFuseArgs), to its node set and converts it to the
// declared type as evalFunc's doc comment says. A single predicate-free
// step is built in the stack's scratch array (evalStepScratch, FuncCall.
// scratch): converted or taken as the bare node, the set is dropped right
// here; passed on as a set, it is detached first.
func (n *FuncCall) evalFusedArg(i int, a Expr, ctx *Context, bc bool) (Object, error) {
	if f, ok := a.(*FuncCall); ok { // (nested)
		s := ctx.ArgStack
		if s == nil {
			return evalExpr(a, ctx)
		}
		return f.evalToSlot(ctx, s.textSlot(len(s.buf)-len(n.Args)+i))
	}
	p := n.form.Load().spec(i)
	var ns NodeSet
	var v Object
	var err error
	inBuf := false
	done := false // evaluated already
	if ctx.ArgStack != nil && n.scratch.Load()&(1<<i) != 0 {
		if st := unionStep(a); st != nil {
			ns, inBuf, err = evalStepScratch(st, ctx, ctx.ArgStack.nodes)
			if inBuf && err == nil {
				keepScratch(ctx, ns)
			}
			done = inBuf
		} else if _, self := a.(*ContextItemExpr); self {
			return p.fusedSelf(a, ctx, bc)
		} else {
			// A path of several steps (scratchPath): its last step's set
			// is built in the scratch array the same way.
			ns, v, inBuf, err = evalPathCountedInto(a.(*PathExpr), ctx, &ctx.ArgStack.nodes, 0)
			done = true
		}
	}
	if !done {
		if _, self := a.(*ContextItemExpr); self {
			return evalExpr(a, ctx)
		}
		ns, v, _, err = evalNodes(a, ctx)
	}
	if err != nil {
		return nil, err
	}
	if v != nil {
		return v, nil
	}
	if !bc {
		if c, ok := p.convertNodes(ns, ctx); ok {
			return c, nil
		}
	}
	if len(ns) == 1 && p.stringy && plainNode(ns[0]) && ns[0].RealItem() == nil {
		// A string parameter takes one plain node as it is: the bare node,
		// which boxes without allocating, where the set around it would
		// allocate. The argument check accepts it (argSpec.fast),
		// ToString/ToBool/ToNumber, Items, Atomize and the item helpers
		// read it as the one-node set, and an implementation that tests
		// for a NodeSet handles the node (fnStringJoin, XSLT's key()).
		// (As a string only where the parameter is one: anyAtomicType
		// tells it from the node's untyped value.)
		if p.atom == XSstring && longText(ns[0]) {
			return ctx.ArgStack.textOf(ns[0]), nil
		}
		return ns[0], nil
	}
	if inBuf {
		return detached(ns), nil
	}
	return ns, nil
}

// fusedSelf is evalFusedArg for the argument "." and a context with a stack
// (written out: a third way into evalFusedArg cost the others a sixth).
func (p *argSpec) fusedSelf(a Expr, ctx *Context, bc bool) (Object, error) {
	ns := selfScratch(ctx)
	if ns == nil {
		return evalExpr(a, ctx) // an atomic item, or none
	}
	if !bc {
		if c, ok := p.convertNodes(ns, ctx); ok {
			return c, nil
		}
	}
	if p.stringy && plainNode(ns[0]) && ns[0].RealItem() == nil {
		if p.atom == XSstring && longText(ns[0]) {
			return ctx.ArgStack.textOf(ns[0]), nil
		}
		return ns[0], nil
	}
	return detached(ns), nil
}

// evalBareArgCall is the call of a bareArgCall (planBareArg) when the
// context is the plain one: the path's set is built in the stack's scratch
// array, one plain node passed as the bare node and any other result as a
// detached set, with the argument slice on the stack too — fn:string
// (argStackSafe) and the constructors read it during the call only
// (CallConstructor and castInContext take the Object). ok is false, and
// nothing has been evaluated, when the step's fast path steps aside.
func (n *FuncCall) evalBareArgCall(ctx *Context, slot *Atomic) (Object, bool, error) {
	if ctx == nil || ctx.ArgStack == nil {
		return nil, false, nil
	}
	var ns NodeSet
	if st := unionStep(n.Args[0]); st != nil {
		var ok bool
		var err error
		ns, ok, err = evalStepScratch(st, ctx, ctx.ArgStack.nodes)
		if !ok {
			return nil, false, nil
		}
		if err != nil {
			return nil, true, err
		}
		keepScratch(ctx, ns)
	} else if _, self := n.Args[0].(*ContextItemExpr); self {
		if ns = selfScratch(ctx); ns == nil {
			return nil, false, nil
		}
	} else {
		// A path of several steps (scratchPath): a postfix value or a
		// pattern top leaves the call to the plain path.
		var v Object
		var inBuf bool
		var err error
		if ns, v, inBuf, err = evalPathCountedInto(n.Args[0].(*PathExpr), ctx, &ctx.ArgStack.nodes, 0); err != nil {
			return nil, true, err
		}
		if !inBuf {
			if v == nil {
				v = ns
			}
			args := ctx.ArgStack.push(1)
			args[0] = v
			v, err = dispatchFunc(n.Prefix, n.Local, args, ctx)
			ctx.ArgStack.pop(1)
			return v, true, err
		}
	}
	args := ctx.ArgStack.push(1)
	if len(ns) == 1 && plainNode(ns[0]) && ns[0].RealItem() == nil {
		args[0] = ns[0]
	} else {
		args[0] = detached(ns)
	}
	ctx.ArgStack.out = slot // (nil for a constructor: only a string function is given one)
	v, err := dispatchFunc(n.Prefix, n.Local, args, ctx)
	ctx.ArgStack.out = nil
	ctx.ArgStack.pop(1)
	return v, true, err
}

// hostArgsOnStack reports a prefixed call (planHostArgs: written with none
// of the conventional prefixes) whose arguments may live on the Context's
// ArgStack: the prefix resolves to a namespace that is none of
// the standard function namespaces or the schema namespace, so dispatchFunc
// takes the call to the host's resolver (Context.Funcs), and the one host
// that gives its contexts a stack is the XSLT engine, whose resolver reads
// the arguments of a stylesheet function during the call only — it binds
// their VALUES to the parameters and keys a memo by them (callUserFunc),
// and the constructor function of an imported type atomizes its one
// argument. A braced EQName arrives as the URI itself, which resolves as
// no prefix, and keeps its heap slice.
func hostArgsOnStack(n *FuncCall, ctx *Context) bool {
	if ctx == nil || ctx.ArgStack == nil || ctx.Funcs == nil || ctx.NS == nil {
		return false
	}
	uri, ok := ctx.NS.ResolveNS(n.Prefix)
	if !ok || uri == "" {
		return false
	}
	switch uri {
	case nsFn, nsMath, nsMap, nsArray, nsXS:
		return false
	}
	return true
}

// argStackSafe lists the fn: built-ins whose implementations read their
// argument slice during the call only — through arg, len, the argument
// helpers and the conversion check, which copies the slice before changing a
// value — and never keep it, a sub-slice of it, or a closure over it: their
// arguments may live on the Context's ArgStack (planStackArgs). A function is
// added here only after reading its implementation (and the helpers it hands
// the slice to); one that returns Sequence(a), wraps a in an array or map, or
// builds a function item over it never qualifies.
var argStackSafe = map[string]bool{
	"concat": true, "contains": true, "starts-with": true, "ends-with": true,
	"substring": true, "substring-before": true, "substring-after": true,
	"string-length": true, "normalize-space": true, "translate": true,
	"upper-case": true, "lower-case": true, "matches": true, "replace": true,
	"string-join": true, "tokenize": true, "compare": true,
	"string-to-codepoints": true, "codepoints-to-string": true,
	"string": true, "number": true, "data": true,
	"sum": true, "avg": true, "min": true, "max": true,
	"floor": true, "ceiling": true, "round": true, "abs": true,
	"format-number": true, "format-integer": true,
	"format-date": true, "format-dateTime": true, "format-time": true,
	"year-from-date": true, "month-from-date": true, "day-from-date": true,
	"year-from-dateTime": true, "month-from-dateTime": true, "day-from-dateTime": true,
	"hours-from-dateTime": true, "minutes-from-dateTime": true, "seconds-from-dateTime": true,
	"hours-from-time": true, "minutes-from-time": true, "seconds-from-time": true,
	"local-name": true, "name": true, "namespace-uri": true, "generate-id": true,
	"position": true, "last": true,
	"root": true, "base-uri": true, "document-uri": true, "path": true, "node-name": true, "has-children": true,
}

// argStackSafeOf is argStackSafe for the functions of map: and array:, by the usual prefix;
// all of math: are.
var argStackSafeOf = map[string]bool{
	"map:get": true, "map:contains": true, "map:size": true, "map:keys": true, "map:put": true,
	"map:remove": true, "map:entry": true, "map:merge": true,
	"array:size": true, "array:get": true, "array:append": true, "array:flatten": true, "array:join": true,
	"array:put": true, "array:head": true, "array:tail": true, "array:subarray": true, "array:remove": true,
	"array:insert-before": true, "array:reverse": true,
}

// The bits of FuncCall.plan.
const (
	planDecided   uint32 = 1 << iota // the plan has been computed
	planSetFunc                      // fusedSetFunc answers the call
	planFuseArgs                     // some argument bit is set
	planStackArgs                    // the arguments may live on the Context's ArgStack (argStackSafe)
	planHostArgs                     // a prefixed call outside the conventional prefixes: the arguments live on the stack when the prefix resolves to a host namespace (hostArgsOnStack)
	planKeyCall                      // key() of two arguments (evalKeyCall)
	planBareArg                      // the one argument is a one-step path passed as its bare node (bareArgCall)
	planMemoCall                     // a call whose result may be remembered (evalMemoCall)
	planJoin                         // string-join of parts evaluated one by one (evalJoin), with planMemoCall of a path (joinSet)
	planMade                         // an atomic type's constructor called with a literal (evalMade)
	// bit planArgShift+i: argument i is a path for an atomic parameter.
	planArgShift = 10
	planMaxArgs  = 32 - planArgShift
)

// fnPlan decides, once per call node, what evalFunc can do for a call of a
// catalogued fn: built-in — one written with no prefix (the only kind the
// plan is kept for: an fn prefix may be bound to the XML Schema namespace
// by the context, so such a call is planned afresh each time) — without
// boxing an argument: answer it as a node-set test (planSetFunc), or
// evaluate the arguments that are paths written for atomic parameters to
// their node sets (planFuseArgs, one bit per argument; the form is kept in
// n.form). The plan is planDecided alone for a call that can do neither.
func (n *FuncCall) fnPlan(ctx *Context) (plan uint32) {
	plan = planDecided
	if n.Prefix != "" && n.Prefix != "fn" {
		// A call written with the xs prefix names a constructor whatever the
		// prefix is bound to (dispatchFunc), so its plan is kept.
		if n.Prefix == "xs" && n.bareArgCall() {
			plan |= planBareArg
		} else if n.Prefix == "xs" && n.madeOfLiteral() {
			plan |= planMade
		}
		switch n.Prefix {
		case "map", "array", "math":
			// (Bound to another namespace, the arguments go to a function of the
			// host, which reads them during the call only: hostArgsOnStack.)
			if len(n.Args) > 0 && (n.Prefix == "math" || argStackSafeOf[n.Prefix+":"+n.Local]) {
				plan |= planStackArgs
			}
		case "xs":
			// The conventional prefixes, as written: bound to their own
			// namespaces, the resolution would say no; bound to another,
			// the call keeps its heap slice. (Deciding this per call cost
			// iterate-map's map: calls 0.8 %.)
		default:
			if len(n.Args) > 0 {
				plan |= planHostArgs
			}
		}
		n.plan.Store(plan)
		return plan
	}
	sig := n.fnSig(ctx)
	if sig == nil {
		if n.Prefix == "" {
			if n.Local == "key" && len(n.Args) == 2 {
				plan |= planKeyCall
			} else if n.Local == "regex-group" && len(n.Args) == 1 {
				plan |= planStackArgs // XSLT's; it reads the number and that is all
			}
			n.plan.Store(plan)
		}
		return plan
	}
	if len(n.Args) == 1 && isSetFunc(n.Local) {
		plan |= planSetFunc
	} else if n.Prefix == "" && n.bareArgCall() {
		plan |= planBareArg
	} else if f := sig.form(len(n.Args)); f != nil && len(n.Args) <= planMaxArgs {
		if len(n.Args) > 0 && argStackSafe[n.Local] {
			plan |= planStackArgs
		}
		if n.memoCall(ctx) {
			plan |= planMemoCall
		}
		if n.joinCall() {
			plan |= planJoin
			if _, isPath := n.Args[0].(*PathExpr); !isPath {
				plan &^= planMemoCall
			}
		}
		var scratch, pass uint32
		for i, a := range n.Args {
			_, isPath := a.(*PathExpr)
			_, self := a.(*ContextItemExpr)
			if isPath || self {
				if p := f.spec(i); p != nil && p.kind == akAtomic {
					plan |= planFuseArgs | 1<<(planArgShift+i)
					if self || unionStep(a) != nil || scratchPath(a) != nil {
						scratch |= 1 << i
					}
				}
			} else if plan&planStackArgs != 0 && n.nested(a, f.spec(i)) {
				plan |= planFuseArgs | 1<<(planArgShift+i)
			} else if lit, isLit := a.(*LiteralExpr); isLit {
				// A literal evaluates to its one value: tested now, as
				// argsPass would test it on every call.
				if p := f.spec(i); p == nil || p.skip || p.fast(lit.Val) {
					pass |= 1 << i
				}
			}
		}
		if plan&planFuseArgs != 0 {
			n.form.Store(f)
			n.scratch.Store(scratch)
		}
		n.pass.Store(pass)
	}
	if n.Prefix == "" {
		n.plan.Store(plan)
	}
	return plan
}

// bareArgCall reports a call of fn:string, or of an atomic type's xs:
// constructor, whose one argument is a path (unionStep, scratchPath) or
// ".": evalFunc
// builds the path's set in the scratch array and passes one plain node as
// the bare node — fn:string reads its item()? argument through the item
// helpers and the constructors through itemCount/itemAt/Atomize, all of
// which read a bare node as the one-node set — and any other result as a
// detached set, as before. (An extension function named with the xs prefix
// is never reached: dispatchFunc takes every xs: call to the constructors.)
func (n *FuncCall) bareArgCall() bool {
	if len(n.Args) != 1 {
		return false
	}
	if _, self := n.Args[0].(*ContextItemExpr); !self && unionStep(n.Args[0]) == nil && scratchPath(n.Args[0]) == nil {
		return false
	}
	if n.Prefix == "xs" {
		_, isType := AtomTypeByName(n.Local)
		return isType
	}
	return n.Local == "string"
}

// madeOfLiteral reports a constructor call such as xs:date('2024-12-31'): the
// one argument is a literal, and the value the same whenever it is asked for.
// (A QName would depend on the namespaces in scope.)
func (n *FuncCall) madeOfLiteral() bool {
	if len(n.Args) != 1 || n.Local == "QName" {
		return false
	}
	_, isLit := n.Args[0].(*LiteralExpr)
	_, isType := constructorType(n.Local)
	return isLit && isType
}

// evalMade is a call of madeOfLiteral, made once and shared by every run, like
// the literal itself: an *Atomic is never changed. An error is not kept. The
// lexical rules of XSD 1.0 for a few types are a host's choice per run, whose
// values are made each time.
func (n *FuncCall) evalMade(ctx *Context) (Object, error) {
	if a := n.made.Load(); a != nil {
		return a, nil
	}
	v, err := dispatchFunc(n.Prefix, n.Local, []Object{n.Args[0].(*LiteralExpr).Val}, ctx)
	if a, ok := v.(*Atomic); ok && err == nil {
		n.made.Store(a)
	}
	return v, err
}

// noFnSig marks a FuncCall looked up in the fn: catalogue without result.
var noFnSig builtinSig

// fnSig returns the catalogued, implemented fn: signature of a call written
// with no prefix or the fn prefix — dispatchFunc takes both to the fn:
// catalogue unconditionally, except an fn prefix bound to the XML Schema
// namespace, which names the constructors — or nil.
func (n *FuncCall) fnSig(ctx *Context) *builtinSig {
	if n.Prefix == "fn" && ctx != nil && ctx.NS != nil {
		if uri, ok := ctx.NS.ResolveNS("fn"); ok && uri == "http://www.w3.org/2001/XMLSchema" {
			return nil
		}
	}
	if s := n.sig.Load(); s != nil {
		if s == &noFnSig {
			return nil
		}
		return s
	}
	ensureCatalog()
	s := sigFn[n.Local]
	if s == nil || s.fn == nil {
		n.sig.Store(&noFnSig)
		return nil
	}
	n.sig.Store(s)
	return s
}

// isSetFunc reports whether local is one of the fn: functions of one
// argument fusedSetFunc answers.
func isSetFunc(local string) bool {
	switch local {
	case "count", "exists", "empty", "boolean", "not":
		return true
	}
	return false
}

// countsBy sets s.counting to the plan of the lookup that e's value is, when
// that can say how many nodes it finds without finding them.
func (s *ArgStack) countsBy(e Expr) bool {
	var p *lookupPlan
	switch e := e.(type) {
	case *PathExpr:
		if e.memo.use.Load()&^memoPrefix != memoLookup {
			return false
		}
		if p = e.memo.look.Load(); p != nil && p.at != len(e.Steps)-1 {
			return false
		}
	case *FilterExpr:
		p = e.look.Load()
	}
	if p == nil || !p.countable() {
		return false
	}
	s.counting = p
	return true
}

// fusedSetFunc answers fn:count, exists, empty, boolean and not of the
// argument e when that evaluates to a node set — unboxed for a path, or as
// a NodeSet value — as the implementations do (count counts the items of
// the set, which it did through a copy of them as a slice; the others take
// its effective boolean value). Any other value takes the ordinary call.
func fusedSetFunc(prefix, local string, e Expr, ctx *Context) (Object, error) {
	var ns NodeSet
	var v Object
	var err error
	isPath := false
	// Only fn:count reads more of the set than whether it is empty.
	lim := pathExists
	if local == "count" {
		lim = 0
		if p, ok := e.(*PathExpr); ok && p.memo.use.Load() == memoRuns && ctx != nil && ctx.ArgStack != nil {
			if n, ok := ctx.ArgStack.countPreceding(p, ctx); ok {
				return NewInteger(int64(n)), nil
			}
		}
	}
	counting := ctx != nil && ctx.ArgStack != nil && len(ctx.ArgStack.lookups) > 0 && ctx.ArgStack.countsBy(e)
	// A single predicate-free step is built in the stack's scratch array:
	// the set is only counted or tested here.
	if ctx != nil && ctx.ArgStack != nil {
		if st := unionStep(e); st != nil {
			ns, isPath, err = evalStepScratch(st, ctx, ctx.ArgStack.nodes)
			if isPath && err == nil {
				keepScratch(ctx, ns)
			}
		} else if sp := scratchPath(e); sp != nil {
			// A path of several steps: its last step's set in the scratch
			// array too (a postfix value comes back as v).
			ns, v, _, err = evalPathCountedInto(sp, ctx, &ctx.ArgStack.nodes, lim)
			isPath = true
		}
	}
	if !isPath {
		if p, ok := e.(*PathExpr); ok && ctx != nil {
			ns, v, _, err = evalPathCountedInto(p, ctx, nil, lim)
			isPath = true
		}
	}
	if !isPath {
		v, err = evalExpr(e, ctx)
	}
	if counting {
		ctx.ArgStack.counting = nil
	}
	if err != nil {
		return nil, err
	}
	if !isPath || v != nil {
		set, isSet := v.(NodeSet)
		if !isSet {
			if b, ok := v.(bool); ok && (local == "not" || local == "boolean") {
				return b != (local == "not"), nil
			}
			switch v.(type) {
			case Sequence, *Atomic: // (only counted: the call would look at every item)
				switch local {
				case "count":
					return NewInteger(int64(itemCount(v))), nil
				case "exists":
					return itemCount(v) > 0, nil
				case "empty":
					return itemCount(v) == 0, nil
				}
			}
			return dispatchFunc(prefix, local, []Object{v}, ctx)
		}
		ns = set
	}
	switch local {
	case "count":
		return NewInteger(int64(len(ns))), nil
	case "exists":
		return len(ns) > 0, nil
	case "empty":
		return len(ns) == 0, nil
	}
	b, err := nodeSetEBV(ns)
	if err != nil {
		return nil, err
	}
	if local == "not" {
		b = !b
	}
	return b, nil
}

// dispatchFunc resolves and invokes a function by (prefix, local) with already
// evaluated arguments. Resolution order: type constructors (xs:), core fn:,
// math:, map:, array:, then the host FuncResolver (XSLT extension functions).
func dispatchFunc(prefix, local string, args []Object, ctx *Context) (Object, error) {
	// A prefix is resolved once (the host's resolver walks the stylesheet
	// element's ancestors for it) and read for both of the following.
	//
	// A non-lexical prefix that RESOLVES to the XMLSchema namespace names the
	// same constructors as the conventional "xs" (assert024's xsd:QName).
	//
	// A prefix bound to one of the standard function namespaces names exactly
	// the same functions as the conventional prefix, however it is spelled
	// (evaluate-004 binds "xfn" to the F&O namespace and calls xfn:tokenize).
	// ONLY the switch below is canonicalized: the host resolver at the bottom
	// must still see the prefix as written, since it resolves that prefix in
	// the stylesheet's own namespace scope.
	sw := prefix
	if prefix != "" && ctx != nil && ctx.NS != nil {
		uri, ok := ctx.NS.ResolveNS(prefix)
		if ok && prefix != "xs" && uri == "http://www.w3.org/2001/XMLSchema" {
			prefix, sw = "xs", "xs"
			// The switch below goes by what "xs" itself is bound to, as
			// it did when the two were separate lookups.
			uri, ok = ctx.NS.ResolveNS("xs")
		}
		if ok && sw != "fn" {
			switch uri {
			case nsFn:
				sw = "fn"
			case nsMath:
				sw = "math"
			case nsMap:
				sw = "map"
			case nsArray:
				sw = "array"
			}
		}
	}
	switch sw {
	case "xs":
		// Atomic-type constructors take exactly one argument.
		if _, isType := constructorType(local); isType || local == "QName" {
			if len(args) != 1 {
				return nil, fmt.Errorf("err:XPST0017: xs:%s() requires exactly one argument", local)
			}
		}
		if len(args) == 1 {
			if n := itemCount(args[0]); n > 1 {
				if _, isType := constructorType(local); isType || local == "QName" {
					if ctx != nil && ctx.BC10 { // the first item, as compat10 takes it
						return dispatchFunc(prefix, local, []Object{FromItems([]Item{itemAt(args[0], 0)})}, ctx)
					}
					return nil, fmt.Errorf("err:XPTY0004: %s() requires a single atomic value, got %d items", local, n)
				}
			}
		}
		if local == "QName" {
			return constructQName(ctx, firstArgOrEmpty(args))
		}
		// These have rules of the context: the version of XSD (+INF, years of
		// zeros), and the form of a URI, which the shared CastTo leaves alone.
		if t, ok := AtomTypeByName(local); ok && (t == XSdouble || t == XSfloat || t == XSgYear || t == XSgYearMonth || t == XSanyURI) {
			items, err := Atomize(firstArgOrEmpty(args))
			if err != nil {
				return nil, err
			}
			switch len(items) {
			case 0:
				return emptySeq, nil
			case 1:
				return castInContext(items[0], t, ctx)
			}
			return nil, fmt.Errorf("err:XPTY0004: %s() requires a single atomic value, got %d items", local, len(items))
		}
		if v, ok, err := CallConstructor(local, firstArgOrEmpty(args)); ok {
			return v, err
		}
		if v, ok, err := callListConstructor(local, args); ok {
			return v, err
		}
	case "", "fn":
		ensureCatalog()
		if v, ok, err := callBuiltin(sigFn, nsFn, local, args, ctx); ok {
			return v, err
		}
	case "math":
		ensureCatalog()
		if v, ok, err := callBuiltin(sigMath, nsMath, local, args, ctx); ok {
			return v, err
		}
	case "map":
		ensureCatalog()
		if v, ok, err := callBuiltin(sigMap, nsMap, local, args, ctx); ok {
			return v, err
		}
	case "array":
		ensureCatalog()
		if v, ok, err := callBuiltin(sigArray, nsArray, local, args, ctx); ok {
			return v, err
		}
	}
	if ctx.Funcs != nil {
		v, ok, err := ctx.Funcs.ResolveFunc(prefix, local, args, ctx)
		if err != nil {
			return nil, err
		}
		if ok {
			return v, nil
		}
	}
	// The CONSTRUCTOR FUNCTION of an imported simple type. XPath 3.1 §3.14.4
	// puts one in the static context for every atomic type in the in-scope
	// schema types, so a stylesheet that imports a schema can write
	// my:hatsize('small') exactly as it writes xs:integer('3')
	// (import-schema-166/167/…, notation-0001..0004).
	//
	// Tried AFTER the host resolver, so a stylesheet function declared with
	// the same name still wins: a user-written xsl:function is the more
	// specific thing, and type-functions-0503 makes such a clash an error
	// rather than a silent shadowing in the other direction.
	if v, ok, err := schemaTypeConstructor(prefix, local, args, ctx); ok {
		return v, err
	}
	return nil, unknownFunction(prefix, local, ctx)
}

// unknownFunction is the error of a call that nothing answers.
func unknownFunction(prefix, local string, ctx *Context) error {
	if ctx.NS != nil && xmltree.IsNCName(prefix) { // else a URI (Q{uri}name)
		if _, ok := ctx.NS.ResolveNS(prefix); !ok {
			return fmt.Errorf("err:XPST0081: prefix %q of %s() has no namespace binding", prefix, qn(prefix, local))
		}
	}
	if ctx.BC10 && prefix != "" {
		// XSLT 3.0 §3.9.1: with 1.0 behaviour such a call is an error only when
		// it is evaluated, and has a code of its own.
		return fmt.Errorf("err:XTDE1425: extension function %s() is not available", qn(prefix, local))
	}
	return fmt.Errorf("err:XPST0017: unknown function %s()", qn(prefix, local))
}

// schemaTypeConstructor implements the constructor function of a user-defined
// simple type. ok is false when the name resolves to no imported simple type,
// in which case the caller keeps its own "unknown function" answer.
func schemaTypeConstructor(prefix, local string, args []Object, ctx *Context) (Object, bool, error) {
	sn := schemaLookupOf(ctx)
	if sn == nil {
		return nil, false, nil
	}
	lex := local
	switch {
	case prefix == "Q{}":
		lex = "Q{}" + local
	case prefix != "" && !xmltree.IsNCName(prefix): // Q{uri}local, see bracedPrefixForURI
		lex = "Q{" + prefix + "}" + local
	case prefix != "":
		lex = prefix + ":" + local
	}
	t, ok := sn.LookupSchemaType(lex)
	if !ok || t.Complex || t.Namespace == nsXS {
		return nil, false, nil
	}
	if len(args) != 1 {
		return nil, true, fmt.Errorf("err:XPST0017: %s() requires exactly one argument", qn(prefix, local))
	}
	items, err := Atomize(args[0])
	if err != nil {
		return nil, true, err
	}
	switch len(items) {
	case 0:
		// Every constructor's signature is ($arg as xs:anyAtomicType?) — the
		// empty sequence in, the empty sequence out.
		return emptySeq, true, nil
	case 1:
	default:
		return nil, true, fmt.Errorf("err:XPTY0004: %s() requires a single atomic value, got %d items",
			qn(prefix, local), len(items))
	}
	v, err := castToNamedSchemaType(items[0], t, ctx)
	return v, true, err
}

// xsListItemType maps the three built-in XSD LIST types to their item type:
// xs:IDREFS / xs:NMTOKENS / xs:ENTITIES are constructor functions too
// (fn-function-lookup-523..528, function-literal-524..528).
func xsListItemType(local string) (AtomType, bool) {
	switch local {
	case "IDREFS":
		return XSidref, true
	case "NMTOKENS":
		return XSnmtoken, true
	case "ENTITIES":
		return XSentity, true
	}
	return 0, false
}

// callListConstructor implements the list-type constructors: the single
// argument's string value is split on XML whitespace and every token is cast
// to the item type; the list must not be empty (FORG0001).
func callListConstructor(local string, args []Object) (Object, bool, error) {
	itemT, ok := xsListItemType(local)
	if !ok {
		return nil, false, nil
	}
	if len(args) != 1 {
		return nil, true, fmt.Errorf("err:XPST0017: xs:%s() requires exactly one argument", local)
	}
	items, err := Atomize(args[0])
	if err != nil {
		return nil, true, err
	}
	if len(items) == 0 {
		return emptySeq, true, nil
	}
	if len(items) > 1 {
		return nil, true, fmt.Errorf("err:XPTY0004: xs:%s() requires a single atomic value", local)
	}
	v, err := castToXSList(items[0], itemT)
	if err != nil {
		return nil, true, err
	}
	return v, true, nil
}

// castToXSList casts one atomic value to a built-in XSD LIST type whose member
// type is itemT: the value's string form is split on XML whitespace and every
// token cast to itemT. A list must have at least one member, so a blank or
// empty value is FORG0001 (castable-007: ” and ' ' are NOT castable as
// xs:NMTOKENS, while ' a b c ' is).
func castToXSList(it Item, itemT AtomType) (Object, error) {
	if a, ok := it.(*Atomic); ok && !isStringType(a.T) && a.T != XSuntypedAtomic {
		// F&O 3.1 §19.3.6: only a string or an untyped value casts to a list.
		return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to a list type", a.T)
	}
	tokens := xmltree.Fields(itemString(it))
	if len(tokens) == 0 {
		return nil, fmt.Errorf("err:FORG0001: a list value needs at least one item")
	}
	out := make([]Item, 0, len(tokens))
	for _, tok := range tokens {
		v, err := CastTo(NewString(tok), itemT)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return FromItems(out), nil
}

// constructQName builds an xs:QName from a lexical string, resolving any prefix
// against the standard function-library prefixes and the in-scope namespaces.
func constructQName(ctx *Context, a Object) (Object, error) {
	items, err := Atomize(a)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return emptySeq, nil
	}
	at, ok := items[0].(*Atomic)
	if !ok {
		return nil, fmt.Errorf("err:XPTY0004: xs:QName expects an atomic value")
	}
	if at.T == XSqname {
		return at, nil
	}
	if at.T == XSnotation {
		return NewQName(at.qnv()), nil
	}
	if len(items) > 1 || !isStringType(at.T) && at.T != XSuntypedAtomic {
		return nil, fmt.Errorf("err:XPTY0004: cannot cast %s to xs:QName", at.T)
	}
	lex := xmltree.TrimSpace(at.Lexical())
	prefix, local, ok := qnValidLexical(lex)
	if !ok {
		return nil, fmt.Errorf("err:FORG0001: %q is not a valid lexical QName", lex)
	}
	space := ""
	if prefix != "" {
		if space, ok = ctx.prefixURI(prefix); !ok {
			return nil, fmt.Errorf("err:FONS0004: no namespace declared for prefix %q", prefix)
		}
	} else if ctx != nil {
		// An unprefixed lexical QName is in the default element/type
		// namespace (K2-SeqExprCast-201).
		space = ctx.DefaultElemNS
		if space == "" && ctx.NS != nil {
			space, _ = ctx.NS.ResolveNS("")
		}
	}
	return NewQName(xmltree.Name{Prefix: prefix, Local: local, Space: space}), nil
}

func firstArgOrEmpty(args []Object) Object {
	if len(args) > 0 {
		return args[0]
	}
	return emptySeq
}

type coreFunc func(ctx *Context, args []Object) (Object, error)

func arg(args []Object, i int) Object {
	if i < len(args) {
		return args[i]
	}
	return nil
}

// coreFuncs is the fn: function registry. It is a package-var literal so that
// init() functions in sibling files (fn_*.go) can safely register additional
// functions into it before any code runs.
var coreFuncs = func() map[string]coreFunc {
	return map[string]coreFunc{
		// node-set
		"last": func(c *Context, a []Object) (Object, error) {
			if c.NoFocus {
				return nil, fmt.Errorf("err:XPDY0002: fn:last with no focus")
			}
			return NewInteger(int64(c.Size)), nil
		},
		"position": func(c *Context, a []Object) (Object, error) {
			if c.NoFocus {
				return nil, fmt.Errorf("err:XPDY0002: fn:position with no focus")
			}
			return NewInteger(int64(c.Pos)), nil
		},
		"count": func(c *Context, a []Object) (Object, error) {
			return NewInteger(int64(len(Items(arg(a, 0))))), nil
		},
		"local-name": fnLocalName,
		"name":       fnName,
		"namespace-uri": func(c *Context, a []Object) (Object, error) {
			// A non-node argument/context is XPTY0004; the result is xs:anyURI
			// (fn-namespace-uri-3/16/26).
			n, err := firstNodeOrContextErr(c, a)
			if err != nil {
				return nil, err
			}
			if n == nil {
				return NewAnyURI(""), nil
			}
			return NewAnyURI(n.Space()), nil
		},
		"id":              fnID,
		"idref":           fnIdref,
		"element-with-id": fnElementWithID,
		"root":            fnRoot,

		// string
		"string":           fnString,
		"concat":           fnConcat,
		"starts-with":      fnStartsWith,
		"ends-with":        fnEndsWith,
		"contains":         fnContains,
		"substring":        fnSubstring,
		"substring-before": fnSubstringBefore,
		"substring-after":  fnSubstringAfter,
		"string-length":    fnStringLength,
		"normalize-space":  fnNormalizeSpace,
		"translate":        fnTranslate,
		// xs:string? arguments: upper-case(12) is XPTY0004 (for-each-902,
		// array-for-each-007).
		"upper-case": func(c *Context, a []Object) (Object, error) {
			s := stringParam(a, 0)
			return strResult(c, upperCaseFull(s)), nil
		},
		"lower-case": func(c *Context, a []Object) (Object, error) {
			s := stringParam(a, 0)
			return strResult(c, lowerCaseFull(s)), nil
		},
		"matches":     fnMatches,
		"replace":     fnReplace,
		"string-join": fnStringJoin,

		// sequence
		"exists": func(c *Context, a []Object) (Object, error) {
			if ns, ok := ToNodeSet(arg(a, 0)); ok {
				return len(ns) > 0, nil
			}
			return arg(a, 0) != nil, nil
		},
		"empty": func(c *Context, a []Object) (Object, error) {
			if ns, ok := ToNodeSet(arg(a, 0)); ok {
				return len(ns) == 0, nil
			}
			return arg(a, 0) == nil, nil
		},
		"abs": fnAbsT,
		"tokenize": func(c *Context, a []Object) (Object, error) {
			input := ToString(arg(a, 0))
			if len(a) < 2 {
				// tokenize#1 splits on the four XML whitespace characters only
				// — a no-break space is content (fn-tokenize-51).
				return fieldsToSeq(input), nil
			}
			// fn:tokenize on a zero-length input returns the empty sequence
			// (not a single empty token, which is what re.Split would yield).
			if input == "" {
				return emptySeq, nil
			}
			flags := flagsArg(a, 2)
			if pat := ToString(a[1]); flags == "" && literalPattern(pat) {
				// A pattern of plain characters (",", "; ") matches only
				// itself, so splitting on the string is splitting on the
				// regular expression, without compiling or matching one.
				return splitToSeq(input, pat), nil
			}
			re, matchesEmpty, err := compileRegexEmpty(c, ToString(a[1]), flags)
			if err != nil {
				return nil, err
			}
			// A pattern that can match a zero-length string is an error for
			// fn:tokenize (fn-tokenize-1/36/37/38 — '.?', '^'/'$'/'^[\s]*$' m).
			if matchesEmpty {
				return nil, fmt.Errorf("err:FORX0003: the pattern matches a zero-length string")
			}
			if re.row != nil {
				if v := re.row.tokens(input); v != nil {
					return v, nil
				}
			}
			parts, err := re.Split(input)
			if err != nil {
				return nil, err
			}
			return stringsToSeq(parts), nil
		},
		"distinct-values": fnDistinctValues,
		"reverse":         fnReverse,
		"subsequence":     fnSubsequence,
		"index-of":        fnIndexOf,
		"head": func(c *Context, a []Object) (Object, error) {
			src := arg(a, 0)
			if itemCount(src) == 0 {
				return emptySeq, nil
			}
			return itemRange(c, src, 0, 1), nil
		},
		"tail": func(c *Context, a []Object) (Object, error) {
			src := arg(a, 0)
			n := itemCount(src)
			if n <= 1 {
				return emptySeq, nil
			}
			return itemRange(c, src, 1, n), nil
		},
		"min": func(c *Context, a []Object) (Object, error) { return fnMinMax(c, "min", a) },
		"max": func(c *Context, a []Object) (Object, error) { return fnMinMax(c, "max", a) },
		"avg": func(c *Context, a []Object) (Object, error) {
			if ns, isNodes := arg(a, 0).(NodeSet); isNodes && c != nil && c.ArgStack != nil && c.ArgStack.runs != nil {
				if sum, ok := c.ArgStack.runningSum(ns); ok {
					return NewDouble(sum / float64(len(ns))), nil
				}
			}
			return aggregate(arg(a, 0), "avg", nil, nil)
		},

		// higher-order functions
		"for-each":      fnForEach,
		"filter":        fnFilter,
		"fold-left":     fnFoldLeft,
		"fold-right":    fnFoldRight,
		"for-each-pair": fnForEachPair,
		"sort":          fnSort,

		// boolean
		"boolean": func(c *Context, a []Object) (Object, error) { return EffectiveBoolErr(arg(a, 0)) },
		"not": func(c *Context, a []Object) (Object, error) {
			b, err := EffectiveBoolErr(arg(a, 0))
			if err != nil {
				return nil, err
			}
			return !b, nil
		},
		"true":  func(c *Context, a []Object) (Object, error) { return true, nil },
		"false": func(c *Context, a []Object) (Object, error) { return false, nil },
		"lang":  fnLang,

		// number
		"number":  fnNumber,
		"sum":     fnSum,
		"floor":   fnFloorT,
		"ceiling": fnCeilingT,
		"round":   fnRoundT,
	}
}()

func argOrContext(c *Context, a []Object) Object {
	if len(a) > 0 {
		return a[0]
	}
	if c.Node != nil {
		return c.Node
	}
	if c.CtxItem != nil {
		return FromItems([]Item{c.CtxItem})
	}
	return ""
}

// argOrContextErr is argOrContext for the functions whose omitted argument
// defaults to the context item: with no focus at all that is XPDY0002
// (fn-string-length-18, fn-number-3) instead of a silent "".
func argOrContextErr(c *Context, a []Object) (Object, error) {
	if len(a) == 0 && c.Node == nil && c.CtxItem == nil && c.NoFocus {
		return nil, fmt.Errorf("err:XPDY0002: the context item is absent")
	}
	return argOrContext(c, a), nil
}

// stringOrContextArg returns the string value of an optional xs:string?
// argument, or string(.) when it is omitted. A plural argument is XPTY0004
// (fn-string-length-19) and a function item cannot be atomized
// (fn-string-length-21).
//
// The two argument forms follow different rules, per fn:normalize-space's own
// F&O 3.1 definition: the ZERO-arg form implicitly takes string(.) (so ANY
// atomic type is fine — string() itself never fails on one), but the explicit
// one-arg form goes through the ordinary xs:string? function conversion
// rules, which only ever promote xs:anyURI or leave a string-family/
// xs:untypedAtomic value alone — an item of any OTHER atomic type (an
// xs:date, an xs:integer, …) matches no rule and is XPTY0004
// (fn-normalize-space-26, fn-string-length-25: normalize-space(.)/
// string-length(.) with the context item bound to a non-string atomic value).
func stringOrContextArg(c *Context, a []Object) (string, error) {
	o, err := argOrContextErr(c, a)
	if err != nil {
		return "", err
	}
	if len(a) == 0 {
		return contextString(o)
	}
	return stringParam(a, 0), nil
}

// contextString is string(.) for the context item o.
func contextString(o Object) (string, error) {
	switch firstItem(o).(type) {
	case *Map, *Array, *Function:
		return "", errors.New("err:FOTY0014: a map/array/function has no string value")
	}
	return ToString(o), nil
}

// plainStringArg is the string an xs:string argument of the common shapes
// converts to, without the atom toAtomic would build for it: a plain Go
// string (fn:tokenize's items, for one) is the single xs:string itself, and
// one plain node — the bare node a string parameter is handed, or a set of
// one — atomizes to the xs:untypedAtomic of its string value, which
// converts to that string. ok is false for every other argument.
func plainStringArg(o Object) (string, bool) {
	switch v := o.(type) {
	case string:
		return v, true
	case *xmltree.Node:
		if plainNode(v) && v.RealItem() == nil || v != nil && stringNode(v) {
			return v.StringValue(), true
		}
	case NodeSet:
		if len(v) == 1 && plainNode(v[0]) && v[0].RealItem() == nil {
			return v[0].StringValue(), true
		}
	}
	return "", false
}

// stringParam is the value of argument i of a parameter declared xs:string or
// xs:string?; an empty sequence and an omitted argument are "". The function
// conversion rules have been applied before the function runs (checkSig): the
// argument is one string-like atomic value or one node standing for its string
// value, and anything else was the XPTY0004 of the check.
func stringParam(a []Object, i int) string {
	o := arg(a, i)
	if s, ok := plainStringArg(o); ok {
		return s
	}
	if at, ok := o.(*Atomic); ok {
		return at.Lexical()
	}
	return ToString(o)
}

// fnNumber implements fn:number($arg as xs:anyAtomicType?) as xs:double: the
// argument (or the context item) is atomized and cast to xs:double; a value
// that cannot be cast — an empty sequence, an xs:anyURI or an xs:gYear as much
// as a non-numeric string — is NaN (K-NodeNumberFunc-13/15). The result is
// always an xs:double (fn-numberint1args-1: -2.147483648E9), a plural
// argument is XPTY0004 and an absent focus XPDY0002 (fn-number-3).
func fnNumber(c *Context, a []Object) (Object, error) {
	o, err := argOrContextErr(c, a)
	if err != nil {
		return nil, err
	}
	if s, ok := plainStringArg(o); ok { // (its cast, without the atoms and the slice)
		if f, ok := doubleOfLexical(s); ok {
			return NewDouble(f), nil
		}
		return NewDouble(math.NaN()), nil
	}
	items, err := Atomize(o)
	if err != nil {
		return nil, err
	}
	if len(items) > 1 {
		return nil, fmt.Errorf("err:XPTY0004: fn:number requires at most one item, got %d", len(items))
	}
	if len(items) == 1 {
		at, ok := items[0].(*Atomic)
		if ok && (at.IsNumeric() || at.T == XSboolean || at.T == XSuntypedAtomic || isStringType(at.T)) {
			if d, err := CastTo(at, XSdouble); err == nil {
				return d, nil
			}
		}
	}
	return NewDouble(math.NaN()), nil
}

// firstNodeOrContextErr is the STRICT form: an explicit non-node argument or
// a non-node context item is XPTY0004 ((1 to 100)[local-name()],
// K-NodeRootFunc-2); an absent focus is XPDY0002.
func firstNodeOrContextErr(c *Context, a []Object) (*xmltree.Node, error) {
	if len(a) > 0 {
		switch v := a[0].(type) {
		case *xmltree.Node:
			if v != nil && v.RealItem() == nil {
				return v, nil
			}
		case NodeSet:
			if len(v) == 0 {
				return nil, nil
			}
			if v[0] != nil && v[0].RealItem() == nil {
				return v[0], nil
			}
		}
		items := Items(a[0])
		if len(items) == 0 {
			return nil, nil
		}
		nd, ok := items[0].(*xmltree.Node)
		if !ok {
			return nil, fmt.Errorf("err:XPTY0004: a node is required")
		}
		return nd, nil
	}
	n := c.Node
	if n == nil {
		n, _ = c.CtxItem.(*xmltree.Node)
	}
	if n != nil && !n.SynthCtx() {
		return n, nil
	}
	if n != nil || c.CtxItem != nil {
		return nil, fmt.Errorf("err:XPTY0004: the context item is not a node")
	}
	if c.NoFocus {
		return nil, fmt.Errorf("err:XPDY0002: the context item is absent")
	}
	return nil, nil
}

func fnLocalName(c *Context, a []Object) (Object, error) {
	n, err := firstNodeOrContextErr(c, a)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return "", nil
	}
	return nameResult(c, n.NameRef, n.Local()), nil
}

func fnName(c *Context, a []Object) (Object, error) {
	n, err := firstNodeOrContextErr(c, a)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return "", nil
	}
	if n.Prefix() != "" {
		// Namespace fixup (XSLT §11.7 "Conflicting Namespace Prefixes") can
		// let a later xsl:namespace instruction rebind an element's own
		// name-derived prefix to a different URI (namespace-2615): the
		// element keeps its namespace, but that prefix string no longer
		// names it. Only trust the stored prefix when it is not itself
		// bound, in scope, to some OTHER URI — an unbound prefix is the
		// normal case for a constructed element with no explicit xmlns
		// node, and must still report its compile-time prefix.
		if uri, ok := n.LookupPrefix(n.Prefix()); ok && uri != n.Space() {
			// The first of the prefixes bound to its namespace in the order
			// of their names: a map's would differ from run to run. (An
			// element may do with the default one, an attribute may not.)
			best := ""
			for p, u := range n.InScopeNamespaces() {
				if u == n.Space() && p != "" && (best == "" || p < best) {
					best = p
				}
			}
			if best == "" {
				return strResult(c, n.Local()), nil
			}
			return strResult(c, best+":"+n.Local()), nil
		}
		if c.ArgStack == nil || n.Local() == "" {
			return strResult(c, n.Prefix()+":"+n.Local()), nil
		}
		if c.ArgStack.qnames == nil {
			c.ArgStack.qnames = new(xmltree.QNames)
		}
		return nameResult(c, n.NameRef, c.ArgStack.qnames.Of(n.NameRef)), nil
	}
	return nameResult(c, n.NameRef, n.Local()), nil
}

// literalPattern reports whether a regular expression is a non-empty string
// of ASCII letters, digits, spaces and punctuation that are not
// metacharacters (none of . [ ] ( ) { } * + ? ^ $ | \ and no '#' or '-'),
// so that it matches exactly itself, never the empty string, and is valid
// under every flag-free interpretation of the XSD regex grammar.
func literalPattern(p string) bool {
	if p == "" {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case c == ' ', c == ',', c == ';', c == ':', c == '_', c == '=', c == '/', c == '@', c == '!',
			c == '%', c == '&', c == '\'', c == '"', c == '<', c == '>', c == '~', c == '`':
		default:
			return false
		}
	}
	return true
}

func fnConcat(c *Context, a []Object) (Object, error) {
	// The parts are collected first so the result is built in one
	// allocation of its final size, not grown piece by piece.
	var buf [8]string
	parts := buf[:0]
	total := 0
	add := func(s string) {
		parts = append(parts, s)
		total += len(s)
	}
	for _, x := range a {
		// The usual arguments — a string, one plain node (as evalFunc hands
		// a string parameter its path argument), one atomic value — take
		// their string directly: itemCount is 1, itemAt is the value, which
		// is none of the kinds below, and ToString of it is this.
		switch v := x.(type) {
		case string:
			add(v)
			continue
		case *xmltree.Node:
			add(nodeStringValue(v))
			continue
		case *Atomic:
			add(v.Lexical())
			continue
		case NodeSet:
			if len(v) == 1 && v[0] != nil && v[0].RealItem() == nil {
				add(nodeStringValue(v[0]))
				continue
			}
		}
		// Each argument is xs:anyAtomicType?: a plural sequence is XPTY0004
		// (K2-ConcatFunc-1..3), a map or function item cannot be atomized
		// (fn-concat-18: FOTY0013), and an array atomizes to its members.
		// The argument check answers all of that; under 1.0 compatibility
		// it does not run (sigForm.self10): the first item counts, and an
		// array, a map or a function is answered here.
		n := itemCount(x)
		if n > 1 && c != nil && c.BC10 {
			x, n = FromItems([]Item{itemAt(x, 0)}), 1
		}
		if n == 1 {
			switch v := itemAt(x, 0).(type) {
			case *Array:
				atoms, err := Atomize(v)
				if err != nil {
					return nil, err
				}
				if len(atoms) > 1 {
					return nil, fmt.Errorf("err:XPTY0004: concat: argument atomizes to %d items", len(atoms))
				}
				if len(atoms) == 1 {
					add(itemString(atoms[0]))
				}
				continue
			case *Map, *Function:
				return nil, fmt.Errorf("err:FOTY0013: concat: cannot atomize a %T", v)
			}
		}
		add(ToString(x))
	}
	if len(parts) > 1 && len(parts[0]) >= growMinStr && c != nil {
		return c.ArgStack.appendString(parts[0], joinParts(parts[1:], total-len(parts[0]), "")), nil
	}
	return strResult(c, joinParts(parts, total, "")), nil
}

// joinParts concatenates parts, whose lengths add up to total, with sep
// between them, in one allocation.
func joinParts(parts []string, total int, sep string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	checkString(total)
	total += len(sep) * (len(parts) - 1)
	checkString(total)
	var b strings.Builder
	b.Grow(total)
	for i, p := range parts {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(p)
	}
	return b.String()
}

// The substring-matching functions take an optional third $collation argument
// (strMatcherArg / strMatcher in fn_collation.go); nil is the codepoint
// collation, i.e. plain string matching.

func fnStartsWith(c *Context, a []Object) (Object, error) {
	m, err := strMatcherArg(c, a, 2)
	if err != nil {
		return nil, err
	}
	s, sub := stringParam(a, 0), stringParam(a, 1)
	return m.hasPrefix(s, sub), nil
}

func fnEndsWith(c *Context, a []Object) (Object, error) {
	m, err := strMatcherArg(c, a, 2)
	if err != nil {
		return nil, err
	}
	s, sub := stringParam(a, 0), stringParam(a, 1)
	return m.hasSuffix(s, sub), nil
}

func fnContains(c *Context, a []Object) (Object, error) {
	m, err := strMatcherArg(c, a, 2)
	if err != nil {
		return nil, err
	}
	s, sub := stringParam(a, 0), stringParam(a, 1)
	_, _, ok := m.find(s, sub)
	return ok, nil
}

func fnSubstringBefore(c *Context, a []Object) (Object, error) {
	m, err := strMatcherArg(c, a, 2)
	if err != nil {
		return nil, err
	}
	s, sep := stringParam(a, 0), stringParam(a, 1)
	if i, _, ok := m.find(s, sep); ok {
		return strResult(c, s[:i]), nil
	}
	return "", nil
}

func fnSubstringAfter(c *Context, a []Object) (Object, error) {
	m, err := strMatcherArg(c, a, 2)
	if err != nil {
		return nil, err
	}
	s, sep := stringParam(a, 0), stringParam(a, 1)
	if _, j, ok := m.find(s, sep); ok {
		return strResult(c, s[j:]), nil
	}
	return "", nil
}

// fnSubstring implements substring() with 1-based rounding semantics, operating
// on runes (Unicode code points).
func fnSubstring(c *Context, a []Object) (Object, error) {
	str := ToString(arg(a, 0))
	start := roundHalfUp(ToNumber(arg(a, 1)))
	end := math.Inf(1)
	if len(a) >= 3 {
		end = start + roundHalfUp(ToNumber(arg(a, 2)))
	}
	if len(str) >= textIndexMin && c != nil {
		if x, at := c.ArgStack.textIndexOf(str); x != nil {
			if math.IsNaN(start) || math.IsNaN(end) {
				return "", nil
			}
			first := x.charAt(at)
			n := float64(x.charAt(at+len(str)) - first)
			lo := math.Min(math.Max(start, 1), n+1)
			hi := math.Min(math.Max(end, 1), n+1)
			if lo >= hi {
				return "", nil
			}
			return x.s[x.byteAt(first+int(lo)-1):x.byteAt(first+int(hi)-1)], nil
		}
	}
	if isASCII(str) {
		// Every character is one byte: the positions are byte offsets and
		// the result is a substring, not a rune slice decoded and encoded
		// again (the clamping below, unchanged).
		if math.IsNaN(start) || math.IsNaN(end) {
			return "", nil
		}
		n := float64(len(str))
		lo := math.Min(math.Max(start, 1), n+1)
		hi := math.Min(math.Max(end, 1), n+1)
		from, to := int(lo)-1, int(hi)-1
		if from >= to {
			return "", nil
		}
		return strResult(c, str[from:to]), nil
	}
	// F&O 3.1 §5.4.3: the characters at the 1-based positions p with
	// start <= p < end. A NaN bound (and -INF + INF) compares false with
	// every p, so nothing is selected. The bounds are clamped to the string
	// while still floating-point: converting NaN or a huge value to int is
	// platform-dependent in Go (0 on arm64, MinInt64 on amd64 — string-018
	// passed on one and failed on the other).
	if math.IsNaN(start) || math.IsNaN(end) {
		return "", nil
	}
	if utf8.ValidString(str) {
		// The result is a part of the string (see textIndexOf): no character past
		// it is looked at.
		if !(start < end) || end <= 1 {
			return "", nil
		}
		from, at := -1, 1.0
		for i := range str {
			if from < 0 && at >= start {
				from = i
			}
			if at >= end {
				if from < 0 || from == i {
					return "", nil
				}
				return strResult(c, str[from:i]), nil
			}
			at++
		}
		if from < 0 {
			return "", nil
		}
		return strResult(c, str[from:]), nil
	}
	s := []rune(str) // (every byte that is none becomes U+FFFD)
	n := float64(len(s))
	lo := math.Min(math.Max(start, 1), n+1)
	hi := math.Min(math.Max(end, 1), n+1)
	from, to := int(lo)-1, int(hi)-1
	if from >= to {
		return "", nil
	}
	return strResult(c, string(s[from:to])), nil
}

func fnStringLength(c *Context, a []Object) (Object, error) {
	s, err := stringOrContextArg(c, a)
	if err != nil {
		return nil, err
	}
	// The ASCII prefix is counted a word at a time (asciiPrefix) and the
	// rest by RuneCountInString, which counts an invalid byte as one
	// character, as the rune conversion decoded it to one U+FFFD.
	if len(s) >= textIndexMin && c != nil {
		if x, at := c.ArgStack.textIndexOf(s); x != nil {
			return NewInteger(int64(x.charAt(at+len(s)) - x.charAt(at))), nil
		}
	}
	n := asciiPrefix(s)
	return NewInteger(int64(n + utf8.RuneCountInString(s[n:]))), nil
}

func fnNormalizeSpace(c *Context, a []Object) (Object, error) {
	s, err := stringOrContextArg(c, a)
	if err != nil {
		return nil, err
	}
	return strResult(c, normalizeSpace(s)), nil
}

// NormalizeSpace is what fn:normalize-space makes of s.
func NormalizeSpace(s string) string { return normalizeSpace(s) }

// normalizeSpace is s with its runs of XML white space (xmltree.IsSpace: F&O
// 3.1 §5.4.5 names the production S, so a no-break space stays) made one space
// each and none at the ends, in one pass, returning s itself when it is
// already so and otherwise building the result once.
func normalizeSpace(s string) string {
	// Already normalized: no space at either end, and every whitespace is a
	// single ' ' between two non-space characters.
	clean, prevSpace := true, true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c > ' ' || !xmltree.IsSpace(c) {
			prevSpace = false
			continue
		}
		if c != ' ' || prevSpace {
			clean = false
			break
		}
		prevSpace = true
	}
	if clean && !prevSpace {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	pending := false // a word has been written and a separator is owed
	start := -1      // the current word's start, -1 between words
	flush := func(end int) {
		if start < 0 {
			return
		}
		if pending {
			b.WriteByte(' ')
		}
		b.WriteString(s[start:end])
		pending, start = true, -1
	}
	for i := 0; i < len(s); i++ {
		if xmltree.IsSpace(s[i]) {
			flush(i)
		} else if start < 0 {
			start = i
		}
	}
	flush(len(s))
	return b.String()
}

// translateTableMin is the length from which a table of the 128 characters is
// filled for fn:translate instead of searching the map string per character.
const translateTableMin = 128

// translateASCII is fn:translate for three strings of ASCII characters.
func translateASCII(s, from, to string) string {
	const drop = 0xFF
	var table [256]byte
	for i := range table {
		table[i] = byte(i)
	}
	for i := len(from) - 1; i >= 0; i-- { // the first occurrence counts
		if i < len(to) {
			table[from[i]] = to[i]
		} else {
			table[from[i]] = drop
		}
	}
	buf := make([]byte, len(s))
	n := 0
	for i := 0; i < len(s); i++ {
		ch := table[s[i]]
		if n < len(buf) {
			buf[n] = ch
		}
		if ch != drop {
			n++
		}
	}
	return unsafe.String(unsafe.SliceData(buf), n)
}

func fnTranslate(c *Context, a []Object) (Object, error) {
	s := stringParam(a, 0)
	fromS := stringParam(a, 1)
	toS := stringParam(a, 2)
	if isASCII(s) && isASCII(fromS) && isASCII(toS) {
		// Every character of the three strings is one byte: the map is
		// searched by byte, and the result built in one allocation, where
		// the general path below decodes the two map strings into rune
		// slices and grows a builder rune by rune. The result is the same:
		// the FIRST occurrence in the map string counts, a character with
		// no replacement is dropped.
		if len(s) >= translateTableMin {
			return translateASCII(s, fromS, toS), nil
		}
		var b strings.Builder
		b.Grow(len(s))
		for i := 0; i < len(s); i++ {
			ch := s[i]
			idx := strings.IndexByte(fromS, ch)
			if idx < 0 {
				b.WriteByte(ch)
			} else if idx < len(toS) {
				b.WriteByte(toS[idx])
			}
		}
		return strResult(c, b.String()), nil
	}
	from, to := []rune(fromS), []rune(toS)
	lookup := func(r rune) int { return indexRune(from, r) }
	if len(from) > 32 {
		// A long map string is searched once per input character: index it
		// (the FIRST occurrence of a repeated character is the one that
		// counts), or a translate over two 850,000-character strings is
		// quadratic (unicode90-*-030).
		pos := make(map[rune]int, len(from))
		for i := len(from) - 1; i >= 0; i-- {
			pos[from[i]] = i
		}
		lookup = func(r rune) int {
			if i, ok := pos[r]; ok {
				return i
			}
			return -1
		}
	}
	var b strings.Builder
	for _, r := range s {
		idx := lookup(r)
		if idx < 0 {
			b.WriteRune(r)
		} else if idx < len(to) {
			b.WriteRune(to[idx])
		}
	}
	return strResult(c, b.String()), nil
}

func indexRune(rs []rune, r rune) int {
	for i, x := range rs {
		if x == r {
			return i
		}
	}
	return -1
}

func fnSum(c *Context, a []Object) (Object, error) {
	if ns, isNodes := arg(a, 0).(NodeSet); isNodes && c != nil && c.ArgStack != nil && c.ArgStack.runs != nil {
		if sum, ok := c.ArgStack.runningSum(ns); ok {
			return NewDouble(sum), nil
		}
	}
	zero := arg(a, 1)
	if zero != nil && itemCount(arg(a, 0)) == 0 {
		// $zero is an xs:anyAtomicType: a node stands for its typed value.
		atoms, err := Atomize(zero)
		if err != nil {
			return nil, err
		}
		zero = FromItems(atoms)
	}
	return aggregate(arg(a, 0), "sum", zero, nil)
}

func roundHalfUp(f float64) float64 {
	if math.IsNaN(f) {
		return f
	}
	return math.Floor(f + 0.5)
}

func fnRoot(c *Context, a []Object) (Object, error) {
	n, err := firstNodeOrContextErr(c, a)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return NodeSet{}, nil
	}
	// effectiveRoot, not the raw Root(): a node extracted from an @as-typed
	// sequence collector is PARENTLESS in the XSLT data model, so the
	// throwaway NoAtomicMerge document that physically holds it is not its
	// root (snapshot-0103/0104: fn:root() of an orphan element/attribute/
	// comment built by an as="node()*" variable is the node itself).
	return NodeSet{effectiveRoot(n)}, nil
}

// idSearchRoot returns the document root to search for fn:id/fn:idref: the
// optional second-argument node's root, else the context node's root. The
// target must be a node — a non-node argument or context item is XPTY0004, an
// absent context is XPDY0002 (fn-idref-2/3/22).
func idSearchRoot(c *Context, a []Object) (*xmltree.Node, error) {
	if len(a) > 1 {
		n, ok := firstItem(arg(a, 1)).(*xmltree.Node)
		if !ok {
			return nil, fmt.Errorf("err:XPTY0004: fn:id/idref target must be a node")
		}
		return n.Root(), nil
	}
	n, err := focusNode(c)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, fmt.Errorf("err:XPDY0002: fn:id/idref has no context node")
	}
	return n.Root(), nil
}

// idTokenSet collects the whitespace-separated candidate id values from every
// string in the first argument.
func idTokenSet(a []Object) map[string]bool {
	want := map[string]bool{}
	for _, it := range Items(arg(a, 0)) {
		for _, tok := range xmltree.Fields(itemString(it)) {
			want[tok] = true
		}
	}
	return want
}

// isIDAttr reports whether an attribute is of type ID: declared ID in the DTD,
// annotated xs:ID by schema validation, or the reserved xml:id (XDM 3.1 §5.5,
// §6.3.3). An attribute that is only called "id" is none.
func isIDAttr(at *xmltree.Node) bool {
	return at.IDKind() == xmltree.IDKindID || isIDTyped(at) ||
		(at.Space() == "http://www.w3.org/XML/1998/namespace" && at.Local() == "id")
}

// isIDTyped reports whether schema validation annotated this node with xs:ID
// (or a type derived from it). XSD gives an ID value to an ELEMENT as readily
// as to an attribute — `<xs:element name="id-elem-only" type="xs:ID"/>` — and
// only a type annotation can say so, since nothing in the node's name or the
// DTD marks it (match-212).
//
// Inert without an annotation, which is every node in a non-schema-aware run.
func isIDTyped(n *xmltree.Node) bool {
	at, ok := nodeAnnotationType(n)
	return ok && (at == XSid || atomDerivesFrom(at, XSid))
}

// isIDElem reports whether an ELEMENT carries the XDM [is-id] property — the
// element-node counterpart of isIDAttr.
//
// Reading IDKind as well as the annotation is what makes it survive
// input-type-annotations="strip": XSLT 3.0 §4.4 strips the TYPE ANNOTATIONS
// from a source tree but leaves the is-id and is-idref properties alone
// ("the is-id and is-idref properties of element and attribute nodes are
// unaffected"), which is precisely what strip-type-annotations-021 asserts —
// data(id-elem[1]) instance of xs:ID is false there, and id('id1') must still
// find that element. IDKind is xmltree's own carrier for that property and is
// already written back by schema validation (xsd/bridge.go's idKindFor), so
// an element whose simple content is xs:ID-derived keeps it.
func isIDElem(n *xmltree.Node) bool {
	return n.IDKind() == xmltree.IDKindID || isIDTyped(n)
}

// fnID implements fn:id. fnElementWithID implements fn:element-with-id. They
// differ in EXACTLY one case, which is the one schema-awareness introduces
// (F&O 3.1 §14.5.1/§14.5.2): when the ID value is the typed value of an
// ELEMENT rather than of an attribute, fn:id returns that element, while
// fn:element-with-id returns the element it IDENTIFIES — its parent.
// match-056 (`match="id('C')"` + `xsl:copy-of select=".."`) and match-054
// (`match="element-with-id('C', $x)"` + `xsl:copy-of select="."`) assert the
// two halves of that distinction against the same shape of document.
func fnID(c *Context, a []Object) (Object, error) { return idLookup(c, a, false) }

func fnElementWithID(c *Context, a []Object) (Object, error) { return idLookup(c, a, true) }

func idLookup(c *Context, a []Object, identified bool) (Object, error) {
	root, err := idSearchRoot(c, a)
	if err != nil {
		return nil, err
	}
	want := idTokenSet(a)
	if idx := c.ArgStack.idIndexFor(root); idx != nil {
		return idx.lookup(want, identified), nil
	}
	var out NodeSet
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		for _, at := range n.Attrs {
			// xs:ID (and so xml:id) has the "collapse" whitespace facet: its
			// value for identity purposes is leading/trailing-trimmed (and any
			// internal whitespace run collapsed), not the raw attribute text —
			// key-076: xml:id="id3 " (a trailing space) must still be found by
			// id(' id3').
			if isIDAttr(at) && want[xmltree.TrimSpace(at.Value)] {
				out = append(out, n)
				break
			}
		}
		// An ID-VALUED element: the ID belongs to n itself, and the element
		// the ID identifies is n's parent.
		if n.Kind == xmltree.KindElement && isIDElem(n) && want[xmltree.TrimSpace(n.StringValue())] {
			if !identified {
				out = append(out, n)
			} else if n.Parent != nil && n.Parent.Kind == xmltree.KindElement {
				out = append(out, n.Parent)
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(root)
	c.ArgStack.idSearched(root)
	return out.normalize(), nil
}

// fnIdref implements fn:idref: the IDREF/IDREFS-typed attribute nodes whose
// token list contains one of the candidate id values (DTD-typed documents).
func fnIdref(c *Context, a []Object) (Object, error) {
	root, err := idSearchRoot(c, a)
	if err != nil {
		return nil, err
	}
	// Unlike fn:id, fn:idref does NOT split its argument into whitespace-
	// separated tokens: each supplied string is one candidate value, compared
	// against the individual IDREF tokens of the nodes searched. A candidate
	// that is not itself a valid xs:IDREF (e.g. one containing a space) can
	// therefore never match anything (id-041).
	want := map[string]bool{}
	for _, it := range Items(arg(a, 0)) {
		want[itemString(it)] = true
	}
	if idx := c.ArgStack.idIndexFor(root); idx != nil {
		return idx.lookupRefs(want), nil
	}
	var out NodeSet
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		for _, at := range n.Attrs {
			if at.IDKind() != xmltree.IDKindIDREF && at.IDKind() != xmltree.IDKindIDREFS {
				continue
			}
			for _, tok := range xmltree.Fields(at.Value) {
				if want[tok] {
					out = append(out, at)
					break
				}
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(root)
	c.ArgStack.idSearched(root)
	return out.normalize(), nil
}

// fnMatches implements matches(input, pattern [, flags]).
func fnMatches(c *Context, a []Object) (Object, error) {
	// $pattern is a required (non-optional) xs:string: an empty or
	// multi-item sequence there is a cardinality violation, not "no
	// pattern" (K-MatchesFunc-1: matches("input", ())).
	pattern := stringParam(a, 1)
	flags := flagsArg(a, 2)
	xsdVersion := ""
	if c != nil {
		xsdVersion = c.XSDVersion
	}
	input := ToString(arg(a, 0))
	g := GrammarXPath
	if xsdVersion == "1.0" {
		g = GrammarXSD10
	}
	r := c.regex(regexKey{pattern, flags, true, true, g})
	re, err := r.re, r.err
	if err != nil {
		return nil, err
	}
	ok, err := re.MatchString(input)
	if err != nil {
		return nil, err
	}
	return ok, nil
}

// beyondRE2 reports whether err says that a pattern exceeds a limit of RE2's
// own: a repeat count above 1000, or a program too large.
func beyondRE2(err error) bool {
	var e *syntax.Error
	return errors.As(err, &e) && (e.Code == syntax.ErrInvalidRepeatSize || e.Code == syntax.ErrLarge)
}

// fnReplace implements replace(input, pattern, replacement [, flags]).
func fnReplace(c *Context, a []Object) (Object, error) {
	replStr := ToString(arg(a, 2))
	flags := flagsArg(a, 3)
	if !strings.Contains(flags, "q") && !validReplacement(replStr) {
		return nil, fmt.Errorf("err:FORX0004: invalid replacement string %q", replStr)
	}
	if strings.Contains(flags, "q") {
		// The 'q' flag makes BOTH pattern and replacement literal, so this is
		// a plain string replacement (fn-replace-49..53). Case-insensitivity
		// still applies if 'i' is also set.
		pat := ToString(arg(a, 1))
		in := ToString(arg(a, 0))
		if pat == "" {
			return nil, fmt.Errorf("err:FORX0003: the pattern matches a zero-length string")
		}
		if strings.Contains(flags, "i") {
			// Keep 'q' so the pattern stays literal; the replacement "is used
			// as is" (F&O 3.1 §5.6.4) — only Go's own '$' needs escaping, a
			// backslash is not special in a Go replacement.
			re, err := compileRegex(pat, flags)
			if err != nil {
				return nil, err
			}
			out, err := re.replaceAll(in, strings.ReplaceAll(replStr, "$", "$$"))
			if err != nil {
				return nil, err
			}
			return strResult(c, out), nil
		}
		return strResult(c, strings.ReplaceAll(in, pat, replStr)), nil
	}
	re, matchesEmpty, err := compileRegexEmpty(c, ToString(arg(a, 1)), flags)
	if err != nil {
		return nil, err
	}
	// A pattern that matches a zero-length string is FORX0003 for fn:replace,
	// exactly as for fn:tokenize (fn-replace-6 '.*?', cbcl-fn-replace-002 '').
	if matchesEmpty {
		return nil, fmt.Errorf("err:FORX0003: the pattern matches a zero-length string")
	}
	repl := xpathReplToGo(replStr, re.NumSubexp())
	out, err := re.replaceAll(ToString(arg(a, 0)), repl)
	if err != nil {
		return nil, err
	}
	return strResult(c, out), nil
}

// fnStringJoin implements string-join(seq [, sep]).
func fnStringJoin(c *Context, a []Object) (Object, error) {
	sep := ""
	if len(a) >= 2 {
		sep = stringParam(a, 1)
	}
	// $arg is declared xs:anyAtomicType*, so the function conversion rule
	// ATOMIZES it (F&O 3.1 §5.4.1). For every ordinary node that is the same
	// string it already had; for a LIST-typed one it is the difference between
	// one item and one per token, which is what the separator then joins
	// (import-schema-029/030: a list of four QNames joined with "," must give
	// "red,green,hat:blue,hat:pink", not the raw space-separated text).
	//
	// The common arguments need no new sequence for that: a node set of
	// ordinary nodes, each of which atomizes to the xs:untypedAtomic (a
	// comment, PI or namespace node: the xs:string) of its string value, and
	// a sequence that is atomic already.
	switch v := arg(a, 0).(type) {
	case *xmltree.Node:
		if plainNode(v) {
			return strResult(c, v.StringValue()), nil // joinNodeStrings of the one node
		}
	case *Atomic:
		if v != nil {
			return strResult(c, v.Lexical()), nil
		}
	case NodeSet:
		plain := true
		for _, n := range v {
			if !plainNode(n) {
				plain = false
				break
			}
		}
		if plain {
			return strResult(c, joinNodeStrings(v, sep)), nil
		}
	case Sequence:
		// Typed atomic values, and plain Go strings (fn:tokenize's items),
		// whose string is the item itself: atomizing them built an Atomic
		// per string only to read its lexical form back.
		atomic := true
		for _, it := range v {
			switch it.(type) {
			case *Atomic, string:
			default:
				atomic = false
			}
			if !atomic {
				break
			}
		}
		if atomic {
			return strResult(c, seqAsString(v, sep)), nil
		}
	}
	items, err := Atomize(arg(a, 0))
	if err != nil {
		return nil, err
	}
	return strResult(c, seqAsString(items, sep)), nil
}

// joinNodeStrings joins the string values of ordinary (untyped) nodes.
func joinNodeStrings(ns NodeSet, sep string) string {
	if len(ns) == 1 {
		return ns[0].StringValue()
	}
	var buf [16]string
	parts := buf[:0]
	total := 0
	for _, n := range ns {
		s := n.StringValue()
		parts = append(parts, s)
		total += len(s)
	}
	return joinParts(parts, total, sep)
}

// flagsArg returns the $flags argument at position i, "" when it is omitted.
// (An empty sequence there is XPTY0004, raised before the function runs: the
// parameter is a required xs:string, K-MatchesFunc-3.)
func flagsArg(a []Object, i int) string {
	if i >= len(a) {
		return ""
	}
	return stringParam(a, i)
}

// CompileRegex compiles an XPath/XSD regex with optional flags into a Go RE2
// regexp. It stays lenient about a bare '{'/'}' so the XSD 1.0 pattern-facet
// validator keeps accepting them literally.
func CompileRegex(pattern, flags string) (*regexp.Regexp, error) {
	re, err := compileRegexOpts(pattern, flags, false, false, GrammarXPath)
	if err != nil {
		return nil, err
	}
	rx := re.re
	if rx == nil {
		return nil, fmt.Errorf("err:FORX0002: back-references are not allowed in this pattern")
	}
	return rx, nil
}

// CompileRegexStrict is the XPath-3.1 regex entry point for the host's
// matches/replace/tokenize/analyze-string (xsl:analyze-string): a bare
// '{' or '}' is a grammar error there (FORX0002 — analyze-string-097).
func CompileRegexStrict(pattern, flags string) (*Regex, error) {
	return compileRegexOpts(pattern, flags, true, true, GrammarXPath)
}

// compileRegex is the XPath-function entry point (matches, replace, tokenize,
// analyze-string): the XPath 3.1 regex grammar is XSD 1.1's, where a bare
// '{' or '}' is not a NormalChar, so those are rejected here. The exported
// CompileRegex stays lenient: XSD 1.0 patterns may still use them literally.
func compileRegex(pattern, flags string) (*Regex, error) {
	return compileRegexOpts(pattern, flags, true, true, GrammarXPath)
}

// checkRegexBraces rejects an unescaped '{' or '}' outside a character class
// that is not a {n,m} quantifier or a \p{…}/\P{…} property (FORX0002 —
// XSLT30 analyze-string-097's '(\{[^}]+})', which RE2 would read literally).
func checkRegexBraces(p string) error {
	rs := []rune(p)
	depth := 0
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case '\\':
			i++
			if i < len(rs) && (rs[i] == 'p' || rs[i] == 'P') {
				for i < len(rs) && rs[i] != '}' {
					i++
				}
			}
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		case '{':
			if depth > 0 {
				continue
			}
			j, digits := i+1, 0
			for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
				j, digits = j+1, digits+1
			}
			if j < len(rs) && rs[j] == ',' {
				for j++; j < len(rs) && rs[j] >= '0' && rs[j] <= '9'; j++ {
				}
			}
			if digits == 0 || j >= len(rs) || rs[j] != '}' {
				return fmt.Errorf("err:FORX0002: invalid regular expression %q: unescaped '{'", p)
			}
			i = j
		case '}':
			if depth == 0 {
				return fmt.Errorf("err:FORX0002: invalid regular expression %q: unescaped '}'", p)
			}
		}
	}
	return nil
}

// compileRegexOpts compiles an XPath/XSD regex with optional flags into a Go
// RE2 regexp. Supported flags: i (case-insensitive), s (dot-all), m
// (multiline), x (whitespace-insensitive), q (literal). strictBraces applies
// checkRegexBraces.
func compileRegexOpts(pattern, flags string, strictBraces, allowBackref bool, grammar RegexGrammar) (*Regex, error) {
	r := compileRegexCached(pattern, flags, strictBraces, allowBackref, grammar)
	return r.re, r.err
}

// compileRegexEmpty is compileRegex also reporting whether the pattern
// matches a zero-length string (FORX0003 for fn:tokenize, fn:replace and
// fn:analyze-string), which is decided once per cached pattern rather than
// by a match per call.
func compileRegexEmpty(c *Context, pattern, flags string) (*Regex, bool, error) {
	r := c.regex(regexKey{pattern, flags, true, true, GrammarXPath})
	if r.err != nil {
		return nil, false, r.err
	}
	e := r.empty.Load()
	if e == 0 {
		e = 1
		if ok, _ := r.re.MatchString(""); ok {
			e = 2
		}
		r.empty.Store(e)
	}
	return r.re, e == 2, nil
}

func compileRegexCached(pattern, flags string, strictBraces, allowBackref bool, grammar RegexGrammar) regexResult {
	k := regexKey{pattern, flags, strictBraces, allowBackref, grammar}
	if v, ok := regexCache.Load(k); ok {
		return v.(regexResult)
	}
	re, err := compileRegexUncached(pattern, flags, strictBraces, allowBackref, grammar)
	if regexCacheSize.Add(1) > regexCacheMax {
		// A bound, not an eviction policy: a stylesheet that builds new
		// patterns without end must not grow the cache without end.
		regexCache.Clear()
		regexCacheSize.Store(1)
	}
	r := regexResult{re: re, err: err, empty: new(atomic.Int32)}
	regexCache.Store(k, r)
	return r
}

// regexCache keeps compiled regular expressions, so fn:matches and friends
// called once per item (matches(@c, $re) over 100,000 nodes) compile their
// pattern once instead of each time: translating an XSD class subtraction
// over the whole code space costs milliseconds. A compiled Regex is safe for
// concurrent use (RE2, and backrefRegex keeps its state per match), and a
// failed compile is cached too, as the same error.
var (
	regexCache     sync.Map // regexKey -> regexResult
	regexCacheSize atomic.Int64
)

const regexCacheMax = 4096

type regexKey struct {
	pattern, flags             string
	strictBraces, allowBackref bool
	grammar                    RegexGrammar
}

type regexResult struct {
	re  *Regex
	err error
	// empty records, once asked, whether re matches a zero-length string:
	// 0 not yet known, 1 no, 2 yes (see compileRegexEmpty).
	empty *atomic.Int32
}

func compileRegexUncached(pattern, flags string, strictBraces, allowBackref bool, grammar RegexGrammar) (*Regex, error) {
	var goFlags string
	literal := false
	ignoreWS := false
	for _, f := range flags {
		switch f {
		case 'i', 's', 'm':
			goFlags += string(f)
		case 'x':
			ignoreWS = true
		case 'q':
			literal = true
		default:
			return nil, fmt.Errorf("err:FORX0001: invalid regex flag %q", f)
		}
	}
	if literal {
		pattern = quoteLiteral(regexp.QuoteMeta(pattern), strings.Contains(goFlags, "i"))
	} else {
		if ignoreWS {
			// F&O 3.1 §5.6.2's own worked example: the 'x' flag strips every
			// whitespace CHARACTER from the pattern TEXT before anything else
			// looks at it (character classes excepted) — including one
			// immediately after a backslash, so "hello\ sworld" becomes
			// "hello\sworld" (a \s escape), not a protected literal space.
			// This must happen before brace-checking, grammar-checking, AND
			// escape parsing all see the pattern, so it is applied to
			// `pattern` itself, once, here — not re-derived separately by
			// each downstream check.
			pattern = stripRegexWSOutsideClasses(pattern)
		}
		if strictBraces {
			if err := checkRegexBraces(pattern); err != nil {
				return nil, err
			}
			// The full F&O 3.1 §5.6.1 grammar check (shared with the XSD
			// pattern-facet path — see regex_grammar.go). RE2 silently accepts
			// a range of shapes the grammar forbids: chained ranges
			// ([a-d-b-c]), a nested '[' or an empty class ([^[a-b]], a[]]b),
			// a subtraction with no base ([-[e-g]) or not in final position,
			// and a ']' outside a class (a]) — all FORX0002.
			if err := ValidateRegexGrammar(pattern, grammar); err != nil {
				return nil, fmt.Errorf("err:FORX0002: %v", err)
			}
		}
		var err error
		var sawBackref bool
		pattern, sawBackref, err = xsdRegexToGo(pattern, ignoreWS, strings.Contains(goFlags, "s"), strings.Contains(goFlags, "i"), allowBackref)
		if err != nil {
			return nil, err
		}
		if sawBackref {
			// RE2 has no back-references at all; this pattern gets the
			// backtracking matcher instead (see regex_backref.go).
			return backrefRegex(pattern, goFlags)
		}
	}
	goPattern := pattern
	if goFlags != "" {
		goPattern = "(?" + goFlags + ")" + pattern
	}
	re, err := regexp.Compile(goPattern)
	if err != nil && !literal && allowBackref && beyondRE2(err) {
		// XSD/XPath regular expressions put no limit on a {n,m} count; 1000 is
		// RE2's own. The backtracking matcher counts repetitions instead of
		// unrolling them (unicode90-Ll-021: \p{Ll}{2063}).
		return backrefRegex(pattern, goFlags)
	}
	if err != nil {
		return nil, fmt.Errorf("err:FORX0002: %v", err)
	}
	r := &Regex{re: re}
	if strings.Contains(goFlags, "m") && !literal && hasAnchor(pattern) {
		r.lineEnds = sync.OnceValue(func() *backtracker {
			b, err := compileBackref(pattern, goFlags)
			if err != nil {
				return nil
			}
			return b
		})
	}
	r.findText()
	if goFlags == "" && !literal && r.text == "" && r.one == nil {
		r.any = &searchTable{src: pattern}
	}
	return r, nil
}

// classText is a class expression of a pattern and what RE2 is given for it.
type classText struct {
	expr []rune
	re2  string
}

const maxClasses = 7

// xsdRegexToGo translates the XSD-regex-specific constructs our RE2 engine does
// not understand natively: the multi-character escapes \i \I \c \C, and (under
// the 'x' flag) whitespace removal that respects character classes and escapes.
// A class RE2 cannot say (a subtraction, any class under the "i" flag) is
// written as its set (regex_set.go); back-references are reported to the caller. Outside dot-all mode the XSD/XPath '.'
// excludes BOTH #xA and #xD (RE2's excludes only #xA), so it becomes [^\n\r]
// (fn-replace-43).
//
// caseInsensitive marks the 'i' flag: F&O §5.6.1.1 says the category escapes
// \p{…}/\P{…} match exactly what they match without the flag, whereas RE2's
// (?i) extends \p{Lu} to lowercase letters — so outside a class they are
// wrapped in a case-sensitive group (caselessmatch14/15).
func xsdRegexToGo(p string, ignoreWS, dotAll, caseInsensitive, allowBackref bool) (string, bool, error) {
	sawBackref := false
	iClass := NameStartClass // XSD \i — XML NameStartChar
	cClass := NameCharClass  // XSD \c — XML NameChar
	var b strings.Builder
	inClass := false
	rs := []rune(p)
	// The escapes for a set of characters are "unaffected by the i flag"
	// (F&O 3.1 §5.6.2).
	afterSet := -1 // the place behind an escape for a set of characters, in a class
	exact, exactEnd := "", ""
	var classes []classText
	if caseInsensitive {
		exact, exactEnd = "(?-i:", ")"
	}
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == '[' && !inClass && (caseInsensitive || hasSubtraction(rs, i)) {
			// (A class written twice is worked out once.)
			k := slices.IndexFunc(classes, func(c classText) bool {
				return len(c.expr) <= len(rs)-i && slices.Equal(c.expr, rs[i:i+len(c.expr)])
			})
			if k < 0 {
				if set, end, ok := classSet(rs, i, caseInsensitive); ok {
					k = min(len(classes), maxClasses)
					classes = append(classes[:k], classText{rs[i : end+1], setToGo(set, caseInsensitive)})
				}
			}
			if k >= 0 {
				b.WriteString(classes[k].re2)
				i += len(classes[k].expr) - 1
				continue
			}
		}
		if r == '\\' && i+1 < len(rs) {
			n := rs[i+1]
			if inClass && strings.ContainsRune("iIcCdDwWsSpP", n) {
				afterSet = i + 2
				for (n == 'p' || n == 'P') && afterSet < len(rs) && rs[afterSet-1] != '}' {
					afterSet++
				}
			}
			switch n {
			case 'i', 'I', 'c', 'C':
				cls := iClass
				if n == 'c' || n == 'C' {
					cls = cClass
				}
				neg := n == 'I' || n == 'C'
				if inClass {
					if neg {
						// \\I / \\C inside a POSITIVE class are legal XSD
						// (App.F charClassEsc includes MultiCharEsc): they
						// contribute the complement-of-Name(Start)Char set
						// (reG18-21, xv100notc/noti, addB058).
						cb := NameStartComplement
						if n == 'C' {
							cb = NameCharComplement
						}
						b.WriteString(cb)
					} else {
						b.WriteString(cls)
					}
				} else if neg {
					b.WriteString(exact + "[^" + cls + "]" + exactEnd)
				} else {
					b.WriteString(exact + "[" + cls + "]" + exactEnd)
				}
				i++
				continue
			case 'd', 'D', 'w', 'W', 's', 'S':
				// XSD multi-character escapes use Unicode semantics, unlike Go RE2's
				// ASCII \d/\w/\s: \d=\p{Nd}, \w=[^\p{P}\p{Z}\p{C}], \s=[ \t\n\r].
				var body string
				// \d/\s and \W are positive sets; \D/\S and \w (= complement of
				// punctuation/separator/other) are negated.
				neg := n == 'D' || n == 'S' || n == 'w'
				switch n {
				case 'd', 'D':
					body = `\p{Nd}`
				case 'w', 'W':
					// \w is the complement of P|Z|C, and C includes the unassigned
					// code points (see the \p{C} case): spelled as the union of
					// the other categories, \W as P|Z plus C's explicit ranges.
					body = `\p{P}\p{Z}` + wordComplementC()
				case 's', 'S':
					body = `\x{20}\t\n\r`
				}
				switch {
				case inClass && !neg:
					b.WriteString(body)
				case inClass && n == 'D':
					b.WriteString(`\P{Nd}`)
				case inClass && n == 'w':
					// \w = ¬(P∪Z∪C) = exactly L∪M∪N∪S — no underscore (reZ002)
					b.WriteString(`\p{L}\p{M}\p{N}\p{S}`)
				case n == 'w':
					b.WriteString(exact + `[\p{L}\p{M}\p{N}\p{S}]` + exactEnd)
				case inClass && n == 'S':
					// \S = ¬{space, tab, nl, cr}, emitted as explicit ranges (reG25)
					b.WriteString(`\x00-\x08\x0B\x0C\x0E-\x1F\x{21}-\x{10FFFF}`)
				case neg:
					b.WriteString(exact + "[^" + body + "]" + exactEnd)
				default:
					b.WriteString(exact + "[" + body + "]" + exactEnd)
				}
				i++
				continue
			case 'p', 'P':
				// \p{...}/\P{...}: XSD Unicode block names (\p{IsBasicLatin}) are
				// unknown to RE2, so translate them to explicit ranges; categories
				// and scripts (\p{L}, \p{Greek}) pass through.
				if i+2 < len(rs) && rs[i+2] == '{' {
					j := i + 3
					for j < len(rs) && rs[j] != '}' {
						j++
					}
					if j >= len(rs) {
						return "", false, fmt.Errorf("err:FORX0002: unterminated \\%c{", n)
					}
					name := string(rs[i+3 : j])
					neg := n == 'P'
					// Cn (unassigned) has no RE2 category: emit the complement
					// of every ASSIGNED category (surrogates cannot occur as
					// runes, Cs needs no mention) — reJ80's \p{Cn}* is valid
					// XSD. Inside a class the union form is inexpressible;
					// leave that to the compile stage.
					// XSD's C is Cc|Cf|Co|Cs|Cn — RE2's \p{C} lacks Cn (the code
					// points no category assigns), so both C and Cn are emitted as
					// explicit ranges, inside or outside a class.
					if name == "C" || name == "Cn" {
						set, _ := categoryRanges(name)
						if neg {
							set = complementRanges(set)
						}
						body := classBody(clipSurrogates(set))
						if inClass {
							b.WriteString(body)
						} else {
							b.WriteString(exact + "[" + body + "]" + exactEnd)
						}
						i = j
						continue
					}
					if strings.HasPrefix(name, "Is") {
						if inClass && neg {
							// \P{IsBlock} inside a class: RE2 can't negate here, so
							// emit the block's complement as explicit ranges.
							cbody, ok := xsdBlockComplementBody(name[2:])
							if !ok {
								return "", false, fmt.Errorf("err:FORX0002: unknown Unicode block %q", name)
							}
							b.WriteString(cbody)
							i = j
							continue
						}
						body, ok := xsdBlockClassBody(name[2:])
						if !ok {
							return "", false, fmt.Errorf("err:FORX0002: unknown Unicode block %q", name)
						}
						if inClass {
							b.WriteString(blockClass(body, neg, inClass))
						} else {
							b.WriteString(exact + blockClass(body, neg, inClass) + exactEnd)
						}
						i = j
						continue
					}
					if caseInsensitive && !inClass {
						b.WriteString("(?-i:" + string(rs[i:j+1]) + ")") // category/script, case-exact
					} else {
						b.WriteString(string(rs[i : j+1])) // category/script → RE2
					}
					i = j
					continue
				}
				b.WriteRune(r)
				b.WriteRune(n)
				i++
				continue
			default:
				// XSD regex permits only a fixed set of letter escapes; others
				// (\b, \B word boundaries; \x, \z, \a, …) are invalid even though
				// RE2 would accept some of them.
				if (n >= 'a' && n <= 'z' || n >= 'A' && n <= 'Z') && !strings.ContainsRune("nrtdDsSwW", n) {
					return "", false, fmt.Errorf("err:FORX0002: invalid escape \\%c", n)
				}
				// A backslash before a digit is neither an octal escape nor a
				// back-reference in the XSD/XPath grammar — both are absent — so
				// RE2's octal interpretation must not leak through (re00615-626,
				// re00785, re00820, re00997).
				if n >= '0' && n <= '9' {
					// A back-reference is legal in the XPath F&O grammar (but
					// never inside a character class, and never \0). The RE2
					// path still rejects it — only the XPath entry points pass
					// allowBackref, and the pattern then goes to the
					// backtracking matcher in regex_backref.go.
					if !allowBackref || inClass || n == '0' {
						return "", false, fmt.Errorf("err:FORX0002: back-reference/octal escape \\%c is not allowed", n)
					}
					sawBackref = true
					b.WriteRune(r)
					b.WriteRune(n)
					i++
					continue
				}
				b.WriteRune(r)
				b.WriteRune(n)
				i++
				continue
			}
		}
		switch r {
		case '.':
			if !inClass && !dotAll {
				b.WriteString(`[^\n\r]`)
				continue
			}
		case '{':
			// A '{' outside a class must open a well-formed quantifier
			// ({n}, {n,}, {n,m}); it is not a normal Char, so RE2's
			// treat-as-literal fallback must not leak through (re00032,
			// re00521, re00567-569).
			if !inClass && !validQuantifierAt(rs, i) {
				return "", false, fmt.Errorf("err:FORX0002: invalid quantifier")
			}
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '-':
			if i == afterSet {
				// A "-" behind such an escape is itself: the set is written
				// out, and RE2 would take its last character for the start of
				// a range ("[\\s-.]").
				b.WriteByte('\\')
			}
		case '(':
			// XSD allows only "(" and "(?:"; inline-flag groups "(?i)", named
			// groups "(?<n>", and look-around "(?=" are not part of the grammar.
			if !inClass && i+1 < len(rs) && rs[i+1] == '?' {
				if i+2 >= len(rs) || rs[i+2] != ':' {
					return "", false, fmt.Errorf("err:FORX0002: extended group (?…) is not allowed in XSD regular expressions")
				}
			}
		case ' ', '\t', '\n', '\r':
			if ignoreWS && !inClass {
				continue // 'x' flag: ignore whitespace outside classes
			}
		}
		if caseInsensitive && !inClass {
			if f := foldLiteral(r); f != "" {
				b.WriteString(f)
				continue
			}
		}
		b.WriteRune(r)
	}
	return b.String(), sawBackref, nil
}

// validQuantifierAt reports whether rs[i:] (rs[i]=='{') is a well-formed XSD
// quantifier: '{' QuantExact ( ',' QuantMax? )? '}', where QuantExact is one or
// more digits.
func validQuantifierAt(rs []rune, i int) bool {
	j := i + 1
	start := j
	for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
		j++
	}
	if j == start {
		return false // no lower bound
	}
	if j < len(rs) && rs[j] == ',' {
		j++
		for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
			j++
		}
	}
	return j < len(rs) && rs[j] == '}'
}

// xpathReplToGo converts XPath replacement syntax ($N, \$, \\) to Go's ${N}.
// ngroups is the pattern's capturing-group count: when several digits follow
// the '$', the longest prefix that names an existing group is the reference
// and the remaining digits are literal ("$1520" with 15 groups is group 15
// followed by "20"; "$17" with 16 groups is group 1 followed by "7" —
// fn-replace-41/42). A single digit beyond the group count expands to "".
// s has passed validReplacement.
func xpathReplToGo(s string, ngroups int) string {
	if !strings.ContainsAny(s, `\$`) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			// Followed by "\" or "$" (validReplacement).
			if i++; s[i] == '$' {
				b.WriteString("$$") // \$ is a literal dollar (fn-replace-38)
			} else {
				b.WriteByte('\\')
			}
		case '$':
			// At least one digit follows (validReplacement).
			j := i + 1
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			digits := s[i+1 : j]
			k := len(digits)
			for k > 1 {
				if n, err := strconv.Atoi(digits[:k]); err == nil && n <= ngroups {
					break
				}
				k--
			}
			// regexp takes a number with a leading zero for a group's name.
			n := strings.TrimLeft(digits[:k], "0")
			if n == "" {
				n = "0"
			}
			b.WriteString("${")
			b.WriteString(n)
			b.WriteByte('}')
			i += k
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func fnLang(c *Context, a []Object) (Object, error) {
	want := strings.ToLower(ToString(arg(a, 0)))
	// The node is the explicit second argument, else the context item — which
	// must be a node (fn-lang-15/22 error on a non-node context).
	var node *xmltree.Node
	if len(a) > 1 {
		n, ok := firstItem(arg(a, 1)).(*xmltree.Node)
		if !ok {
			return nil, fmt.Errorf("err:XPTY0004: fn:lang second argument must be a node")
		}
		node = n
	} else {
		n, err := focusNode(c)
		if err != nil {
			return nil, err
		}
		if n == nil {
			return nil, fmt.Errorf("err:XPDY0002: fn:lang has no context node")
		}
		node = n
	}
	for n := node; n != nil; n = n.Parent {
		if v, ok := n.Attr("http://www.w3.org/XML/1998/namespace", "lang"); ok {
			lv := strings.ToLower(v)
			return lv == want || strings.HasPrefix(lv, want+"-"), nil
		}
	}
	return false, nil
}

// fnString implements fn:string: FOTY0014 for a map/array/function argument,
// XPDY0002 when there is no context item to default to.
func fnString(c *Context, a []Object) (Object, error) {
	if len(a) == 0 {
		if c.Node == nil && c.CtxItem == nil {
			return nil, fmt.Errorf("err:XPDY0002: fn:string() has no context item")
		}
		s, err := contextString(argOrContext(c, a))
		if err != nil {
			return nil, err
		}
		return s, nil
	}
	// One node without a typed value, most often.
	var n *xmltree.Node
	switch v := a[0].(type) {
	case *xmltree.Node:
		n = v
	case NodeSet:
		if len(v) == 1 {
			n = v[0]
		}
	}
	if n != nil && n.Untyped() && n.RealItem() == nil {
		if c != nil && longText(n) {
			return c.ArgStack.textOf(n), nil
		}
		return strResult(c, n.StringValue()), nil
	}
	switch firstItem(a[0]).(type) {
	case *Map, *Array, *Function:
		return nil, fmt.Errorf("err:FOTY0014: a map/array/function has no string value")
	}
	// $arg is item()?: a sequence of two or more items is XPTY0004
	// (K-StringFunc-6, fo-test-fn-string-004).
	if n := itemCount(a[0]); n > 1 {
		return nil, fmt.Errorf("err:XPTY0004: fn:string requires at most one item, got %d", n)
	}
	return strResult(c, ToString(a[0])), nil
}

// validReplacement reports whether an fn:replace replacement string is
// well-formed: '\' and '$' must each be followed by an allowed character
// (FORX0004).
func validReplacement(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			if i+1 >= len(s) || (s[i+1] != '\\' && s[i+1] != '$') {
				return false
			}
			i++
		case '$':
			if i+1 >= len(s) || s[i+1] < '0' || s[i+1] > '9' {
				return false
			}
		}
	}
	return true
}

// wordComplementC is the explicit class body of XSD's \p{C} (surrogates left
// out, a Go string cannot contain one), for the \W escape.
var wordComplementC = sync.OnceValue(func() string {
	set, _ := categoryRanges("C")
	return classBody(clipSurrogates(set))
})
