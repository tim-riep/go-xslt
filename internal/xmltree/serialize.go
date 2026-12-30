package xmltree

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// outWriter is what the serializer writes through. A textOut (Serialize)
// and bufio.Writer (WriteTo, ChunkWriter) both satisfy it; neither reports an
// error mid-walk — a textOut cannot fail and a bufio.Writer latches its first
// error and turns every later write into a no-op — so the walk itself stays
// error-free and the single error check happens at Flush.
type outWriter interface {
	io.Writer
	WriteString(string) (int, error)
}

// SerializeOptions controls output serialization.
type SerializeOptions struct {
	Method             string // "xml" | "html" | "text"
	Indent             bool
	OmitXMLDeclaration bool
	Encoding           string
	CharacterMap       map[rune]string // xsl:character-map: mapped chars emit their replacement raw
	// SeparateItems + ItemSeparator implement the serialization
	// "item-separator" parameter: the TOP-LEVEL nodes of the result are
	// serialized with ItemSeparator written between each adjacent pair,
	// instead of being run together. The caller must have kept those items
	// discrete while building the tree (xslt sets NoAtomicMerge on the result
	// root when an item-separator is in force) — a merged text run is one item
	// here, exactly as sequence normalization would have produced.
	SeparateItems bool
	ItemSeparator string
	// Standalone ("yes"/"no") adds the standalone pseudo-attribute to the XML
	// declaration; "" leaves it out.
	Standalone string
	// CDATAElements lists the elements whose text children are written as
	// CDATA sections (cdata-section-elements).
	CDATAElements []Name
	// SuppressIndentation lists the elements whose content is never indented
	// even when Indent is set (suppress-indentation).
	SuppressIndentation []Name
	// HTMLVersion is the html method's html-version; 5 (or more) emits the
	// <!DOCTYPE HTML> declaration.
	HTMLVersion string
	// IncludeContentType adds a Content-Type <meta> as the first child of an
	// html/xhtml head element (include-content-type; spec default is on).
	IncludeContentType bool
	// MediaType is the html/xhtml methods' media-type serialization parameter,
	// used in the generated Content-Type meta's content value
	// ("<media-type>; charset=<encoding>"); "" defaults to "text/html".
	MediaType string
	// DoctypePublic/DoctypeSystem (xml/xhtml methods): when DoctypeSystem is
	// set, a <!DOCTYPE> declaration is written immediately before the first
	// element (output-0234) — PUBLIC form when DoctypePublic is also set,
	// SYSTEM form otherwise. A DoctypePublic with no DoctypeSystem is not
	// well-formed XML on its own and is ignored.
	DoctypePublic string
	// NoHTML5Doctype: this is not the beginning of the result, so no DOCTYPE is
	// added for html-version 5.
	NoHTML5Doctype bool
	DoctypeSystem  string
	// NoEscapeURIAttributes disables the html/xhtml methods' default
	// percent-encoding of non-ASCII bytes in well-known URI-valued attributes
	// (escape-uri-attributes="no"/"false"/"0"). The spec default is escaping
	// ON, so the zero value (false) keeps that default.
	NoEscapeURIAttributes bool
	// ByteOrderMark prepends a literal U+FEFF to the serialized output
	// (byte-order-mark="yes"), for every method.
	ByteOrderMark bool
	// NormalizationForm is xsl:output/@normalization-form ("" / "none" means
	// no normalization; "NFC"/"NFD"/"NFKC"/"NFKD" normalize text and
	// attribute content — but not a character map's own replacement strings,
	// which are immune (character-map-025/028): mapChars normalizes each
	// unmapped run before escaping it, leaving mapped substitutions raw).
	NormalizationForm string
	// XMLVersion is the xml/xhtml methods' "version" serialization parameter
	// ("" = 1.0). It selects the version written in the XML declaration and,
	// at 1.1, turns C0/C1 control characters into numeric character
	// references (they are legal in an XML 1.1 document only in that form —
	// xml-version-007..010/018).
	XMLVersion string
	// UndeclarePrefixes is the xml method's "undeclare-prefixes" parameter:
	// at XML 1.1 a namespace node explicitly undeclaring a prefix is
	// serialized as xmlns:p="" instead of being dropped (xml-version-026).
	UndeclarePrefixes bool
}

// xmlVersion11 reports whether the xml/xhtml output version is 1.1.
func (s *serializer) xmlVersion11() bool {
	// Decided once: opts never change after construction, and this is asked
	// for every text node and attribute.
	if !s.v11OK {
		s.v11 = TrimSpace(s.opts.XMLVersion) == "1.1" &&
			(s.opts.Method == "" || s.opts.Method == "xml" || s.opts.Method == "xhtml")
		s.v11OK = true
	}
	return s.v11
}

// isXMLControlChar reports whether r is a control character that an XML 1.1
// serializer must write as a numeric character reference: the C0 range minus
// tab/LF/CR, plus DEL and the C1 range.
func isXMLControlChar(r rune) bool {
	return (r >= 0x1 && r <= 0x1F && r != 0x9 && r != 0xA && r != 0xD) ||
		(r >= 0x7F && r <= 0x9F)
}

// nameIn reports whether n's expanded name is in the list.
func nameIn(list []Name, n Name) bool {
	for _, x := range list {
		if x.Local == n.Local && x.Space == n.Space {
			return true
		}
	}
	return false
}

// htmlVersion5 reports whether an html-version value denotes HTML 5 or later.
func htmlVersion5(v string) bool {
	f, err := strconv.ParseFloat(TrimSpace(v), 64)
	return err == nil && f >= 5
}

// quoteLiteral wraps a DOCTYPE public/system literal in double quotes, or
// single quotes if the value itself contains a double quote (output-0311: a
// system literal of ABC"DEF cannot use "..." without breaking out early —
// the XML grammar allows either delimiter, so switch to '...' instead).
func quoteLiteral(s string) string {
	if strings.Contains(s, `"`) {
		return `'` + s + `'`
	}
	return `"` + s + `"`
}

// doctypeDecl builds the <!DOCTYPE ...> declaration text for the xml/xhtml
// output methods' doctype-public/doctype-system serialization parameters.
//
// The html method takes a public identifier alone.
func doctypeDecl(rootName, public, system string) string {
	if public != "" && system == "" {
		return `<!DOCTYPE ` + rootName + ` PUBLIC ` + quoteLiteral(public) + `>`
	}
	if public != "" {
		return `<!DOCTYPE ` + rootName + ` PUBLIC ` + quoteLiteral(public) + ` ` + quoteLiteral(system) + `>`
	}
	return `<!DOCTYPE ` + rootName + ` SYSTEM ` + quoteLiteral(system) + `>`
}

// htmlFamilyNS are the three namespaces HTML 5 treats as "in the document" and
// that the xhtml output method at html-version 5 writes without a prefix (see
// the prefix-normalization block in serializer.element).
var htmlFamilyNS = map[string]bool{
	"http://www.w3.org/1999/xhtml":       true,
	"http://www.w3.org/2000/svg":         true,
	"http://www.w3.org/1998/Math/MathML": true,
}

// isHTMLVoidElement reports whether a lower-cased element name is an HTML
// void element (written as a bare start tag by the html method). A switch,
// asked for every empty element the html method writes, where a map hashes.
func isHTMLVoidElement(lower string) bool {
	switch lower {
	case "area", "base", "br", "col", "embed",
		"hr", "img", "input", "keygen", "link", "meta",
		"param", "source", "track", "wbr",
		// HTML4-only void elements, dropped from HTML5's own void list but
		// still void-empty under this serializer's (HTML5-agnostic,
		// html-version unset) default treatment (output-0116/0116a/0116b,
		// result-document-0278/0280/0282/0283).
		"basefont", "frame", "isindex":
		return true
	}
	return false
}

// voidElement is isHTMLVoidElement for the output method in use: xhtml goes by
// the list of the version asked for (Serialization 3.1 §6).
func (s *serializer) voidElement(lower string) bool {
	if s.xhtml {
		switch lower {
		case "basefont", "frame", "isindex":
			return !s.html5
		case "keygen", "source", "track", "wbr":
			return s.html5
		}
	}
	return isHTMLVoidElement(lower)
}

// isScriptOrStyle reports whether local names one of the two HTML elements
// whose content the html method never escapes, in any case.
func isScriptOrStyle(local string) bool {
	return (len(local) == 6 || len(local) == 5) && (local[0]|0x20) == 's' &&
		(strings.EqualFold(local, "script") || strings.EqualFold(local, "style"))
}

// isHTMLBooleanAttr reports whether a lower-cased attribute name is one of
// the HTML4-recognized boolean attributes (attribute-0701): the html output
// method serializes one of these as a bare `name` rather than `name="value"`
// when its value equals the attribute's own name (case-insensitively) — per
// XSLT's HTML output method rules, §16.2. A switch, not a map: it is asked
// for every attribute the html method writes, and a string switch compares
// where a map hashes.
func isHTMLBooleanAttr(lower string) bool {
	switch lower {
	case "checked", "compact", "declare", "defer",
		"disabled", "ismap", "multiple", "noresize",
		"noshade", "nowrap", "readonly", "selected":
		return true
	}
	return false
}

// isHTML5BooleanAttr reports whether a lower-cased attribute name is one of the
// boolean attributes HTML5 adds, on the element (its name in any case) HTML5
// gives it to: elsewhere, on a custom element say, the short form would change
// the attribute's value.
func isHTML5BooleanAttr(elem, lower string) bool {
	elems := ""
	switch lower {
	case "hidden", "itemscope":
		return true // on every element
	case "autoplay", "controls", "loop", "muted":
		elems = " audio video "
	case "required":
		elems = " input select textarea "
	case "autofocus":
		elems = " button input keygen select textarea "
	case "open":
		elems = " details dialog "
	case "formnovalidate":
		elems = " button input "
	case "async":
		elems = " script "
	case "novalidate":
		elems = " form "
	case "reversed":
		elems = " ol "
	case "default":
		elems = " track "
	case "scoped":
		elems = " style "
	case "sortable":
		elems = " table "
	case "typemustmatch":
		elems = " object "
	case "allowfullscreen", "seamless":
		elems = " iframe "
	}
	return elems != "" && strings.Contains(elems, " "+lowerName(elem)+" ")
}

// The URI-valued attributes of the HTML elements, as bits: htmlURIAttrsOf
// gives an element's set, htmlURIAttrBit an attribute name's bit, and an
// attribute is URI-valued when the two meet. This is the well-known table
// of HTML attributes whose value is a URI: the html/xhtml output methods
// percent-escape non-ASCII (and other unsafe) bytes in these — but only
// these — attribute values by default (escape-uri-attributes, XSLT §21.2;
// attribute-0301: <a href> is escaped, <input value>/<textarea> content is
// not). Both take lower-cased names. The table is appendix D of Serialization 3.1
// without its last row, value on input, which is no URI and stays as it is, and
// with attributes of older browsers.
const (
	uriHref uint32 = 1 << iota
	uriSrc
	uriCite
	uriAction
	uriBackground
	uriLongdesc
	uriUsemap
	uriCodebase
	uriClassid
	uriData
	uriProfile
	uriFormaction
	uriLowsrc
	uriDynsrc
	uriPoster
	uriArchive
	uriDatasrc
	uriFor
	uriIcon
	uriManifest
	uriName
)

func htmlURIAttrsOf(elem string) uint32 {
	switch elem {
	case "a":
		return uriHref | uriName
	case "area", "base", "link", "xmp":
		return uriHref
	case "applet":
		return uriCodebase
	case "blockquote", "del", "ins", "q":
		return uriCite
	case "table":
		return uriBackground | uriDatasrc
	case "div", "select", "span", "textarea":
		return uriDatasrc
	case "command":
		return uriIcon
	case "html":
		return uriManifest
	case "body", "tbody", "td", "tfoot", "th", "thead", "tr":
		return uriBackground
	case "button":
		return uriFormaction | uriDatasrc
	case "form":
		return uriAction
	case "frame", "iframe":
		return uriLongdesc | uriSrc
	case "head":
		return uriProfile
	case "img":
		return uriLongdesc | uriSrc | uriUsemap | uriLowsrc | uriDynsrc
	case "input":
		return uriSrc | uriUsemap | uriFormaction | uriDatasrc
	case "object":
		return uriClassid | uriCodebase | uriData | uriUsemap | uriArchive | uriDatasrc
	case "script":
		return uriSrc | uriFor
	case "audio", "embed", "source", "track":
		return uriSrc
	case "video":
		return uriSrc | uriPoster
	}
	return 0
}

func htmlURIAttrBit(attr string) uint32 {
	switch attr {
	case "href":
		return uriHref
	case "src":
		return uriSrc
	case "cite":
		return uriCite
	case "action":
		return uriAction
	case "background":
		return uriBackground
	case "longdesc":
		return uriLongdesc
	case "usemap":
		return uriUsemap
	case "codebase":
		return uriCodebase
	case "classid":
		return uriClassid
	case "data":
		return uriData
	case "profile":
		return uriProfile
	case "formaction":
		return uriFormaction
	case "lowsrc":
		return uriLowsrc
	case "dynsrc":
		return uriDynsrc
	case "poster":
		return uriPoster
	case "archive":
		return uriArchive
	case "datasrc":
		return uriDatasrc
	case "for":
		return uriFor
	case "icon":
		return uriIcon
	case "manifest":
		return uriManifest
	case "name":
		return uriName
	}
	return 0
}

// escapeHTMLURIAttr percent-encodes every byte of s outside the printable
// ASCII range 32..126 inclusive — the same algorithm as fn:escape-html-uri —
// leaving an already-percent-escaped "%XX" sequence untouched (each of its
// three bytes is itself printable ASCII). s is first NFC-normalized
// (output-0101/0164: a decomposed "å" (a + combining ring) must percent-encode
// to the same %C3%A5 as its precomposed form, not %61%CC%8A).
func escapeHTMLURIAttr(s string) string {
	s = norm.NFC.String(s)
	needsEscape := false
	for i := 0; i < len(s); i++ {
		if s[i] < 32 || s[i] > 126 {
			needsEscape = true
			break
		}
	}
	if !needsEscape {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= 32 && ch <= 126 {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

// Serialize renders a node (document, element, or synthetic result-tree root)
// to a string according to opts.
func Serialize(n *Node, opts SerializeOptions) string {
	out, _ := SerializeChecking(n, opts)
	return out
}

// SerializeChecking is Serialize, also reporting whether the tree holds a
// byte XML 1.0 cannot carry in any form — a C0 control other than tab, LF
// and CR (NUL excepted) — in the value of a text, comment or
// processing-instruction node or of an attribute: the characters the xml
// method's SERE0006 is about. The report is a SUPERSET: false means no such
// byte is anywhere a walk of those values would find one, true means the
// caller must walk the tree itself for the character and the verdict. It
// comes from the serializer's own escaping scan, which passes every such
// value: the xml method's plain paths test the escC0 class together with
// their escaper's, and everything else the walk writes or skips — raw text,
// CDATA, comments, PIs, a carried item's value, the general paths' values —
// is scanned where it is written (noteC0). Nothing in the output depends
// on it. The text and xhtml methods never scan (false; the xhtml method keeps
// its walk), and the html method reports a processing instruction with a ">"
// instead, which it cannot write (SERE0015).
func SerializeChecking(n *Node, opts SerializeOptions) (out string, c0 bool) {
	t := textOuts.Get().(*textOut)
	c0 = writeDoc(t, n, opts)
	return t.finish(), c0 // (after a panic it is garbage)
}

// WriteTo serializes n to w exactly as Serialize does, but incrementally \u2014
// nothing larger than the write buffer is ever held. It is the entry point for
// a caller that streams a large result somewhere (a file, a socket) instead of
// wanting it back as one string. The only difference from Serialize is that a
// write failure is reported rather than impossible.
func WriteTo(w io.Writer, n *Node, opts SerializeOptions) error {
	bw := bufio.NewWriterSize(w, chunkBufSize)
	writeDoc(bw, n, opts)
	return bw.Flush()
}

// WriteToChecking is WriteTo with SerializeChecking's report. The output is
// written as the tree is walked, so a caller that rejects the result on the
// report has written it already (a mid-run failure, whose bytes are the
// caller's to discard).
func WriteToChecking(w io.Writer, n *Node, opts SerializeOptions) (c0 bool, err error) {
	bw := bufio.NewWriterSize(w, chunkBufSize)
	c0 = writeDoc(bw, n, opts)
	return c0, bw.Flush()
}

// chunkBufSize is the write-buffer size for WriteTo and ChunkWriter: big
// enough that per-node writes amortize away, small enough to stay a constant
// next to the tree being drained.
const chunkBufSize = 32 << 10

// xmlNS is permanently bound to the "xml" prefix: pre-seeding it in a
// serializer's scope maps means resolvePrefix treats it as already in scope
// instead of emitting xmlns:xml="..." the first time an xml:lang/xml:space
// attribute is serialized (output-0104).
const xmlNS = "http://www.w3.org/XML/1998/namespace"

// XMLNamespace is xmlNS for the packages that make names.
const XMLNamespace = xmlNS

func newSerializer(out outWriter, opts SerializeOptions) *serializer {
	var s *serializer
	if t, ok := out.(*textOut); ok {
		s = &t.ser // zero: see takeBack
		t.lend(s)
	} else {
		s = new(serializer)
		// Allocated once at its flush size: grown by appending, the buffer
		// cost a dozen allocations on its way there.
		s.out = make([]byte, 0, outFlushSize)
		s.declared, s.prefixes = map[string]string{}, map[string]string{}
	}
	s.b, s.opts, s.html, s.xhtml = out, opts, opts.Method == "html", opts.Method == "xhtml"
	s.declared[xmlNS], s.prefixes["xml"] = "xml", xmlNS
	switch opts.NormalizationForm {
	case "NFC", "NFD", "NFKC", "NFKD":
	default:
		s.normNone = true
	}
	if opts.Method == "html" || opts.Method == "xhtml" {
		// Decided once: startTag asked for every element, and parsing the
		// (usually empty) version string allocated an error each time.
		v := opts.HTMLVersion
		if s.html && v == "" {
			v = opts.XMLVersion // the requested HTML version (§7.4.1)
		}
		s.html5 = htmlVersion5(v)
		s.htmlNS = s.html && (s.html5 || v == "")
	}
	s.plain = len(opts.CharacterMap) == 0 && s.normNone && !s.outEnc().limited && !s.xmlVersion11()
	s.plainText = s.plain && !s.html && !s.xhtml && len(opts.CDATAElements) == 0
	s.c0Scan = !s.html && !s.xhtml
	s.fileMapped()
	return s
}

// fileMapped fills mapped and mappedHigh, which mapChars goes by.
func (s *serializer) fileMapped() {
	for r := range s.opts.CharacterMap {
		if r < utf8.RuneSelf {
			s.mapped[r>>6] |= 1 << (r & 63)
		} else {
			s.mappedHigh = true
		}
	}
}

// writeXMLDeclaration writes the XML declaration the xml/xhtml/adaptive
// methods prepend unless omit-xml-declaration is set. The adaptive method
// serializes a node exactly as the xml method does, declaration included
// (output-0721).
func writeXMLDeclaration(out outWriter, opts SerializeOptions) {
	if opts.OmitXMLDeclaration {
		return
	}
	if opts.Method != "xml" && opts.Method != "xhtml" && opts.Method != "adaptive" {
		return
	}
	enc := OutputEncodingName(opts.Encoding)
	xmlVer := "1.0"
	if TrimSpace(opts.XMLVersion) == "1.1" {
		xmlVer = "1.1"
	}
	out.WriteString(`<?xml version="`)
	out.WriteString(xmlVer)
	out.WriteString(`" encoding="`)
	out.WriteString(enc)
	if opts.Standalone != "" {
		out.WriteString(`" standalone="`)
		out.WriteString(opts.Standalone)
	}
	out.WriteString(`"?>`)
}

// writeDoc is Serialize's body, writing through out instead of returning a
// string.
func writeDoc(out outWriter, n *Node, opts SerializeOptions) (c0 bool) {
	if opts.Method == "" {
		opts.Method = "xml"
	}

	if opts.Method == "text" {
		// The character map and @normalization-form apply to the WHOLE text
		// result at once (BOM included, as it always has been), so they need
		// it buffered; without either, every piece goes straight out.
		dst, post := out, len(opts.CharacterMap) > 0 || opts.NormalizationForm != ""
		var buf strings.Builder
		if post {
			dst = &buf
		}
		if opts.ByteOrderMark && encodingHasBOM(opts.Encoding) {
			dst.WriteString("\ufeff")
		}
		if opts.SeparateItems {
			for i, c := range topLevel(n) {
				if i > 0 {
					dst.WriteString(opts.ItemSeparator)
				}
				writeTextValue(dst, c)
			}
		} else {
			writeTextValue(dst, n)
		}
		if post {
			text := &serializer{opts: opts}
			text.fileMapped()
			out.WriteString(text.mapChars(buf.String(), nil))
		}
		return false
	}

	if opts.ByteOrderMark && encodingHasBOM(opts.Encoding) {
		out.WriteString("\ufeff")
	}
	writeXMLDeclaration(out, opts)
	s := newSerializer(out, opts)
	children := topLevel(n)
	needDoctype := (opts.Method == "xml" || opts.Method == "xhtml") && opts.DoctypeSystem != "" ||
		opts.Method == "html" && (opts.DoctypeSystem != "" || opts.DoctypePublic != "")
	// html-version >= 5 (html or xhtml method) auto-generates <!DOCTYPE html>
	// immediately before the root element — but only when that root element is
	// actually html: named "html" (output-0213: a non-html root gets no
	// DOCTYPE), and for the xhtml method only when it's genuinely in the XHTML
	// namespace (output-0214/0215: an "alien" namespace — even one still
	// locally called html/z:html — gets no DOCTYPE either). Only an explicit
	// doctype-system/-public takes priority over this. The keyword echoes the
	// root element's own name/case (output-0208/0209/0210 use lower/upper/
	// mixed-case <html> and expect the DOCTYPE to match).
	needHTML5Doctype := !needDoctype && !opts.NoHTML5Doctype && (opts.Method == "html" || opts.Method == "xhtml") && s.html5
	for ci, c := range children {
		if opts.SeparateItems && ci > 0 {
			s.writeString(opts.ItemSeparator)
			if TrimSpace(opts.ItemSeparator) != "" {
				needHTML5Doctype = false
			}
		}
		if needDoctype && c.Kind == KindElement {
			name := c.Local()
			if p := c.Prefix(); p != "" && !s.html && !(s.html5 && htmlFamilyNS[c.Space()]) {
				name = p + ":" + name // the name the element is written with
			}
			if s.html && !strings.EqualFold(name, "html") {
				name = "html" // §7.4.6
			}
			s.writeString(doctypeDecl(name, opts.DoctypePublic, opts.DoctypeSystem))
			needDoctype = false
		}
		if needHTML5Doctype && c.Kind == KindText && TrimSpace(c.Value) != "" {
			needHTML5Doctype = false // text before the element (§7.4.6)
		}
		if needHTML5Doctype && c.Kind == KindElement {
			isHTMLRoot := strings.EqualFold(c.Local(), "html") &&
				(opts.Method == "html" || c.Space() == "" || c.Space() == "http://www.w3.org/1999/xhtml")
			if isHTMLRoot {
				s.writeString("<!DOCTYPE " + c.Local() + ">")
			}
			needHTML5Doctype = false
		}
		s.node(c, 0)
	}
	s.flush()
	c0 = s.c0
	if t, ok := out.(*textOut); ok {
		t.takeBack(s)
	}
	return c0
}

// topLevel returns the nodes to serialize: children of a document/result root,
// or the node itself if it is an element.
func topLevel(n *Node) []*Node {
	if n.Kind == KindDocument || (n.Kind == KindElement && n.Local() == "" && n.Space() == "") {
		return n.Children
	}
	return []*Node{n}
}

type serializer struct {
	// child describes the node about to be serialized relative to its parent,
	// set by the loop that walks the parent's children (see childPos): it is
	// how startTag decides indentation without rescanning siblings.
	child    childPos
	b        outWriter
	qnames   *QNames
	opts     SerializeOptions
	declared map[string]string // uri -> prefix currently in scope
	prefixes map[string]string // prefix -> uri currently in scope
	suppress bool              // inside a suppress-indentation element
	// out gathers the output — every tag, built in place by startTag and
	// closeTag, and every text node — and reaches the writer in pieces of
	// outFlushSize (flush), where every tag and text node was a call to the
	// writer of its own: an element cost two or three calls through the
	// interface and bufio's bookkeeping each. Whatever writes to b directly
	// must flush first, and the walk ends with a flush.
	out []byte
	// decls are the declarations of the start tag being written, saveStack what the
	// open elements have changed in the two maps (elemOpen.saves are parts of it).
	decls     []byte
	saveStack []nsSave
	// enc caches the output encoding once encOK is set: opts never change
	// after construction.
	enc   outEncoding
	encOK bool
	// html5 is htmlVersion5(opts.HTMLVersion) for the html and xhtml
	// methods, computed in newSerializer.
	html5 bool
	// htmlNS: the html method serializes an element of the XHTML namespace as
	// an HTML element (Serialization 3.1 §7.1: at version 5.0, which is also
	// this processor's version when none is requested).
	htmlNS bool
	// rawText: inside a script or style element of the html method, whose
	// descendants are not escaped (§7.1).
	rawText bool
	// v11 caches xmlVersion11() once v11OK is set, for the same reason.
	v11   bool
	v11OK bool
	// html, xhtml: opts.Method is "html" / "xhtml", decided in newSerializer
	// (the two comparisons ran for every element and text node); normNone:
	// opts.NormalizationForm names no normalization, so normalize returns
	// its argument at once. A serializer built as a bare literal has all
	// three false, which only sends it down the general paths.
	html, xhtml bool
	normNone    bool
	// plain: no character map, no normalization form, an unrestricted
	// output encoding and not XML 1.1, decided in newSerializer — then an
	// attribute value or a text node is only escaped, and startTag and
	// node skip the four calls that each would return their argument. A
	// bare literal has it false and takes the general path.
	plain bool
	// plainText: plain, the xml method (neither html nor xhtml) and no
	// cdata-section-elements — a text node is escaped (escapeTextXML) or,
	// disable-output-escaping, written as it is, and nothing else; the
	// attribute values of such a serializer are escaped by escapeAttrXML
	// alone, which startTag's loop for the xml method relies on.
	plainText bool
	// defURI mirrors prefixes[""] (defOK: the entry exists): the default
	// namespace in scope, read for every no-namespace element without the
	// map lookup. declare and undeclare keep it current.
	defURI string
	defOK  bool
	// c0 records that a value written or scanned held a byte of the escC0
	// class (see SerializeChecking): set by noteC0, never cleared. c0Scan
	// is the xml method (neither html nor xhtml), the one that reports.
	c0, c0Scan bool
	// mapped holds the ASCII characters of the character map, mappedHigh says
	// that it has others (fileMapped).
	mapped     [2]uint64
	mappedHigh bool
}

// noteC0 records a value holding a byte XML 1.0 cannot carry (see
// SerializeChecking). It is called for every value written outside the xml
// method's plain paths, which test the class in their own scan, and scans
// nothing for the html and xhtml methods (c0Scan).
// noteAttrsC0 is SerializeChecking's scan of the attribute values for the
// xml method's general path in startTag (a character map, a normalization
// form, a limited encoding, XML 1.1, cdata-section-elements): a pass of its
// own, out of line, so the attribute loop keeps the shape and the register
// allocation the html method runs — the scan in the loop's branches cost
// that method 2 % of startTag, and the pass inlined there 1 %.
//
//go:noinline
func (s *serializer) noteAttrsC0(attrs []*Node) {
	for _, a := range attrs {
		if needsEscape(a.Value, escC0) {
			s.c0 = true
		}
	}
}

func (s *serializer) noteC0(v string) {
	if s.c0Scan && needsEscape(v, escC0) {
		s.c0 = true
	}
}

// outEnc is lookupOutEncoding(s.opts.Encoding), looked up once.
func (s *serializer) outEnc() *outEncoding {
	if !s.encOK {
		s.enc, _ = lookupOutEncoding(s.opts.Encoding)
		s.encOK = true
	}
	return &s.enc
}

func (s *serializer) node(n *Node, depth int) {
	if n.extPtr != nil { // RealItem lives in the side struct most nodes lack
		if nd, ok := n.extPtr.RealItem.(*Node); ok {
			s.noteC0(n.Value) // the carrier's value is what a walk of the tree reads
			n = nd            // a node carried by reference (see RealItem)
		}
	}
	switch n.Kind {
	case KindElement:
		s.element(n, depth)
	case KindText:
		if s.plainText {
			// The rule for the xml method without cdata-section-elements:
			// escaped, or as it is under disable-output-escaping, and
			// nothing else (see serializer.plainText) — what the general
			// path below comes to, without its tests and calls.
			// escapeTextXML with its scan in place, the escC0 class tested
			// with the escaper's (SerializeChecking).
			if v := n.Value; n.Raw() {
				s.noteC0(v)
				s.out = append(s.out, v...)
			} else if needsEscape(v, escTextXML|escC0) {
				s.noteC0(v)
				s.out = appendEscaped(s.out, v, escTextXML)
			} else {
				s.out = append(s.out, v...)
			}
			if len(s.out) >= outFlushSize {
				s.flush()
			}
			return
		}
		// disable-output-escaping skips markup escaping, but the HTML/XHTML
		// no-break-space mapping is a character encoding choice that still applies.
		var v string
		if len(s.opts.CDATAElements) > 0 && !n.Raw() && depth > 0 && n.Parent != nil && nameIn(s.opts.CDATAElements, n.Parent.QName()) &&
			(!s.html || s.alien(n.Parent)) {
			// cdata-section-elements: the text goes out unescaped inside a
			// CDATA section (never through the character map — output-0115c),
			// split around any "]]>" it contains and, per @normalization-form
			// and the output encoding's repertoire, around any character a
			// CDATA section cannot carry literally either (output-0115b/d/e).
			// The html method has them in XML islands only (§7.4.4).
			s.noteC0(n.Value) // SerializeChecking (nothing for the html method)
			s.writeCDATA(n.Value)
			return
		}
		// The html output method (not xhtml) never escapes below a script or
		// style element (s.rawText) — any escaping needed (e.g. a literal
		// "</script>") is the stylesheet author's own responsibility
		// (output-0154/0159).
		if s.plain && !n.Raw() && !s.rawText {
			// The value is escaped and nothing else (see serializer.plain):
			// the general path below, without its calls and its strings.
			class := uint8(escTextXML)
			if s.html {
				class = escTextHTML
			}
			if v = n.Value; needsEscape(v, class|escC0) {
				s.noteC0(v) // nothing for the html method
				s.out = appendEscaped(s.out, v, class)
			} else {
				s.out = append(s.out, v...)
			}
			if len(s.out) >= outFlushSize {
				s.flush()
			}
			return
		} else {
			// SerializeChecking's scan goes with the branches the html
			// method does not take, so that method tests nothing per value.
			switch v = n.Value; {
			case n.Raw():
				// No character map where escaping is disabled (§11, XSLT 3.0 §26.1).
				s.noteC0(v)
				v = s.normalize(v)
				if s.html && !s.rawText && s.outEnc().fits(0xA0) {
					v = strings.ReplaceAll(v, "\u00a0", "&nbsp;")
				}
				s.out = s.appendRun(s.out, v, 0)
			case s.html:
				s.out = s.appendValue(s.out, v, escTextHTML)
			default:
				s.noteC0(v)
				s.out = s.appendValue(s.out, v, escTextXML)
			}
			if len(s.out) >= outFlushSize {
				s.flush()
			}
		}
	case KindComment:
		s.noteC0(n.Value)
		s.writeString("<!--" + n.Value + "-->")
	case KindPI:
		s.noteC0(n.Value)
		end := "?>"
		if s.html {
			end = ">" // §7.3
			if strings.Contains(n.Value, end) {
				s.c0 = true // SERE0015 (SerializeChecking)
			}
		}
		s.writeString("<?" + n.Local() + " " + n.Value + end)
	case KindDocument:
		if s.opts.Indent {
			prevInline := false
			for _, c := range n.Children {
				s.child = childPos{parentMayIndent: true, prevInline: prevInline}
				s.node(c, depth)
				prevInline = s.inlineElement(c)
			}
		} else {
			for _, c := range n.Children {
				s.node(c, depth)
			}
		}
	}
}

// nsSave records the previous state of the serializer's namespace maps so a
// subtree's declarations can be undone when the element closes.
type nsSave struct {
	uri, prevPfx string
	hadURI       bool
	pfx, prevURI string
	hadPfx       bool
}

// declare binds pfx->uri for the current subtree, and writes the
// declaration to s.decls, from where startTag takes it.
func (s *serializer) declare(pfx, uri string, saves *[]nsSave) {
	sv := nsSave{uri: uri, pfx: pfx}
	sv.prevPfx, sv.hadURI = s.declared[uri]
	sv.prevURI, sv.hadPfx = s.prefixes[pfx]
	*saves = append(*saves, sv)
	s.declared[uri] = pfx
	s.prefixes[pfx] = uri
	if pfx == "" {
		s.defURI, s.defOK = uri, true
		s.decls = append(s.decls, ` xmlns="`...)
	} else {
		s.decls = append(append(append(s.decls, " xmlns:"...), pfx...), `="`...)
	}
	s.decls = append(append(s.decls, escapeAttr(uri)...), '"')
}

// undeclareOutOfScope undeclares the prefixes that are bound where n begins but
// not in scope for it (undeclare-prefixes, Serialization 3.1 §5.1.8).
func (s *serializer) undeclareOutOfScope(n *Node, saves *[]nsSave) {
	var gone []string
	for pfx, uri := range s.prefixes {
		if pfx == "" || pfx == "xml" || uri == "" {
			continue
		}
		if _, ok := n.LookupPrefix(pfx); !ok {
			gone = append(gone, pfx)
		}
	}
	sort.Strings(gone)
	for _, pfx := range gone {
		s.declare(pfx, "", saves)
	}
}

// xhtmlNamed reports whether n is in a namespace whose elements the xhtml method
// recognizes as HTML elements.
func (s *serializer) xhtmlNamed(n *Node) bool {
	return n.Space() == "http://www.w3.org/1999/xhtml" || s.html5 && n.Space() == ""
}

// resolvePrefix picks the serialization prefix for a name in a namespace,
// declaring the binding if needed: the name's own one, though it may be bound to
// something else further out. Only where the same start tag needs it for another
// namespace does the name get a numeric suffix (ns -> ns_0). name is that of the
// element el or of one of its attributes.
func (s *serializer) resolvePrefix(el *Node, name Name, attr bool, saves *[]nsSave) string {
	uri := name.Space
	if uri == "" {
		return ""
	}
	// The declared[uri] cache remembers the FIRST prefix uri was bound to,
	// but a later sibling/descendant can shadow that binding (e.g. rebind the
	// default namespace to "" or to a different URI) without ever un-caching
	// it here — so the cached prefix must still be the AMBIENT one before
	// it's reused, or a namespace once redeclared away from a URI would
	// never be redeclared back to it for a later element that needs it
	// (namespace-3132: default ns "http://x/" on the grandparent, "" on the
	// parent, "http://x/" again on the child).
	// A node keeps the prefix its name was created with (XDM names carry
	// one; namespace fixup only ever ADDS the binding it needs): a copied
	// qri:QuoteRef stays qri:QuoteRef even under a parent that binds the
	// same URI as its default namespace (copy-4901/5201), so the node's own
	// prefix wins over a cached default-prefix binding to that URI.
	if name.Prefix != "" {
		if cur, ok := s.prefixes[name.Prefix]; ok && cur == uri {
			return name.Prefix
		}
	}
	if name.Prefix == "" && !attr && s.defOK && s.defURI == uri {
		// A name without a prefix keeps it so, though another prefix may be
		// bound to its namespace (for an attribute, namespace-3309).
		return ""
	}
	if pfx, ok := s.declared[uri]; ok && !(attr && pfx == "") && s.prefixes[pfx] == uri && name.Prefix == "" {
		return pfx
	}
	pfx := name.Prefix
	if pfx == "" && attr {
		pfx = "ns" // attributes in a namespace always need a prefix
	}
	// The default (empty) prefix has no numbered fallback: no attribute uses
	// it, so the element's name can always have it.
	if pfx != "" {
		if cur, taken := s.prefixes[pfx]; pfx == "xmlns" || taken && cur != uri && prefixNeeded(el, pfx, cur, *saves) {
			base := pfx
			for i := 0; ; i++ {
				cand := fmt.Sprintf("%s_%d", base, i)
				if cur, taken := s.prefixes[cand]; !taken {
					pfx = cand
					break
				} else if cur == uri {
					return cand
				}
			}
		}
	}
	s.declare(pfx, uri, saves)
	return pfx
}

// prefixNeeded reports whether the start tag of el needs prefix pfx for uri, to
// which it is bound: it has declared it, or has another name in that namespace.
func prefixNeeded(el *Node, pfx, uri string, saves []nsSave) bool {
	if pfx == "xml" || el.Space() == uri {
		return true
	}
	for i := range saves {
		if saves[i].pfx == pfx {
			return true
		}
	}
	for _, a := range el.Attrs {
		if a.Space() == uri {
			return true
		}
	}
	for _, ns := range el.ScopeDecls() {
		if ns.Local() == pfx {
			return true
		}
	}
	return false
}

// elemOpen is what startTag fills in so the element can be closed later.
// serializer.element closes it immediately; ChunkWriter keeps it on a stack and
// closes it once the element's last child has arrived, possibly many flushes
// later — which is the whole reason the start tag is written by its own method.
type elemOpen struct {
	qname string
	meta  string
	saves []nsSave
	// indent is whether the END tag gets its own indented line.
	indent bool
	// may is whether the element's immediate content takes indentation
	// (contentShape); set only when indenting.
	may bool
	// suppress records that this element turned suppress-indentation ON, so
	// the closer knows to turn it back off.
	suppress bool
}

// startTag writes an element's leading indentation and its start tag up to
// (but not including) the ">" — namespace declarations and attributes
// included. Everything after that depends on the children, which the caller
// owns.
func (s *serializer) startTag(n *Node, depth int, o *elemOpen) {
	html, xhtml := s.html, s.xhtml
	htmlish := html || xhtml
	island := html && s.alien(n) // written as XML
	// An element NAMED in suppress-indentation must itself lose its own
	// closing tag's indentation too, not just its children's — s.suppress
	// only turns on further below, after `indent` used to be computed, so
	// the element that TRIGGERS suppression was, wrongly, still judged by
	// its PARENT's (not-yet-suppressed) state (fn-transform-66: <my:b> has
	// an element child and was still indenting its own </my:b>).
	// (The list is empty for nearly every output: tested before the call.)
	triggersSuppress := !s.suppress && s.opts.Indent && s.keepsSpace(n)
	// Indentation whitespace goes only where Serialization 3.1 lets it: in
	// the immediate content of an element without non-whitespace text
	// (§5.1.4: never next to a text node that has other characters), never
	// inside pre/script/style/title/textarea and never next to an inline
	// element for html/xhtml (§6.1.4, §7.4.3: it would change rendering —
	// validation-0201's "Kennedy <span>").
	pos := s.child
	var indent, inline bool
	if s.opts.Indent && !s.suppress {
		inline = s.inlineElement(n)
		if !triggersSuppress {
			elems, text := contentShape(n)
			o.may = !text
			indent = elems && !text && !s.inlineElement(n.Children[len(n.Children)-1])
		}
	}

	// The whole start tag — its indentation, "<", the name, the namespace
	// declarations and the attributes — is gathered in the serializer's
	// scratch buffer and written by flushTag in ONE call to the writer,
	// together with whatever the caller puts after it (">", "/>", an end
	// tag): every piece was a call to the writer of its own, and those
	// calls were 9 % of a copy of a large document.
	buf := s.out
	if s.opts.Indent && !s.suppress && depth > 0 && pos.parentMayIndent &&
		!inline && !pos.prevInline {
		buf = appendIndent(buf, depth)
	}
	suppressed := false
	if triggersSuppress {
		s.suppress = true
		suppressed = true
	}
	// include-content-type: an HTML/XHTML head gets the Content-Type meta
	// first. For the xhtml method that is a head recognized as an HTML element
	// (§6): in the XHTML namespace, or in none under HTML 5 (output-0214/0215:
	// one of another namespace gets no meta, matching the DOCTYPE rule above).
	isHeadNS := html || s.xhtmlNamed(n)
	headWantsContentType := htmlish && s.opts.IncludeContentType && strings.EqualFold(n.Local(), "head") && isHeadNS
	// The URI-valued attributes of this HTML element, looked up once per
	// element (not per attribute); zero for the xml method, which tests
	// nothing else of it, and for an element with none.
	var uriAttrs uint32
	if htmlish {
		if !s.opts.NoEscapeURIAttributes && len(n.Attrs) > 0 && (html && !island || !html && !s.alien(n)) {
			uriAttrs = htmlURIAttrsOf(lowerName(n.Local()))
		}
	}

	saves := s.saveStack[len(s.saveStack):]

	// XHTML 5 "prefix normalization" (Serialization 3.1 §7.2): under the xhtml
	// output method at html-version 5, an element in the XHTML, SVG or MathML
	// namespace is written with NO prefix — the namespace becomes the default
	// namespace at that point — and every namespace NODE binding a prefix to
	// one of those three namespaces is removed from the output
	// (output-0211/0221/0225/0226 all assert no "h:" / "s:" / "m:" survives).
	// The html output method at html-version 5 normalizes the same way: the
	// suite treats its results as definitive where the spec's HTML wording is
	// unclear (output-0602a's own description; 0602b/0603a likewise).
	normalizePfx := htmlish && s.html5
	// The name of such an element takes the default namespace, whatever the
	// element itself has as its default.
	bare := normalizePfx && n.Space() != "" && htmlFamilyNS[n.Space()]

	// Explicitly-declared namespace nodes (e.g. from xsl:namespace or copied
	// namespaces) own their prefixes; declare them first.
	own := n.NSDecls()
	if depth == 0 {
		own = n.ScopeDecls()
	}
	for _, ns := range own {
		if normalizePfx && ns.Local() != "" && htmlFamilyNS[ns.Value] {
			continue // prefixed binding for XHTML/SVG/MathML: removed
		}
		if ns.Local() == "" && ns.Value != "" && (n.foreignDefault(ns.Value) || bare && ns.Value != n.Space()) {
			// The name declares or undeclares the default namespace below:
			// the two would be the same attribute twice.
			continue
		}
		if ns.Value == "" {
			// A namespace UNDECLARATION (xmlns:p=""). Only XML 1.1 can
			// express one, and only when undeclare-prefixes is on; at 1.0 it
			// is silently dropped, which is what the serialization spec
			// prescribes (xml-version-027/028 vs 026/035).
			// The default namespace can be undeclared in both (xmlns=""), and is
			// where the name has a prefix (below for one without a
			// namespace): a QName in the content without a prefix means no
			// namespace there (Serialization 3.1 §5, namespace-3001).
			if ns.Local() == "" && n.Prefix() != "" && !bare && s.defOK && s.defURI != "" {
				s.declare("", "", &saves)
			}
			if ns.Local() != "" && s.opts.UndeclarePrefixes && s.xmlVersion11() {
				if cur, ok := s.prefixes[ns.Local()]; ok && cur != "" {
					s.declare(ns.Local(), "", &saves)
				}
			}
			continue
		}
		if ns.Local() == "xml" {
			// The xml: prefix is permanently bound to the XML namespace and
			// must never be declared explicitly (output-0104).
			continue
		}
		if cur, ok := s.prefixes[ns.Local()]; ok && cur == ns.Value {
			continue // already in scope
		}
		s.declare(ns.Local(), ns.Value, &saves)
	}

	// An element serialized on its own out of a larger tree keeps the
	// namespace nodes it inherits from its ancestors: the reconstructed tree
	// must have every namespace node the original has (Serialization 3.1 §5;
	// fn-doc-37's xs:attribute keeps the xmlns:atomic of its document
	// element). Nested elements get them from this one.
	if depth == 0 && n.Parent != nil && n.Parent.Kind == KindElement {
		seen := map[string]bool{}
		for _, ns := range n.NSDecls() {
			seen[ns.Local()] = true
		}
		for cur := n; cur.Parent != nil && cur.Parent.Kind == KindElement; cur = cur.Parent {
			seen[""] = seen[""] || cur.undoesDefault()
			for _, ns := range cur.Parent.declsFor(cur.NSBarrier()) {
				pfx := ns.Local()
				if seen[pfx] {
					continue
				}
				seen[pfx] = true
				if ns.Value == "" || cur.NSBarrier() || pfx == "xml" || pfx == "" && (n.foreignDefault(ns.Value) || bare && ns.Value != n.Space()) || (normalizePfx && pfx != "" && htmlFamilyNS[ns.Value]) {
					continue
				}
				if cur, ok := s.prefixes[pfx]; ok && cur == ns.Value {
					continue
				}
				s.declare(pfx, ns.Value, &saves)
			}
		}
	}

	// inherit-namespaces="no" (NSBarrier): this element does not inherit its
	// parent's namespace declarations, so a DEFAULT namespace that is in
	// scope in the serialized output but not for this element has
	// to be undeclared right here (or that of an ancestor declared again). Leaving it to resurface on the first
	// no-namespace descendant (which is where the "a no-namespace element
	// undeclares the default" rule below would otherwise catch it) puts the
	// xmlns="" in the wrong place and, worse, leaves the default prefix in
	// scope on this element — visible to in-scope-prefixes() when the result
	// is read back (namespace-0913/0914).
	//
	// It is skipped whenever the element's own NAME will settle the default
	// prefix anyway: a no-namespace name undeclares it just below, and a name
	// written without a prefix binds it to that element's namespace — emitting
	// xmlns="" first would then produce two xmlns attributes on one element
	// (element-0306).
	if n.NSBarrier() && n.Space() != "" && n.Prefix() != "" && !bare {
		if def, _ := n.LookupPrefix(""); s.defOK && s.defURI != def {
			s.declare("", def, &saves)
		}
	}

	if n.NSBarrier() && s.opts.UndeclarePrefixes && s.xmlVersion11() && !html {
		// The same for the prefixes, which XML 1.1 can undeclare
		// (namespace-2603).
		s.undeclareOutOfScope(n, &saves)
	}

	// Element name.
	var qname string
	if n.Space() == "" {
		qname = n.Local()
		// A default namespace in scope must be undeclared for a no-namespace
		// element.
		if s.defOK && s.defURI != "" {
			s.declare("", "", &saves)
		}
	} else if bare {
		// Prefix normalization: the name is written bare and its namespace
		// becomes the default one here (declared only when it is not already
		// the default in scope, so a run of sibling XHTML elements declares it
		// just once, on their common ancestor).
		qname = n.Local()
		if !s.defOK || s.defURI != n.Space() {
			s.declare("", n.Space(), &saves)
		}
	} else {
		pfx := s.resolvePrefix(n, n.QName(), false, &saves)
		if pfx == "" {
			qname = n.Local()
		} else if pfx == n.Prefix() && n.Local() != "" {
			if s.qnames == nil {
				s.qnames = new(QNames)
			}
			qname = s.qnames.Of(n.NameRef)
		} else {
			qname = pfx + ":" + n.Local()
		}
	}

	// Attributes (namespaced attributes may add declarations).
	attrClass := uint8(escAttrHTML)
	if !html || island {
		attrClass = escAttrXML
	}
	// The attributes follow the name in the buffer; the namespace
	// declarations, which resolving an attribute's prefix may still add to,
	// are inserted before them once all are known (declsAt) — nearly every
	// element declares none. Every piece is appended separately: building
	// each attribute, and then the whole tag, by string concatenation cost
	// three allocations per element.
	buf = append(buf, '<')
	buf = append(buf, qname...)
	declsAt := len(buf)
	attrs := buf
	if s.plainText {
		// The xml method's plain case: every test of the loop below is
		// decided (no content-type attribute to fix, no URI attributes, no
		// HTML tables, no C1 escaping), and a value is escaped by
		// escapeAttrXML alone (see serializer.plainText).
		for _, a := range n.Attrs {
			attrs = append(attrs, ' ')
			if a.Space() != "" {
				attrs = append(append(attrs, s.resolvePrefix(n, a.QName(), true, &saves)...), ':')
			}
			attrs = append(attrs, a.Local()...)
			attrs = append(attrs, '=', '"')
			// escapeAttrXML with its scan in place, the escC0 class tested
			// with the escaper's (SerializeChecking).
			if v := a.Value; needsEscape(v, escAttrXML|escC0) {
				s.noteC0(v)
				attrs = appendEscaped(attrs, v, escAttrXML)
			} else {
				attrs = append(attrs, v...)
			}
			attrs = append(attrs, '"')
		}
	} else {
		if s.c0Scan {
			s.noteAttrsC0(n.Attrs)
		}
		for _, a := range n.Attrs {
			aq := a.Local()
			if a.Space() != "" {
				pfx := s.resolvePrefix(n, a.QName(), true, &saves)
				aq = pfx + ":" + a.Local()
			}
			// The HTML tables, by the attribute's name lower-cased once for
			// both; the xml method takes the same two tests as before and
			// nothing more.
			isURIAttr := false
			if html && a.Space() == "" && !island {
				lower := lowerName(a.Local())
				if len(a.Value) == len(lower) && strings.EqualFold(a.Value, lower) &&
					(isHTMLBooleanAttr(lower) || isHTML5BooleanAttr(n.Local(), lower)) {
					// HTML boolean attribute (attribute-0701): serialize as a
					// bare name, not name="value".
					attrs = append(attrs, ' ')
					attrs = append(attrs, aq...)
					continue
				}
				if uriAttrs != 0 {
					isURIAttr = uriAttrs&htmlURIAttrBit(lower) != 0
				}
			} else if uriAttrs != 0 && a.Space() == "" { // zero for an alien element
				isURIAttr = uriAttrs&htmlURIAttrBit(lowerName(a.Local())) != 0
			}
			val := a.Value
			if isURIAttr {
				// A URI-valued HTML/XHTML attribute is percent-escaped instead of
				// going through the character map (character-map-009: a character
				// map must not rewrite characters inside an already-escaped URI).
				val = escapeHTMLURIAttr(val)
			}
			if s.plain && !s.rawText {
				// Escaped and nothing else, which is what the general path
				// comes to, straight into the buffer.
				attrs = append(attrs, ' ')
				attrs = append(attrs, aq...)
				attrs = append(attrs, '=', '"')
				if needsEscape(val, attrClass) {
					attrs = appendEscaped(attrs, val, attrClass)
				} else {
					attrs = append(attrs, val...)
				}
				attrs = append(attrs, '"')
				continue
			}
			attrs = append(attrs, ' ')
			attrs = append(attrs, aq...)
			attrs = append(attrs, '=', '"')
			if isURIAttr {
				attrs = s.appendRun(attrs, val, attrClass)
			} else {
				attrs = s.appendValue(attrs, val, attrClass)
			}
			attrs = append(attrs, '"')
		}
	}
	if d := len(s.decls); d > 0 {
		attrs = append(attrs, s.decls...)
		copy(attrs[declsAt+d:], attrs[declsAt:len(attrs)-d])
		copy(attrs[declsAt:], s.decls)
		s.decls = s.decls[:0]
	}
	s.out = attrs
	// Filled in place: returned, the struct was built and copied into the
	// caller's variable for every element. The caller's record is zero, so
	// only what is set is stored (each pointer store goes through the write
	// barrier; meta, saves and suppress are rare).
	o.qname, o.indent = qname, indent
	if headWantsContentType {
		o.meta = s.contentTypeMeta(strings.TrimSuffix(qname, n.Local())+"meta", island)
	}
	if n := len(saves); n > 0 {
		o.saves = saves
		if at := len(s.saveStack); at+n <= cap(s.saveStack) && &s.saveStack[:at+1][at] == &saves[0] {
			s.saveStack = s.saveStack[:at+n]
		} else if at == 0 {
			s.saveStack = make([]nsSave, 0, 16)
		}
	}
	if suppressed {
		o.suppress = true
	}
}

// flushTag completes the start tag startTag left in the output buffer with
// tail after it.
func (s *serializer) flushTag(tail string) {
	s.out = append(s.out, tail...)
	if len(s.out) >= outFlushSize {
		s.flush()
	}
}

// flushTagOpen is flushTag(">") and flushTagEmpty flushTag("/>"), each
// appending its bytes in place: appending the string was a memmove call
// for one or two bytes, through a call of its own.
func (s *serializer) flushTagOpen() {
	s.out = append(s.out, '>')
	if len(s.out) >= outFlushSize {
		s.flush()
	}
}

func (s *serializer) flushTagEmpty() {
	s.out = append(s.out, '/', '>')
	if len(s.out) >= outFlushSize {
		s.flush()
	}
}

// flushTagClosed is flushTag(">" + "</" + qname + ">") without the
// concatenation: an empty element written as a start and an end tag.
func (s *serializer) flushTagClosed(qname string) {
	buf := append(s.out, "></"...)
	buf = append(buf, qname...)
	s.out = append(buf, '>')
	if len(s.out) >= outFlushSize {
		s.flush()
	}
}

// outFlushSize is the output gathered before it goes to the writer: large
// enough that the calls amortize away (some forty tags), small enough that
// a serializer costs little to make (one is made per result document and
// per fn:serialize call).
const outFlushSize = 2 << 10

// flush hands the gathered output to the writer.
func (s *serializer) flush() {
	if len(s.out) > 0 {
		s.b.Write(s.out)
		s.out = s.out[:0]
	}
}

// writeString appends v to the output.
func (s *serializer) writeString(v string) {
	s.out = append(s.out, v...)
	if len(s.out) >= outFlushSize {
		s.flush()
	}
}

// indentSpaces is the longest run of indentation written in one piece.
const indentSpaces = "                                                                "

// appendIndent appends a line break and two spaces per level, from a
// constant instead of a string built for every element.
func appendIndent(buf []byte, depth int) []byte {
	buf = append(buf, '\n')
	for n := 2 * depth; n > 0; {
		k := min(n, len(indentSpaces))
		buf = append(buf, indentSpaces[:k]...)
		n -= k
	}
	return buf
}

// closeTag writes an element's end tag (with its indentation, in one call
// to the writer) and unwinds the scope startTag opened.
func (s *serializer) closeTag(o *elemOpen, depth int) {
	buf := s.out
	if o.indent {
		buf = appendIndent(buf, depth)
	}
	buf = append(buf, "</"...)
	buf = append(buf, o.qname...)
	s.out = append(buf, '>')
	if len(s.out) >= outFlushSize {
		s.flush()
	}
	if o.saves != nil { // a call per element otherwise, for nearly always nothing
		s.undeclare(o.saves)
	}
	if o.suppress {
		s.suppress = false
	}
}

func (s *serializer) element(n *Node, depth int) {
	// The plain start tag (see startTagPlain) or, when the element is not
	// plain after all, the general one: startTagPlain leaves the output
	// untouched when it declines. A plain element has no record to keep
	// (no declarations to undo, no meta element, no suppression to end):
	// its name and the end tag's indentation travel as two values, and
	// the general path's record is neither cleared nor read for it.
	if s.plainText && n.extPtr == nil && depth > 0 && len(s.opts.SuppressIndentation) == 0 {
		if qname, indent, ok := s.startTagPlain(n, depth); ok {
			// The tag's tail and a text child are written here rather than
			// through flushTagEmpty/flushTagOpen and node (a call each, for
			// the two or three nodes every element comes with), and a child
			// element is dispatched to element directly: node's own tests
			// are decided for a node without a side struct.
			if len(n.Children) == 0 {
				s.out = append(s.out, '/', '>') // the xml method: no meta, no void elements
				if len(s.out) >= outFlushSize {
					s.flush()
				}
				return
			}
			// A leaf holding one text node without a side struct — most
			// elements of a data document — is completed here in one pass
			// when nothing is indented: the tag's tail, the escaped text
			// (the loop below's case for such a node) and the end tag go
			// into one local slice, stored and checked against the flush
			// size once, where the loop loaded and stored s.out and tested
			// the size for each of the three pieces. The bytes are the
			// loop's; only where the output is handed on may differ.
			if c := n.Children; len(c) == 1 && c[0].Kind == KindText && c[0].extPtr == nil && !s.opts.Indent {
				buf := append(s.out, '>')
				if v := c[0].Value; needsEscape(v, escTextXML|escC0) {
					s.noteC0(v)
					buf = appendEscaped(buf, v, escTextXML)
				} else {
					buf = append(buf, v...)
				}
				buf = append(buf, "</"...)
				buf = append(buf, qname...)
				s.out = append(buf, '>')
				if len(s.out) >= outFlushSize {
					s.flush()
				}
				return
			}
			s.out = append(s.out, '>')
			if len(s.out) >= outFlushSize {
				s.flush()
			}
			if s.opts.Indent {
				// indent says it for every child that asks, an element.
				for _, c := range n.Children {
					s.child = childPos{parentMayIndent: indent}
					if c.Kind == KindElement && c.extPtr == nil {
						s.element(c, depth+1)
					} else {
						s.node(c, depth+1)
					}
				}
			} else {
				for _, c := range n.Children {
					switch {
					case c.extPtr != nil:
						s.node(c, depth+1) // a carried item, or a raw text node
					case c.Kind == KindElement:
						s.element(c, depth+1)
					case c.Kind == KindText:
						// node's plainText case for a text node without a
						// side struct (so not raw): escaped and appended —
						// escapeTextXML with its scan in place, so a value
						// written as it is costs no call; the escC0 class is
						// tested with the escaper's (SerializeChecking).
						if v := c.Value; needsEscape(v, escTextXML|escC0) {
							s.noteC0(v)
							s.out = appendEscaped(s.out, v, escTextXML)
						} else {
							s.out = append(s.out, v...)
						}
						if len(s.out) >= outFlushSize {
							s.flush()
						}
					default:
						s.node(c, depth+1)
					}
				}
			}
			// closeTag, with nothing to undeclare or to stop suppressing.
			buf := s.out
			if indent {
				buf = appendIndent(buf, depth)
			}
			buf = append(buf, "</"...)
			buf = append(buf, qname...)
			s.out = append(buf, '>')
			if len(s.out) >= outFlushSize {
				s.flush()
			}
			return
		}
	}
	if (s.html || s.xhtml) && s.isReplacedMeta(n) {
		return
	}
	var o elemOpen
	s.startTag(n, depth, &o)

	if len(n.Children) == 0 {
		if htmlish := s.html || s.xhtml; !htmlish {
			s.flushTagEmpty() // the xml method: no meta (htmlish only), no void elements
		} else {
			switch {
			case o.meta != "": // also in an XML island (§7.1), as with children
				s.flushTag(">" + o.meta + "</" + o.qname + ">")
			case s.html && s.alien(n):
				s.flushTagEmpty() // an XML island (§7.1)
			case s.voidElement(lowerName(n.Local())) && (s.html || s.xhtmlNamed(n)):
				// HTML void element: <br>; XHTML keeps the XML self-close, with the
				// HTML4-compatibility space before the slash: <br />
				// (output-0107/0116/0132..0135).
				if s.xhtml {
					s.flushTag(" />")
				} else {
					s.flushTagOpen()
				}
			default:
				// Non-void empty element must use a separate end tag (<p></p>).
				s.flushTagClosed(o.qname)
			}
		}
		if o.saves != nil { // a call per element otherwise, for nearly always nothing
			s.undeclare(o.saves)
		}
		if o.suppress {
			s.suppress = false
		}
		return
	}

	s.flushTagOpen()
	if o.meta != "" {
		s.writeString(o.meta)
	}
	enteredRaw := false
	if s.html && isScriptOrStyle(n.Local()) && !s.rawText && !s.alien(n) {
		s.rawText, enteredRaw = true, true
	}
	// s.child is read only when indenting (startTag's two uses of pos are
	// under s.opts.Indent): without indentation nothing is stored per child.
	if s.opts.Indent {
		may, htmlish, prevInline := o.may, s.html || s.xhtml, false
		for _, c := range n.Children {
			s.child = childPos{parentMayIndent: may, prevInline: prevInline}
			if c.Kind == KindElement && c.extPtr == nil {
				s.element(c, depth+1) // node's dispatch, without its frame
			} else {
				s.node(c, depth+1)
			}
			prevInline = htmlish && s.inlineElement(c)
		}
	} else {
		for _, c := range n.Children {
			if c.Kind == KindElement && c.extPtr == nil {
				s.element(c, depth+1)
			} else {
				s.node(c, depth+1)
			}
		}
	}
	if enteredRaw {
		s.rawText = false
	}
	s.closeTag(&o, depth)
}

// startTagPlain is startTag for the common element of a plainText
// serializer (the xml method, see serializer.plainText) with no
// suppress-indentation list, at depth > 0, with no side struct (so no
// namespace nodes of its own and no inherit-namespaces barrier), whose name
// and attributes resolve without a namespace declaration: a no-namespace
// name with no default namespace to undeclare, an unprefixed name whose
// namespace is the default in scope and the first prefix it was bound to,
// or a prefixed name whose prefix is bound to its namespace; and only
// no-namespace attributes. For such an element the general startTag's
// every other test is decided, and its frame (a strings.Builder, the saves
// and a dozen locals) cost more than the tag. It reports false, with o and
// s.out untouched, for any element it does not handle, and the caller takes
// the general path; it must stay the general path's equal for the
// elements it accepts (TestStartTagPlainMatchesGeneral). It returns the
// two fields of the start tag's record such an element has — the name as
// written and whether the end tag is indented; the general startTag sets
// nothing else for it — as values, so the caller keeps no record.
func (s *serializer) startTagPlain(n *Node, depth int) (qname string, indent bool, ok bool) {
	switch {
	case n.Space() == "":
		if s.defOK && s.defURI != "" {
			return "", false, false // a default namespace to undeclare
		}
		qname = n.Local()
	case n.Prefix() == "":
		// resolvePrefix's cached-binding case for the default prefix.
		if pfx, ok := s.declared[n.Space()]; !ok || pfx != "" || !s.defOK || s.defURI != n.Space() {
			return "", false, false
		}
		qname = n.Local()
	default:
		// resolvePrefix's first case: the node's own prefix is in scope.
		if cur, ok := s.prefixes[n.Prefix()]; !ok || cur != n.Space() {
			return "", false, false
		}
		if s.qnames == nil {
			s.qnames = new(QNames)
		}
		qname = s.qnames.Of(n.NameRef)
	}
	buf := s.out
	if s.opts.Indent {
		// startTag's two decisions, for the xml method (no element is an
		// inline one); s.suppress is an ancestor's xml:space="preserve".
		if !s.suppress {
			elems, text := contentShape(n)
			indent = elems && !text
			if s.child.parentMayIndent {
				buf = appendIndent(buf, depth)
			}
		}
	}
	buf = append(buf, '<')
	buf = append(buf, qname...)
	for _, a := range n.Attrs {
		if a.Space() != "" {
			return "", false, false // a prefix to resolve: s.out is unchanged below its length
		}
		buf = append(buf, ' ')
		buf = append(buf, a.Local()...)
		buf = append(buf, '=', '"')
		// escapeAttrXML with its scan in place: a value written as it is
		// (nearly every one) costs no call. The escC0 class is tested with
		// the escaper's (SerializeChecking).
		if v := a.Value; needsEscape(v, escAttrXML|escC0) {
			s.noteC0(v)
			buf = appendEscaped(buf, v, escAttrXML)
		} else {
			buf = append(buf, v...)
		}
		buf = append(buf, '"')
	}
	s.out = buf
	return qname, indent, true
}

// isContentTypeMeta reports whether n is an html/xhtml <meta
// http-equiv="Content-Type"> element (the one include-content-type manages),
// regardless of what other attributes — even a bogus one — it also carries.
func isContentTypeMeta(n *Node) bool {
	if !strings.EqualFold(n.Local(), "meta") {
		return false
	}
	for _, a := range n.Attrs {
		if a.Space() == "" && strings.EqualFold(a.Local(), "http-equiv") &&
			strings.EqualFold(TrimSpace(a.Value), "content-type") {
			return true
		}
	}
	return false
}

// isReplacedMeta reports whether n is a Content-Type meta element of a head that
// gets one from the serializer: it is discarded (Serialization 3.1 §6.1.14,
// §7.4.13).
func (s *serializer) isReplacedMeta(n *Node) bool {
	p := n.Parent
	return s.opts.IncludeContentType && p != nil && p.Kind == KindElement && len(p.Local()) == len("head") &&
		strings.EqualFold(p.Local(), "head") && (s.html || s.xhtmlNamed(p)) && isContentTypeMeta(n)
}

// contentTypeValue is the include-content-type meta's content value:
// "<media-type>; charset=<encoding>", defaulting to "text/html; charset=UTF-8".
func (s *serializer) contentTypeValue() string {
	mt := s.opts.MediaType
	if mt == "" {
		mt = "text/html"
	}
	return mt + "; charset=" + OutputEncodingName(s.opts.Encoding)
}

// contentTypeMeta builds the auto-generated Content-Type <meta> for the
// html/xhtml methods' include-content-type serialization parameter, under the
// prefix of its head: self-closed for xhtml and for an html head that is
// written as XML, a bare start tag for html.
func (s *serializer) contentTypeMeta(name string, island bool) string {
	tag := "<" + name + ` http-equiv="Content-Type" content="` + s.mapChars(s.contentTypeValue(), escapeAttr) + `"`
	switch {
	case s.opts.Method == "xhtml":
		return tag + " />"
	case island:
		return tag + "/>"
	}
	return tag + ">"
}

func (s *serializer) undeclare(saves []nsSave) {
	// Restore in reverse order so nested re-declarations unwind correctly.
	for i := len(saves) - 1; i >= 0; i-- {
		sv := saves[i]
		if sv.hadURI {
			s.declared[sv.uri] = sv.prevPfx
		} else {
			delete(s.declared, sv.uri)
		}
		if sv.hadPfx {
			s.prefixes[sv.pfx] = sv.prevURI
		} else {
			delete(s.prefixes, sv.pfx)
		}
		if sv.pfx == "" {
			s.defURI, s.defOK = sv.prevURI, sv.hadPfx
		}
	}
	if at := len(s.saveStack) - len(saves); at >= 0 && len(saves) > 0 && &s.saveStack[at] == &saves[0] {
		s.saveStack = s.saveStack[:at]
	}
}

// childPos is what indentation needs to know about a node's position: whether
// its parent's immediate content may take indentation whitespace at all, and
// the node just before it.
type childPos struct {
	parentMayIndent bool
	prevInline      bool // the node before is an inline element (html, xhtml)
}

// isHTMLInline names the inline elements of Serialization 3.1 §6.1.4 / §7.4.3:
// the %inline elements of the XHTML 1.0 DTDs plus the HTML5 phrasing elements
// (meta and link only count as phrasing in special cases and are left out, so a
// head still indents). A switch, asked twice per element: a map hashes.
func isHTMLInline(lower string) bool {
	switch lower {
	case "a", "abbr", "acronym", "applet", "audio", "b", "basefont", "bdi", "bdo", "big", "br",
		"button", "canvas", "cite", "code", "data", "datalist", "del", "dfn", "em", "embed",
		"font", "i", "iframe", "img", "input", "ins", "kbd", "label", "map", "mark", "math",
		"meter", "noscript", "object", "output", "picture", "progress", "q", "ruby", "s", "samp",
		"script", "select", "slot", "small", "span", "strike", "strong", "sub", "sup", "svg",
		"template", "textarea", "time", "tt", "u", "var", "video", "wbr":
		return true
	}
	return false
}

// isHTMLFormatted names the elements that keep their content's whitespace
// exactly (§6.1.4, §7.4.3).
func isHTMLFormatted(lower string) bool {
	switch lower {
	case "pre", "script", "style", "title", "textarea":
		return true
	}
	return false
}

// htmlElement reports whether n is recognized as an HTML element by the
// current output method: no namespace for html, the XHTML namespace for
// xhtml.
func (s *serializer) htmlElement(n *Node) bool {
	if n == nil || n.Kind != KindElement {
		return false
	}
	switch {
	case s.html:
		return n.Space() == "" || n.Space() == "http://www.w3.org/1999/xhtml"
	case s.xhtml:
		return s.xhtmlNamed(n)
	}
	return false
}

// alien reports whether the rules for HTML elements and their attributes do
// not apply to n under the html or xhtml method: an element of another
// namespace, SVG or Atom say, which the html method writes as the xml method
// would (an "XML island", Serialization 3.1 §7.1).
func (s *serializer) alien(n *Node) bool {
	sp := n.Space()
	return sp != "" && (sp != "http://www.w3.org/1999/xhtml" || s.html && !s.htmlNS)
}

func (s *serializer) inlineElement(n *Node) bool {
	return s.htmlElement(n) && isHTMLInline(lowerName(n.Local()))
}

// keepsSpace reports whether nothing may be added to the content of n, however
// deep: xml:space="preserve" (Serialization 3.1 §5.1.4), an element of the
// suppress-indentation list and, for html and xhtml, a formatted element
// (§6.1.4, §7.4.3).
func (s *serializer) keepsSpace(n *Node) bool {
	for _, a := range n.Attrs {
		if a.Local() == "space" && a.Space() == xmlNS && a.Value == "preserve" {
			return true
		}
	}
	if s.htmlElement(n) && isHTMLFormatted(lowerName(n.Local())) {
		return true
	}
	for i := range s.opts.SuppressIndentation {
		l := &s.opts.SuppressIndentation[i]
		if l.Local == n.Local() && l.Space == n.Space() {
			return true
		}
		if (s.html || s.xhtml) && strings.EqualFold(l.Local, n.Local()) &&
			(l.Space == "" && n.Space() == "" ||
				s.html5 && (l.Space == "" && n.Space() == "http://www.w3.org/1999/xhtml" || l.Space == "http://www.w3.org/1999/xhtml" && n.Space() == "")) {
			return true
		}
	}
	return false
}

// contentShape reports whether n has an element among its children and whether
// it has text other than white space, next to which nothing may be added
// (§5.1.4); the first is not looked for once the second is known.
func contentShape(n *Node) (elems, text bool) {
	for _, c := range n.Children {
		switch c.Kind {
		case KindElement:
			elems = true
		case KindText:
			if v := c.Value; v != "" && (v[0] > ' ' || TrimSpace(v) != "") {
				return elems, true
			}
		}
	}
	return
}

func writeTextValue(b outWriter, n *Node) {
	switch n.Kind {
	case KindText:
		b.WriteString(n.Value)
	case KindElement, KindDocument:
		for _, c := range n.Children {
			writeTextValue(b, c)
		}
	}
}

// mapChars applies the character map to v: mapped characters emit their
// replacement string raw; the runs between them go through esc (nil = raw),
// after Unicode normalization (opts.NormalizationForm) — normalization never
// touches a character map's own raw replacement text.
func (s *serializer) mapChars(v string, esc func(string) string) string {
	cmap := s.opts.CharacterMap
	if len(cmap) == 0 {
		// The rule: no character map. Straight through, without the
		// closures the general case below builds for every call.
		v = s.normalize(v)
		if esc == nil {
			return v
		}
		return esc(v)
	}
	// The runs between mapped characters are normalized and escaped, each by
	// itself; most values have no such character and are one run.
	one := func(x string) string {
		if x = s.normalize(x); esc != nil && x != "" {
			x = esc(x)
		}
		return x
	}
	var b strings.Builder
	from := 0
	for i, r := range v {
		if r < utf8.RuneSelf {
			if s.mapped[r>>6]&(1<<(r&63)) == 0 {
				continue
			}
		} else if !s.mappedHigh {
			continue
		}
		rep, ok := cmap[r]
		if !ok {
			continue
		}
		b.WriteString(one(v[from:i]))
		b.WriteString(rep)
		from = i + utf8.RuneLen(r)
	}
	if from == 0 {
		return one(v)
	}
	b.WriteString(one(v[from:]))
	return b.String()
}

// writeCDATA writes v as one or more CDATA sections, splitting around any
// "]]>" it contains — and, per the declared output encoding's repertoire,
// around any character a CDATA section cannot carry literally (a character
// reference has no meaning inside "<![CDATA[...]]>", so such a character
// must break out into raw text between two CDATA sections instead;
// output-0115b/d/e). Character maps never apply inside a CDATA section
// (output-0115c); normalization (@normalization-form) does.
func (s *serializer) writeCDATA(v string) {
	v = s.normalize(v)
	enc := s.outEnc()
	if !enc.limited {
		s.writeString("<![CDATA[" + strings.ReplaceAll(v, "]]>", "]]]]><![CDATA[>") + "]]>")
		return
	}
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			s.writeString("<![CDATA[" + strings.ReplaceAll(run.String(), "]]>", "]]]]><![CDATA[>") + "]]>")
			run.Reset()
		}
	}
	for _, r := range v {
		if !enc.fits(r) {
			flush()
			s.out = append(s.out, "&#"...)
			s.out = strconv.AppendInt(s.out, int64(r), 10)
			s.writeString(";")
		} else {
			run.WriteRune(r)
		}
	}
	flush()
}

// normalize applies opts.NormalizationForm (if any) to v.
func (s *serializer) normalize(v string) string {
	if s.normNone {
		return v
	}
	switch s.opts.NormalizationForm {
	case "NFC":
		return norm.NFC.String(v)
	case "NFD":
		return norm.NFD.String(v)
	case "NFKC":
		return norm.NFKC.String(v)
	case "NFKD":
		return norm.NFKD.String(v)
	}
	return v
}

// appendValue appends a value with the character map applied, its other runs
// normalized and escaped (class). What the map puts in stays as it is (§11).
func (s *serializer) appendValue(dst []byte, v string, class uint8) []byte {
	cmap := s.opts.CharacterMap
	from := 0
	if len(cmap) > 0 {
		for i, r := range v {
			if r < utf8.RuneSelf {
				if s.mapped[r>>6]&(1<<(r&63)) == 0 {
					continue
				}
			} else if !s.mappedHigh {
				continue
			}
			if rep, ok := cmap[r]; ok {
				dst = s.appendRun(dst, s.normalize(v[from:i]), class)
				dst = append(dst, rep...)
				from = i + utf8.RuneLen(r)
			}
		}
	}
	return s.appendRun(dst, s.normalize(v[from:]), class)
}

// appendRun appends a value with the characters of the escaper class, those
// the output encoding lacks and, under XML 1.1, the control characters
// written as references. Below a script or style element of the html method
// nothing is: there are no references there (SERE0008, NewOutputWriter).
func (s *serializer) appendRun(dst []byte, v string, class uint8) []byte {
	if s.rawText {
		return append(dst, v...)
	}
	v11 := s.xmlVersion11()
	enc := s.outEnc()
	if !enc.limited && !v11 {
		return appendEscaped(dst, v, class)
	}
	from := 0
	for i := 0; i < len(v); {
		c := v[i]
		if c < utf8.RuneSelf && (!v11 || c >= ' ' && c != 0x7F) {
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(v[i:])
		if enc.fits(r) && !(v11 && isXMLControlChar(r)) {
			i += n
			continue
		}
		dst = appendEscaped(dst, v[from:i], class)
		k := len(dst)
		if dst = appendEscaped(dst, v[i:i+n], class); dst[k] != '&' { // else &nbsp; and the like
			dst = append(strconv.AppendInt(append(dst[:k], "&#"...), int64(r), 10), ';')
		}
		i += n
		from = i
	}
	return appendEscaped(dst, v[from:], class)
}

// lowerName is strings.ToLower for an element or attribute name: a name of
// lower-case ASCII, nearly every HTML name, is returned as it is after one
// look at its bytes, without the call.
func lowerName(s string) string {
	// One table look per byte (three comparisons before), for a name that
	// is nearly always lower-case ASCII already.
	for i := 0; i < len(s); i++ {
		if notLowerASCII[s[i]] {
			return strings.ToLower(s)
		}
	}
	return s
}

// notLowerASCII marks the bytes lowerName has to lower-case or look at: the
// ASCII capitals and every non-ASCII byte.
var notLowerASCII = func() (t [256]bool) {
	for c := 0; c < 256; c++ {
		t[c] = 'A' <= c && c <= 'Z' || c >= 0x80
	}
	return
}()

const (
	textSpecials    = "&<>"
	textXMLSpecials = "&<>\r"
	attrSpecials    = "&<>\""
	attrXMLSpecials = "&<>\"\t\n\r"
	// "<" is never escaped in an attribute value of the html method
	// (Serialization 3.1 §7.2).
	attrHTMLSpecials = "&>\""
)

// The pre-check tables: byte -> which escapers must look at it (a bit per
// escaper). strings.IndexAny builds its own ASCII set from the specials on
// every call; one table lookup per byte needs no set-up, and the values
// here are mostly short.
const (
	escTextXML  = 1 << iota // textXMLSpecials
	escAttr                 // attrSpecials
	escAttrXML              // attrXMLSpecials
	escAttrHTML             // attrHTMLSpecials
	escTextHTML             // textSpecials, U+00A0
	// escC0: a byte XML 1.0 cannot carry in any form, a C0 control other
	// than tab, LF and CR (not NUL: the class stands in for the SERE0006
	// walk of the result tree, which does not look for it). No escaper's
	// own class: the xml method's plain paths test it together with
	// theirs, so a value holding such a byte takes their slow branch,
	// which records it (noteC0) and writes the value as before — the
	// replacer changes nothing for it.
	escC0
)

var escapeClass = func() (t [256]uint8) {
	for _, c := range []byte(textXMLSpecials) {
		t[c] |= escTextXML
	}
	for _, c := range []byte(attrSpecials) {
		t[c] |= escAttr
	}
	for _, c := range []byte(attrXMLSpecials) {
		t[c] |= escAttrXML
	}
	for _, c := range []byte(attrHTMLSpecials) {
		t[c] |= escAttrHTML
	}
	for _, c := range []byte(textSpecials) {
		t[c] |= escTextHTML
	}
	for c := 0x01; c <= 0x1F; c++ {
		if c != '\t' && c != '\n' && c != '\r' {
			t[c] |= escC0
		}
	}
	// The first bytes of the characters above ASCII appendEscaped writes as
	// references (nearly every other character with one of them needs none),
	// and DEL.
	for _, c := range []byte{0x7F, 0xC2, 0xE2} {
		t[c] |= escTextXML | escAttrXML
	}
	t[0xC2] |= escTextHTML | escAttrHTML
	return
}()

// appendEscaped appends v to dst with every character of the escaper class
// written as an entity or character reference.
//
// The xml and xhtml classes hold DEL, the C1 controls (NEL among them) and the
// LINE SEPARATOR U+2028, which Serialization 3.1 §5 wants as references
// "regardless of the value of the version parameter": an XML 1.1 parser reads a
// literal NEL or LINE SEPARATOR as a line feed, and does not accept the others.
// The html classes hold the C1 controls, and in text U+00A0, written &nbsp;.
// An "&" before "{" stays as it is in an attribute of the html method (§7.2).
//
// The quote is a numeric reference (&#34;) rather than the named &quot; entity:
// the suite wants &#34;/&#x22; (output-0102c/0103c) and never &quot;.
func appendEscaped(dst []byte, v string, class uint8) []byte {
	last := 0
	for i := 0; i < len(v); i++ {
		if escapeClass[v[i]]&class == 0 {
			continue
		}
		n, ref := 1, ""
		switch v[i] {
		case '&':
			if class == escAttrHTML && i+1 < len(v) && v[i+1] == '{' {
				continue
			}
			ref = "&amp;"
		case '<':
			ref = "&lt;"
		case '>':
			ref = "&gt;"
		case '"':
			ref = "&#34;"
		case '\t':
			ref = "&#9;"
		case '\n':
			ref = "&#10;"
		case '\r':
			ref = "&#13;"
		case 0x7F:
			ref = "&#127;"
		case 0xC2:
			n = 2
			switch {
			case i+1 == len(v) || v[i+1] < 0x80 || v[i+1] > 0xA0:
				continue
			case v[i+1] < 0xA0:
				ref = c1Refs[v[i+1]-0x80]
			case class == escTextHTML:
				ref = "&nbsp;"
			default:
				continue
			}
		case 0xE2:
			if n = 3; !strings.HasPrefix(v[i:], "\u2028") {
				continue
			}
			ref = "&#8232;"
		}
		dst = append(append(dst, v[last:i]...), ref...)
		i += n - 1
		last = i + 1
	}
	return append(dst, v[last:]...)
}

// c1Refs are the character references of U+0080 to U+009F.
var c1Refs = func() (t [32]string) {
	for i := range t {
		t[i] = "&#" + strconv.Itoa(0x80+i) + ";"
	}
	return
}()

// escaped is appendEscaped for a string; v itself when nothing is to be done.
func escaped(v string, class uint8) string {
	if !needsEscape(v, class) {
		return v
	}
	return string(appendEscaped(make([]byte, 0, len(v)+16), v, class))
}

// needsEscape reports whether s holds a byte of the escaper class.
func needsEscape(s string, class uint8) bool {
	for i := 0; i < len(s); i++ {
		if escapeClass[s[i]]&class != 0 {
			return true
		}
	}
	return false
}

// escapeTextHTML escapes text for the html method.
func escapeTextHTML(s string) string { return escaped(s, escTextHTML) }

// escapeTextXML also writes a CR as a reference: under the xml output method a
// literal CR in text would be line-end-normalized away on re-parse
// (Serialization 3.1 §6.1.4; xml-version-002/020 round-trip &#13; through a
// text node).
func escapeTextXML(s string) string { return escaped(s, escTextXML) }

// escapeAttr escapes a value the serializer makes itself (a namespace, the
// content of the Content-Type meta).
func escapeAttr(s string) string { return escaped(s, escAttr) }

// escapeAttrHTML escapes an attribute value of the html method.
func escapeAttrHTML(s string) string { return escaped(s, escAttrHTML) }

// escapeAttrXML also writes tab, LF and CR as references (attribute-1101):
// under XML(/XHTML) rules a literal one of these in an attribute value would
// attribute-value-normalize to an ordinary space on re-parse, silently losing
// which whitespace character was actually there. The html output method has no
// such normalization step.
func escapeAttrXML(s string) string { return escaped(s, escAttrXML) }

// ---------------------------------------------------------------------------
// incremental (bounded-memory) serialization
// ---------------------------------------------------------------------------

// ChunkWriter serializes a result tree WHILE IT IS STILL BEING BUILT, writing
// out every subtree that is provably finished and detaching it from the tree,
// so a transformation that produces a huge result never holds more than the
// part still under construction.
//
// THE INVARIANT IT RESTS ON. The XSLT engine builds a result tree strictly
// depth-first, and appends a constructed element to its parent BEFORE filling
// it (see execLitElement). So at any moment the only nodes that can still grow
// are those on the RIGHTMOST PATH — root, its last child, that node's last
// child, and so on. Everything to the left of that path is final. Sync walks
// the rightmost path, emits and drops each level's non-last children, and
// commits a start tag for each level it descends through.
//
// WHEN IT MAY BE CALLED. Only at a QUIESCENT point — between two instructions,
// never in the middle of one. Detaching a written subtree renumbers its former
// siblings, and an instruction that has appended several nodes and is about to
// revisit them by index (execCopyOf's namespace fix-up is the one that does)
// would then read the wrong ones. Its caller, not this type, owns that timing.
//
// WHY COMMITTING A START TAG IS SAFE. Descending into an element means writing
// its start tag, which fixes its name, namespaces and attributes forever. Sync
// therefore descends only into an element that ALREADY HAS A CHILD: XSLT
// forbids adding an attribute or namespace node to an element after content has
// been added to it (XTDE0410), so an element with children can no longer change
// its start tag. An element that is still empty is simply left alone until its
// first child arrives.
//
// WHAT IT DOES NOT DO. It handles the xml and text output methods only, and
// only for option sets whose serialization does not depend on the whole result
// being present (see CanChunk). Everything else keeps using Serialize/WriteTo,
// which are unaffected by any of this.
type ChunkWriter struct {
	w    *bufio.Writer
	s    *serializer
	opts SerializeOptions
	root *Node
	// text is the text output method, which writes no markup at all: there is
	// nothing to commit and nothing to close, only string values to emit.
	text  bool
	began bool
	// open is the chain of elements whose start tag has been written, outermost
	// first. It is exactly the committed prefix of the rightmost path.
	open  []chunkOpen
	err   error
	since int
	// Every is how many Tick calls may pass before the next flush. It trades
	// flush overhead against retained nodes; zero means the default.
	Every int
	// Validate, when set, is called with a node right after it was written —
	// an element at commit time, with its start tag only, and each of its
	// children later — whenever the serializer saw in the values it wrote a
	// byte XML 1.0 cannot carry (SerializeChecking's rule). It lets the
	// caller apply the whole-result SERE0006 check it can no longer run at
	// the end, because by then the tree is gone, and only for a node that
	// may need it; its answer is the verdict: an error ends the run (what
	// was written stays written, as for any mid-run failure), nil clears the
	// record. Under the text method, which has no serializer, it is called
	// for every node before the node is written.
	Validate func(*Node) error
	// End, when set, is called once everything was written and flushed.
	End func() error
}

// checked runs Validate for a node the serializer flagged (see Validate)
// and reports whether to keep going.
func (c *ChunkWriter) checked(n *Node) bool {
	if c.s.c0 {
		c.s.c0 = false
		if c.Validate != nil {
			if err := c.Validate(n); err != nil {
				c.err = err
				return false
			}
		}
	}
	return true
}

type chunkOpen struct {
	n     *Node
	o     elemOpen
	depth int
}

// defaultChunkEvery is how many Ticks trigger a flush. Small enough that
// retention stays flat, large enough that the rightmost-path walk amortizes to
// nothing.
const defaultChunkEvery = 64

// CanChunk reports whether opts can be served incrementally. Everything it
// rejects needs the complete result before the first byte can be written: an
// item separator and indentation both depend on what comes next, a doctype or
// standalone declaration on the top-level element count, and the html/xhtml
// methods on children an element does not have yet (the Content-Type <meta>
// scan). A character map or @normalization-form is fine for xml (both apply per
// text node) but not for text, where they apply to the whole result at once.
func CanChunk(opts SerializeOptions) bool {
	switch opts.Method {
	case "xml":
	case "text":
		if len(opts.CharacterMap) > 0 || opts.NormalizationForm != "" {
			return false
		}
	default:
		return false
	}
	return !opts.Indent && !opts.SeparateItems &&
		opts.Standalone == "" && opts.DoctypeSystem == "" && opts.DoctypePublic == ""
}

// NewChunkWriter returns a ChunkWriter feeding w. opts must satisfy CanChunk.
func NewChunkWriter(w io.Writer, opts SerializeOptions) *ChunkWriter {
	if opts.Method == "" {
		opts.Method = "xml"
	}
	bw := bufio.NewWriterSize(w, chunkBufSize)
	c := &ChunkWriter{w: bw, opts: opts, text: opts.Method == "text"}
	if !c.text {
		c.s = newSerializer(bw, opts)
	}
	return c
}

// Attach makes root the tree this writer drains.
func (c *ChunkWriter) Attach(root *Node) { c.root = root }

// Tick is the caller's "this is a quiescent point" signal, to be called as
// often as convenient — it is a counter test, and only every Every-th call does
// any work, so it is cheap enough to sit on a hot dispatch path. See the
// ChunkWriter doc comment for what "quiescent" has to mean. It reports whether it
// wrote.
func (c *ChunkWriter) Tick() bool {
	c.since++
	every := c.Every
	if every <= 0 {
		every = defaultChunkEvery
	}
	if c.since >= every {
		c.since = 0
		c.Sync()
		return true
	}
	return false
}

// begin writes the one-off prologue (BOM, XML declaration).
func (c *ChunkWriter) begin() {
	if c.began {
		return
	}
	c.began = true
	if c.opts.ByteOrderMark && encodingHasBOM(c.opts.Encoding) {
		c.w.WriteString("\ufeff")
	}
	if !c.text {
		writeXMLDeclaration(c.w, c.opts)
	}
}

// emit writes one finished node and reports whether to keep going.
func (c *ChunkWriter) emit(n *Node, depth int) bool {
	if c.text {
		if c.Validate != nil {
			if err := c.Validate(n); err != nil {
				c.err = err
				return false
			}
		}
		writeTextValue(c.w, n)
		return true
	}
	c.s.node(n, depth)
	return c.checked(n)
}

// commit writes the start tag of an element the walk is descending into and
// pushes it on the open chain. Under the text method there is no tag to write,
// but the element still has to be tracked so its children are emitted in order.
func (c *ChunkWriter) commit(n *Node, depth int) bool {
	var o elemOpen
	if !c.text {
		c.s.startTag(n, depth, &o)
		c.s.flushTag(">" + o.meta)
		if !c.checked(n) {
			return false
		}
	}
	c.open = append(c.open, chunkOpen{n: n, o: o, depth: depth})
	return true
}

// closeFrom finishes every open element from the innermost one down to index i:
// whatever is still attached to it is emitted, then its end tag is written and
// it is detached from its own parent. Inner elements close first, so by the
// time an outer one is reached its already-closed child is gone from Children
// and the remaining ones are exactly its unwritten content, still in order.
func (c *ChunkWriter) closeFrom(i int) {
	for k := len(c.open) - 1; k >= i; k-- {
		oe := c.open[k]
		for _, ch := range oe.n.Children {
			if !c.emit(ch, oe.depth+1) {
				c.open = c.open[:i]
				return
			}
			release(ch, oe.n)
		}
		oe.n.Children = nil
		if !c.text {
			c.s.closeTag(&oe.o, oe.depth)
		}
		detachChild(oe.n)
	}
	c.open = c.open[:i]
}

// release cuts a written node off from its parent: other nodes of its allocation
// (NodeAlloc) are still in use, and the parent may lie in an older one, which
// would stay with all the ones before it.
func release(n, parent *Node) {
	if n.Parent == parent {
		n.Parent = nil
	}
}

// detachChild removes n from its parent's child list, which is what actually
// releases a written-out subtree.
func detachChild(n *Node) {
	p := n.Parent
	if p == nil {
		return
	}
	for i, ch := range p.Children {
		if ch == n {
			p.Children = append(p.Children[:i], p.Children[i+1:]...)
			n.Parent = nil
			return
		}
	}
}

// Sync writes out and drops everything in the attached tree that can no longer
// change. It is safe to call at any point during construction.
func (c *ChunkWriter) Sync() {
	if c.err != nil || c.root == nil {
		return
	}
	c.begin()

	// Descend the already-committed chain. An open element that has acquired a
	// FOLLOWING SIBLING has in fact finished (nothing can be added to a node
	// the engine has already moved past), so the chain unwinds from there.
	cur, depth := c.root, 0
	for i := 0; i < len(c.open); i++ {
		oe := c.open[i]
		if len(cur.Children) == 0 || cur.Children[0] != oe.n {
			c.err = errors.New("xmltree: incremental serializer lost track of its open element")
			return
		}
		if len(cur.Children) > 1 {
			c.closeFrom(i)
			break
		}
		cur, depth = oe.n, depth+1
	}

	for {
		kids := cur.Children
		if len(kids) == 0 {
			break
		}
		for j := 0; j < len(kids)-1; j++ {
			if !c.emit(kids[j], depth) {
				return
			}
			release(kids[j], cur)
		}
		last := kids[len(kids)-1]
		cur.Children = append(cur.Children[:0], last)
		if last.Kind == KindElement && !last.Borrowed() {
			// The element may get more children, from allocations made after this
			// one (NodeAlloc.Cut). Its list may lie in one that nodes still in use
			// share: a later child in it would keep its allocation, and that one the
			// next. So the list gets an array of its own.
			last.Children = append([]*Node(nil), last.Children...)
		}
		if last.Kind != KindElement || len(last.Children) == 0 || last.Borrowed() {
			break // nothing to take apart, or not its own to take apart
		}
		if !c.commit(last, depth) {
			return
		}
		cur, depth = last, depth+1
	}
}

// Finish writes whatever is left, closes every open element and flushes the
// underlying writer. The attached tree is empty afterwards.
func (c *ChunkWriter) Finish() error {
	if c.err == nil && c.root != nil {
		c.begin()
		c.closeFrom(0)
		if c.err == nil {
			for _, ch := range c.root.Children {
				if !c.emit(ch, 0) {
					break
				}
			}
			c.root.Children = nil
		}
	}
	if c.s != nil { // nil under the text method, which writes no markup
		c.s.flush()
	}
	if err := c.w.Flush(); err != nil && c.err == nil {
		c.err = err
	}
	if c.End != nil {
		if err := c.End(); err != nil && c.err == nil {
			c.err = err
		}
		c.End = nil
	}
	c.root = nil
	return c.err
}

// HTMLVersion5 reports whether the requested HTML version of an html output is 5
// (Serialization 3.1 §7.4.1); without html-version and version it is.
func HTMLVersion5(opts SerializeOptions) bool {
	v := TrimSpace(opts.HTMLVersion)
	if v == "" {
		v = TrimSpace(opts.XMLVersion)
	}
	return v == "" || htmlVersion5(v)
}
