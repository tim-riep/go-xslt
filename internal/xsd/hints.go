package xsd

import (
	"context"
	"errors"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// What a message says beyond the defect: the values allowed, the name that was
// probably meant. Error.more works it out when the error is reported (stampLoc);
// many an error is not, as that of a union's member which does not take a value.

// withMore gives e the rest of its message.
func withMore(e *Error, more func() string) *Error {
	e.more = more
	return e
}

// namedMost and namedLen bound the list of allowed values in a message.
const (
	namedMost = 8
	namedLen  = 160
)

func errEnumeration(f *facetSet, v string) *Error {
	return withMore(invalidf("cvc-enumeration-valid", "value %q is not in the enumeration", v), func() string {
		if len(f.enumeration) <= namedMost {
			names := make([]string, len(f.enumeration))
			for i, e := range f.enumeration {
				names[i] = strconv.Quote(e)
			}
			if list := " (" + strings.Join(names, ", ") + ")"; len(list) <= namedLen {
				return list
			}
		}
		return xpath.DidYouMean(v, slices.Values(f.enumeration))
	})
}

func errPattern(group []*xpath.FacetPattern, v string) *Error {
	return withMore(invalidf("cvc-pattern-valid", "value %q does not match the required pattern", v), func() string {
		var b strings.Builder
		for i, p := range group {
			if i > 0 {
				b.WriteString(" or")
			}
			b.WriteString(" " + p.Pattern())
			if b.Len() > namedLen {
				return ""
			}
		}
		return b.String()
	})
}

// valueOf is ": " and the value v, for a message about its length or digits.
func valueOf(v string) string { return ": " + xpath.ShortText(v) }

// nameHint is what a message adds to the name n that nothing declares: the namespace
// in which there is one, or a name that is nearly the same.
func nameHint(n xname, declared iter.Seq[xname]) string {
	var other *xname
	for d := range declared {
		if d.Local == n.Local && d.Space != n.Space && (other == nil || d.Space < other.Space) {
			other = &d
		}
	}
	if other != nil {
		if other.Space == "" {
			return " (the schema has it in no namespace)"
		}
		return " (the schema has it in the namespace " + strconv.Quote(other.Space) + ")"
	}
	return xpath.DidYouMean(n.Local, func(yield func(string) bool) {
		for d := range declared {
			if d.Space == n.Space && !yield(d.Local) {
				return
			}
		}
	})
}

// errNotDeclared is the error for a document element without a declaration.
func (s *Schema) errNotDeclared(name xname, root *xmltree.Node) *Error {
	return withMore(invalidf("cvc-elt.1", "element %s is not declared", name), func() string {
		if why := s.unusedHints(root); why != "" {
			return why
		}
		if len(s.elements) == 0 {
			return " (there is no schema with element declarations)"
		}
		return nameHint(name, func(yield func(xname) bool) {
			for n := range s.elements {
				if !yield(n) {
					return
				}
			}
		})
	})
}

// unusedHints says why the schema documents that root's xsi:schemaLocation or
// xsi:noNamespaceSchemaLocation names are not in use, "" when they are.
func (s *Schema) unusedHints(root *xmltree.Node) string {
	pairs, _ := root.Attr(xsiNS, "schemaLocation")
	f := xmltree.Fields(pairs)
	if len(f)%2 != 0 {
		return " (xsi:schemaLocation holds pairs of a namespace and a location, but has " + strconv.Itoa(len(f)) + " parts)"
	}
	var locs []string
	for i := 1; i < len(f); i += 2 {
		locs = append(locs, f[i])
	}
	if v, ok := root.Attr(xsiNS, "noNamespaceSchemaLocation"); ok {
		locs = append(locs, xmltree.TrimSpace(v))
	}
	files := s.files.Fresh()
	for _, loc := range locs {
		path := fileuri.Clean(files.Resolve(s.baseDir, loc))
		if d, ok := s.loaded[path]; ok && d.err == nil {
			continue
		}
		not := " (the schema document " + strconv.Quote(loc) + " was not used: "
		if files.Unread(path) {
			return not + "network access is not allowed)"
		}
		text, err := files.ReadText(path)
		if err != nil {
			return not + fsaccess.Reason(err).Error() + ")"
		}
		if _, err := compile(context.Background(), []sourceDoc{{text, path}}, s.baseDir, s.version, false, files, nil); err != nil {
			at := ""
			var e *Error
			if errors.As(err, &e) && e.Line > 0 {
				at = "line " + strconv.Itoa(e.Line) + ": "
			}
			return not + at + err.Error() + ")"
		}
	}
	return ""
}

// errTextInContent is the error for text beside the children of el, at its place.
func (s *Schema) errTextInContent(el *xmltree.Node) *Error {
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindText && nonWSText(ch.Value) {
			e := invalidf("cvc-complex-type.2.3", "text %s is not allowed in %s, which has only elements",
				xpath.ShortText(xmltree.TrimSpace(ch.Value)), nameOf(el))
			e.Line, e.Col = int(ch.Line), int(ch.Col)
			return e
		}
	}
	return invalidf("cvc-complex-type.2.3", "text is not allowed in %s, which has only elements", nameOf(el))
}

func errAttrNotAllowed(name xname, uses []*attrUse) *Error {
	return withMore(invalidf("cvc-complex-type.3.2.2", "attribute %s is not allowed", name), func() string {
		return nameHint(name, func(yield func(xname) bool) {
			for _, u := range uses {
				if !u.prohibited && !yield(u.decl.name) {
					return
				}
			}
		})
	})
}

// childHint is nameHint for the child element k that the model p does not have.
func (s *Schema) childHint(p *particle, k *xmltree.Node) string {
	decls := map[xname]*ElementDecl{}
	s.contentDecls(p, decls)
	name := nameOf(k)
	if decls[name] != nil {
		return ""
	}
	return nameHint(name, func(yield func(xname) bool) {
		for n, d := range decls {
			if !d.abstract && !yield(n) {
				return
			}
		}
	})
}

// ofAttr puts the attribute's name in front of what is wrong with its value.
func ofAttr(name xname, err error) error {
	if e, ok := err.(*Error); ok {
		e.Message = "attribute " + name.String() + ": " + e.Message
	}
	return err
}

// builtinHint names the built-in type that name is probably meant to be.
func builtinHint(name string) string { return xpath.DidYouMean(name, xpath.AtomTypeNames()) }

// attrHint does the same for an attribute of a schema element.
func attrHint(spec schemaElem, name string) string {
	return xpath.DidYouMean(name, maps.Keys(spec.attrs))
}

// elementHint does it for an element of a schema document, unless there is one of the
// name, which only stands in the wrong place.
func elementHint(allowed map[string]bool, name string) string {
	if _, known := schemaElems[name]; known {
		return ""
	}
	return xpath.DidYouMean(name, maps.Keys(allowed))
}
