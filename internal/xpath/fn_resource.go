package xpath

import (
	"fmt"
	"github.com/tim-riep/go-xslt/internal/lazyre"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

func init() {
	coreFuncs["parse-xml"] = fnParseXML
	coreFuncs["parse-xml-fragment"] = fnParseXMLFragment
	coreFuncs["unparsed-text"] = fnUnparsedText
	coreFuncs["unparsed-text-lines"] = fnUnparsedTextLines
	coreFuncs["unparsed-text-available"] = fnUnparsedTextAvailable
	coreFuncs["doc"] = fnDoc
	coreFuncs["collection"] = fnCollection
	coreFuncs["uri-collection"] = fnURICollection
	coreFuncs["doc-available"] = fnDocAvailable
	// The engine exposes no environment variables (a conforming choice); the
	// FOTS tests are all guarded by "empty($all) or …".
	coreFuncs["environment-variable"] = func(c *Context, a []Object) (Object, error) {
		items := Items(arg(a, 0))
		if len(items) != 1 || !qnStringy(items[0]) {
			return nil, fmt.Errorf("err:XPTY0004: environment-variable expects a single xs:string")
		}
		return emptySeq, nil
	}
	coreFuncs["available-environment-variables"] = func(c *Context, a []Object) (Object, error) { return emptySeq, nil }
}

// ResolveAgainstBase is the exported form of resolveAgainstBase, for a host
// (internal/xslt's fn:transform bridge) that needs the identical
// fn:doc/unparsed-text URI-resolution rule outside this package.
func ResolveAgainstBase(base, ref string) string { return resolveAgainstBase(base, ref) }

// resolveAgainstBase resolves a possibly-relative URI reference against the
// static base URI, matching the resolution fn:unparsed-text/doc apply.
func resolveAgainstBase(base, ref string) string {
	if base == "" {
		return ref
	}
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// reEncodingName matches the XML EncName production; an encoding argument that
// fails it is FOUT1190 (fn-unparsed-text-036: "123").
var reEncodingName = lazyre.New(`^[A-Za-z][A-Za-z0-9._-]*$`)

func validEncodingName(s string) bool { return reEncodingName().MatchString(s) }

// hrefArg returns the $href argument of the resource functions ($href as
// xs:string?); ok is false for the empty sequence. (A value that is no string
// is XPTY0004 before the function runs, doc-available(xs:integer(2)).)
func hrefArg(a []Object) (href string, ok bool) {
	if itemCount(arg(a, 0)) == 0 {
		return "", false
	}
	return stringParam(a, 0), true
}

// encodingArg returns the $encoding argument, if there is one; the caller
// decides whether a value that is not an EncName is FOUT1190 or "unavailable".
func encodingArg(a []Object) (enc string, present bool) {
	if len(a) < 2 {
		return "", false
	}
	return stringParam(a, 1), true
}

// retrieveText fetches $href through the resolver and checks the result is
// text: undecodable bytes (not UTF-8 under the assumed encoding) or a
// non-XML character are FOUT1200 (fn-unparsed-text-037/038/039).
func retrieveText(c *Context, uri, encoding string) (string, error) {
	if c.Resolver == nil {
		return "", fmt.Errorf("err:FOUT1170: cannot retrieve unparsed text %q", uri)
	}
	// F&O 3.1 fn:unparsed-text: "A dynamic error is raised [err:FOUT1170] if
	// $href contains a fragment identifier" — text has no fragments to
	// address, so the resource is not retrieved at all
	// (fn-unparsed-text-013/014, which only passed offline because
	// www.example.org could not be reached).
	if strings.ContainsRune(uri, '#') {
		return "", fmt.Errorf("err:FOUT1170: unparsed text URI %q contains a fragment identifier", uri)
	}
	var s string
	var ok bool
	if r, can := c.Resolver.(TextInResolver); can && encoding != "" {
		s, ok = r.ResolveTextIn(uri, encoding)
	} else {
		s, ok = c.Resolver.ResolveText(uri)
	}
	if !ok {
		if re, is := c.Resolver.(ResourceErrors); is && encoding != "" {
			switch re.LastResourceError() {
			case xmltree.ErrEncoding:
				return "", fmt.Errorf("err:FOUT1190: the encoding %q is not supported", encoding)
			case xmltree.ErrOctets:
				return "", fmt.Errorf("err:FOUT1190: resource %q cannot be decoded as %s", uri, encoding)
			}
		}
		return "", fmt.Errorf("err:FOUT1170: cannot retrieve unparsed text %q%s", uri, WhyMissing(c.Resolver))
	}
	if !utf8.ValidString(s) {
		if encoding != "" {
			return "", fmt.Errorf("err:FOUT1190: resource %q cannot be decoded as %s", uri, encoding)
		}
		return "", fmt.Errorf("err:FOUT1200: resource %q cannot be decoded as text", uri)
	}
	// F&O 3.1: FOUT1190 covers octets that cannot be decoded with the chosen
	// encoding AND the case where the resulting characters are not permitted
	// XML characters; FOUT1200 is only "no encoding given and none can be
	// inferred". A NUL in the resource is squarely FOUT1190, which is the code
	// unparsed-text-lines-004's xsl:catch selects on.
	if !allValidXMLChars(s) {
		return "", fmt.Errorf("err:FOUT1190: resource %q contains characters that are not permitted in XML", uri)
	}
	return s, nil
}

func fnUnparsedText(c *Context, a []Object) (Object, error) {
	href, ok := hrefArg(a)
	enc, present := encodingArg(a)
	if present && !validEncodingName(enc) {
		return nil, fmt.Errorf("err:FOUT1190: invalid encoding name %q", enc)
	}
	if !ok {
		return emptySeq, nil
	}
	uri := resolveAgainstBase(c.StaticBase(), href)
	s, err := retrieveText(c, uri, enc)
	if err != nil {
		return nil, err
	}
	return NewString(s), nil
}

// fnUnparsedTextLines splits the retrieved text into lines (on \r\n, \r or \n),
// without a trailing empty line for a terminating newline.
func fnUnparsedTextLines(c *Context, a []Object) (Object, error) {
	href, ok := hrefArg(a)
	enc, present := encodingArg(a)
	if present && !validEncodingName(enc) {
		return nil, fmt.Errorf("err:FOUT1190: invalid encoding name %q", enc)
	}
	if !ok {
		return emptySeq, nil
	}
	uri := resolveAgainstBase(c.StaticBase(), href)
	s, err := retrieveText(c, uri, enc)
	if err != nil {
		return nil, err
	}
	// F&O 3.1 §14.6.6: the same as tokenize($text, '\r\n|\r|\n')
	// [not(position()=last() and .='')] — an empty resource gives (), a lone
	// newline one empty line.
	if s == "" {
		return emptySeq, nil
	}
	items := lineItems(s)
	return FromItems(items), nil
}

func fnUnparsedTextAvailable(c *Context, a []Object) (Object, error) {
	// Argument TYPE errors are still raised (fn-unparsed-text-available-008/
	// 010/012); it is only the retrieval outcome that is folded into false.
	href, ok := hrefArg(a)
	enc, present := encodingArg(a)
	if !ok {
		return NewBool(false), nil
	}
	// A bad encoding name, an unretrievable resource, or content that is not
	// valid text (bad UTF-8 or a non-XML character) all make it false — never
	// an error (fn-unparsed-text-available-035/037/038).
	if present && !validEncodingName(enc) {
		return NewBool(false), nil
	}
	uri := resolveAgainstBase(c.StaticBase(), href)
	if _, err := retrieveText(c, uri, enc); err != nil {
		return NewBool(false), nil
	}
	return NewBool(true), nil
}

// allValidXMLChars reports whether every rune of s is a legal XML character.
// A byte below 0x80 is answered from xmlPlainByte, the rest by decoding
// the rune as a range loop would (an invalid byte is U+FFFD, a character).
func allValidXMLChars(s string) bool {
	for i := 0; i < len(s); {
		// Eight bytes a word while that many are left (the compiler reads
		// the eight as one word): a word whose bytes are all between 0x20
		// and 0x7F is eight XML characters; any other word — one holding a
		// tab, a line feed, a carriage return, a control or a byte of a
		// multi-byte character — is read byte by byte below, and the words
		// resume after it. The text checked here is a whole resource, so
		// the words carry it, unlike the short strings elsewhere.
		if len(s)-i >= 8 {
			w := s[i : i+8]
			v := uint64(w[0]) | uint64(w[1])<<8 | uint64(w[2])<<16 | uint64(w[3])<<24 |
				uint64(w[4])<<32 | uint64(w[5])<<40 | uint64(w[6])<<48 | uint64(w[7])<<56
			if v&0x8080808080808080 == 0 && (v+0x6060606060606060)&0x8080808080808080 == 0x8080808080808080 {
				i += 8
				continue
			}
		}
		if c := s[i]; c < utf8.RuneSelf {
			if !xmlPlainByte[c] {
				return false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if !isValidXMLChar(r) {
			return false
		}
		i += size
	}
	return true
}

// HomeDocReader is implemented by a FuncResolver whose modules, read as source
// documents, are not the trees they were compiled from (xsl:strip-space).
// Context.HomeDoc is then only the module, and the document is made when
// doc(”) asks for it.
type HomeDocReader interface {
	ReadHomeDoc(module *xmltree.Node) *xmltree.Node
}

func fnDoc(c *Context, a []Object) (Object, error) {
	href, ok := hrefArg(a)
	if !ok {
		return emptySeq, nil
	}
	uri := resolveAgainstBase(c.StaticBase(), href)
	if c.HomeDoc != nil && (uri == "" || uri == c.HomeDoc.Base()) {
		// doc(''): the tree of the stylesheet module containing this call
		// (document-0302), matching the legacy document('') special case —
		// but only when the effective (resolved) URI actually denotes that
		// module's own location; an xml:base override in scope at the call
		// site can redirect an EMPTY href elsewhere entirely (base-uri-050),
		// in which case this falls through to a real resolver lookup below.
		if h, ok := c.Funcs.(HomeDocReader); ok {
			return NodeSet{h.ReadHomeDoc(c.HomeDoc)}, nil
		}
		return NodeSet{c.HomeDoc}, nil
	}
	if c.Resolver != nil {
		if d, ok := c.Resolver.ResolveDoc(uri); ok {
			return NodeSet{d}, nil
		}
	}
	return nil, fmt.Errorf("err:FODC0002: cannot retrieve document %q%s", uri, WhyMissing(c.Resolver))
}

func fnDocAvailable(c *Context, a []Object) (Object, error) {
	href, ok := hrefArg(a)
	if !ok {
		return NewBool(false), nil
	}
	uri := resolveAgainstBase(c.StaticBase(), href)
	if c.Resolver != nil {
		if _, ok := c.Resolver.ResolveDoc(uri); ok {
			return NewBool(true), nil
		}
	}
	return NewBool(false), nil
}

// fnParseXML implements fn:parse-xml: a well-formed document parsed to a
// document node (FODC0006 otherwise).
func fnParseXML(c *Context, a []Object) (Object, error) {
	in := arg(a, 0)
	if len(Items(in)) == 0 {
		return emptySeq, nil
	}
	src := xmltree.Decoded(ToString(in))
	var doc *xmltree.Node
	var err error
	done := false
	if tp, ok := c.Resolver.(TextParser); ok && strings.Contains(src, "<!DOCTYPE") {
		doc, done, err = tp.ParseText(src, c.StaticBase())
	}
	if !done {
		doc, err = xmltree.Parse(src)
	}
	if err != nil {
		return nil, fmt.Errorf("err:FODC0006: not a well-formed document: %v", xmltree.Placed(err))
	}
	// fn:parse-xml's result has no document-uri property (XDM 3.1 §6.2.1) —
	// it was never retrieved from anywhere, unlike an fn:doc() result. Marked
	// Ephemeral so fn:document-uri's own "fall back to the calling
	// expression's static base URI" default (for a host resolver that never
	// populates Node.Base itself) does not misattribute this constructed
	// document to wherever the CALLER happens to live (parse-xml-011).
	doc.SetEphemeral(true)
	return NodeSet{doc}, nil
}

// fnParseXMLFragment implements fn:parse-xml-fragment: external general
// parsed entity rules — multiple roots and bare text are fine, a full XML
// declaration with standalone is not.
func fnParseXMLFragment(c *Context, a []Object) (Object, error) {
	in := arg(a, 0)
	if len(Items(in)) == 0 {
		return emptySeq, nil
	}
	s := ToString(in)
	// A leading text declaration is allowed, but per the XML TextDecl grammar
	// it MUST carry an encoding and MUST NOT carry a standalone pseudo-attr;
	// strip a valid one, reject an invalid one (parse-xml-fragment-014/016).
	s = strings.TrimPrefix(s, "\uFEFF")
	if len(s) > 5 && strings.HasPrefix(s, "<?xml") && xmltree.IsSpace(s[5]) {
		end := strings.Index(s, "?>")
		if end < 0 || !xmltree.IsTextDecl(s[:end+2]) {
			return nil, fmt.Errorf("err:FODC0006: a fragment text declaration must have an encoding and no standalone")
		}
		s = s[end+2:]
	}
	// Wrap the fragment in a synthetic root so multiple top-level items and
	// bare text parse; the wrapper is stripped afterwards. Its name must be a
	// valid element name (a NUL-based name is rejected by the XML parser).
	doc, err := xmltree.Parse("<parse-xml-fragment-root>" + s + "</parse-xml-fragment-root>")
	if err != nil {
		return nil, fmt.Errorf("err:FODC0006: not a well-formed fragment: %v", err)
	}
	root := xmltree.RootElement(doc)
	frag := &xmltree.Node{Kind: xmltree.KindDocument}
	frag.SetEphemeral(true) // (no document-uri)
	if root != nil {
		for _, ch := range root.Children {
			ch.Parent = frag
			frag.Children = append(frag.Children, ch)
		}
	}
	return NodeSet{frag}, nil
}

// collectionURI resolves the optional $uri argument of fn:collection /
// fn:uri-collection: the empty sequence (or an omitted argument) names the
// DEFAULT collection, reported as the empty URI.
func collectionURI(c *Context, a []Object) string {
	href, ok := hrefArg(a)
	if !ok {
		return ""
	}
	return resolveAgainstBase(c.StaticBase(), href)
}

// fnCollection implements fn:collection: the sequence of nodes in the
// collection named by $uri, or in the default collection when $uri is absent
// or the empty sequence. A host supplies collections through a resolver that
// also implements CollectionResolver; with none, the default collection is
// empty (a conforming choice) and any named collection is FODC0002.
func fnCollection(c *Context, a []Object) (Object, error) {
	uri := collectionURI(c, a)
	cr, ok := c.Resolver.(CollectionResolver)
	if !ok {
		return nil, fmt.Errorf("err:FODC0002: cannot retrieve collection %q", uri)
	}
	nodes, err := cr.ResolveCollection(uri)
	if err != nil {
		return nil, fmt.Errorf("err:FODC0002: cannot retrieve collection %q: %v", uri, err)
	}
	out := make(NodeSet, 0, len(nodes))
	return append(out, nodes...), nil
}

// fnURICollection implements fn:uri-collection: the URIs of a collection's
// resources, which are not read for it (F&O 3.1 §14.6.4).
func fnURICollection(c *Context, a []Object) (Object, error) {
	uri := collectionURI(c, a)
	cr, ok := c.Resolver.(CollectionResolver)
	if !ok {
		return nil, fmt.Errorf("err:FODC0002: cannot retrieve collection %q", uri)
	}
	uris, err := cr.CollectionURIs(uri)
	if err != nil {
		return nil, fmt.Errorf("err:FODC0002: cannot retrieve collection %q: %v", uri, err)
	}
	items := make([]Item, len(uris))
	for i, u := range uris {
		items[i] = NewAnyURI(u)
	}
	return FromItems(items), nil
}

// TextInResolver is implemented by a Resolver that can read a text resource in
// the encoding the caller names; the reason for a refusal is xmltree.ErrEncoding
// where it does not know the encoding, xmltree.ErrOctets where the text is not in it.
type TextInResolver interface {
	ResolveTextIn(uri, encoding string) (string, bool)
}

// lineItems are the lines of s, which end at "\r\n", "\r" or "\n"; what follows
// the last end is a line unless it is empty.
func lineItems(s string) []Item {
	n := strings.Count(s, "\n") + 1
	cr := strings.IndexByte(s, '\r') >= 0
	if cr {
		n += strings.Count(s, "\r") - strings.Count(s, "\r\n")
	}
	if last := s[len(s)-1]; last == '\n' || last == '\r' {
		n--
	}
	items := make([]Item, 0, n)
	var atoms stringAtoms
	for s != "" {
		var at int
		if cr {
			at = strings.IndexAny(s, "\r\n")
		} else {
			at = strings.IndexByte(s, '\n')
		}
		if at < 0 {
			items = append(items, atoms.of(s, n-len(items)))
			break
		}
		items = append(items, atoms.of(s[:at], n-len(items)))
		if s[at] == '\r' && at+1 < len(s) && s[at+1] == '\n' {
			at++
		}
		s = s[at+1:]
	}
	return items
}
