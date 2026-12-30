package xpath

import (
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// A string function called as a string argument of another function —
// concat(substring($a, 1, 4), upper-case(@b)) — or as the whole select of an
// xsl:value-of or an attribute value template gives a string that is read once
// and dropped. As an Object it would be an allocation of its own (the string's
// header). Instead the reader names a text slot, an xs:string atom of the
// ArgStack, and the function leaves its result there (strResult).
//
// Only a reader that takes the string out before the slot is used again may name
// one: an argument declared xs:string, or one of fn:concat and fn:string-join,
// of a function whose arguments live on the stack (argStackSafe) and which never
// hands the argument itself on.

// strFuncs are the fn: functions whose string results go through strResult.
// (fn:replace hands on what its matcher returns.) None of them evaluates anything between being called and returning.
var strFuncs = map[string]bool{
	"concat": true, "substring": true, "substring-before": true, "substring-after": true,
	"normalize-space": true, "translate": true, "upper-case": true, "lower-case": true,
	"string-join": true, "string": true, "name": true, "local-name": true,
	"format-number": true, "format-integer": true, "replace": true,
	"format-date": true, "format-dateTime": true, "format-time": true,
}

// textSlotMax bounds the strings put into a slot. A longer one is a value that
// the memos of long values may keep, for which a slot is no place.
const textSlotMax = 128

// strResult is s as the result of a function in strFuncs: in the slot its caller
// named, if any.
func strResult(c *Context, s string) Object {
	if c != nil && c.ArgStack != nil {
		if o := c.ArgStack.out; o != nil && len(s) < textSlotMax && len(s) < callMemoMinStr {
			c.ArgStack.out = nil
			o.s = s
			return o
		}
	}
	if len(s) == 1 && s[0] >= ' ' && s[0] < 0x7F {
		return &asciiStrings[s[0]]
	}
	return s
}

// StringResult is strResult for a function of the host's that is given a slot.
func StringResult(c *Context, s string) Object { return strResult(c, s) }

// nameResult is strResult for a string made of the name n: a walk over a document
// asks for the same few names again and again, and the value of the last ones is kept.
// (A Name never changes, and this lives as long as ArgStack.qnames.)
func nameResult(c *Context, n *xmltree.Name, s string) Object {
	if c == nil || n == nil || c.ArgStack == nil || c.ArgStack.out != nil || len(s) < 2 {
		return strResult(c, s)
	}
	e := &c.ArgStack.nameVals[(uintptr(unsafe.Pointer(n))>>4^uintptr(len(s)))%16]
	if e.name != n || len(e.text) != len(s) { // (prefix:local is longer than local)
		e.name, e.text, e.v = n, s, s
	}
	return e.v
}

// textSlot is the slot of the argument at index i of the stack.
func (s *ArgStack) textSlot(i int) *Atomic {
	for len(s.texts) <= i {
		s.texts = append(s.texts, &Atomic{T: XSstring})
	}
	return s.texts[i]
}

// nested reports whether argument a, for a parameter p of n, is a call whose
// result may go through a slot.
func (n *FuncCall) nested(a Expr, p *argSpec) bool {
	f, ok := a.(*FuncCall)
	return ok && f.Prefix == "" && f.Holes == 0 && strFuncs[f.Local] && p != nil && p.kind == akAtomic &&
		(p.atom == XSstring || n.Local == "concat" || n.Local == "string-join")
}

// textCall is e as a call whose result may go through a slot for a host that
// only reads its text (EvalNodesInto).
func textCall(e Expr) *FuncCall {
	if f, ok := e.(*FuncCall); ok && f.Prefix == "" && f.Holes == 0 {
		return f
	}
	return nil
}

// evalToSlot is evalExpr of a call whose result may go into slot.
func (f *FuncCall) evalToSlot(ctx *Context, slot *Atomic) (Object, error) {
	ctx.evalDepth++
	if ctx.evalDepth > maxEvalDepth {
		ctx.evalDepth--
		return nil, errNesting()
	}
	v, err := evalFunc(f, ctx, slot)
	ctx.evalDepth--
	return v, err
}

// callToSlot calls the implementation, whose string result may go into slot.
func (sig *builtinSig) callToSlot(ctx *Context, args []Object, slot *Atomic) (Object, error) {
	if ctx.ArgStack == nil {
		return sig.fn(ctx, args)
	}
	ctx.ArgStack.out = slot
	v, err := sig.fn(ctx, args)
	ctx.ArgStack.out = nil
	return v, err
}

// evalNodeArg is the value of the path a as an argument of a function that takes a
// node as it is, without a set around it.
func evalNodeArg(a *PathExpr, ctx *Context) (Object, error) {
	ns, v, inBuf, err := evalPathCountedInto(a, ctx, &ctx.ArgStack.nodes, 0)
	switch {
	case err != nil:
		return nil, err
	case v != nil:
		return v, nil
	case len(ns) == 1 && plainNode(ns[0]) && ns[0].RealItem() == nil:
		return ns[0], nil
	case inBuf:
		return detached(ns), nil
	}
	return ns, nil
}

// evalHostCall is evalFunc for a call of a stylesheet function (hostArgsOnStack):
// the arguments live on the stack, and a plain node that a path or "." gives is
// handed over as it is.
func (n *FuncCall) evalHostCall(ctx *Context) (Object, error) {
	s := ctx.ArgStack
	args := s.push(len(n.Args))
	for i, a := range n.Args {
		var v Object
		var err error
		switch a := a.(type) {
		case *PathExpr:
			v, err = evalNodeArg(a, ctx)
		case *ContextItemExpr:
			if nd := ctx.Node; ctx.CtxItem == nil && plainNode(nd) && !nd.SynthCtx() && nd.RealItem() == nil {
				v = nd
				break
			}
			v, err = evalExpr(a, ctx)
		default:
			v, err = evalExpr(a, ctx)
		}
		if err != nil {
			s.pop(len(n.Args))
			return nil, err
		}
		args[i] = v
	}
	v, err := dispatchFunc(n.Prefix, n.Local, args, ctx)
	s.pop(len(n.Args))
	return v, err
}

// evalKeyCall is evalFunc for XSLT's key() with two arguments, whose
// implementation takes the search values out of its arguments before it returns:
// a path's one plain node is handed over as it is, a string through a slot.
func (n *FuncCall) evalKeyCall(ctx *Context) (v Object, err error) {
	s := ctx.ArgStack
	args := s.push(2)
	if args[0], err = evalExpr(n.Args[0], ctx); err == nil {
		switch a := n.Args[1].(type) {
		case *PathExpr:
			args[1], err = evalNodeArg(a, ctx)
		case *FuncCall:
			if a.Prefix == "" && a.Holes == 0 && strFuncs[a.Local] {
				args[1], err = a.evalToSlot(ctx, s.textSlot(len(s.buf)-1))
				break
			}
			args[1], err = evalExpr(a, ctx)
		default:
			args[1], err = evalExpr(a, ctx)
		}
	}
	if err == nil {
		v, err = dispatchFunc(n.Prefix, n.Local, args, ctx)
	}
	s.pop(2)
	if err != nil {
		return nil, err
	}
	return v, nil
}
