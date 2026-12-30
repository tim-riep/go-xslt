package xpath

import "github.com/tim-riep/go-xslt/internal/xmltree"

// placesOf is the other form of
//
//	for $i in 1 to count($nodes) return $i[$nodes[$i] is $node]
//
// (functx:index-of-node, also written with "if ($nodes[$i] is $node) then $i else ()"): the
// places of one node in a list, found by going through the list once.
type placesOf struct {
	Expr  // nil: it is never evaluated
	nodes *VarRef
	node  Expr
}

func (n *ForExpr) placesForm(ctx *Context) *placesOf {
	if len(n.Binds) != 1 {
		return nil
	}
	b := n.Binds[0]
	over, ok := b.Seq.(*RangeExpr)
	if !ok {
		return nil
	}
	i := varName{b.Prefix, b.Local}
	if !isOne(over.From) {
		return nil
	}
	count, ok := over.To.(*FuncCall)
	if !ok || count.Prefix != "" || count.Local != "count" || len(count.Args) != 1 {
		return nil
	}
	nodes, ok := count.Args[0].(*VarRef)
	if !ok || isVarRef(nodes, i) {
		return nil
	}
	var test Expr
	switch v := n.Body.(type) {
	case *FilterExpr:
		if !isVarRef(v.Primary, i) || len(v.Preds) != 1 {
			return nil
		}
		test = v.Preds[0]
	case *IfExpr:
		if none, isSeq := v.Else.(*SequenceExpr); !isVarRef(v.Then, i) || !isSeq || len(none.Items) != 0 {
			return nil
		}
		test = v.Cond
	}
	c, ok := test.(*CompareExpr)
	if !ok || c.Kind != compNode || c.Op != "is" {
		return nil
	}
	list, node := c.L, c.R
	at := func(e Expr) bool { // $nodes[$i]
		f, ok := e.(*FilterExpr)
		return ok && isVarRef(f.Primary, varName{nodes.Prefix, nodes.Local}) && len(f.Preds) == 1 && isVarRef(f.Preds[0], i)
	}
	if !at(list) {
		list, node = node, list
	}
	if !at(list) || walkVarRefs(node, i, nil) || callsOut(node) || !focusFree(node, ctx) {
		return nil
	}
	return &placesOf{nodes: nodes, node: node}
}

func isVarRef(e Expr, v varName) bool {
	r, ok := e.(*VarRef)
	return ok && r.Prefix == v.prefix && r.Local == v.local
}

// find gives the places; ok is false when the loop has to be evaluated as it is written.
func (p *placesOf) find(ctx *Context) (v Object, ok bool) {
	if disableLazy {
		return nil, false
	}
	list, err := evalExpr(p.nodes, ctx)
	if err != nil {
		return nil, false
	}
	nodes, isSet := list.(NodeSet)
	if !isSet || len(nodes) == 0 {
		return nil, false
	}
	x, err := evalExpr(p.node, ctx)
	if err != nil {
		return nil, false
	}
	var one *xmltree.Node
	switch x := x.(type) {
	case *xmltree.Node:
		one = x
	case NodeSet:
		if len(x) == 1 {
			one = x[0]
		}
	}
	if one == nil || one.Kind == xmltree.KindText || one.Kind == xmltree.KindNamespace {
		return nil, false // (a text node may stand for a value, namespace nodes are no two of one)
	}
	first, more := 0, Sequence(nil)
	for i, n := range nodes {
		if n == one {
			if first == 0 {
				first = i + 1
			} else {
				if more == nil {
					more = Sequence{NewInteger(int64(first))}
				}
				more = append(more, NewInteger(int64(i+1)))
			}
		} else if n.Kind == xmltree.KindText && n.RealItem() != nil {
			return nil, false
		}
	}
	switch {
	case first == 0:
		return emptySeq, true
	case more == nil:
		return NewInteger(int64(first)), true
	}
	return more, true
}
