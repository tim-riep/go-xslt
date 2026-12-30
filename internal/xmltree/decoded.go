package xmltree

import "strings"

// Decoded is an XML document held as a string of characters, not of octets:
// the encoding its declaration names has no meaning (F&O 3.1 §14.7.1) and is
// taken out, blanks in its place, so that every position stays.
func Decoded(src string) string {
	enc := xmlDeclOf(strings.TrimPrefix(src, "\uFEFF")).encoding
	if enc == "" || strings.EqualFold(enc, "utf-8") {
		return src
	}
	at := strings.Index(src, "encoding")
	end := at + strings.Index(src[at:], enc) + len(enc) + 1
	return src[:at] + strings.Repeat(" ", end-at) + src[end:]
}

// IsTextDecl reports whether decl, from "<?xml" to "?>", is a text declaration
// (XML 1.0 [77]): an encoding, a version before it or none, nothing else.
func IsTextDecl(decl string) bool {
	in := strings.TrimSuffix(strings.TrimPrefix(decl, "<?xml"), "?>")
	if strings.HasPrefix(trimLeft(in), "encoding") {
		in = ` version="1.0" ` + in
	}
	d, bad := parseXMLDecl(in)
	return bad == "" && d.encoding != "" && !strings.Contains(in, "standalone")
}
