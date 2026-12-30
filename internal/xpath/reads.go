package xpath

import "slices"

// Reads says which part of the tree below an element some expressions can look at
// when the element is their context item: what a copy of the tree, made for them
// alone, has to hold (ReadsOf). It may say too much, never too little. The element
// itself, its name and type are always read.
type Reads struct {
	All   bool // the element with everything below it
	Attrs bool // its attributes
	Kids  []KidReads
}

// KidReads is what is read of the child elements with a local name ("*": of the
// others, whatever they are called).
type KidReads struct {
	Local string
	*Reads
}

// Kid is what is read of a child element: nil for nothing at all.
func (r *Reads) Kid(local string) *Reads {
	if r.All {
		return allReads
	}
	for i := range r.Kids {
		if k := &r.Kids[i]; k.Local == local || k.Local == "*" { // "*" is the last one (finish)
			return k.Reads
		}
	}
	return nil
}

var allReads = &Reads{All: true, Attrs: true}

// ReadsOf works out what the expressions read, all evaluated with the same element
// as context item, an element without a parent. nil: it cannot be told, or
// anything could be read, the namespaces in scope included.
func ReadsOf(tests ...*Parsed) *Reads {
	r := &Reads{}
	for _, p := range tests {
		if !r.of(p.root, false) || r.All {
			return nil
		}
	}
	r.finish()
	return r
}

// finish makes "*" stand for the names not listed: what is read of any child is
// read of the listed ones, too.
func (r *Reads) finish() {
	if r.All {
		r.Kids, r.Attrs = nil, true
		return
	}
	if i := slices.IndexFunc(r.Kids, func(k KidReads) bool { return k.Local == "*" }); i >= 0 {
		star := r.Kids[i]
		r.Kids = append(slices.Delete(r.Kids, i, i+1), star)
		for _, k := range r.Kids[:len(r.Kids)-1] {
			k.merge(star.Reads)
		}
	}
	for _, k := range r.Kids {
		k.finish()
	}
}

func (r *Reads) merge(o *Reads) {
	r.All, r.Attrs = r.All || o.All, r.Attrs || o.Attrs
	for _, k := range o.Kids {
		r.kid(k.Local).merge(k.Reads)
	}
}

func (r *Reads) kid(local string) *Reads {
	for _, k := range r.Kids {
		if k.Local == local {
			return k.Reads
		}
	}
	k := &Reads{}
	r.Kids = append(r.Kids, KidReads{local, k})
	return k
}

// of adds what e reads when r is its context item. r is nil where that is
// something read as a whole already (a node with all below it, an attribute, an
// atomic value, or none). exists says that of the nodes e gives only their number
// is looked at. It reports whether it knows e; a new kind of expression is unknown
// until it is listed here.
func (r *Reads) of(e Expr, exists bool) bool {
	all := func(es ...Expr) bool {
		for _, x := range es {
			if !r.of(x, false) {
				return false
			}
		}
		return true
	}
	binds := func(bs []VarBind) bool {
		for _, b := range bs {
			if !r.of(b.Seq, false) {
				return false
			}
		}
		return true
	}
	switch v := e.(type) {
	case *LiteralExpr, *VarRef: // (a variable's nodes were read where it was bound)
		return true
	case *ContextItemExpr:
		if r != nil && !exists {
			r.All = true
		}
		return true
	case *PathExpr:
		return r.ofPath(v, exists)
	case *FilterExpr:
		var in *Reads
		if !r.of(v.Primary, false) {
			return false
		}
		return in.ofPreds(v.Preds)
	case *FuncCall:
		return r.ofCall(v)
	case *BinaryExpr:
		logic := v.Op == "and" || v.Op == "or"
		return r.of(v.L, logic) && r.of(v.R, logic)
	case *UnaryExpr:
		return r.of(v.X, false)
	case *CompareExpr:
		return all(v.L, v.R)
	case *UnionExpr:
		return r.of(v.L, exists) && r.of(v.R, exists)
	case *IntersectExceptExpr:
		return r.of(v.L, exists) && r.of(v.R, exists)
	case *StringConcatExpr:
		return all(v.Parts...)
	case *SequenceExpr:
		return all(v.Items...)
	case *RangeExpr:
		return all(v.From, v.To)
	case *IfExpr:
		return r.of(v.Cond, true) && r.of(v.Then, exists) && r.of(v.Else, exists)
	case *ForExpr:
		return binds(v.Binds) && r.of(v.Body, false)
	case *LetExpr:
		return binds(v.Binds) && r.of(v.Body, false)
	case *QuantExpr:
		return binds(v.Binds) && r.of(v.Satisfies, true)
	case *SimpleMapExpr:
		in := r
		for _, s := range v.Steps {
			if !in.of(s, false) {
				return false
			}
			in = nil
		}
		return true
	case *InstanceOfExpr:
		return all(v.X)
	case *TreatExpr:
		return all(v.X)
	case *CastExpr:
		return all(v.X)
	}
	return false
}

func (r *Reads) ofPreds(preds []Expr) bool {
	for _, p := range preds {
		if !r.of(p, true) { // a number is no node
			return false
		}
	}
	return true
}

func (r *Reads) ofPath(p *PathExpr, exists bool) bool {
	if p.Absolute {
		return false
	}
	at := r
	if p.Start != nil {
		if !r.of(p.Start, false) {
			return false
		}
		at = nil
	}
	for _, s := range p.Steps {
		if s.Postfix != nil {
			if !at.of(s.Postfix, false) {
				return false
			}
			at = nil
			continue
		}
		t := &s.Test
		if t.TypeName != "" || t.SchemaType != nil || t.TypedElem {
			return false
		}
		switch s.Axis {
		case "self":
		case "attribute":
			if at != nil {
				at.Attrs = true
				at = nil
			}
		case "child":
			switch {
			case at == nil:
			case (t.Kind == testName || t.Kind == testElement) && t.Local != "" && t.Local != "*":
				at = at.kid(t.Local)
			case t.Kind == testName || t.Kind == testElement:
				at = at.kid("*")
			default: // text nodes among them
				at.All, at = true, nil
			}
		case "descendant", "descendant-or-self":
			if at != nil {
				at.All, at = true, nil
			}
		default:
			return false // (upwards and beside: beyond what the binding of a variable read)
		}
		if !at.ofPreds(s.Preds) {
			return false
		}
	}
	if at != nil && !exists {
		at.All = true
	}
	return true
}

// ofCall: a function of its arguments reads what they give. A few look only at the
// number of nodes; without arguments, those of the context item's value read it.
func (r *Reads) ofCall(c *FuncCall) bool {
	if c.Holes > 0 {
		return false
	}
	exists := false
	switch c.Prefix {
	case "xs", "math":
	case "", "fn":
		switch c.Local {
		case "count", "exists", "empty", "not", "boolean":
			exists = true
		case "string", "number", "data", "normalize-space", "string-length":
			if len(c.Args) == 0 && r != nil {
				r.All = true
			}
		default:
			if !readsArguments[c.Local] {
				return false
			}
		}
	default:
		return false
	}
	for _, a := range c.Args {
		if !r.of(a, exists) {
			return false
		}
	}
	return true
}

// readsArguments lists functions that look at their arguments, the name and
// position of the context item and the static context, at nothing else.
var readsArguments = map[string]bool{
	"position": true, "last": true, "true": true, "false": true, "name": true, "local-name": true, "namespace-uri": true,
	"concat": true, "contains": true, "starts-with": true, "ends-with": true, "substring": true, "substring-before": true,
	"substring-after": true, "translate": true, "upper-case": true, "lower-case": true, "string-join": true, "matches": true,
	"replace": true, "tokenize": true, "compare": true, "codepoint-equal": true, "string-to-codepoints": true, "codepoints-to-string": true,
	"abs": true, "floor": true, "ceiling": true, "round": true, "round-half-to-even": true, "sum": true, "min": true, "max": true, "avg": true,
	"distinct-values": true, "index-of": true, "reverse": true, "head": true, "tail": true, "subsequence": true, "insert-before": true, "remove": true,
	"zero-or-one": true, "one-or-more": true, "exactly-one": true, "current-date": true, "current-dateTime": true, "current-time": true,
	"dateTime": true, "year-from-date": true, "month-from-date": true, "day-from-date": true, "timezone-from-date": true,
	"year-from-dateTime": true, "month-from-dateTime": true, "day-from-dateTime": true, "hours-from-dateTime": true,
	"minutes-from-dateTime": true, "seconds-from-dateTime": true, "timezone-from-dateTime": true,
	"hours-from-time": true, "minutes-from-time": true, "seconds-from-time": true, "timezone-from-time": true,
	"years-from-duration": true, "months-from-duration": true, "days-from-duration": true, "hours-from-duration": true,
	"minutes-from-duration": true, "seconds-from-duration": true, "adjust-date-to-timezone": true, "adjust-dateTime-to-timezone": true,
	"adjust-time-to-timezone": true, "implicit-timezone": true, "encode-for-uri": true,
}
