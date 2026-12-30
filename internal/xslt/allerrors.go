package xslt

import (
	"cmp"
	"slices"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// All the static errors of a stylesheet, not only the first one.
//
// The first error ends a compile, and it is what counts. Where the host wants the
// others too (CompileOptions.AllErrors), the stylesheet is then compiled once more
// with a compiler that notes an error and goes on with the next instruction or
// declaration. What that one accepts or refuses decides nothing, so a check may
// give up there whenever going on would only report consequences.

// moreErrorsMost is the number of errors that are looked for.
const moreErrorsMost = 50

// foundErrors are the errors of the second compile.
type foundErrors struct {
	errs   []*CompileError
	at     map[*xmltree.Node]bool // elements with an error: one is enough for each
	failed map[string]bool        // names of declarations that were not compiled
}

// More are the other errors of a stylesheet that cannot be compiled, in the order in
// which they stand there (CompileOptions.AllErrors).
func (e *CompileError) More() []*CompileError { return e.more }

// withMore gives first, the error of a compile, the errors that another one finds.
func withMore(first error, again func(*foundErrors) error) error {
	ce, ok := first.(*CompileError)
	if !ok {
		ce = &CompileError{Msg: first.Error()}
	}
	found := &foundErrors{at: map[*xmltree.Node]bool{}, failed: map[string]bool{}}
	func() {
		// Whatever trips over something that did not compile: the errors
		// found until then are right.
		defer func() { _ = recover() }()
		if err := again(found); err != nil {
			found.add(nil, err)
		}
	}()
	place := func(e *CompileError) [2]any { return [2]any{[2]int{e.Line, e.Col}, e.Module()} }
	out := *ce
	out.more = nil
	seen := map[[2]any]bool{place(ce): true}
	for _, e := range found.errs {
		if e.Line == 0 || seen[place(e)] {
			continue // without a place, it may be the first error again
		}
		seen[place(e)] = true
		out.more = append(out.more, e)
	}
	// In the order of the text; the modules in the order in which one was met first.
	modules := map[string]int{"": 0}
	for _, e := range out.more {
		if _, ok := modules[e.Module()]; !ok {
			modules[e.Module()] = len(modules)
		}
	}
	slices.SortStableFunc(out.more, func(a, b *CompileError) int {
		return cmp.Or(cmp.Compare(modules[a.Module()], modules[b.Module()]), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Col, b.Col))
	})
	return &out
}

// add notes err, which arose at el, and reports whether to go on; without a second
// compile (f is nil) that is never so.
func (f *foundErrors) add(el *xmltree.Node, err error) bool {
	if f == nil {
		return false
	}
	ce := placed(el, err)
	if ce.el != nil {
		if f.at[ce.el] {
			return true
		}
		f.at[ce.el] = true
	}
	if len(f.errs) >= moreErrorsMost {
		return false
	}
	f.errs = append(f.errs, ce)
	return true
}

// placed is err with a place, that of el if it has none.
func placed(el *xmltree.Node, err error) *CompileError {
	ce, ok := err.(*CompileError)
	if !ok || ce.Line == 0 && el != nil {
		ce = errAt(el, "%s", err.Error())
	}
	return ce
}

// addDecl is add for a declaration that was not compiled.
func (f *foundErrors) addDecl(el *xmltree.Node, err error) bool {
	if f == nil {
		return false
	}
	if name, ok := el.AttrLocal("name"); ok {
		f.failed[localPart(name)] = true
	}
	return f.add(el, err)
}

// localPart is what a lexical QName or Q{uri}local calls the thing.
func localPart(name string) string {
	name = xmltree.TrimSpace(name)
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == ':' || name[i] == '}' {
			return name[i+1:]
		}
	}
	return name
}

// validate is validateTree that goes on after an error.
func (f *foundErrors) validate(root *xmltree.Node) {
	if root.Kind != xmltree.KindElement {
		return
	}
	elemTables.Do(makeElemTables)
	var specs specCache
	var walk func(el *xmltree.Node, spec, parent *vSpec)
	walk = func(el *xmltree.Node, spec, parent *vSpec) {
		var err error
		switch {
		case spec == notXSLT:
			err = validateLREAttrs(el)
		case spec == unknownXSLT && inForwardsCompatScope(el):
			return
		default:
			err = validateXSLTElement(el, spec, parent, &specs)
		}
		if err != nil {
			f.add(el, err)
			if spec == unknownXSLT {
				return
			}
		}
		for _, ch := range el.Children {
			if ch.Kind != xmltree.KindElement {
				if ch.Kind == xmltree.KindText && spec.sheet && xmltree.TrimSpace(ch.Value) != "" {
					f.add(el, errAt(el, "err:XTSE0120: text is not allowed at the top level of a stylesheet"))
				}
				continue
			}
			chSpec := specs.of(ch)
			if isDataElement(ch) {
				continue
			}
			if spec.sheet && chSpec != notXSLT && !validTopLevelDecls[ch.Local()] && inForwardsCompatScope(ch) {
				continue
			}
			walk(ch, chSpec, spec)
		}
	}
	walk(root, specs.of(root), specs.parentOf(root))
}

// names looks for what the declarations of the stylesheet do not have: templates that
// are called, variables and functions that are referred to.
func (f *foundErrors) names(c *compiler, ss *Stylesheet) {
	if ss.pkgs != nil {
		return // what a name means there takes a stylesheet without errors
	}
	var walk func(el *xmltree.Node)
	walk = func(el *xmltree.Node) {
		if isDataElement(el) {
			return
		}
		if el.Space() == NS && el.Local() == "call-template" {
			if name, ok := el.AttrLocal("name"); ok && !f.failed[localPart(name)] {
				if err := checkOneCallTemplate(ss, el, name); err != nil {
					f.add(el, err)
				}
			}
		}
		for _, ch := range el.Children {
			if ch.Kind == xmltree.KindElement {
				walk(ch)
			}
		}
	}
	for _, r := range c.moduleRoots {
		walk(r)
	}
	if err := c.checkOpenNames(ss); err != nil {
		f.add(nil, err)
	}
}

// openName reports whether to go on after a name that nothing declares.
func (f *foundErrors) openName(o openName, err error) bool {
	if f == nil {
		return false
	}
	return f.failed[o.name.Local] || f.add(o.el, err)
}
