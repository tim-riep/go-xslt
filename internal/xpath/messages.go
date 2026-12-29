package xpath

import (
	"fmt"
	"iter"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What error messages say of values, names and places. All of it is worked out when
// an error is made; no step of an evaluation that succeeds may call it.

// DescribeValue words a value for an error message.
func DescribeValue(v Object) string {
	switch n := itemCount(v); n {
	case 0:
		return "the empty sequence"
	case 1:
		return describeItem(itemAt(v, 0))
	default:
		return fmt.Sprintf("a sequence of %d items starting with %s", n, describeItem(itemAt(v, 0)))
	}
}

func describeItem(it Item) string {
	switch v := it.(type) {
	case *Atomic:
		return v.T.String() + " " + ShortText(ToString(v))
	case string:
		return "xs:string " + ShortText(v)
	case float64:
		return "xs:double " + ShortText(ToString(v))
	case bool:
		return "xs:boolean " + ShortText(ToString(v))
	case *xmltree.Node:
		return describeNode(v)
	case *Map:
		return "a map"
	case *Array:
		return "an array"
	case *Function:
		return "a function item"
	}
	return fmt.Sprintf("%T", it)
}

func describeNode(n *xmltree.Node) string {
	name := n.Local()
	if p := n.Prefix(); p != "" {
		name = p + ":" + name
	}
	switch n.Kind {
	case xmltree.KindElement:
		switch {
		case len(n.Children) == 0:
			return "the empty element " + name
		case len(n.Children) == 1 && n.Children[0].Kind == xmltree.KindText:
			return "the element " + name + " with " + ShortText(n.Children[0].Value)
		}
		return "the element " + name
	case xmltree.KindAttribute:
		return "the attribute " + name + " with " + ShortText(n.Value)
	case xmltree.KindText:
		return "the text node " + ShortText(n.Value)
	case xmltree.KindDocument:
		return "a document node"
	case xmltree.KindComment:
		return "a comment"
	case xmltree.KindPI:
		return "the processing instruction " + name
	}
	return "a namespace node"
}

// ShortText is s in quotation marks, cut where it is long.
func ShortText(s string) string {
	const most = 40
	if len(s) > most {
		cut := most
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		return strconv.Quote(s[:cut]) + "…"
	}
	return strconv.Quote(s)
}

// DidYouMean is ` (did you mean "x"?)` for the candidate that name is most likely a
// slip of the pen for, or "".
func DidYouMean(name string, candidates iter.Seq[string]) string {
	most := min(1+len(name)/4, 3)
	if len(name) < 2 || len(name) > 60 {
		return ""
	}
	best := ""
	for c := range candidates {
		if c == name || len(c) < 2 || len(c)-len(name) > most || len(name)-len(c) > most {
			continue
		}
		d := editDistance(strings.ToLower(name), strings.ToLower(c))
		if d < most || d == most && (best == "" || c < best) {
			most, best = d, c
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(" (did you mean %q?)", best)
}

// editDistance counts the letters to add, drop, change or swap with the next one.
func editDistance(a, b string) int {
	before, last := make([]int, len(b)+1), make([]int, len(b)+1)
	row := make([]int, len(b)+1)
	for j := range last {
		last[j] = j
	}
	for i := 1; i <= len(a); i++ {
		row[0] = i
		for j := 1; j <= len(b); j++ {
			d := last[j-1]
			if a[i-1] != b[j-1] {
				d++
			}
			d = min(d, last[j]+1, row[j-1]+1)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d = min(d, before[j-2]+1)
			}
			row[j] = d
		}
		before, last, row = last, row, before
	}
	return last[len(b)]
}

// NoSuchFunction is the error of a call of a function that the namespace uri, one of
// the standard ones, does not have, or not with so many arguments. more are functions
// the host has there.
func NoSuchFunction(u NameUse, uri string, more *SigCatalog) error {
	var arities []int
	add := func(s *builtinSig) {
		for n := range maxNamedArity {
			if s != nil && s.hasArity(n) {
				arities = append(arities, n)
			}
		}
	}
	sig := builtinSigOf(uri, u.Local)
	add(sig)
	if lo, hi, ok := stdArity(uri, u.Local); ok && sig == nil {
		for n := lo; n <= hi && n < maxNamedArity; n++ {
			arities = append(arities, n)
		}
	}
	if uri == nsFn && more != nil {
		add(more.set[u.Local])
	}
	if len(arities) == 0 {
		return fmt.Errorf("err:XPST0017: there is no function %s()%s", u, DidYouMean(u.Local, func(yield func(string) bool) {
			for name := range sigSetFor(uri) {
				if !yield(name) {
					return
				}
			}
			if uri == nsXS {
				for name := range atomTypeByLocal {
					if !yield(name) {
						return
					}
				}
			}
			if uri == nsFn && more != nil {
				for name := range more.set {
					if !yield(name) {
						return
					}
				}
			}
		}))
	}
	slices.Sort(arities)
	arities = slices.Compact(arities)
	takes := strconv.Itoa(arities[0])
	switch last := arities[len(arities)-1]; {
	case last == maxNamedArity-1:
		takes += " or more"
	case len(arities) == 2:
		takes += " or " + strconv.Itoa(last)
	case len(arities) > 2:
		takes += " to " + strconv.Itoa(last)
	}
	return fmt.Errorf("err:XPST0017: %s() does not accept %d arguments, it takes %s", u, u.Arity, takes)
}

const maxNamedArity = 20

// found words the token that is not what the parser wants there, with its place where
// the parser knows the source.
func (p *parser) found() string {
	t := p.cur()
	if t.kind == tEOF {
		return "the end of the expression"
	}
	if at := p.place(); at >= 0 {
		return fmt.Sprintf("%q at character %d", t.text, utf8.RuneCountInString(p.src[:at])+1)
	}
	return strconv.Quote(t.text)
}

// place is where the current token begins in the source, or -1. A name or a literal is
// a part of the source; an operator, whose text is the lexer's own, is looked for
// behind the token before it.
func (p *parser) place() int {
	if p.src == "" || strings.Contains(p.src, "(:") {
		return -1
	}
	at, end := -1, 0
	for i := 0; i <= p.pos && i < len(p.toks); i++ {
		t := p.toks[i].text
		if t == "" {
			at = -1
			continue
		}
		off := uintptr(unsafe.Pointer(unsafe.StringData(t))) - uintptr(unsafe.Pointer(unsafe.StringData(p.src)))
		if off < uintptr(len(p.src)) {
			at = int(off)
		} else if n := strings.Index(p.src[end:], t); n >= 0 {
			at = end + n
		} else {
			at = -1
			continue
		}
		end = at + len(t)
	}
	return at
}
