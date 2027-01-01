package xpath

import (
	"fmt"
	"math"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
)

// This file reads the patterns RE2 cannot run — those with a back-reference
// (\1 … \9, and multi-digit forms) and those beyond its limits, such as
// \d{2000} — for the backtracking matcher of regex_backtrack.go. Every other
// pattern goes to regexp.Compile, and so do all of XSD's pattern facets, which
// know no back-references.
//
// Every SINGLE-CHARACTER atom (a literal, an escape, a character class, the
// translated '.') is parsed by regexp/syntax into the set of characters it
// matches, so that its meaning is the same on both ways.

// ---- AST -------------------------------------------------------------------

type brNode interface{ brnode() }

type brSeq struct{ items []brNode }
type brAlt struct{ alts []brNode }
type brRepeat struct {
	item     brNode
	min, max int // max < 0 means unbounded
	greedy   bool
}
type brGroup struct {
	idx  int // 1-based capture index; 0 = non-capturing
	body brNode
}
type brLeaf struct{ set *runeSet } // matches exactly one character
type brBackref struct {
	n  int
	ci bool
}
type brAnchor struct{ end bool }

func (*brSeq) brnode()     {}
func (*brAlt) brnode()     {}
func (*brRepeat) brnode()  {}
func (*brGroup) brnode()   {}
func (*brLeaf) brnode()    {}
func (*brBackref) brnode() {}
func (*brAnchor) brnode()  {}

// ---- parser ----------------------------------------------------------------

type brParser struct {
	src    []rune
	pos    int
	ngroup int
	depth  int  // of open groups
	ci     bool // 'i' in scope
	multi  bool // 'm' in scope (affects the anchors)
	// closed holds the capture groups whose ')' has already been consumed. A
	// back-reference may only name one of those: a FORWARD reference, or one
	// to the group it sits inside, is FORX0002 (regex-syntax-0820..0938,
	// fn-matches-37/38).
	closed map[int]bool
	// total is the number of capturing groups in the WHOLE pattern, counted
	// up front: a single digit naming no group at all is reported as such.
	// A multi-digit "\NN" additionally needs group NN opened before it.
	total int
}

// compileBackref builds the backtracking matcher for an ALREADY-TRANSLATED
// pattern (Go regexp syntax, as produced by xsdRegexToGo) plus the global
// flag letters that would otherwise have been written as a (?…) prefix.
func compileBackref(pattern, goFlags string) (*backtracker, error) {
	p := &brParser{
		src:    []rune(pattern),
		ci:     strings.Contains(goFlags, "i"),
		multi:  strings.Contains(goFlags, "m"),
		closed: map[int]bool{},
	}
	p.total = countCaptureGroups(p.src)
	node, err := p.parseAlt()
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.src) {
		return nil, fmt.Errorf("err:FORX0002: unexpected %q in regular expression", string(p.src[p.pos]))
	}
	return newBacktracker(node, p.ngroup, p.multi), nil
}

func (p *brParser) parseAlt() (brNode, error) {
	first, err := p.parseSeq()
	if err != nil {
		return nil, err
	}
	if p.pos >= len(p.src) || p.src[p.pos] != '|' {
		return first, nil
	}
	alt := &brAlt{alts: []brNode{first}}
	for p.pos < len(p.src) && p.src[p.pos] == '|' {
		p.pos++
		nxt, err := p.parseSeq()
		if err != nil {
			return nil, err
		}
		alt.alts = append(alt.alts, nxt)
	}
	return alt, nil
}

func (p *brParser) parseSeq() (brNode, error) {
	seq := &brSeq{}
	for p.pos < len(p.src) && p.src[p.pos] != '|' && p.src[p.pos] != ')' {
		item, err := p.parseQuantified()
		if err != nil {
			return nil, err
		}
		if item != nil {
			seq.items = append(seq.items, item)
		}
	}
	return seq, nil
}

func (p *brParser) parseQuantified() (brNode, error) {
	atom, err := p.parseAtom()
	if err != nil {
		return nil, err
	}
	if atom == nil || p.pos >= len(p.src) {
		return atom, nil
	}
	min, max := 0, 0
	switch p.src[p.pos] {
	case '*':
		min, max = 0, -1
		p.pos++
	case '+':
		min, max = 1, -1
		p.pos++
	case '?':
		min, max = 0, 1
		p.pos++
	case '{':
		n, m, next, ok := parseBrace(p.src, p.pos)
		if !ok {
			return atom, nil // a literal '{' the translator already vetted
		}
		min, max, p.pos = n, m, next
	default:
		return atom, nil
	}
	greedy := true
	if p.pos < len(p.src) && p.src[p.pos] == '?' {
		greedy = false
		p.pos++
	}
	return &brRepeat{item: atom, min: min, max: max, greedy: greedy}, nil
}

// parseBrace reads a {n}, {n,} or {n,m} quantifier starting at i.
func parseBrace(rs []rune, i int) (min, max, next int, ok bool) {
	j := i + 1
	start := j
	for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
		j++
	}
	if j == start {
		return 0, 0, 0, false
	}
	min = repeatCount(rs[start:j])
	max = min
	if j < len(rs) && rs[j] == ',' {
		j++
		start = j
		for j < len(rs) && rs[j] >= '0' && rs[j] <= '9' {
			j++
		}
		if j == start {
			max = -1
		} else {
			max = repeatCount(rs[start:j])
		}
	}
	if j >= len(rs) || rs[j] != '}' {
		return 0, 0, 0, false
	}
	return min, max, j + 1, true
}

// repeatCount is the number the digits name, or one no text is long enough for.
func repeatCount(digits []rune) int {
	n, err := strconv.Atoi(string(digits))
	if err != nil || n > math.MaxInt32 {
		return math.MaxInt32
	}
	return n
}

func (p *brParser) parseAtom() (brNode, error) {
	if p.pos >= len(p.src) {
		return nil, nil
	}
	switch r := p.src[p.pos]; r {
	case '^':
		p.pos++
		return &brAnchor{}, nil
	case '$':
		p.pos++
		return &brAnchor{end: true}, nil
	case '(':
		return p.parseGroup()
	case '[':
		start := p.pos
		end, err := scanClass(p.src, p.pos)
		if err != nil {
			return nil, err
		}
		p.pos = end
		return p.leaf(string(p.src[start:end]))
	case '\\':
		return p.parseEscape()
	case '.':
		// Outside dot-all the translator already wrote '.' as [^\n\r], so a
		// bare '.' only survives under 's', where it matches every character
		// (F&O 3.1 §5.6.2) — it is a wildcard, not a literal '.'.
		p.pos++
		return p.leaf(`(?s:.)`)
	case ')':
		return nil, fmt.Errorf("err:FORX0002: unbalanced ')' in regular expression")
	case '*', '+', '?':
		// A quantifier where an atom is expected has nothing to repeat
		// (re00971's "(?:?=(a+?))").
		return nil, fmt.Errorf("err:FORX0002: nothing to repeat before %q", string(r))
	default:
		p.pos++
		return p.leaf(regexp.QuoteMeta(string(r)))
	}
}

func (p *brParser) parseGroup() (brNode, error) {
	if p.depth++; p.depth > 1000 { // regexp/syntax's own bound
		return nil, fmt.Errorf("err:FORX0002: the regular expression nests too deeply")
	}
	defer func() { p.depth-- }()
	p.pos++ // '('
	idx := 0
	savedCI, savedMulti := p.ci, p.multi
	if p.pos < len(p.src) && p.src[p.pos] == '?' {
		// (?:…) or an inline flag group (?flags:…) — the translator emits
		// (?-i:…) around \p{…} category escapes under the 'i' flag.
		j := p.pos + 1
		neg := false
		for j < len(p.src) && p.src[j] != ':' && p.src[j] != ')' {
			switch p.src[j] {
			case '-':
				neg = true
			case 'i':
				p.ci = !neg
			case 'm':
				p.multi = !neg
			case 's':
				// dot-all was already resolved by the translator
			default:
				return nil, fmt.Errorf("err:FORX0002: unsupported group modifier %q", string(p.src[j]))
			}
			j++
		}
		if j >= len(p.src) || p.src[j] != ':' {
			return nil, fmt.Errorf("err:FORX0002: unsupported group construct")
		}
		p.pos = j + 1
	} else {
		p.ngroup++
		idx = p.ngroup
	}
	body, err := p.parseAlt()
	if err != nil {
		return nil, err
	}
	if p.pos >= len(p.src) || p.src[p.pos] != ')' {
		return nil, fmt.Errorf("err:FORX0002: missing ')' in regular expression")
	}
	p.pos++
	p.ci, p.multi = savedCI, savedMulti
	if idx > 0 {
		p.closed[idx] = true
	}
	return &brGroup{idx: idx, body: body}, nil
}

func (p *brParser) parseEscape() (brNode, error) {
	if p.pos+1 >= len(p.src) {
		return nil, fmt.Errorf("err:FORX0002: trailing backslash in regular expression")
	}
	n := p.src[p.pos+1]
	if n >= '1' && n <= '9' {
		// A back-reference. The digit run is resolved greedily against the
		// groups OPENED so far — "\11" is group 11 when that group's '(' is
		// already behind, else group 1 followed by a literal '1'.
		j := p.pos + 1
		for j < len(p.src) && p.src[j] >= '0' && p.src[j] <= '9' {
			j++
		}
		digits := p.src[p.pos+1 : j]
		p.pos = j
		num, k := 0, 0
		// No pattern has a group whose number has ten digits.
		for n := min(len(digits), 9); n >= 1; n-- {
			v64, err := strconv.ParseInt(string(digits[:n]), 10, 32)
			if err != nil {
				break
			}
			v := int(v64)
			// A further digit joins the reference only if group NN's opening
			// parenthesis precedes it (F&O 3.1 §5.6.1.4); p.ngroup counts
			// the groups opened so far.
			if v >= 1 && v <= p.total && (n == 1 || v <= p.ngroup) {
				num, k = v, n
				break
			}
		}
		if num == 0 {
			return nil, fmt.Errorf("err:FORX0002: back-reference \\%s does not refer to a capturing group", string(digits))
		}
		if !p.closed[num] {
			return nil, fmt.Errorf("err:FORX0002: back-reference \\%d refers to a group that is not yet closed", num)
		}
		ref := &brBackref{n: num, ci: p.ci}
		if k == len(digits) {
			return ref, nil
		}
		seq := &brSeq{items: []brNode{ref}}
		for _, d := range digits[k:] {
			lit, lerr := p.leaf(regexp.QuoteMeta(string(d)))
			if lerr != nil {
				return nil, lerr
			}
			seq.items = append(seq.items, lit)
		}
		return seq, nil
	}
	if n == 'p' || n == 'P' {
		j := p.pos + 2
		if j < len(p.src) && p.src[j] == '{' {
			for j < len(p.src) && p.src[j] != '}' {
				j++
			}
			if j >= len(p.src) {
				return nil, fmt.Errorf("err:FORX0002: unterminated \\%c{", n)
			}
			j++
		} else {
			j++
		}
		src := string(p.src[p.pos:j])
		p.pos = j
		return p.leaf(src)
	}
	src := string(p.src[p.pos : p.pos+2])
	p.pos += 2
	return p.leaf(src)
}

// leaf reads one single-character atom.
func (p *brParser) leaf(src string) (brNode, error) {
	flags := syntax.Perl
	if p.ci {
		flags |= syntax.FoldCase
	}
	re, err := syntax.Parse(src, flags)
	if err != nil {
		return nil, fmt.Errorf("err:FORX0002: invalid regular expression: %v", err)
	}
	set, ok := newRuneSet(re)
	if !ok {
		return nil, fmt.Errorf("err:FORX0002: %q is not a single character", src)
	}
	return &brLeaf{set}, nil
}

// scanClass returns the index just past the character class starting at i.
func scanClass(rs []rune, i int) (int, error) {
	j := i + 1
	if j < len(rs) && rs[j] == '^' {
		j++
	}
	if j < len(rs) && rs[j] == ']' { // a leading ']' is a literal
		j++
	}
	for j < len(rs) {
		switch rs[j] {
		case '\\':
			j += 2
			continue
		case ']':
			return j + 1, nil
		}
		j++
	}
	return 0, fmt.Errorf("err:FORX0002: unterminated character class")
}

// expandRepl expands the Go-style $N / ${N} references in a replacement
// string against one match's capture vector.
func expandRepl(repl, src string, m []int) string {
	var b strings.Builder
	writeRepl(&b, repl, src, m)
	return b.String()
}

// writeRepl is expandRepl into b.
func writeRepl(b *strings.Builder, repl, src string, m []int) {
	for {
		i := strings.IndexByte(repl, '$')
		if i < 0 {
			b.WriteString(repl)
			return
		}
		b.WriteString(repl[:i])
		repl = repl[i+1:]
		if repl != "" && repl[0] == '$' {
			b.WriteByte('$')
			repl = repl[1:]
			continue
		}
		braced := repl != "" && repl[0] == '{'
		if braced {
			repl = repl[1:]
		}
		num, n := 0, 0
		for ; n < len(repl) && repl[n] >= '0' && repl[n] <= '9'; n++ {
			num = min(10*num+int(repl[n]-'0'), 1<<24) // (no pattern has so many groups)
		}
		if n == 0 {
			b.WriteByte('$')
			if braced {
				b.WriteByte('{')
			}
			continue
		}
		repl = repl[n:]
		if braced && repl != "" && repl[0] == '}' {
			repl = repl[1:]
		}
		if 2*num+1 < len(m) && m[2*num] >= 0 {
			b.WriteString(src[m[2*num]:m[2*num+1]])
		}
	}
}

// countCaptureGroups counts the capturing groups in a translated pattern:
// every '(' that is not escaped, not inside a character class, and not
// followed by '?'.
func countCaptureGroups(rs []rune) int {
	n, inClass := 0, false
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case '\\':
			i++
		case '[':
			if !inClass {
				inClass = true
			}
		case ']':
			inClass = false
		case '(':
			if !inClass && !(i+1 < len(rs) && rs[i+1] == '?') {
				n++
			}
		}
	}
	return n
}
