package xpath

import (
	"fmt"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Declared signatures of the built-in functions, so that a named function
// reference such as name#1 carries its parameter and return types and typed
// function tests can judge it precisely (instanceof128..130: name#1 is NOT a
// function(item()) as xs:string; ArrayTest-064/084: [floor#1, …, name#1] is
// not an array(function(xs:numeric?) as xs:numeric?); instanceof134:
// fn:filter's predicate parameter is function(item()) as xs:boolean, so
// filter#2 is not a function(function(*), item()*) as item()*, parameter
// types being contravariant). The signatures are the catalogue's
// (fn_catalog.go, parsed by fn_argcheck.go), the same lines that drive the
// argument checks of a call. Function COERCION of arguments stays arity-based
// (convertForParamCtx), so a typed built-in passed where a different function
// type is expected is still accepted and checked when called.

// sigParseSeqType parses one SequenceType from its lexical form.
func sigParseSeqType(s string) (*SeqType, bool) {
	tp, err := lex(xmltree.TrimSpace(s))
	if err != nil {
		return nil, false
	}
	defer releaseTokens(tp)
	toks := *tp
	pr := &parser{toks: toks}
	st, err := pr.parseSequenceType()
	if err != nil || pr.cur().kind != tEOF {
		return nil, false
	}
	return st, true
}

// optionalAtomicType is xs:anyAtomicType?.
var optionalAtomicType = &SeqType{Item: ItemType{Kind: itAtomic, Atom: XSanyAtomicType}, Occur: '?'}

// partialFunc is a partial function application (XPath 3.1 §3.1.5.1): the
// arguments at the fixed positions are converted to the types of their
// parameters now, and the new function has the signature of f without those
// positions. call takes the complete arguments; f, nil where nothing is known of
// the function, gives the signature only.
func partialFunc(f *Function, template []Object, isHole []bool, holes int, ctx *Context, call func([]Object) (Object, error)) (*Function, error) {
	out := &Function{Arity: holes}
	if f != nil && f.Typed && f.Arity == len(template) {
		out.Typed, out.Ret = true, f.Ret
		out.Params = make([]*SeqType, 0, holes)
		for i, p := range f.Params {
			if isHole[i] {
				out.Params = append(out.Params, p)
				continue
			}
			if p == nil {
				continue
			}
			v, ok := convertForParamCtx(p, template[i], ctx)
			if !ok {
				return nil, conversionError(p, template[i], ctx, fmt.Sprintf("argument %d does not match the required parameter type", i+1))
			}
			template[i] = v
		}
	}
	out.Call = counted(ctx, func(supplied []Object) (Object, error) {
		filled := make([]Object, len(template))
		si := 0
		for i := range template {
			if !isHole[i] {
				filled[i] = template[i]
			} else if si < len(supplied) {
				filled[i] = supplied[si]
				si++
			}
		}
		return call(filled)
	})

	return out, nil
}

// calledFunc is the function a static call names, for its signature; nil where
// there is none to be had.
func calledFunc(prefix, local string, arity int, ctx *Context) *Function {
	o, err := evalNodeNamedFuncRef(&NamedFuncRef{Prefix: prefix, Local: local, Arity: arity}, ctx)
	if err != nil {
		return nil
	}
	f, _ := o.(*Function)
	return f
}

// maxTypedArity is the largest arity of a function item (fn:concat has them all)
// that carries the types of its parameters: the arity is written by whoever
// writes the expression, and a list of that length must not use up the memory.
const maxTypedArity = 1 << 12

// sigApply attaches the catalogued signature of a built-in function to a
// named function reference. A function with no catalogue entry (or whose
// return type is not a SequenceType, fn:error's "none") stays untyped.
func sigApply(f *Function) *Function {
	if f == nil {
		return f
	}
	if f.NS == nsXS {
		// A constructor function (F&O 3.1 §18.1): xs:T($arg as
		// xs:anyAtomicType?) as xs:T?.
		if t, ok := constructorType(f.Name); ok && f.Arity == 1 {
			f.Typed, f.Params = true, []*SeqType{optionalAtomicType}
			f.Ret = &SeqType{Item: ItemType{Kind: itAtomic, Atom: t}, Occur: '?'}
			if t == XSerror {
				f.Ret = &SeqType{Empty: true}
			}
		} else if t, ok := xsListItemType(f.Name); ok && f.Arity == 1 {
			f.Typed, f.Params = true, []*SeqType{optionalAtomicType}
			f.Ret = &SeqType{Item: ItemType{Kind: itAtomic, Atom: t}, Occur: '*'}
		}
		return f
	}
	sig := builtinSigOf(f.NS, f.Name)
	if sig == nil {
		return f
	}
	form := sig.form(f.Arity)
	if form == nil || form.retST == nil {
		return f
	}
	if f.Arity > maxTypedArity {
		return f // concat#2147483647 exists, but nothing can call it
	}
	params := make([]*SeqType, f.Arity)
	for i := range params {
		p := form.spec(i)
		if p == nil {
			return f
		}
		params[i] = p.declared
	}
	f.Typed, f.Params, f.Ret = true, params, form.retST
	return f
}
