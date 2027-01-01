package xmltree

import "strings"

// What the output methods cannot write (Serialization 3.1 §5, §7), found by a walk of
// the tree.

// HasC1Control reports whether any text or attribute value in the
// tree contains a character in #x7F-#x9F (DEL plus the C1 controls).
func HasC1Control(n *Node) bool {
	inRange := func(s string) bool {
		for _, r := range s {
			if r >= 0x7F && r <= 0x9F {
				return true
			}
		}
		return false
	}
	switch n.Kind {
	case KindText:
		if inRange(n.Value) {
			return true
		}
	case KindElement:
		for _, a := range n.Attrs {
			if inRange(a.Value) {
				return true
			}
		}
	}
	for _, c := range n.Children {
		if HasC1Control(c) {
			return true
		}
	}
	return false
}

// PIContainsGT reports whether any processing instruction in the tree has a
// ">" in its content (illegal in the html method, which has no PI escaping).
func PIContainsGT(n *Node) bool {
	if n.Kind == KindPI && strings.Contains(n.Value, ">") {
		return true
	}
	for _, c := range n.Children {
		if PIContainsGT(c) {
			return true
		}
	}
	return false
}

// IllegalXML10Char walks a result tree for the first character that no
// XML 1.0 document may contain — a C0 control other than tab, LF and CR.
// (XML 1.1 admits them as character references, which is why the caller only
// applies this at version 1.0.) Element/attribute NAMES are not checked: the
// 5th edition of XML 1.0 adopted the 1.1 Name production, so a name legal in
// 1.1 is legal in 1.0 too (xml-version-029's note).
func IllegalXML10Char(n *Node) (rune, bool) {
	// Every character looked for is ASCII, and in UTF-8 (valid or not) a
	// byte below 0x80 only ever stands for that ASCII character itself, so a
	// byte scan finds exactly what decoding rune by rune would.
	bad := func(s string) (rune, bool) {
		for i := 0; i < len(s); i++ {
			if c := s[i]; c >= 0x1 && c <= 0x1F && c != 0x9 && c != 0xA && c != 0xD {
				return rune(c), true
			}
		}
		return 0, false
	}
	switch n.Kind {
	case KindText, KindComment, KindPI:
		if r, ok := bad(n.Value); ok {
			return r, true
		}
	}
	for _, a := range n.Attrs {
		if r, ok := bad(a.Value); ok {
			return r, true
		}
	}
	for _, c := range n.Children {
		// A child that is not an element has nothing below it: its value
		// is scanned here, without a call per text node (most nodes of a
		// result tree are text nodes under elements).
		if c.Kind != KindElement {
			if c.Kind != KindText && c.Kind != KindComment && c.Kind != KindPI {
				continue
			}
			if r, ok := bad(c.Value); ok {
				return r, true
			}
			continue
		}
		if r, ok := IllegalXML10Char(c); ok {
			return r, true
		}
	}
	return 0, false
}
