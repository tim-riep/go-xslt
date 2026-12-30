package xmltree

import "unicode/utf8"

// The engine's one definition of an XML name: the NameStartChar and NameChar
// productions of XML 1.0 (5th edition) §2.3, the edition XDM 3.1, F&O 3.1 and
// Namespaces in XML 1.0 (3rd edition) refer to, and the one XML 1.1 shares.
// NCName is Name without ':' (Namespaces in XML §3).
//
// Everything that judges a name by the Name production goes through these
// predicates or through the tables behind them: the XPath lexer, the
// xs:NCName / xs:QName / xs:Name casts and XSD's \i \c escapes (which build
// their character classes from NameStartRanges / NameExtraRanges), the XSLT
// checks on constructed names (xsl:element, xsl:attribute, xsl:namespace,
// xsl:processing-instruction) and the parser's repair of names that
// encoding/xml's older tables (namechars.go) refuse.
//
// This is NOT the table the tokenizer applies: that one stays encoding/xml's
// (XML 1.0 2nd edition Appendix B, BMP only) so the tokenizer remains a
// step-for-step copy of RawToken. parseLenient11WithBaseStrip bridges the
// difference for the names this table allows and that one does not.

// nameStartRanges5e is NameStartChar, ':' included.
var nameStartRanges5e = [][2]rune{
	{':', ':'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'},
	{0xC0, 0xD6}, {0xD8, 0xF6}, {0xF8, 0x2FF}, {0x370, 0x37D}, {0x37F, 0x1FFF},
	{0x200C, 0x200D}, {0x2070, 0x218F}, {0x2C00, 0x2FEF}, {0x3001, 0xD7FF},
	{0xF900, 0xFDCF}, {0xFDF0, 0xFFFD}, {0x10000, 0xEFFFF},
}

// nameExtraRanges5e are the characters a NameChar may have beyond a
// NameStartChar.
var nameExtraRanges5e = [][2]rune{
	{'-', '-'}, {'.', '.'}, {'0', '9'}, {0xB7, 0xB7},
	{0x300, 0x36F}, {0x203F, 0x2040},
}

// NameStartRanges returns a copy of the NameStartChar ranges (':' included).
func NameStartRanges() [][2]rune { return append([][2]rune(nil), nameStartRanges5e...) }

// NameExtraRanges returns a copy of the ranges a NameChar adds to a
// NameStartChar.
func NameExtraRanges() [][2]rune { return append([][2]rune(nil), nameExtraRanges5e...) }

func inRanges5e(r rune, rs [][2]rune) bool {
	for _, rg := range rs {
		if r < rg[0] {
			return false // the tables are sorted
		}
		if r <= rg[1] {
			return true
		}
	}
	return false
}

// The ASCII rows of the two predicates as tables: the XPath lexer asks
// them for every character of every name it reads, and a look costs less
// than the range comparisons.
var nameStartASCII, nameCharASCII = func() (start, char [utf8.RuneSelf]bool) {
	for r := rune(0); r < utf8.RuneSelf; r++ {
		start[r] = inRanges5e(r, nameStartRanges5e)
		char[r] = start[r] || inRanges5e(r, nameExtraRanges5e)
	}
	return
}()

// IsNameStartChar reports whether r is a NameStartChar (':' included).
func IsNameStartChar(r rune) bool {
	if r < utf8.RuneSelf {
		return r >= 0 && nameStartASCII[r]
	}
	return inRanges5e(r, nameStartRanges5e)
}

// IsNameChar reports whether r is a NameChar (':' included).
func IsNameChar(r rune) bool {
	if r < utf8.RuneSelf {
		return r >= 0 && nameCharASCII[r]
	}
	return inRanges5e(r, nameStartRanges5e) || inRanges5e(r, nameExtraRanges5e)
}

// IsNCNameStartChar is IsNameStartChar without ':'.
func IsNCNameStartChar(r rune) bool { return r != ':' && IsNameStartChar(r) }

// IsNCNameChar is IsNameChar without ':'.
func IsNCNameChar(r rune) bool { return r != ':' && IsNameChar(r) }

// IsNCName reports whether s is an NCName: one NameStartChar other than ':'
// followed by NameChars other than ':'. Invalid UTF-8 is no name.
func IsNCName(s string) bool {
	if s == "" {
		return false
	}
	if b := s[0]; b < utf8.RuneSelf && ncNameASCII[b]&ncNameStart == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if b := s[i]; b >= utf8.RuneSelf {
			return isNCNameFrom(s, i)
		} else if ncNameASCII[b]&ncNamePart == 0 {
			return false
		}
	}
	return true
}

// isNCNameFrom is IsNCName for what is behind s[:i], which is found correct.
func isNCNameFrom(s string, i int) bool {
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 || i == 0 && !IsNCNameStartChar(r) || !IsNCNameChar(r) {
			return false
		}
		i += n
	}
	return true
}

const (
	ncNameStart = 1 << iota
	ncNamePart
)

// ncNameASCII holds for an ASCII character whether an NCName may begin with it
// and whether it may stand behind the first, as the functions above say.
var ncNameASCII = func() (t [utf8.RuneSelf]uint8) {
	for r := range t {
		if IsNCNameStartChar(rune(r)) {
			t[r] |= ncNameStart
		}
		if IsNCNameChar(rune(r)) {
			t[r] |= ncNamePart
		}
	}
	return t
}()

// IsNmtoken reports whether s is an Nmtoken: NameChars, colons included, and at
// least one of them.
func IsNmtoken(s string) bool {
	for i := 0; i < len(s); {
		r, n := rune(s[i]), 1
		if r >= utf8.RuneSelf {
			r, n = utf8.DecodeRuneInString(s[i:])
		}
		if r == utf8.RuneError && n == 1 || !IsNameChar(r) {
			return false
		}
		i += n
	}
	return s != ""
}

// IsName reports whether s is a Name (colons allowed anywhere, as in the XML
// 1.0 production).
func IsName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); {
		r, n := rune(s[i]), 1
		if r >= utf8.RuneSelf {
			r, n = utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && n == 1 {
				return false
			}
		}
		if i == 0 {
			if !IsNameStartChar(r) {
				return false
			}
		} else if !IsNameChar(r) {
			return false
		}
		i += n
	}
	return true
}

// QNames remembers the written form prefix:local of the names used last, which is
// a string of its own for every request otherwise. It keeps the names themselves
// (a Name never changes), so it must not outlive the documents whose names it was
// asked for (ParseMemory).
type QNames struct {
	at [64]struct {
		name *Name
		text string
	}
}

// Of returns n.Prefix + ":" + n.Local; the local part is not empty.
func (c *QNames) Of(n *Name) string {
	l := n.Local
	e := &c.at[(uint(len(l))*7+uint(l[0])+uint(l[len(l)/2])*5+uint(l[len(l)-1])*3)&63]
	if e.name != n {
		// (Another Name for the same name: every literal result element of a
		// stylesheet has its own.)
		if e.name == nil || e.name.Local != l || e.name.Prefix != n.Prefix {
			e.text = n.Prefix + ":" + l
		}
		e.name = n
	}
	return e.text
}
