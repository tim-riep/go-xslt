package xmltree

// White space, for every specification the engine implements, is XML's
// production S: space, tab, CR and LF and nothing else (XML 1.0 and 1.1 §2.3;
// XSLT 3.0's whitespace text nodes, fn:normalize-space, the whiteSpace facet,
// cvc-complex-type). strings.TrimSpace, strings.Fields and unicode.IsSpace
// also take a no-break space (U+00A0), NEL, the em space, the ideographic space
// and others, which are character data: they are not for use on text of a
// document, a schema or a stylesheet.

// IsSpace reports whether c is an XML white space character. All four are
// ASCII, so no byte of a multi-byte sequence is one.
func IsSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\t' || c == '\r'
}

// TrimSpace is s without XML white space at either end.
func TrimSpace(s string) string {
	for len(s) > 0 && IsSpace(s[0]) {
		s = s[1:]
	}
	for len(s) > 0 && IsSpace(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return s
}

// NextField is the first of the Fields of s and what follows it; "" when there
// is none.
func NextField(s string) (field, rest string) {
	i := 0
	for i < len(s) && IsSpace(s[i]) {
		i++
	}
	from := i
	for i < len(s) && !IsSpace(s[i]) {
		i++
	}
	return s[from:i], s[i:]
}

// Fields splits s at runs of XML white space, like strings.Fields.
func Fields(s string) []string {
	n, in := 0, false
	for i := 0; i < len(s); i++ {
		if IsSpace(s[i]) {
			in = false
		} else if !in {
			n, in = n+1, true
		}
	}
	out := make([]string, 0, n) // (as strings.Fields, never nil)
	for i := 0; i < len(s) && len(out) < n; {
		for IsSpace(s[i]) {
			i++
		}
		from := i
		for i < len(s) && !IsSpace(s[i]) {
			i++
		}
		out = append(out, s[from:i])
	}
	return out
}
