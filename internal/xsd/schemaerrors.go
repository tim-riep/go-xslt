package xsd

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// All the errors of a schema, not only the first one.
//
// The first error ends a compile, and it is what counts. Where the host wants the
// others too (MoreErrors), the schema is then compiled once more by a compiler that
// notes an error and goes on with the next element or component. What that one
// accepts or refuses decides nothing, so where going on would only report
// consequences of an error, it does not.

// schemaErrorsMost is the number of errors that are looked for.
const schemaErrorsMost = 50

// schemaErrors are the errors of the second compile.
type schemaErrors struct {
	errs []*Error
	// bad are the names of components that have an error or refer to one that has.
	bad map[xname]bool
	// tainted says so of the component being compiled: only an error about a name
	// is one of its own then.
	tainted bool
	mark    int // the number of errors before the component
}

var errStopSchema = errors.New("enough errors")

// MoreErrors gives first, the error with which compiling the schema documents ended,
// and after it the other errors they have, in the order of the documents.
func MoreErrors(ctx context.Context, first error, docs []string, baseDir string, v Version, files *fsaccess.Guard) []error {
	var fe *Error
	if !errors.As(first, &fe) || errors.Is(first, ErrUnsupported) {
		return []error{first}
	}
	found := &schemaErrors{bad: map[xname]bool{}}
	func() {
		// Whatever trips over a component that was not compiled: the errors found
		// until then are right.
		defer func() { _ = recover() }()
		_, err := compileWith(ctx, suppliedDocs(docs), baseDir, v, false, files, nil, found)
		if e, ok := err.(*Error); ok {
			found.errs = append(found.errs, e) // where nothing could go on
		}
	}()
	type place struct {
		doc       string
		line, col int
	}
	of := func(e *Error) place { return place{e.Document, e.Line, e.Col} }
	seen := map[place]bool{of(fe): true}
	order := map[string]int{"": 0}
	var rest []*Error
	for _, e := range found.errs {
		if e.Line == 0 || seen[of(e)] {
			continue // without a place, it may be the first error again
		}
		seen[of(e)] = true
		if _, ok := order[e.Document]; !ok {
			order[e.Document] = len(order)
		}
		rest = append(rest, e)
	}
	slices.SortStableFunc(rest, func(a, b *Error) int {
		return cmp.Or(cmp.Compare(order[a.Document], order[b.Document]), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
	})
	out := []error{first}
	for _, e := range rest {
		out = append(out, e)
	}
	return out
}

// goOn notes err and reports whether to go on with what comes next; in the compile
// that counts (c.found is nil) that is never so.
func (c *compiler) goOn(err error) bool {
	f := c.found
	if f == nil {
		return false
	}
	e, ok := err.(*Error)
	if !ok || len(f.errs) >= schemaErrorsMost {
		return false
	}
	if f.tainted && e.Code != "src-resolve" {
		return true
	}
	c.explainUnread(err)
	c.placeError(err)
	f.errs = append(f.errs, e)
	return true
}

// startComponent prepares for the errors of the component of node.
func (c *compiler) startComponent(node *xmltree.Node) {
	c.sch.poll()
	if f := c.found; f != nil {
		f.tainted, f.mark = f.refersToBad(node), len(f.errs)
	}
}

// endComponent notes err, with which compiling the component k ended (nil: none), and
// reports whether to go on.
func (c *compiler) endComponent(k xname, err error) bool {
	f := c.found
	if f == nil {
		return err == nil
	}
	if err != nil && !c.goOn(err) {
		return false
	}
	if f.tainted || err != nil || len(f.errs) > f.mark {
		f.bad[k] = true
	}
	f.tainted = false
	return true
}

// refersToBad reports whether node or something in it refers to a bad component.
func (f *schemaErrors) refersToBad(node *xmltree.Node) bool {
	if len(f.bad) == 0 {
		return false
	}
	for _, a := range node.Attrs {
		if a.Space() != "" {
			continue
		}
		switch a.Local() {
		case "base", "type", "ref", "itemType", "memberTypes", "substitutionGroup":
			for _, q := range xmltree.Fields(a.Value) {
				if f.bad[resolveQName(node, q)] {
					return true
				}
			}
		}
	}
	for _, ch := range node.Children {
		if ch.Kind == xmltree.KindElement && f.refersToBad(ch) {
			return true
		}
	}
	return false
}

// checkGrammar is validateAttrValues and validateSchemaAttrs of the element el and
// what it holds, going on after an error.
func (c *compiler) checkGrammar(el *xmltree.Node, ids map[string]bool) error {
	if el.Kind != xmltree.KindElement {
		return nil
	}
	for _, err := range []error{checkAttrValues(el, ids, c.sch.version), locateSchemaError(checkSchemaElement(el, c.sch.version), el)} {
		if err != nil {
			at := el
			if e, ok := err.(*Error); ok && e.at != nil {
				at = e.at
			}
			if !c.goOn(err) {
				return errStopSchema
			}
			// The component it is in.
			for n := at; n.Parent != nil; n = n.Parent {
				if n.Parent.Local() == "schema" && n.Parent.Space() == xsNS {
					tns, _ := n.Parent.AttrLocal("targetNamespace")
					c.found.bad[xname{tns, declName(n)}] = true
				}
			}
			break
		}
	}
	if el.Space() != xsNS || el.Local() == "appinfo" || el.Local() == "documentation" {
		return nil
	}
	for _, ch := range el.Children {
		if err := c.checkGrammar(ch, ids); err != nil {
			return err
		}
	}
	return nil
}
