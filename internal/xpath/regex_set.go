package xpath

import (
	"sort"
	"strings"
	"unicode"
)

// A character class expression ([…]) as the set of characters it matches.
//
// xsdRegexToGo hands a class to RE2 as it is written wherever RE2 means the
// same by it. Two things RE2 cannot say: a subtraction ("[a-z-[aeiou]]", to any
// depth), and the "i" flag of F&O 3.1 §5.6.2, which extends the characters and
// ranges written in a class, but not its category, block and multi-character
// escapes ("[\p{Lu}]" matches upper-case letters only, whatever the flag).
// Such a class is written as the explicit ranges of its set.

// caseVariantExceptions lists the characters whose case variants (F&O 3.1
// §5.6.2: fn:lower-case or fn:upper-case of the two are equal) are not the
// orbit unicode.SimpleFold walks. TestCaseVariantsMatchDefinition compares the
// two over all characters.
var caseVariantExceptions = map[rune][]rune{
	'I':    {'i', 'ı'},
	'i':    {'I', 'ı'},
	'ı':    {'I', 'i'},
	0x0390: {0x1FD3}, // iota with dialytika and tonos / oxia
	0x1FD3: {0x0390},
	0x03B0: {0x1FE3}, // upsilon with dialytika and tonos / oxia
	0x1FE3: {0x03B0},
	0x03D1: {0x0398, 0x03B8}, // theta symbol: not the capital theta symbol
	0x03F4: {0x0398, 0x03B8},
	0xFB05: {0xFB06}, // long s t / st ligature: both ST in upper case
	0xFB06: {0xFB05},
}

// caseVariants calls add for every case variant of r other than r itself.
func caseVariants(r rune, add func(rune)) {
	if v, ok := caseVariantExceptions[r]; ok {
		for _, x := range v {
			add(x)
		}
		return
	}
	for x := unicode.SimpleFold(r); x != r; x = unicode.SimpleFold(x) {
		add(x)
	}
}

// caseEqual reports whether b is a or a case variant of a.
func caseEqual(a, b rune) bool {
	if a == b {
		return true
	}
	eq := false
	caseVariants(a, func(x rune) { eq = eq || x == b })
	return eq
}

// foldLiteral is the class a character outside a class expression stands for
// under the "i" flag, or "" where RE2's own (?i) means the same.
func foldLiteral(r rune) string {
	if _, ok := caseVariantExceptions[r]; !ok {
		return ""
	}
	set := [][2]rune{{r, r}}
	caseVariants(r, func(x rune) { set = append(set, [2]rune{x, x}) })
	return "(?-i:[" + classBody(set) + "])"
}

// withCaseVariants adds to a range the case variants of its characters.
func withCaseVariants(set [][2]rune, lo, hi rune) [][2]rune {
	set = append(set, [2]rune{lo, hi})
	add := func(x rune) {
		if x < lo || x > hi {
			set = append(set, [2]rune{x, x})
		}
	}
	if hi-lo < 64 {
		for r := lo; r <= hi; r++ {
			caseVariants(r, add)
		}
		return set
	}
	// Every other character with a variant has an entry in the case tables.
	for r := range caseVariantExceptions {
		if lo <= r && r <= hi {
			caseVariants(r, add)
		}
	}
	for _, c := range unicode.CaseRanges {
		for r := max(lo, rune(c.Lo)); r <= min(hi, rune(c.Hi)); r++ {
			caseVariants(r, add)
		}
	}
	return set
}

// classSet reads the class expression that starts at rs[i] ('[') and returns
// its set, sorted and merged, and the index of its closing ']'. ci: under the
// "i" flag. ok is false for a class the grammar does not have; the caller then
// leaves it to RE2, which reports it.
func classSet(rs []rune, i int, ci bool) (set [][2]rune, end int, ok bool) {
	j := i + 1
	neg := j < len(rs) && rs[j] == '^'
	if neg {
		j++
	}
	start := j
	var sub [][2]rune
	for ; ; j++ {
		if j >= len(rs) {
			return nil, 0, false
		}
		if rs[j] == '\\' {
			j++
			continue
		}
		if rs[j] == ']' {
			end = j
			break
		}
		if rs[j] != '[' {
			continue
		}
		if j == start || rs[j-1] != '-' {
			return nil, 0, false
		}
		var k int
		if sub, k, ok = classSet(rs, j, ci); !ok || k+1 >= len(rs) || rs[k+1] != ']' {
			return nil, 0, false
		}
		end = k + 1
		j-- // the '-' is the subtraction's
		break
	}
	if j <= start {
		return nil, 0, false
	}
	if set, ok = parseClassRanges(string(rs[start:j]), ci); !ok {
		return nil, 0, false
	}
	set = mergeRanges(set)
	if neg {
		set = complementRanges(set)
	}
	if len(sub) > 0 {
		set = mergeRanges(intersectRanges(set, complementRanges(sub)))
	}
	return set, end, true
}

// hasSubtraction reports whether the class expression at rs[i] subtracts
// another.
func hasSubtraction(rs []rune, i int) bool {
	for j := i + 1; j < len(rs) && rs[j] != ']'; j++ {
		if rs[j] == '\\' {
			j++
		} else if rs[j] == '[' {
			return true
		}
	}
	return false
}

// setToGo writes a set as an RE2 class.
func setToGo(set [][2]rune, ci bool) string {
	body := classBody(clipSurrogates(set))
	if body == "" {
		body = `^\x{0}-\x{10FFFF}` // matches nothing
	}
	if ci {
		return "(?-i:[" + body + "])"
	}
	return "[" + body + "]"
}

// mergeRanges sorts ranges and joins those that touch.
func mergeRanges(rs [][2]rune) [][2]rune {
	sort.Slice(rs, func(i, j int) bool { return rs[i][0] < rs[j][0] })
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && r[0] <= out[n-1][1]+1 {
			out[n-1][1] = max(out[n-1][1], r[1])
			continue
		}
		out = append(out, r)
	}
	return out
}

// quoteLiteral is the pattern of the "q" flag: every character for itself.
func quoteLiteral(quoted string, ci bool) string {
	if !ci {
		return quoted
	}
	var b strings.Builder
	for _, r := range quoted {
		if f := foldLiteral(r); f != "" {
			b.WriteString(f)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
