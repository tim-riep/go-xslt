package xmltree

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// XML Inclusions (XInclude) Version 1.0, Second Edition: an xi:include element is
// replaced by the document, part of a document or text it names. The pointers supported
// are those a processor must know (§4.2): a name, and the schemes element() and xmlns().

const xiNS = "http://www.w3.org/2001/XInclude"

// maxIncludes is how many inclusions may stand within each other.
const maxIncludes = 1000

// includer is the work on one document.
type includer struct {
	files *fsaccess.Guard
	root  *Node // the document itself
	texts map[string]string
	size  expansion // what was read, and what came of it more than once
	done  int       // elements replaced
}

// infoset is a document that is worked on: the source, or one that is included (§4.2).
type infoset struct {
	text string
	uri  string // its base URI
	path string // what was read, "" for a source that came without a place
	ptr  string // the xpointer it was asked for with
	up   *infoset
	n    int // how many are above it
}

// Include replaces the xi:include elements of doc, which was parsed from src, if files
// says that the host wants that. uri is the document's, or empty: then references are
// resolved against the directory baseDir, if there is one. An error is a *ParseError.
func Include(doc *Node, src, uri, baseDir string, files *fsaccess.Guard) error {
	if !files.Includes() || doc == nil || !strings.Contains(src, xiNS) && doctypeAt(src) < 0 {
		return nil
	}
	s := &infoset{text: src, uri: uri}
	switch {
	case uri != "":
		if fileuri.IsRemote(uri) || fileuri.Local(uri) != uri {
			s.path = fileuri.Join("", uri)
		} else if !fileuri.HasScheme(uri) {
			s.path = fileuri.Clean(uri)
		}
	case baseDir != "":
		if abs, err := fileuri.Abs(baseDir); err == nil {
			s.uri = strings.TrimSuffix(placeURI(abs), "/") + "/"
		}
	}
	x := &includer{files: files, root: doc, texts: map[string]string{}}
	x.size.read = len(src)
	if s.path != "" {
		x.texts[s.path] = src
	}
	if err := x.document(doc, s, 0); err != nil {
		return err
	}
	if x.done > 0 {
		assignOrder(doc)
	}
	return nil
}

func placeURI(path string) string {
	if fileuri.IsRemote(path) {
		return path
	}
	return strings.ReplaceAll(fileuri.EscapedFromPath(path), " ", "%20")
}

// written is the name of an element as it is written.
func written(n *Node) string {
	if p := n.Prefix(); p != "" {
		return p + ":" + n.Local()
	}
	return n.Local()
}

// fatal is an error at the element el of s (§1.2: processing stops).
func fatal(el *Node, format string, args ...any) error {
	return &ParseError{Line: int(el.Line), Col: int(el.Col), Msg: "XInclude: " + fmt.Sprintf(format, args...)}
}

// document works on the content of a document node. Its element may be replaced by one
// element, comments and processing instructions only (§4.5).
func (x *includer) document(doc *Node, s *infoset, depth int) error {
	before := x.done
	at := RootElement(doc)
	if err := x.content(doc, s, depth, false); err != nil || x.done == before {
		return err
	}
	elems := 0
	for _, c := range doc.Children {
		if c.Kind == KindElement {
			elems++
		} else if c.Kind == KindText {
			return fatal(at, "text takes the place of the document element")
		}
	}
	if elems != 1 {
		return fatal(at, "%d elements take the place of the document element", elems)
	}
	return nil
}

// content replaces the inclusions among the children of parent and everything below.
func (x *includer) content(parent *Node, s *infoset, depth int, inFallback bool) error {
	if depth > MaxDepth {
		return errTooDeep
	}
	var out []*Node // the new list, once there is one
	for i, c := range parent.Children {
		if c.Kind != KindElement {
			if out != nil {
				out = appendMerged(out, c)
			}
			continue
		}
		items, replaced, err := x.element(c, s, depth, inFallback)
		if err != nil {
			return err
		}
		if !replaced {
			if out != nil {
				out = append(out, c)
			}
			continue
		}
		if out == nil {
			out = append(make([]*Node, 0, len(parent.Children)+len(items)), parent.Children[:i]...)
		}
		for _, it := range items {
			it.Parent = parent
			out = appendMerged(out, it)
		}
	}
	if out != nil {
		parent.Children = out
	}
	return nil
}

// appendMerged appends n, or its text to the text at the end of list.
func appendMerged(list []*Node, n *Node) []*Node {
	if n.Kind == KindText {
		if n.Value == "" {
			return list
		}
		if k := len(list) - 1; k >= 0 && list[k].Kind == KindText {
			list[k].AppendText(n.Value)
			return list
		}
	}
	return append(list, n)
}

// element works on the element el: replaced says that items take its place.
func (x *includer) element(el *Node, s *infoset, depth int, inFallback bool) (items []*Node, replaced bool, err error) {
	if el.Space() == xiNS {
		switch {
		case el.Local() == "include":
			items, err = x.include(el, s, depth)
			x.done++
			return items, true, err
		case el.Local() == "fallback":
			return nil, false, fatal(el, "%s stands outside an include element", written(el))
		case inFallback:
			return nil, false, fatal(el, "%s is not allowed in a fallback element", written(el))
		}
	}
	return nil, false, x.content(el, s, depth+1, inFallback)
}

// include gives what takes the place of el, an xi:include (§3.1, §4).
func (x *includer) include(el *Node, s *infoset, depth int) ([]*Node, error) {
	var fallback *Node
	for _, c := range el.Children {
		if c.Kind != KindElement || c.Space() != xiNS {
			continue
		}
		if c.Local() != "fallback" {
			return nil, fatal(c, "%s is not allowed in an include element", written(c))
		}
		if fallback != nil {
			return nil, fatal(c, "an include element has one fallback element at most")
		}
		fallback = c
	}
	href, _ := el.AttrLocal("href")
	href = TrimSpace(href)
	ptr, hasPtr := el.AttrLocal("xpointer")
	parse, hasParse := el.AttrLocal("parse")
	if !hasParse {
		parse = "xml"
	}
	for _, name := range [...]string{"accept", "accept-language"} {
		if v, _ := el.AttrLocal(name); strings.IndexFunc(v, func(r rune) bool { return r < 0x20 || r > 0x7E }) >= 0 {
			return nil, fatal(el, "%s has a character that an HTTP header cannot have", name)
		}
	}
	_, hasHref := el.AttrLocal("href")
	switch {
	case parse != "xml" && parse != "text":
		return nil, fatal(el, "parse is %q, neither \"xml\" nor \"text\"", parse)
	case strings.Contains(href, "#"):
		return nil, fatal(el, "href %q has a fragment identifier: the part of a document is named by xpointer", href)
	case parse == "text" && hasPtr:
		return nil, fatal(el, "xpointer is not allowed with parse=\"text\"")
	case !hasPtr && !hasHref:
		return nil, fatal(el, "an include element needs href or xpointer")
	}
	items, reason, err := x.target(el, s, href, parse, ptr, depth)
	if err != nil {
		return nil, err
	}
	if reason == nil {
		return items, nil
	}
	// A resource error (§4.4).
	if fallback == nil {
		what := href
		if what == "" {
			what = ptr
		}
		return nil, fatal(el, "%q cannot be included, and there is no fallback: %v", what, reason)
	}
	if err := x.content(fallback, s, depth, true); err != nil {
		return nil, err
	}
	place(fallback.Children, el.Parent, s.uri, s.uri)
	return fallback.Children, nil
}

// target gives the included items of el, ready to stand in its place. reason is a
// resource error, err a fatal one.
func (x *includer) target(el *Node, s *infoset, href, parse, ptr string, depth int) (items []*Node, reason, err error) {
	path := s.path
	if href != "" {
		base := baseOf(el, s.uri)
		if base == "" && x.files.NoFile(href) {
			return nil, errors.New("the document has no base URI"), nil
		}
		path = fileuri.Clean(x.files.Resolve(fileuri.SourceDir(base, ""), href))
	} else if parse == "text" && path == "" {
		return nil, errors.New("the document has no URI"), nil
	}
	if parse == "text" {
		text, reason := x.text(el, path)
		if errors.Is(reason, ErrOctets) || reason == nil && !utf8.ValidString(text) {
			return nil, nil, fatal(el, "%s: %v", path, ErrOctets)
		}
		if reason != nil {
			return nil, reason, nil
		}
		if r, bad := firstNonXMLChar(text); bad {
			return nil, nil, fatal(el, "the text of %s has the character #x%X, which XML does not allow", path, r)
		}
		if err := x.charge(el, path, len(text)); err != nil {
			return nil, nil, err
		}
		return []*Node{{Kind: KindText, Value: text, Line: el.Line, Col: el.Col}}, nil, nil
	}

	n := &infoset{uri: s.uri, path: path, ptr: TrimSpace(ptr), up: s, n: s.n + 1}
	same := href == "" || // the source, where it has no path, is the same document only so
		path == s.path && path != ""
	for up := s; up != nil; up = up.up {
		if up.path == n.path && up.ptr == n.ptr && (up.path != "" || same) {
			return nil, nil, fatal(el, "the document includes itself (%s)", strings.TrimSpace(path+" "+ptr))
		}
	}
	if n.n > maxIncludes {
		return nil, nil, fatal(el, "more than %d inclusions within each other (implementation limit)", maxIncludes)
	}
	if same {
		n.text = s.text
	} else {
		n.uri = placeURI(path)
		var ok bool
		if n.text, ok = x.texts[path]; !ok {
			if n.text, reason = x.files.ReadText(path); reason != nil {
				return nil, fsaccess.Reason(reason), nil
			}
		}
	}
	if err := x.charge(el, path, len(n.text)); err != nil {
		return nil, nil, err
	}
	x.texts[path] = n.text
	dir := ""
	if !fileuri.IsRemote(path) && path != "" { // (a remote DOCTYPE names no file of the host)
		dir = filepath.Dir(path)
	}
	// Every inclusion has a tree of its own, for its nodes become part of the result.
	doc, err := ParseLenient11WithBaseFS(n.text, dir, x.files)
	if err != nil {
		if _, e := DecodeTextIn(nil, cmp.Or(xmlDeclEncoding(n.text), "utf-8")); e != nil {
			return nil, e, nil
		}
		return nil, nil, x.within(el, n, err)
	}
	if doctypeAt(n.text) >= 0 {
		if x.size.add(textSize(doc)) != nil {
			return nil, nil, fatal(el, "the included documents expand to more than %d bytes (implementation limit)", x.size.limit())
		}
	}
	intra := same && ptr != ""
	if !intra {
		// The pointer is one into the document with its own inclusions done; within
		// the same document, into the document as it was written (§4.2, §4.5).
		if err := x.document(doc, n, depth); err != nil {
			return nil, nil, x.within(el, n, err)
		}
	}
	items = doc.Children
	if ptr != "" {
		found, err := pointTo(doc, ptr)
		if err != nil {
			return nil, err, nil
		}
		if intra {
			its, replaced, err := x.element(found, n, depth, false)
			if err != nil {
				return nil, nil, err
			}
			if items = its; !replaced {
				items = []*Node{found}
			}
		} else {
			items = []*Node{found}
		}
	}
	x.take(doc)
	place(items, el.Parent, n.uri, s.uri)
	return items, nil, nil
}

// charge counts what is read: a text that is used again counts as expanded, as the one
// of an entity does.
func (x *includer) charge(el *Node, path string, n int) error {
	if _, again := x.texts[path]; !again {
		x.texts[path] = ""
		x.size.read += n
		n = 0
	}
	if x.size.add(n+64) != nil {
		return fatal(el, "the inclusions expand the document to more than %d bytes (implementation limit)", x.size.limit())
	}
	return nil
}

func textSize(n *Node) int {
	k := len(n.Value)
	for _, a := range n.Attrs {
		k += len(a.Value)
	}
	for _, c := range n.Children {
		k += textSize(c)
	}
	return k
}

// within is an error of the included document n, found at el.
func (x *includer) within(el *Node, n *infoset, err error) error {
	where := n.path
	if pe := (*ParseError)(nil); errors.As(err, &pe) && pe.Line > 0 {
		where += fmt.Sprintf(" (line %d, column %d)", pe.Line, pe.Col)
	}
	return fatal(el, "%s: %s", where, strings.TrimPrefix(err.Error(), "XInclude: "))
}

// take keeps of an included document what belongs to a document as a whole.
func (x *includer) take(doc *Node) {
	if !doc.BindsNoXSI() {
		x.root.flags &^= nodeFlagNoXSI
	}
	// (Of two unparsed entities with one name the first one counts. §4.5.1 has an error
	// for that, where both are referred to.)
	if more := doc.Unparsed(); len(more) > 0 {
		all := map[string]UnparsedEntity{}
		for _, m := range [...]map[string]UnparsedEntity{more, x.root.Unparsed()} {
			for name, e := range m {
				all[name] = e
			}
		}
		x.root.SetUnparsed(all)
	}
}

// text reads a resource as text (§4.3).
func (x *includer) text(el *Node, path string) (string, error) {
	b, err := x.files.ReadFile(path)
	if err != nil {
		return "", fsaccess.Reason(err)
	}
	charset := ""
	if fileuri.IsRemote(path) {
		if r, err := x.files.Network().Fetch(path); err == nil { // (the answer just given)
			charset = r.Charset
		}
	}
	if charset == "" {
		if n := strings.ToLower(filepath.Ext(path)); n == ".xml" || n == ".xsl" || n == ".xslt" || n == ".xsd" {
			charset = xmlDeclEncoding(decodeBOM(string(b)))
		}
	}
	if charset == "" {
		charset, _ = el.AttrLocal("encoding")
	}
	if TrimSpace(charset) == "" {
		charset = "UTF-8"
	}
	return DecodeTextIn(b, charset)
}

func firstNonXMLChar(s string) (rune, bool) {
	for _, r := range s {
		if !isXMLChar(r) {
			return r, true
		}
	}
	return 0, false
}

// baseOf is the base URI of an element in a document with the base URI doc (XML Base).
func baseOf(n *Node, doc string) string {
	var bases []string
	for ; n != nil && n.Kind == KindElement; n = n.Parent {
		if b, ok := n.Attr(xmlNS, "base"); ok {
			bases = append(bases, b)
		}
		if b := n.EntityBase(); b != "" {
			doc = b
			break
		}
	}
	for _, b := range slices.Backward(bases) {
		ref, err := url.Parse(TrimSpace(b))
		if err != nil {
			continue
		}
		if on, err := url.Parse(doc); err == nil && doc != "" {
			ref = on.ResolveReference(ref)
		}
		doc = ref.String()
	}
	return doc
}

func langOf(n *Node) string {
	for ; n != nil && n.Kind == KindElement; n = n.Parent {
		if l, ok := n.Attr(xmlNS, "lang"); ok {
			return l
		}
	}
	return ""
}

// place prepares items, still in their document (base URI from), to become children of
// parent (to): their base URI, language and namespaces stay what they are (§4.5.4 to
// §4.5.6).
func place(items []*Node, parent *Node, from, to string) {
	pbase, plang := baseOf(parent, to), langOf(parent)
	for _, it := range items {
		if it.Kind != KindElement {
			continue
		}
		base, lang := baseOf(it, from), langOf(it)
		it.Attrs = it.Attrs[:len(it.Attrs):len(it.Attrs)]
		if it.Parent != nil && it.Parent.Kind == KindElement {
			own := map[string]bool{}
			for _, d := range it.NSDecls() {
				own[d.Local()] = true
			}
			scope := it.InScopeNamespaces()
			for _, p := range sortedKeys(scope) {
				if own[p] || p == "xml" || scope[p] == "" {
					continue
				}
				if u, ok := parent.LookupPrefix(p); !ok || u != scope[p] {
					it.AddNS(&Node{Kind: KindNamespace, NameRef: &Name{Local: p}, Value: scope[p], Parent: it})
				}
			}
		}
		if base != pbase && base != "" {
			it.SetAttr(Name{Space: xmlNS, Local: "base", Prefix: "xml"}, base)
		}
		if !strings.EqualFold(lang, plang) {
			it.SetAttr(Name{Space: xmlNS, Local: "lang", Prefix: "xml"}, lang)
		}
	}
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// pointTo finds the element a pointer names (XPointer Framework; XPointer element()
// Scheme). Of several parts the first one counts that finds something; a scheme that is
// not known finds nothing.
func pointTo(doc *Node, ptr string) (*Node, error) {
	ptr = TrimSpace(ptr)
	if IsNCName(ptr) {
		if n := elementByID(doc, ptr); n != nil {
			return n, nil
		}
		return nil, fmt.Errorf("no element has the ID %q", ptr)
	}
	for rest := ptr; rest != ""; rest = strings.TrimLeft(rest, " \t\r\n") {
		name, after, ok := strings.Cut(rest, "(")
		if !ok || !IsName(name) || strings.HasPrefix(name, ":") || strings.HasSuffix(name, ":") || strings.Count(name, ":") > 1 {
			return nil, fmt.Errorf("%q is not an XPointer", ptr)
		}
		// The data of a part: parentheses are balanced or escaped by ^.
		var data strings.Builder
		level, i := 1, 0
		for ; i < len(after); i++ {
			c := after[i]
			if c == '^' {
				if i++; i >= len(after) || strings.IndexByte("^()", after[i]) < 0 {
					return nil, fmt.Errorf("%q is not an XPointer: ^ stands before ^, ( or ) only", ptr)
				}
				c = after[i]
			} else if c == '(' {
				level++
			} else if c == ')' {
				if level--; level == 0 {
					break
				}
			}
			data.WriteByte(c)
		}
		if level > 0 {
			return nil, fmt.Errorf("%q is not an XPointer: a parenthesis is not closed", ptr)
		}
		rest = after[i+1:]
		if name == "element" {
			n, err := childSequence(doc, data.String())
			if n != nil || err != nil {
				return n, err
			}
		}
	}
	return nil, fmt.Errorf("the XPointer %q finds nothing (supported are a name and element())", ptr)
}

// childSequence finds /1/4/3, name or name/4/3.
func childSequence(doc *Node, data string) (*Node, error) {
	id, seq, more := strings.Cut(data, "/")
	at := doc
	if id != "" {
		if !IsNCName(id) {
			return nil, fmt.Errorf("element(%s) is not an XPointer", data)
		}
		at = elementByID(doc, id)
	} else if !more {
		return nil, errors.New("element() needs a name or a child sequence")
	}
	if !more {
		return at, nil
	}
	for _, step := range strings.Split(seq, "/") {
		k, err := strconv.Atoi(step)
		if err != nil && !errors.Is(err, strconv.ErrRange) || step[0] < '1' || step[0] > '9' {
			return nil, fmt.Errorf("element(%s) is not an XPointer", data)
		}
		if at == nil {
			continue // (the rest may still be wrong)
		}
		var next *Node
		for _, c := range at.Children {
			if c.Kind == KindElement {
				if k--; k == 0 {
					next = c
					break
				}
			}
		}
		at = next
	}
	return at, nil
}

func elementByID(n *Node, id string) *Node {
	for _, a := range n.Attrs {
		if a.Value == id && (a.IDKind() == IDKindID || a.Local() == "id" && a.Space() == xmlNS) {
			return n
		}
	}
	for _, c := range n.Children {
		if c.Kind == KindElement {
			if f := elementByID(c, id); f != nil {
				return f
			}
		}
	}
	return nil
}
