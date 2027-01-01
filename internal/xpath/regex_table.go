package xpath

import (
	"regexp/syntax"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// setPattern is a pattern that is one set of characters, or one with "+" behind it
// ("\s+", "[^0-9]"): its matches are found by a look at each character.
type setPattern struct {
	set  *runeSet
	plus bool
}

func findSetPattern(p *syntax.Regexp) *setPattern {
	o := &setPattern{}
	if p.Op == syntax.OpPlus && p.Flags&syntax.NonGreedy == 0 {
		o.plus, p = true, p.Sub[0]
	}
	switch p.Op {
	case syntax.OpCharClass, syntax.OpLiteral, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		if set, ok := newRuneSet(p); ok {
			o.set = set
			return o
		}
	}
	return nil
}

// next returns the first match in s from pos on, -1 for none.
func (o *setPattern) next(s string, pos int) (from, to int) {
	for ; pos < len(s); pos++ {
		n := 1
		if b := s[pos]; b < utf8.RuneSelf {
			if o.set.ascii[b>>6]&(1<<(b&63)) == 0 {
				continue
			}
		} else if n = o.set.step(s, pos); n == 0 {
			_, n = utf8.DecodeRuneInString(s[pos:])
			pos += n - 1
			continue
		}
		to = pos + n
		for o.plus {
			if n = o.set.step(s, to); n == 0 {
				break
			}
			to += n
		}
		return pos, to
	}
	return -1, -1
}

func (o *setPattern) split(s string) []string {
	n := 1
	for from, to := o.next(s, 0); from >= 0; from, to = o.next(s, to) {
		n++
	}
	out, prev := make([]string, 0, n), 0
	for from, to := o.next(s, 0); from >= 0; from, to = o.next(s, to) {
		out, prev = append(out, s[prev:from]), to
	}
	return append(out, s[prev:])
}

func (o *setPattern) replaceAll(s, repl string) string {
	from, to := o.next(s, 0)
	if from < 0 {
		return s
	}
	refs := strings.Contains(repl, "$")
	var b strings.Builder
	b.Grow(len(s))
	prev := 0
	for ; from >= 0; from, to = o.next(s, to) {
		b.WriteString(s[prev:from])
		if refs {
			b.WriteString(expandRepl(repl, s, []int{from, to}))
		} else {
			b.WriteString(repl)
		}
		prev = to
	}
	b.WriteString(s[prev:])
	return b.String()
}

// searchTable answers whether a string holds a match, from the table of states
// of the pattern with anything before and behind it (see FacetPattern).
type searchTable struct {
	src  string // the translated pattern, "" where no table can be made
	uses atomic.Int32
	dfa  atomic.Pointer[patternDFA]
}

func (t *searchTable) match(s string) (ok, known bool) {
	if d := t.dfa.Load(); d != nil {
		return d.match(s)
	}
	if t.src != "" && t.uses.Load() < patternWarm && t.uses.Add(1) == patternWarm {
		d := &patternDFA{}
		if bt, err := compileBackref(wholePattern(t.src), ""); err == nil {
			d = newPatternDFA(bt)
		}
		d.findDone()
		t.dfa.Store(d)
	}
	return false, false
}

// findDone finds the state in which everything that may follow matches.
func (d *patternDFA) findDone() {
	for s := 1; s < len(d.accept); s++ {
		done := d.accept[s]
		for c := 0; done && c < d.classes; c++ {
			done = int(d.next[s*d.classes+c]) == s
		}
		if done {
			d.done = s
			return
		}
	}
}

// wholePattern turns a pattern to be searched for into one for the whole
// string. An anchor anywhere else leaves it without a table (newPatternDFA).
func wholePattern(p string) string {
	const any = `[\x00-\x{10FFFF}]*`
	before, behind := any, any
	if !topLevelBar(p) {
		if q, ok := strings.CutPrefix(p, "^"); ok && !quantified(q) {
			p, before = q, ""
		}
		if q, ok := strings.CutSuffix(p, "$"); ok && (len(q)-len(strings.TrimRight(q, `\`)))%2 == 0 {
			p, behind = q, ""
		}
	}
	return before + "(?:" + p + ")" + behind
}

func quantified(rest string) bool {
	return rest != "" && strings.IndexByte("*+?{", rest[0]) >= 0
}

func topLevelBar(p string) bool {
	depth, inClass := 0, false
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '\\':
			i++
		case inClass:
			inClass = c != ']'
		case c == '[':
			inClass = true
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == '|' && depth == 0:
			return true
		}
	}
	return false
}

// regexMemo holds the regular expressions a run used last, in front of the
// cache all runs share.
type regexMemo struct {
	keys [4]regexKey
	vals [4]regexResult
	next uint8
}

func (c *Context) regex(k regexKey) regexResult {
	if c == nil || c.ArgStack == nil {
		return compileRegexCached(k.pattern, k.flags, k.strictBraces, k.allowBackref, k.grammar)
	}
	m := c.ArgStack.regs
	if m == nil {
		m = &regexMemo{}
		c.ArgStack.regs = m
	}
	for i := range m.keys {
		if m.keys[i].pattern == k.pattern && m.keys[i] == k && m.vals[i].empty != nil {
			return m.vals[i]
		}
	}
	r := compileRegexCached(k.pattern, k.flags, k.strictBraces, k.allowBackref, k.grammar)
	m.keys[m.next], m.vals[m.next] = k, r
	m.next = (m.next + 1) & 3
	return r
}
