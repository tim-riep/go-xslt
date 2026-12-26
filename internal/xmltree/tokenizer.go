package xmltree

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// tokenizer is the XML tokenizer behind parseRaw. It replaces
// encoding/xml's Decoder.RawToken (configured as parseRaw used to configure
// it: Strict, no AutoClose, an Entity map, charsetReader) and reproduces it
// exactly — the same tokens, the same byte offsets, the same accept/reject
// decision and the same error text, line numbers included — but over a
// string held whole in memory, which is what parseRaw has anyway:
//
//   - names, attribute values, character data, comments and PI data are
//     substrings of the source wherever encoding/xml's result equals the raw
//     text; only an entity or character reference or a CR (line-end
//     normalization) makes a value a new string;
//   - a token is a kind plus fields of the tokenizer, not an interface value,
//     and the attribute slice is reused from element to element, so the
//     per-token allocations of RawToken (the boxed StartElement/EndElement,
//     the []Attr, the copied names and text) are gone.
//
// FuzzTokenizer compares it with encoding/xml token for token. Where
// encoding/xml accepts something XML 1.0 forbids, this tokenizer accepts it
// too: the reference is the decoder parseRaw used, not the spec.
//
// stream.go's incremental reader runs it too, over a window of its input
// (stream_tok.go), so a streamed document's names and text are substrings
// of the window they were read in.
type tokenizer struct {
	s   string
	pos int // the decoder's InputOffset: everything before it is consumed
	err error
	// eofErr is what reading past the end reports: io.EOF, or the error a
	// charset decoder stopped with (encoding/xml's reader would return it at
	// that point).
	eofErr error
	entity map[string]string

	needClose bool // the last start tag was <x/>: its end tag comes next
	toClose   xml.Name

	// The current token. Which fields are set depends on the kind; data and
	// attrs are reused by the next call.
	name xml.Name // tokStart, tokEnd
	// rawName is the start or end tag's name as written (prefix, colon and
	// local part in one substring), for the readers' end-tag check: one
	// string compares in one call where the two parts took two, and a
	// frame keeps two words of it instead of four. nsname stores every
	// name it reads here (the substring it has in hand anyway; cutting it
	// again in next cost a bounds check per tag), and next puts the
	// element's back after the attribute names. The end tag of <x/> keeps
	// the start tag's.
	rawName string
	attrs   []xml.Attr // tokStart
	// tag and tagAttrs are the known names of a start tag and of its
	// attributes, one for each of attrs (see nameTable); behind them are those
	// of earlier tags.
	tag      *knownName
	tagAttrs []*knownName
	names    nameTable
	str      string // tokText when raw, tokComment, tokPI (instruction)
	data     []byte // tokText when !raw, tokDirective
	raw      bool   // tokText: the text is str, not data
	target   string // tokPI

	buf []byte
	// nameASCII: the name the last successful readName took is all ASCII.
	// nameBad: its first byte is an ASCII name byte that cannot start a
	// name (a digit, '-' or '.'), which makes an all-ASCII name invalid.
	// colon: the offset of its one colon, -1 for none, -2 for several
	// (nsname's split, found while the name is read).
	nameASCII bool
	nameBad   bool
	colon     int
	// check: the last scanText met a byte its fast path does not clear (a
	// non-ASCII or control byte, in an attribute value a tab or line feed
	// too) and ran the character check. attrWS: an attribute value of the
	// last start tag holds a tab, LF or CR — what normalizeAttrWhitespace
	// would have rewritten in the source. A value that stayed raw and
	// needed no check cannot hold one, so only the others are looked at.
	check  bool
	attrWS bool
	// attrNS: an attribute of the start tag just read is named xmlns or
	// xmlns:p — a namespace declaration. Without one the readers skip
	// their pass over the attributes that looks for declarations (a tag
	// supplied declarations by a DTD default is their own concern).
	attrNS bool
	// twice is the name two attributes of the tag are written with: attrNS is
	// set too, so the readers look for it in their pass over the declarations
	// only. (encoding/xml has nothing against it.) tags counts the tags that
	// checkTwice compared.
	twice *knownName
	tags  uint32

	// nl is the number of line feeds in s[:pos] and ls the offset just
	// after the last of them (0 while there is none): the parser reads a
	// token's line and column from them before next, instead of scanning
	// the source a second time for its line breaks. Every path that
	// consumes a byte keeps them (scanText and space count as they scan;
	// a comment, PI or directive is counted whole at its end); a path
	// that ends in an error may leave them behind, since an error's
	// position is computed from scratch.
	nl int
	ls int

	// normAttr makes scanText write a literal tab, LF or CR inside a quoted
	// attribute value as a space (XML 1.0 §3.3.3's attribute-value
	// normalization of the literal characters; a reference stays the
	// character it names), exactly as normalizeAttrWhitespace's pre-pass
	// over the source would have had it — each byte one space, so a CR LF
	// pair is two, and the line feed is not counted as a line break, since
	// the pre-pass had replaced it before the tokenizer counted. The
	// parser's lazy path sets it (parseDecoded) instead of normalizing the
	// rest of the source and scanning it again at the first such value;
	// encoding/xml normalizes nothing, so the flag is off for the
	// comparisons with it. A value the slow path built under the flag is
	// kept in arena (one allocation per chunk, where each was its own).
	normAttr bool
	arena    *strings.Builder

	// expectEnd is the name, as written, of the end tag the reader expects
	// next — the open element's (the parser's and the stream reader's
	// frames keep it; "" at the document level and for a tokenizer run on
	// its own). next takes the end tag `</expectEnd>` by one comparison of
	// the bytes against it: what nsname, space and mustgetc read for it is
	// exactly those bytes (the name's bytes are name bytes and the '>'
	// after them is not one, so nsname stops there), and the readers then
	// compare the same string. Any other end tag, and one that reaches the
	// window's end, takes the general path. For a tag taken this way the
	// split name is not set: no reader reads it for an end tag.
	expectEnd string

	// The streaming reader runs this tokenizer over a WINDOW of its input
	// (stream_tok.go): lineBase is the number of newlines before s, so an
	// error names the right line, and noDecode tells xmlDecl that the
	// input already arrives decoded (the window cannot be re-read through
	// a charset decoder). Both are zero for a whole-source parse.
	lineBase int
	noDecode bool

	// strict makes the tokenizer refuse what encoding/xml lets pass although
	// the document is not well-formed (wellformed.go). Both readers set it; the
	// comparisons with encoding/xml do not. moved says that s no longer begins
	// where the document does. doctype is where the DOCTYPE was read, a line and
	// an offset in it, both from 1; a line of 0 says that there was none.
	strict, moved bool
	doctype       [2]int
}

type tokKind uint8

const (
	tokStart tokKind = iota + 1
	tokEnd
	tokText
	tokComment
	tokPI
	tokDirective
)

func newTokenizer(src string, entity map[string]string) *tokenizer {
	return &tokenizer{s: src, eofErr: io.EOF, entity: entity}
}

// textBytes returns a tokText token's character data without copying a
// substring: the caller appends it somewhere.
func (t *tokenizer) textBytes() []byte { return t.data }

// syntaxError is encoding/xml's SyntaxError at the current position: its
// line is one more than the newlines consumed so far.
func (t *tokenizer) syntaxError(msg string) error {
	return &xml.SyntaxError{Msg: msg, Line: 1 + t.lineBase + strings.Count(t.s[:t.pos], "\n")}
}

func (t *tokenizer) getc() (byte, bool) {
	if t.err != nil {
		return 0, false
	}
	if t.pos >= len(t.s) {
		t.err = t.eofErr
		return 0, false
	}
	b := t.s[t.pos]
	t.pos++
	return b, true
}

func (t *tokenizer) mustgetc() (byte, bool) {
	b, ok := t.getc()
	if !ok && t.err == io.EOF {
		t.err = t.syntaxError("unexpected EOF")
	}
	return b, ok
}

// getcFast is mustgetc's common case, small enough to inline: the next
// byte while the input is in its ordinary state. When it reports false the
// caller reads through mustgetc, which then decides as before (a call per
// structural byte of a start tag was 4 % of a parse).
func (t *tokenizer) getcFast() (byte, bool) {
	if t.err == nil && t.pos < len(t.s) {
		b := t.s[t.pos]
		t.pos++
		return b, true
	}
	return 0, false
}

// runOut is what mustgetc does when a scan reaches the end of the input.
func (t *tokenizer) runOut() {
	t.pos = len(t.s)
	if t.err == nil {
		t.err = t.eofErr
	}
	if t.err == io.EOF {
		t.err = t.syntaxError("unexpected EOF")
	}
}

func (t *tokenizer) ungetc() { t.pos-- }

func (t *tokenizer) space() {
	if t.err != nil {
		return
	}
	// One table look per byte: the first byte is usually not white space
	// (a start tag's '=' and quote follow their names directly), and the
	// four-way comparison cost more than the look.
	for t.pos < len(t.s) && spaceByte[t.s[t.pos]] {
		if t.s[t.pos] == '\n' {
			t.nl++
			t.ls = t.pos + 1
		}
		t.pos++
	}
	if t.pos < len(t.s) {
		return
	}
	t.err = t.eofErr
}

// spaceByte marks the XML white space bytes.
var spaceByte = [256]bool{' ': true, '\r': true, '\n': true, '\t': true}

// valueEnd marks the bytes that may follow an attribute's value: white space
// is required before the next one (XML 1.0 §3.1 [40]).
var valueEnd = [256]bool{' ': true, '\r': true, '\n': true, '\t': true, '>': true, '/': true}

// countLines adds the line feeds of s[from:to], a token read whole by a
// library search (a comment, PI or directive), to the line count.
func (t *tokenizer) countLines(from, to int) {
	if i := strings.LastIndexByte(t.s[from:to], '\n'); i >= 0 {
		t.nl += strings.Count(t.s[from:from+i], "\n") + 1
		t.ls = from + i + 1
	}
}

// next reads the next token. At the end of the input it returns io.EOF.
func (t *tokenizer) next() (tokKind, error) {
	if t.err != nil {
		return 0, t.err
	}
	if t.needClose {
		t.needClose = false
		t.name = t.toClose
		return tokEnd, nil
	}
	b, ok := t.getc()
	if !ok {
		return 0, t.err
	}
	if b != '<' {
		t.ungetc()
		if !t.scanTextFast() && !t.scanText(-1, false) {
			return 0, t.err
		}
		return tokText, nil
	}
	if b, ok = t.getcFast(); !ok {
		if b, ok = t.mustgetc(); !ok {
			return 0, t.err
		}
	}
	switch b {
	case '/':
		if e := t.expectEnd; len(e) > 0 {
			if p, n := t.pos, len(e); p+n < len(t.s) && t.s[p+n] == '>' && t.s[p:p+n] == e {
				t.pos = p + n + 1
				t.rawName = e
				return tokEnd, nil
			}
		}
		name, ok := t.nsname()
		if !ok {
			if t.err == nil {
				t.err = t.syntaxError("expected element name after </")
			}
			return 0, t.err
		}
		t.space()
		if b, ok = t.mustgetc(); !ok {
			return 0, t.err
		}
		if b != '>' {
			t.err = t.syntaxError("invalid characters between </" + name.Local + " and >")
			return 0, t.err
		}
		t.name = name
		return tokEnd, nil

	case '?':
		return t.pi()

	case '!':
		return t.declaration()
	}

	// A start tag.
	t.ungetc()
	tag := t.expect()
	if tag == nil {
		name, ok := t.nsname()
		if !ok {
			if t.err == nil {
				t.err = t.syntaxError("expected element name after <")
			}
			return 0, t.err
		}
		tag = t.learn(name)
	}
	t.attrs = t.attrs[:0]
	t.attrWS, t.attrNS = false, false
	empty := false
	for {
		if t.pos == len(t.s) || spaceByte[t.s[t.pos]] {
			t.space()
		}
		if b, ok = t.getcFast(); !ok {
			if b, ok = t.mustgetc(); !ok {
				return 0, t.err
			}
		}
		if b == '/' {
			empty = true
			if b, ok = t.mustgetc(); !ok {
				return 0, t.err
			}
			if b != '>' {
				t.err = t.syntaxError("expected /> in element")
				return 0, t.err
			}
			break
		}
		if b == '>' {
			break
		}
		t.ungetc()
		an := t.expect()
		if an == nil {
			name, ok := t.nsname()
			if !ok {
				if t.err == nil {
					t.err = t.syntaxError("expected attribute name in element")
				}
				return 0, t.err
			}
			an = t.learn(name)
		}
		// Nearly every attribute's name is followed by '=' and the quote
		// directly: both are read in one look (the input is in its
		// ordinary state here, nsname having just succeeded). Anything else
		// — white space around the '=', the end of the input, an error —
		// takes the general path, which skips space and reads through
		// mustgetc as before.
		if p := t.pos; p+1 < len(t.s) && t.s[p] == '=' && (t.s[p+1] == '"' || t.s[p+1] == '\'') {
			b = t.s[p+1]
			t.pos = p + 2
		} else {
			t.space()
			if b, ok = t.getcFast(); !ok {
				if b, ok = t.mustgetc(); !ok {
					return 0, t.err
				}
			}
			if b != '=' {
				t.err = t.syntaxError("attribute name without = in element")
				return 0, t.err
			}
			t.space()
			if b, ok = t.getcFast(); !ok {
				if b, ok = t.mustgetc(); !ok {
					return 0, t.err
				}
			}
			if b != '"' && b != '\'' {
				t.err = t.syntaxError("unquoted or missing attribute value in element")
				return 0, t.err
			}
		}
		// The byte classes are chosen here, per attribute: a choice made
		// once per tag was two pointers live across this loop, and their
		// spills cost more than the test.
		class := &dqClass
		if b == '\'' {
			class = &sqClass
		}
		if t.normAttr {
			class = &dqClassNorm
			if b == '\'' {
				class = &sqClassNorm
			}
		}
		if !t.scanQuotedFast(class, b) && !t.scanText(int(b), false) {
			return 0, t.err
		}
		v := t.str
		if !t.raw {
			if t.normAttr {
				v = t.arenaString(t.data)
			} else {
				v = string(t.data)
			}
		}
		if (t.check || !t.raw) && hasTabOrNewline(v) {
			t.attrWS = true
		}
		if an.isNS {
			t.attrNS = true
		}
		// The attribute is stored in place when the slice has room (it is
		// reused from tag to tag, so nearly always): append of the literal
		// built the 48-byte record and copied it into the slot.
		n := len(t.attrs)
		if n > 0 && (n > 1 || t.tagAttrs[0] == an) {
			t.checkTwice(an, n)
		}
		if n < cap(t.attrs) {
			t.attrs = t.attrs[:n+1]
			at := &t.attrs[n]
			at.Name, at.Value = an.name, v
		} else {
			t.attrs = append(t.attrs, xml.Attr{Name: an.name, Value: v})
		}
		if n < len(t.tagAttrs) {
			t.tagAttrs[n] = an
		} else {
			t.tagAttrs = append(t.tagAttrs, an)
		}
		// What ends the tag nearly always follows the last value directly, and
		// white space is required before another attribute (XML 1.0 §3.1 [40]).
		if p := t.pos; p < len(t.s) {
			if b = t.s[p]; b == '>' {
				t.pos = p + 1
				break
			}
			if b == '/' && p+1 < len(t.s) && t.s[p+1] == '>' {
				t.pos = p + 2
				empty = true
				break
			}
			if b == ' ' {
				t.pos = p + 1
			} else if !valueEnd[b] && t.gluedAttr() {
				return 0, t.err
			}
		}
	}
	if empty {
		t.needClose = true
		t.toClose = tag.name
	}
	t.tag, t.name, t.rawName = tag, tag.name, tag.raw
	return tokStart, nil
}

// pi reads a processing instruction behind its "<?". It and declaration are
// functions of their own so that next, which reads the tags, keeps its registers.
func (t *tokenizer) pi() (tokKind, error) {
	target, ok := t.nameStr()
	if !ok {
		if t.err == nil {
			t.err = t.syntaxError("expected target name after <?")
		}
		return 0, t.err
	}
	t.space()
	if t.err != nil { // space ran off the end: the next read fails
		t.runOut()
		return 0, t.err
	}
	k := strings.Index(t.s[t.pos:], "?>")
	if k < 0 {
		t.runOut()
		return 0, t.err
	}
	data := t.s[t.pos : t.pos+k]
	if t.strict && !t.checkPI(target, data) {
		return 0, t.err
	}
	t.countLines(t.pos, t.pos+k)
	t.pos += k + 2
	if target == "xml" && !t.xmlDecl(data) {
		return 0, t.err
	}
	t.target, t.str = target, data
	return tokPI, nil
}

// declaration reads a comment, a CDATA section or a directive behind its "<!".
func (t *tokenizer) declaration() (tokKind, error) {
	b, ok := t.mustgetc()
	if !ok {
		return 0, t.err
	}
	switch b {
	case '-':
		if b, ok = t.mustgetc(); !ok {
			return 0, t.err
		}
		if b != '-' {
			t.err = t.syntaxError("invalid sequence <!- not part of <!--")
			return 0, t.err
		}
		// The first "--" must be followed by '>'.
		start := t.pos
		k := strings.Index(t.s[start:], "--")
		if k < 0 || start+k+2 >= len(t.s) {
			t.runOut()
			return 0, t.err
		}
		t.pos = start + k + 3
		if t.s[start+k+2] != '>' {
			t.err = t.syntaxError(`invalid sequence "--" not allowed in comments`)
			return 0, t.err
		}
		t.str = t.s[start : start+k]
		if t.strict && !t.checkComment(start) {
			return 0, t.err
		}
		t.countLines(start, start+k)
		return tokComment, nil

	case '[':
		for i := 0; i < 6; i++ {
			if b, ok = t.mustgetc(); !ok {
				return 0, t.err
			}
			if b != "CDATA["[i] {
				t.err = t.syntaxError("invalid <![ sequence")
				return 0, t.err
			}
		}
		if !t.checkCDATA() || !t.scanText(-1, true) {
			return 0, t.err
		}
		return tokText, nil
	}
	start := t.pos - len("<!") - 1
	if !t.directive(b) {
		return 0, t.err
	}
	if t.strict && !t.checkDirective(start) {
		return 0, t.err
	}
	return tokDirective, nil
}

// xmlDecl applies an XML declaration the way encoding/xml does: a version
// other than 1.0 is an error, and an encoding other than UTF-8 re-reads the
// rest of the input through charsetReader.
func (t *tokenizer) xmlDecl(content string) bool {
	ver, enc := "", ""
	if t.strict {
		d, _ := parseXMLDecl(" " + content) // (checked by checkPI)
		enc = d.encoding
	} else {
		ver, enc = procInstParam("version", content), procInstParam("encoding", content)
	}
	if ver != "" && ver != "1.0" {
		t.err = fmt.Errorf("xml: unsupported version %q; only version 1.0 is supported", ver)
		return false
	}
	if enc == "" || strings.EqualFold(enc, "utf-8") || t.noDecode {
		return true
	}
	in := strings.NewReader(t.s[t.pos:])
	r := charsetReader(enc, in)
	if r == io.Reader(in) { // passed through unchanged
		return true
	}
	rest, rerr := io.ReadAll(r)
	t.s = t.s[:t.pos] + string(rest)
	if rerr != nil {
		t.eofErr = rerr
	}
	return true
}

// procInstParam returns the quoted value of param="…" or param='…' in s, ""
// when there is none — encoding/xml's own (deliberately loose) reading of
// the XML declaration, kept identical: the first "param=" that is followed
// by a quote wins, wherever it stands.
func procInstParam(param, s string) string {
	param += "="
	i := 0
	var sep byte
	for i < len(s) {
		sub := s[i:]
		k := strings.Index(sub, param)
		if k < 0 || len(param)+k >= len(sub) {
			return ""
		}
		i += len(param) + k + 1
		if c := sub[len(param)+k]; c == '\'' || c == '"' {
			sep = c
			break
		}
	}
	if sep == 0 {
		return ""
	}
	j := strings.IndexByte(s[i:], sep)
	if j < 0 {
		return ""
	}
	return s[i : i+j]
}

// directive reads a <!…> declaration after its first byte b (a DOCTYPE and
// its internal subset, typically) into data. Quoted angle brackets do not
// nest; a comment inside is replaced by a space.
func (t *tokenizer) directive(b byte) bool {
	start := t.pos - 1
	buf := append(t.buf[:0], b)
	var inquote byte
	depth := 0
	ok := true
	for {
		if b, ok = t.mustgetc(); !ok {
			t.buf = buf
			return false
		}
		if inquote == 0 && b == '>' && depth == 0 {
			break
		}
	HandleB:
		buf = append(buf, b)
		switch {
		case b == inquote:
			inquote = 0
		case inquote != 0:
			// in quotes, no special action
		case b == '\'' || b == '"':
			inquote = b
		case b == '>':
			depth--
		case b == '<':
			const open = "!--"
			for i := 0; i < len(open); i++ {
				if b, ok = t.mustgetc(); !ok {
					t.buf = buf
					return false
				}
				if b != open[i] {
					buf = append(buf, open[:i]...)
					depth++
					goto HandleB
				}
			}
			buf = buf[:len(buf)-1] // the '<'
			var b0, b1 byte
			for {
				if b, ok = t.mustgetc(); !ok {
					t.buf = buf
					return false
				}
				if b0 == '-' && b1 == '-' && b == '>' {
					break
				}
				b0, b1 = b1, b
			}
			buf = append(buf, ' ')
		}
	}
	t.buf = buf
	t.data = buf
	t.countLines(start, t.pos)
	return true
}

// Byte classes for scanText's fast path: 0 copies the byte unexamined, 2
// copies it but the text then needs the character check, 4 is a line feed
// (copied and counted; 6 in a quoted value, where it also needs the check),
// 1 stops the fast path (a byte the slow path has to look at).
var textClass, cdataClass, dqClass, sqClass [256]uint8

// dqClassNorm and sqClassNorm are dqClass and sqClass under normAttr: a tab
// or line feed stops the fast path, since the slow path writes it as a space.
var dqClassNorm, sqClassNorm [256]uint8

func init() {
	for _, tab := range []*[256]uint8{&textClass, &cdataClass, &dqClass, &sqClass} {
		for c := 0; c < 256; c++ {
			if c >= utf8.RuneSelf || (c < 0x20 && c != '\t' && c != '\n') {
				tab[c] = 2
			}
		}
		tab['\r'] = 1
		tab['\n'] = 4
	}
	for _, c := range "<&]>" {
		textClass[c] = 1
	}
	for _, c := range "]>" {
		cdataClass[c] = 1
	}
	for _, c := range "<&\"" {
		dqClass[c] = 1
	}
	for _, c := range "<&'" {
		sqClass[c] = 1
	}
	// A tab or line feed in an attribute value is rare and matters to the
	// parser (attrWS): the fast path copies it but notes that the value
	// needs a look, which the character check then passes (the line feed
	// keeps its count bit).
	for _, tab := range []*[256]uint8{&dqClass, &sqClass} {
		tab['\t'], tab['\n'] = 2, 6
	}
	dqClassNorm, sqClassNorm = dqClass, sqClass
	for _, tab := range []*[256]uint8{&dqClassNorm, &sqClassNorm} {
		tab['\t'], tab['\n'] = 1, 1
	}
}

// arenaChunk is the size of one arena allocation (see tokenizer.arena).
const arenaChunk = 4 << 10

// arenaString returns b's text as a string kept in the arena: a chunk is a
// strings.Builder grown once to its capacity and never beyond, so the
// strings cut from its content stay valid while it is appended to.
func (t *tokenizer) arenaString(b []byte) string {
	if t.arena == nil || t.arena.Cap()-t.arena.Len() < len(b) {
		t.arena = &strings.Builder{}
		t.arena.Grow(max(arenaChunk, len(b)))
	}
	off := t.arena.Len()
	t.arena.Write(b)
	return t.arena.String()[off:]
}

// hasTabOrNewline reports whether v holds a tab, LF or CR.
func hasTabOrNewline(v string) bool {
	for i := 0; i < len(v); i++ {
		if c := v[i]; c == '\t' || c == '\n' || c == '\r' {
			return true
		}
	}
	return false
}

// scanTextFast is scanText(-1, false) for the common run of character data:
// ordinary bytes (class 0: no markup, reference, CR, control or non-ASCII
// byte, no line feed) up to a '<'. The run is a substring, needs no
// character check and moves no line count, so the token is complete here;
// anything else (a reference, a CR, the end of the input, a ']' or '>',
// which scanText has to look at for "]]>") is left to scanText, with
// nothing consumed. scanText's frame and its state for the general case
// cost more than a short run itself.
func (t *tokenizer) scanTextFast() bool {
	s, start := t.s, t.pos
	p := start
	for p < len(s) && textClass[s[p]] == 0 {
		p++
	}
	if p == len(s) || s[p] != '<' {
		return false
	}
	t.str, t.pos = s[start:p], p
	t.raw, t.check = true, false
	t.buf = t.buf[:0]
	return true
}

// scanQuotedFast is scanText(quote, false) for the common attribute value:
// ordinary bytes (as for scanTextFast; a tab or line feed is not one) up to
// the closing quote, by the quote's class table. Anything else is left to
// scanText, with nothing consumed. Both fast paths are inlined into next.
func (t *tokenizer) scanQuotedFast(class *[256]uint8, quote byte) bool {
	s, start := t.s, t.pos
	p := start
	for p < len(s) && class[s[p]] == 0 {
		p++
	}
	if p == len(s) || s[p] != quote {
		return false
	}
	t.str, t.pos = s[start:p], p+1
	t.raw, t.check = true, false
	t.buf = t.buf[:0]
	return true
}

// charRefValue is the character a reference names by its digits, which are
// digits of base (10 or 16).
func charRefValue(digits string, base int) (rune, bool) {
	n := 0
	for i := 0; i < len(digits); i++ {
		d := int(digits[i] - '0')
		if d > 9 {
			d = int(digits[i]|0x20-'a') + 10
		}
		if n = n*base + d; n > unicode.MaxRune {
			return 0, false
		}
	}
	return rune(n), len(digits) > 0
}

// scanText reads character data: text up to the next '<' (quote < 0, !cdata),
// a quoted attribute value up to its closing quote (quote is the quote
// byte), or a CDATA section up to "]]>" (cdata). The result is str (raw) or
// data. It is encoding/xml's Decoder.text, step for step: line ends are
// normalized, references replaced, and only once the whole run is read is
// every character checked — so which error a bad run reports, and the
// offset and line it reports it at, are the decoder's.
func (t *tokenizer) scanText(quote int, cdata bool) bool {
	var class *[256]uint8
	normAttr := false // read only for a quoted value: a text run never looks
	switch {
	case cdata:
		class = &cdataClass
	case quote == '"':
		class = &dqClass
		if normAttr = t.normAttr; normAttr {
			class = &dqClassNorm
		}
	case quote == '\'':
		class = &sqClass
		if normAttr = t.normAttr; normAttr {
			class = &sqClassNorm
		}
	default:
		class = &textClass
	}
	s := t.s
	var b0, b1 byte // the last two bytes read (reset by a reference)
	trunc := 0
	start := t.pos
	end := 0
	raw := true // the text so far is s[start:t.pos]; else it is buf
	buf := t.buf[:0]
	check := false
	// seen gathers the classes of the bytes the fast paths copied: bit 1
	// (class 2, or a line feed's 6 in a quoted value) means the text needs
	// the character check. An OR per rare byte, not a flag set under a
	// branch, keeps the loop's state in registers.
	var seen uint8
Input:
	for {
		// The fast path copies a run of bytes that need no look; a \n right
		// after a \r is not one (the pair becomes a single \n).
		if p := t.pos; p < len(s) && class[s[p]] != 1 && b1 != '\r' {
			for p < len(s) {
				// One test clears the ordinary byte; the rare classes
				// are told apart behind it. A line feed is counted here,
				// on the tokenizer itself, so the parser never scans the
				// source for one.
				if c := class[s[p]]; c != 0 {
					if c == 1 {
						break
					}
					seen |= c
					if c >= 4 {
						t.nl++
						t.ls = p + 1
					}
				}
				p++
			}
			if !raw {
				buf = append(buf, s[t.pos:p]...)
			}
			if p-t.pos >= 2 {
				b0 = s[p-2]
			} else {
				b0 = b1
			}
			b1 = s[p-1]
			t.pos = p
		}
		b, ok := t.getc()
		if !ok {
			if cdata {
				if t.err == io.EOF {
					t.err = t.syntaxError("unexpected EOF in CDATA section")
				}
				return false
			}
			end = t.pos
			break Input
		}
		if c := class[b]; c >= 2 { // the fast path was skipped (after a \r)
			seen |= c
			if c >= 4 {
				t.nl++
				t.ls = t.pos
			}
		}
		// A CDATA section ends with ]]>, which is an error in ordinary text
		// but allowed in a quoted string.
		if quote < 0 && b0 == ']' && b1 == ']' && b == '>' {
			if cdata {
				trunc = 2
				end = t.pos - 1
				break Input
			}
			t.err = t.syntaxError("unescaped ]]> not in CDATA section")
			return false
		}
		if b == '<' && !cdata {
			if quote >= 0 {
				t.err = t.syntaxError("unescaped < inside quoted string")
				return false
			}
			t.ungetc()
			end = t.pos
			break Input
		}
		if quote >= 0 && b == byte(quote) {
			end = t.pos - 1
			break Input
		}
		if b == '&' && !cdata {
			amp := t.pos - 1
			if raw {
				buf = append(buf, s[start:amp]...)
				raw = false
			}
			text, haveText := "", false
			if quote < 0 && !t.checkRef(amp) {
				return false
			}
			if b, ok = t.mustgetc(); !ok {
				return false
			}
			if b == '#' {
				if b, ok = t.mustgetc(); !ok {
					return false
				}
				base := 10
				if b == 'x' {
					base = 16
					if b, ok = t.mustgetc(); !ok {
						return false
					}
				}
				digits := t.pos - 1
				for '0' <= b && b <= '9' ||
					base == 16 && 'a' <= b && b <= 'f' ||
					base == 16 && 'A' <= b && b <= 'F' {
					if b, ok = t.mustgetc(); !ok {
						return false
					}
				}
				if b != ';' {
					t.ungetc()
				} else {
					if r, ok := charRefValue(s[digits:t.pos-1], base); ok {
						if uint32(r)-0xD800 < 0x800 && !t.checkSurrogate(r, amp) {
							return false
						}
						text = string(r)
						haveText = true
					}
				}
			} else {
				t.ungetc()
				if !t.readName() && t.err != nil {
					return false
				}
				if b, ok = t.mustgetc(); !ok {
					return false
				}
				if b != ';' {
					t.ungetc()
				} else if name := s[amp+1 : t.pos-1]; isXMLName(name) {
					switch name {
					case "lt":
						text, haveText = "<", true
					case "gt":
						text, haveText = ">", true
					case "amp":
						text, haveText = "&", true
					case "apos":
						text, haveText = "'", true
					case "quot":
						text, haveText = `"`, true
					default:
						if t.entity != nil {
							text, haveText = t.entity[name]
						}
					}
				}
			}
			if haveText {
				buf = append(buf, text...)
				check = true
				b0, b1 = 0, 0
				continue Input
			}
			ent := s[amp:t.pos]
			if ent[len(ent)-1] != ';' {
				ent += " (no semicolon)"
			}
			t.err = t.syntaxError("invalid character entity " + ent)
			return false
		}
		// A literal tab, LF or CR in an attribute value is a space under
		// normAttr (see the field): the byte the pre-pass would have
		// replaced, so the line is not counted and a CR pairs with no LF.
		if normAttr && (b == '\t' || b == '\n' || b == '\r') {
			if raw {
				buf = append(buf, s[start:t.pos-1]...)
				raw = false
			}
			buf = append(buf, ' ')
			b0, b1 = b1, ' '
			continue Input
		}
		// Unescaped \r and \r\n become \n.
		if b == '\r' {
			if raw {
				buf = append(buf, s[start:t.pos-1]...)
				raw = false
			}
			buf = append(buf, '\n')
		} else if b1 == '\r' && b == '\n' {
			// skip: the \n is written already
		} else if !raw {
			buf = append(buf, b)
		}
		b0, b1 = b1, b
	}
	check = check || seen&2 != 0
	t.raw, t.check = raw, check
	if raw {
		t.str = s[start : end-trunc]
		t.buf = buf
		if check {
			return t.checkString(t.str)
		}
		return true
	}
	buf = buf[:len(buf)-trunc]
	t.buf = buf
	t.data = buf
	if check {
		return t.checkBytes(buf)
	}
	return true
}

// checkString and checkBytes reject character data that is not UTF-8 or
// holds a character outside the XML Char production.
func (t *tokenizer) checkString(d string) bool {
	for i := 0; i < len(d); {
		if c := d[i]; c < utf8.RuneSelf {
			if c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
				t.err = t.syntaxError(fmt.Sprintf("illegal character code %U", rune(c)))
				return false
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(d[i:])
		if !t.checkRune(r, n) {
			return false
		}
		i += n
	}
	return true
}

func (t *tokenizer) checkBytes(d []byte) bool {
	for i := 0; i < len(d); {
		if c := d[i]; c < utf8.RuneSelf {
			if c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
				t.err = t.syntaxError(fmt.Sprintf("illegal character code %U", rune(c)))
				return false
			}
			i++
			continue
		}
		r, n := utf8.DecodeRune(d[i:])
		if !t.checkRune(r, n) {
			return false
		}
		i += n
	}
	return true
}

func (t *tokenizer) checkRune(r rune, n int) bool {
	if r == utf8.RuneError && n == 1 {
		t.err = t.syntaxError("invalid UTF-8")
		return false
	}
	if !(r >= 0x20 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF) {
		t.err = t.syntaxError(fmt.Sprintf("illegal character code %U", r))
		return false
	}
	return true
}

// nsname reads a name with at most one colon, which splits it into prefix
// (Space, as RawToken reports it) and local part.
func (t *tokenizer) nsname() (xml.Name, bool) {
	// readName's scan, written out here with its verdicts as locals: every
	// element and attribute name comes through this function, and the call
	// (readName's frame, the three fields it reported through and the
	// substring bounds checked again) was a tenth of a name's cost. nameStr
	// and the DTD scanner still read through readName; the two scans must
	// stay the same (ownTokens checks every name of the suites).
	start := t.pos
	b, ok := t.getcFast()
	if !ok {
		if b, ok = t.mustgetc(); !ok {
			return xml.Name{}, false
		}
	}
	c0 := nameClass[b]
	if c0 == nameNot {
		t.ungetc()
		return xml.Name{}, false
	}
	colon := -1
	if c0 == nameColon {
		colon = start
	}
	ascii := c0 != nameHigh
	s := t.s
	p := start + 1
	for ; p < len(s); p++ {
		if c := nameClass[s[p]]; c > nameNoStart {
			if c == nameNot {
				break
			}
			if c == nameColon {
				if colon < 0 {
					colon = p
				} else {
					colon = -2
				}
			} else {
				ascii = false
			}
		}
	}
	if p == len(s) {
		t.runOut()
		return xml.Name{}, false
	}
	t.pos = p
	name := s[start:p]
	t.rawName = name
	// Only name bytes were taken; when they were all ASCII, isXMLName's
	// verdict comes down to the first one's class.
	if ascii {
		if c0 == nameNoStart {
			t.err = t.syntaxError("invalid XML name: " + name)
			return xml.Name{}, false
		}
	} else if !isXMLName(name) {
		t.err = t.syntaxError("invalid XML name: " + name)
		return xml.Name{}, false
	}
	// The colon was found as the name was read (a search call per name
	// cost more than the name's bytes).
	if colon == -1 {
		return xml.Name{Local: name}, true
	}
	if colon == -2 { // several colons
		return xml.Name{}, false
	}
	i := colon - start
	if i == 0 || i == len(name)-1 {
		return xml.Name{Local: name}, true
	}
	return xml.Name{Space: name[:i], Local: name[i+1:]}, true
}

// nameStr reads a name. A missing name leaves t.err unset (unless the input
// ended), for the caller to report in context.
func (t *tokenizer) nameStr() (string, bool) {
	start := t.pos
	if !t.readName() {
		return "", false
	}
	s := t.s[start:t.pos]
	// readName took only name bytes; when they were all ASCII, isXMLName's
	// verdict comes down to the first one, which readName classed.
	if t.nameASCII {
		if t.nameBad {
			t.err = t.syntaxError("invalid XML name: " + s)
			return "", false
		}
		return s, true
	}
	if !isXMLName(s) {
		t.err = t.syntaxError("invalid XML name: " + s)
		return "", false
	}
	return s, true
}

// readName consumes the bytes of a name: up to the first ASCII byte that
// cannot occur in one (every non-ASCII byte is taken; isXMLName judges them).
func (t *tokenizer) readName() bool {
	b, ok := t.getcFast()
	if !ok {
		if b, ok = t.mustgetc(); !ok {
			return false
		}
	}
	// One table look per byte, over all 256 values: an ordinary ASCII name
	// byte is cleared by one test, and only the rare classes — a colon,
	// whose offset nsname wants, and a non-ASCII byte, taken like a name
	// byte for isXMLName to judge — are told apart behind it. The first
	// byte's class also says whether it may start a name (nameBad, for
	// nsname's verdict on an all-ASCII name).
	c0 := nameClass[b]
	if c0 == nameNot {
		t.ungetc()
		return false
	}
	colon := -1
	if c0 == nameColon {
		colon = t.pos - 1
	}
	ascii := c0 != nameHigh
	s := t.s
	p := t.pos
	for ; p < len(s); p++ {
		if c := nameClass[s[p]]; c > nameNoStart {
			if c == nameNot {
				break
			}
			if c == nameColon {
				if colon < 0 {
					colon = p
				} else {
					colon = -2
				}
			} else {
				ascii = false
			}
		}
	}
	if p == len(s) {
		t.runOut()
		return false
	}
	t.pos = p
	t.nameASCII, t.nameBad, t.colon = ascii, c0 == nameNoStart, colon
	return true
}

// nameByte holds the ASCII bytes a name may contain. nameClass classes
// every byte value for readName: an ordinary ASCII name byte, an ASCII
// name byte that cannot start a name (a digit, '-' or '.'), not a name
// byte, the colon, a non-ASCII byte. The two classes a name byte in the
// middle of a name may have come first, so one comparison clears both.
const (
	nameOrdinary uint8 = iota
	nameNoStart
	nameNot
	nameColon
	nameHigh
)

var nameByte, nameClass = func() (tab [utf8.RuneSelf]bool, class [256]uint8) {
	for c := 0; c < 256; c++ {
		ok := 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' ||
			c == '_' || c == ':' || c == '.' || c == '-'
		switch {
		case c >= utf8.RuneSelf:
			class[c] = nameHigh
		case c == ':':
			class[c] = nameColon
			tab[c] = true
		case c == '-' || c == '.' || '0' <= c && c <= '9':
			class[c] = nameNoStart
			tab[c] = true
		case ok:
			class[c] = nameOrdinary
			tab[c] = true
		default:
			class[c] = nameNot
		}
	}
	return
}()

// isXMLName reports whether s is a name by encoding/xml's rules.
func isXMLName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if !nameByte[c] || i == 0 && (c == '-' || c == '.' || '0' <= c && c <= '9') {
				return false
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			return false
		}
		if i == 0 {
			if !inNameRanges(nameStartRanges, r) {
				return false
			}
		} else if !inNameRanges(nameCharRanges, r) {
			return false
		}
		i += n
	}
	return true
}
