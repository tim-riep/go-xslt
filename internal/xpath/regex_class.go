package xpath

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// unionRanges merges two range sets into one sorted, coalesced set.
func unionRanges(a, b [][2]rune) [][2]rune {
	all := append(append([][2]rune{}, a...), b...)
	sort.Slice(all, func(i, j int) bool { return all[i][0] < all[j][0] })
	var out [][2]rune
	for _, r := range all {
		if len(out) > 0 && r[0] <= out[len(out)-1][1]+1 {
			if r[1] > out[len(out)-1][1] {
				out[len(out)-1][1] = r[1]
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// parseClassRanges parses a class body of literals, ranges (a-z), simple escapes
// and \p{IsBlock} into codepoint ranges. It returns ok=false if it meets a
// construct it cannot reduce to ranges. Under ci (the "i" flag) a character or
// range brings its case variants along, an escape for several characters does not.
func parseClassRanges(s string, ci bool) ([][2]rune, bool) {
	rs := []rune(s)
	var out [][2]rune
	for i := 0; i < len(rs); i++ {
		var lo rune
		switch {
		case rs[i] == '\\' && i+1 < len(rs):
			n := rs[i+1]
			if c, ok := singleCharEscape(n); ok {
				lo = c
				i++
				break
			}
			switch n {
			case 'i':
				// XSD \i (XML NameStartChar) — expand so class subtraction like
				// [\i-[:]] reduces to explicit ranges.
				out = append(out, xmlNameStartRanges...)
				i++
				continue
			case 'c':
				// XSD \c (XML NameChar).
				out = append(out, xmlNameCharRanges...)
				i++
				continue
			case 'I', 'C':
				// Their complements (XSD Part 2 §G.4.2.5), e.g. [\I-[a]].
				if n == 'I' {
					out = append(out, complementRanges(xmlNameStartRanges)...)
				} else {
					out = append(out, complementRanges(xmlNameCharRanges)...)
				}
				i++
				continue
			case 'p', 'P':
				// \p{IsBlock} expands to its range; \p{L}, \p{Nd}, \p{Cn}, ... to
				// the code points of that general category; \P{..} to the
				// complement of either.
				if i+2 >= len(rs) || rs[i+2] != '{' {
					return nil, false
				}
				e := i + 3
				for e < len(rs) && rs[e] != '}' {
					e++
				}
				if e >= len(rs) {
					return nil, false
				}
				name := string(rs[i+3 : e])
				var set [][2]rune
				if strings.HasPrefix(name, "Is") {
					rr, ok := blockRanges(name[2:])
					if !ok || len(rr) == 0 {
						return nil, false
					}
					set = rr
				} else {
					var ok bool
					if set, ok = categoryRanges(name); !ok {
						return nil, false
					}
				}
				if n == 'P' {
					set = complementRanges(set)
				}
				out = append(out, set...)
				i = e
				continue
			case 'd', 'D', 's', 'S', 'w', 'W':
				// XSD multi-character escapes (Unicode semantics, not RE2's ASCII
				// ones): \d = \p{Nd}, \s = [ \t\n\r], \w = everything except
				// \p{P}, \p{Z}, \p{C}; the capital forms are their complements.
				var set [][2]rune
				switch n {
				case 'd', 'D':
					set, _ = categoryRanges("Nd")
				case 's', 'S':
					set = [][2]rune{{9, 10}, {13, 13}, {32, 32}}
				default:
					p, _ := categoryRanges("P")
					z, _ := categoryRanges("Z")
					c, _ := categoryRanges("C")
					set = complementRanges(unionRanges(unionRanges(p, z), c))
				}
				if n == 'D' || n == 'S' || n == 'W' {
					set = complementRanges(set)
				}
				out = append(out, set...)
				i++
				continue
			default:
				return nil, false // \\ escapes this cannot reduce
			}
		default:
			lo = rs[i]
		}
		// Range "lo-hi"?
		if i+1 < len(rs) && rs[i+1] == '-' && i+2 < len(rs) && rs[i+2] != ']' {
			hiStart := i + 2
			var hi rune
			if rs[hiStart] == '\\' && hiStart+1 < len(rs) {
				// An escaped endpoint denotes the escaped character
				// (seRange ::= charOrEsc '-' charOrEsc): [\t-\r] is #x9..#xD.
				c, ok := singleCharEscape(rs[hiStart+1])
				if !ok {
					return nil, false
				}
				hi = c
				i = hiStart + 1
			} else {
				hi = rs[hiStart]
				i = hiStart
			}
			if hi < lo {
				return nil, false
			}
			if ci {
				out = withCaseVariants(out, lo, hi)
			} else {
				out = append(out, [2]rune{lo, hi})
			}
			continue
		}
		if ci {
			out = withCaseVariants(out, lo, lo)
		} else {
			out = append(out, [2]rune{lo, lo})
		}
	}
	return out, true
}

// singleCharEscape decodes the letter after '\' of a single-character escape
// (\n \r \t and the escaped metacharacters) to the character it denotes;
// ok=false for any other escape.
func singleCharEscape(n rune) (rune, bool) {
	switch n {
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	case '\\', '-', ']', '[', '^', '$', '.', '|', '(', ')', '{', '}', '*', '+', '?', '/':
		return n, true
	}
	return 0, false
}

// intersectRanges returns the codepoints present in both a and b, two sorted
// lists of separate ranges.
func intersectRanges(a, b [][2]rune) [][2]rune {
	var out [][2]rune
	for i, j := 0, 0; i < len(a) && j < len(b); {
		if lo, hi := max(a[i][0], b[j][0]), min(a[i][1], b[j][1]); lo <= hi {
			out = append(out, [2]rune{lo, hi})
		}
		if a[i][1] < b[j][1] {
			i++
		} else {
			j++
		}
	}
	return out
}

// emitRanges writes ranges as the inside of a character class.
func emitRanges(ranges [][2]rune) string {
	var b strings.Builder
	for _, r := range clipSurrogates(ranges) {
		if r[0] == r[1] {
			b.WriteString(classEscape(r[0]))
		} else {
			b.WriteString(classEscape(r[0]) + "-" + classEscape(r[1]))
		}
	}
	return b.String()
}

// classEscape renders a single codepoint for inclusion in a character class.
// It emits literal runes (escaping only class-significant characters) rather
// than \x{…} hex.
func classEscape(r rune) string {
	switch r {
	case '\\', ']', '^', '-', '[':
		return "\\" + string(r)
	}
	return string(r)
}

// --- XML Name productions ----------------------------------------------------
//
// XML 1.0 (5th edition) NameStartChar / NameChar. These back the XSD regex
// escapes \i and \c (whose definition is "the first character of a Name" and
// "a Name character") as well as the xs:Name / xs:NCName / xs:NMTOKEN lexical
// spaces, so all of them agree by construction. The tables are
// xmltree.NameStartRanges / NameExtraRanges — the engine's one definition,
// shared with the parser's name repair and the XSLT name checks.

var xmlNameStartRanges = xmltree.NameStartRanges()

// The additional characters a NameChar may have beyond a NameStartChar.
var xmlNameExtraRanges = xmltree.NameExtraRanges()

var xmlNameCharRanges = append(append([][2]rune{}, xmlNameStartRanges...), xmlNameExtraRanges...)

// The same two productions with ':' removed — the NCName forms.
var (
	ncNameStartRanges = dropColon(xmlNameStartRanges)
	ncNameCharRanges  = dropColon(xmlNameCharRanges)
)

// dropColon returns rs without the ':' character (NCName is Name without colons).
func dropColon(rs [][2]rune) [][2]rune {
	out := make([][2]rune, 0, len(rs))
	for _, r := range rs {
		if r == [2]rune{':', ':'} {
			continue
		}
		out = append(out, r)
	}
	return out
}

// classBody renders ranges as the inside of a Go regexp character class, using
// \x{...} escapes throughout so no member can be read as a metacharacter.
func classBody(rs [][2]rune) string {
	var b strings.Builder
	for _, r := range rs {
		fmt.Fprintf(&b, `\x{%X}`, r[0])
		if r[1] != r[0] {
			fmt.Fprintf(&b, `-\x{%X}`, r[1])
		}
	}
	return b.String()
}

// complementBody renders the COMPLEMENT of a range table as a character-class
// body: the gaps over U+0000..U+10FFFF, with the surrogate block excluded
// (RE2 rejects literal surrogates). Input need not be sorted or merged.
func complementBody(rs [][2]rune) string {
	sorted := append([][2]rune{}, rs...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i][0] < sorted[j][0] })
	var merged [][2]rune
	for _, r := range sorted {
		if n := len(merged); n > 0 && r[0] <= merged[n-1][1]+1 {
			if r[1] > merged[n-1][1] {
				merged[n-1][1] = r[1]
			}
			continue
		}
		merged = append(merged, r)
	}
	var gaps [][2]rune
	next := rune(0)
	for _, r := range merged {
		if r[0] > next {
			gaps = append(gaps, [2]rune{next, r[0] - 1})
		}
		if r[1]+1 > next {
			next = r[1] + 1
		}
	}
	if next <= 0x10FFFF {
		gaps = append(gaps, [2]rune{next, 0x10FFFF})
	}
	var clipped [][2]rune
	for _, g := range gaps {
		lo, hi := g[0], g[1]
		if lo <= 0xDFFF && hi >= 0xD800 { // clip the surrogate block
			if lo <= 0xD7FF {
				clipped = append(clipped, [2]rune{lo, min32(hi, 0xD7FF)})
			}
			if hi >= 0xE000 {
				clipped = append(clipped, [2]rune{max32(lo, 0xE000), hi})
			}
			continue
		}
		clipped = append(clipped, g)
	}
	return classBody(clipped)
}

func min32(a, b rune) rune {
	if a < b {
		return a
	}
	return b
}
func max32(a, b rune) rune {
	if a > b {
		return a
	}
	return b
}

// Character-class bodies for the XML name productions, for callers that build a
// regexp (the XSD simple-type lexical checks) rather than match rune by rune.
var (
	NameStartClass   = classBody(xmlNameStartRanges)
	NameCharClass    = classBody(xmlNameCharRanges)
	NCNameStartClass = classBody(dropColon(xmlNameStartRanges))
	NCNameCharClass  = classBody(dropColon(xmlNameCharRanges))
	// Complements, for \I and \C inside a character class (a union
	// contribution of "everything that is NOT a Name(Start)Char").
	NameStartComplement = complementBody(xmlNameStartRanges)
	NameCharComplement  = complementBody(xmlNameCharRanges)
)

// clipSurrogates removes U+D800..U+DFFF: a Go string cannot hold a surrogate
// code point, so a class listing one literally would silently become U+FFFD.
func clipSurrogates(rs [][2]rune) [][2]rune {
	var out [][2]rune
	for _, r := range rs {
		lo, hi := r[0], r[1]
		if hi < 0xD800 || lo > 0xDFFF {
			out = append(out, r)
			continue
		}
		if lo < 0xD800 {
			out = append(out, [2]rune{lo, 0xD7FF})
		}
		if hi > 0xDFFF {
			out = append(out, [2]rune{0xE000, hi})
		}
	}
	return out
}

// complementRanges returns the gaps of a (sorted or unsorted) range set over
// U+0000..U+10FFFF.
func complementRanges(rs [][2]rune) [][2]rune {
	merged := unionRanges(rs, nil)
	var out [][2]rune
	next := rune(0)
	for _, r := range merged {
		if r[0] > next {
			out = append(out, [2]rune{next, r[0] - 1})
		}
		if r[1]+1 > next {
			next = r[1] + 1
		}
	}
	if next <= 0x10FFFF {
		out = append(out, [2]rune{next, 0x10FFFF})
	}
	return out
}

// tableRanges turns a Go range table into sorted ranges.
func tableRanges(t *unicode.RangeTable) [][2]rune {
	var out [][2]rune
	for _, r := range t.R16 {
		if r.Stride == 1 {
			out = append(out, [2]rune{rune(r.Lo), rune(r.Hi)})
			continue
		}
		for c := rune(r.Lo); c <= rune(r.Hi); c += rune(r.Stride) {
			out = append(out, [2]rune{c, c})
		}
	}
	for _, r := range t.R32 {
		if r.Stride == 1 {
			out = append(out, [2]rune{rune(r.Lo), rune(r.Hi)})
			continue
		}
		for c := rune(r.Lo); c <= rune(r.Hi); c += rune(r.Stride) {
			out = append(out, [2]rune{c, c})
		}
	}
	return out
}

// categoryRanges returns the code points of an XSD general-category escape
// (\p{L}, \p{Lu}, \p{Cn}, \p{C}, ...). Go's unicode.C is Cc|Cf|Co|Cs and has no
// Cn, whereas XSD's C includes the unassigned code points, so C and Cn are
// derived as the complement of every other (assigned) category.
func categoryRanges(name string) ([][2]rune, bool) {
	switch name {
	case "C", "Cn":
		var assigned [][2]rune
		for _, g := range []string{"L", "M", "N", "P", "S", "Z"} {
			assigned = append(assigned, tableRanges(unicode.Categories[g])...)
		}
		if name == "Cn" {
			for _, g := range []string{"Cc", "Cf", "Co", "Cs"} {
				assigned = append(assigned, tableRanges(unicode.Categories[g])...)
			}
		}
		return complementRanges(assigned), true
	}
	t, ok := unicode.Categories[name]
	if !ok {
		return nil, false
	}
	return unionRanges(tableRanges(t), nil), true
}
