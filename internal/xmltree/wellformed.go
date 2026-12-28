package xmltree

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// What XML 1.0 asks of a document beyond what encoding/xml looks at, whose
// tokens the tokenizer reproduces: every one of these is a violation of a
// production or of a well-formedness constraint, so a fatal error (§1.2). The
// tokenizer reports them for the readers (tokenizer.strict):
//
//   - the XML declaration has a version, then perhaps an encoding and
//     standalone, nothing else, and begins the document (§2.8 [23], §2.9 [32]);
//     no processing instruction is called "xml" (§2.6 [17]);
//   - white space stands before every attribute (§3.1 [40], [44]) and behind
//     the target of a processing instruction (§2.6 [16]);
//   - a character reference names a character (§4.1, WFC: Legal Character),
//     also in the internal subset, and comments and processing instructions
//     hold nothing else (§2.2);
//   - there is one root element, with only comments, processing instructions
//     and white space beside it, and one DOCTYPE before it (§2.1 [1], §2.8 [22]).
//
// All of it is asked where the construct is rare.

const (
	secondRoot  = "more than one root element"
	lateDoctype = "the DOCTYPE must stand before the root element"
)

// xmlDecl holds what the readers need of an XML declaration.
type xmlDecl struct{ version, encoding string }

// parseXMLDecl takes the text between "<?xml" and "?>" apart, by productions
// [23] to [26], [32] and [80], [81] of XML 1.0. bad says what is wrong with it.
func parseXMLDecl(s string) (d xmlDecl, bad string) {
	names := [...]string{"version", "encoding", "standalone"}
	next := 0
	for {
		rest := trimLeft(s)
		if rest == "" {
			break
		}
		n := 0
		for n < len(rest) && isASCIILetter(rest[n]) {
			n++
		}
		name := rest[:n]
		at := 0
		for at < len(names) && names[at] != name {
			at++
		}
		switch {
		case at == len(names):
			return d, "the XML declaration may hold only version, encoding and standalone"
		case next == 0 && at != 0:
			return d, "the XML declaration must begin with the version"
		case at < next:
			return d, "the XML declaration holds version, encoding and standalone, each once and in this order"
		case len(rest) == len(s):
			return d, "white space is missing before " + name + " in the XML declaration"
		}
		next = at + 1
		rest = trimLeft(rest[n:])
		if rest == "" || rest[0] != '=' {
			return d, name + " has no value in the XML declaration"
		}
		rest = trimLeft(rest[1:])
		end := -1
		if rest != "" && (rest[0] == '"' || rest[0] == '\'') {
			end = strings.IndexByte(rest[1:], rest[0])
		}
		if end < 0 {
			return d, "the value of " + name + " is not quoted in the XML declaration"
		}
		v := rest[1 : end+1]
		s = rest[end+2:]
		ok := false
		switch at {
		case 0:
			d.version, ok = v, len(v) > 2 && v[:2] == "1." && strings.Trim(v[2:], "0123456789") == ""
		case 1:
			d.encoding, ok = v, isEncName(v)
		case 2:
			ok = v == "yes" || v == "no"
		}
		if !ok {
			return d, fmt.Sprintf("invalid %s %q in the XML declaration", name, v)
		}
	}
	if next == 0 {
		return d, "the XML declaration must begin with the version"
	}
	return d, ""
}

func trimLeft(s string) string { return strings.TrimLeft(s, " \t\r\n") }

func isASCIILetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

// isEncName is production [81].
func isEncName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isASCIILetter(c) && (i == 0 || !(c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-')) {
			return false
		}
	}
	return s != ""
}

// xmlDeclOf returns the XML declaration src begins with, a zero one if there
// is none (or it is none, which the tokenizer reports).
func xmlDeclOf(src string) xmlDecl {
	if !strings.HasPrefix(src, "<?xml") {
		return xmlDecl{}
	}
	end := strings.Index(src, "?>")
	if end < 0 {
		return xmlDecl{}
	}
	d, _ := parseXMLDecl(src[len("<?xml"):end])
	return d
}

// declaresXML11 reports whether src declares version 1.1.
func declaresXML11(src string) bool { return xmlDeclOf(src).version == "1.1" }

// gluedAttr refuses what begins at t.pos, right behind an attribute's value.
func (t *tokenizer) gluedAttr() bool {
	if t.strict {
		t.err = t.syntaxError("white space is missing before an attribute")
	}
	return t.strict
}

// checkComment refuses the comment t.str, whose text begins at start.
func (t *tokenizer) checkComment(start int) bool {
	if !t.checkLong(t.str) {
		t.pos = start - len("<!--")
	}
	return t.err == nil
}

// checkLong is checkString for the text of a comment, which is long: it takes
// eight bytes at a time where all of them are between 0x20 and 0x7F.
func (t *tokenizer) checkLong(d string) bool {
	for len(d) >= 8 {
		w := d[:8]
		v := uint64(w[0]) | uint64(w[1])<<8 | uint64(w[2])<<16 | uint64(w[3])<<24 |
			uint64(w[4])<<32 | uint64(w[5])<<40 | uint64(w[6])<<48 | uint64(w[7])<<56
		if v&0x8080808080808080 == 0 && (v+0x6060606060606060)&0x8080808080808080 == 0x8080808080808080 {
			d = d[8:]
			continue
		}
		if c := d[0]; c >= ' ' && c < utf8.RuneSelf || spaceByte[c] {
			d = d[1:]
			continue
		}
		_, n := utf8.DecodeRuneInString(d)
		if !t.checkString(d[:n]) {
			return false
		}
		d = d[n:]
	}
	return t.checkString(d)
}

// checkCDATA refuses the CDATA section whose text begins at t.pos beside the
// root element (expectEnd is empty there and nowhere else).
func (t *tokenizer) checkCDATA() bool {
	if !t.strict || t.expectEnd != "" {
		return true
	}
	t.pos -= len("<![CDATA[")
	t.err = t.syntaxError("CDATA section outside the root element")
	return false
}

// checkRef refuses the reference in character data that begins at amp beside
// the root element.
func (t *tokenizer) checkRef(amp int) bool {
	if !t.strict || t.expectEnd != "" {
		return true
	}
	t.pos = amp
	t.err = t.syntaxError("reference outside the root element")
	return false
}

// checkSurrogate refuses r, the character of the reference that begins at amp:
// it is half a surrogate pair, and string(r) would be U+FFFD. (What else is no
// Char is found when the text is checked.)
func (t *tokenizer) checkSurrogate(r rune, amp int) bool {
	if !t.strict {
		return true
	}
	t.pos = amp
	t.err = t.syntaxError(fmt.Sprintf("illegal character code %U", r))
	return false
}

// checkPI refuses the processing instruction being read, whose content begins
// at t.pos, or leaves t as it is.
func (t *tokenizer) checkPI(target, content string) bool {
	start := strings.LastIndex(t.s[:t.pos], "<?")
	behind := t.s[start+len("<?")+len(target) : t.pos] // white space only
	bad := ""
	switch {
	case !strings.EqualFold(target, "xml"):
		if behind == "" && content != "" {
			bad = "white space is missing behind the processing instruction target " + target
		}
	case target != "xml":
		bad = "a processing instruction must not be called " + target
	case start != 0 || t.moved:
		bad = "the XML declaration must stand at the very start of the document"
	default:
		_, bad = parseXMLDecl(behind + content)
	}
	if bad != "" {
		t.pos = start
		t.err = t.syntaxError(bad)
	} else if !t.checkLong(content) {
		t.pos = start
	}
	return t.err == nil
}

// checkDirective refuses the "<!…>" just read outside a DTD, which begins at
// start. (That it stands behind the root element is for the readers to see.)
func (t *tokenizer) checkDirective(start int) bool {
	bad := ""
	switch d := string(t.data[:min(len(t.data), len("DOCTYPE"))]); {
	case d != "DOCTYPE":
		bad = "a markup declaration may stand only in a DTD"
	case t.expectEnd != "":
		bad = lateDoctype
	case t.doctype[0] != 0:
		bad = "more than one DOCTYPE"
	}
	if bad != "" {
		t.pos = start
		t.err = t.syntaxError(bad)
		return false
	}
	before := t.s[:start]
	t.doctype = [2]int{1 + t.lineBase + strings.Count(before, "\n"), start - strings.LastIndexByte(before, '\n')}
	return true
}

// checkTop reports what a document may not have at its top: it is prolog element
// Misc* (XML 1.0 §2.1 [1]), one root element and no character data beside it
// (white space there was dropped). doctype is where the DOCTYPE was read.
func checkTop(doc *Node, doctype [2]int) error {
	hasRoot := false
	for _, ch := range doc.Children {
		line, col := int(ch.Line), int(ch.Col)
		switch ch.Kind {
		case KindElement:
			if hasRoot {
				return &ParseError{Line: line, Col: col, Msg: secondRoot}
			}
			hasRoot = true
			if at := doctype; at[0] > line || at[0] == line && at[1] > col {
				return &ParseError{Line: at[0], Col: at[1], Msg: lateDoctype}
			}
		case KindText:
			return &ParseError{Line: line, Col: col, Msg: "character data outside the root element"}
		}
	}
	if !hasRoot {
		return &ParseError{Msg: "no root element"}
	}
	return nil
}

// illegalCharRef returns the first character reference of the internal subset
// of src that names no character, "" if there is none.
func illegalCharRef(src string) string {
	sub, ok := internalSubset(src)
	if !ok || !strings.Contains(sub, "&#") {
		return ""
	}
	xml11 := declaresXML11(src)
	for sub = declText(sub); ; sub = sub[2:] {
		i := strings.Index(sub, "&#")
		if i < 0 {
			return ""
		}
		sub = sub[i:]
		end := strings.IndexByte(sub, ';')
		if end < 0 {
			return ""
		}
		digits, base, set := sub[2:end], 10, "0123456789"
		if strings.HasPrefix(digits, "x") {
			digits, base, set = digits[1:], 16, "0123456789abcdefABCDEF"
		}
		if digits != "" && strings.Trim(digits, set) == "" {
			r, ok := charRefValue(digits, base)
			if xml11 && r > 0 && r < 0x20 {
				continue // a character of XML 1.1, if only by reference
			}
			if !ok || !isXMLChar(r) {
				return sub[:end+1]
			}
		}
	}
}

// isXMLChar is production [2], Char.
func isXMLChar(r rune) bool {
	return r >= 0x20 && r <= 0xD7FF || r == '\t' || r == '\n' || r == '\r' ||
		r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF
}

// unclosed is the message about a document that ends within the element written
// as raw, whose start tag is where the error is.
func unclosed(raw string) string {
	return "unexpected end of document: element <" + raw + "> is not closed"
}
