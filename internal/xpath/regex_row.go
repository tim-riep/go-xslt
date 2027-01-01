package xpath

import (
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

// A rowPattern is a regular expression that is a row of character sets, each
// repeated or not: \s+, [^0-9], ^[A-Z]\d+$, (\d+)-(\d+)-(\d+), \s*[,;]\s*. Where every
// repetition ends for certain, because what may follow it has no character in common
// with it, there is one way to match from a place at most, the longest, and a loop
// over the characters finds it: a tenth of the work of the general matcher, which
// keeps a list or a table of the ways there are.
type rowPattern struct {
	items      []rowItem
	groups     [][2]int // of each group, the items it begins and ends before
	begin, end bool     // anchored
}

type rowItem struct {
	set      *runeSet
	min, max int // max < 0: no bound
}

const rowItems = 12

// newRowPattern returns p as a row, nil if it is none or could match "".
func newRowPattern(p *syntax.Regexp) *rowPattern {
	r := &rowPattern{groups: make([][2]int, p.MaxCap())}
	parts := []*syntax.Regexp{p}
	if p.Op == syntax.OpConcat {
		parts = p.Sub
	}
	if parts[0].Op == syntax.OpBeginText {
		r.begin, parts = true, parts[1:]
	}
	if n := len(parts); n > 0 && parts[n-1].Op == syntax.OpEndText {
		r.end, parts = true, parts[:n-1]
	}
	for _, q := range parts {
		if !r.add(q) {
			return nil
		}
	}
	size := 0
	for i := range r.items {
		it := &r.items[i]
		size += it.min
		if it.min == it.max {
			continue
		}
		for j := i + 1; j < len(r.items); j++ {
			if it.set.meets(r.items[j].set) {
				return nil
			}
			if r.items[j].min > 0 {
				break
			}
		}
	}
	if size == 0 {
		return nil
	}
	return r
}

func (r *rowPattern) add(q *syntax.Regexp) bool {
	it := rowItem{min: 1, max: 1}
	switch q.Op {
	case syntax.OpConcat:
		for _, s := range q.Sub {
			if !r.add(s) {
				return false
			}
		}
		return true
	case syntax.OpCapture:
		at := len(r.items)
		ok := r.add(q.Sub[0])
		r.groups[q.Cap-1] = [2]int{at, len(r.items)}
		return ok
	case syntax.OpLiteral:
		if len(r.items)+len(q.Rune) > rowItems {
			return false
		}
		for i := range q.Rune {
			set, _ := newRuneSet(&syntax.Regexp{Op: syntax.OpLiteral, Flags: q.Flags, Rune: q.Rune[i : i+1]})
			r.items = append(r.items, rowItem{set, 1, 1})
		}
		return true
	case syntax.OpStar:
		it.min, it.max = 0, -1
	case syntax.OpPlus:
		it.max = -1
	case syntax.OpQuest:
		it.min = 0
	case syntax.OpRepeat:
		it.min, it.max = q.Min, q.Max
	case syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
	default:
		return false
	}
	of := q
	if len(q.Sub) > 0 {
		if of = q.Sub[0]; q.Flags&syntax.NonGreedy != 0 {
			return false
		}
	}
	switch of.Op {
	case syntax.OpLiteral, syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
	default:
		return false
	}
	var ok bool
	if it.set, ok = newRuneSet(of); !ok || len(r.items) >= rowItems {
		return false
	}
	r.items = append(r.items, it)
	return true
}

// meets reports whether s and t have a character in common.
func (s *runeSet) meets(t *runeSet) bool {
	for i, j := 0, 0; i < len(s.ranges) && j < len(t.ranges); {
		switch {
		case s.ranges[i+1] < t.ranges[j]:
			i += 2
		case t.ranges[j+1] < s.ranges[i]:
			j += 2
		default:
			return true
		}
	}
	return false
}

// rowMatch holds where the items of a match begin, and behind them its end.
type rowMatch [rowItems + 1]int

// find looks for the first match in s that begins at from or behind it. work is what
// it may still look at: beyond it (a pattern like \d+x on many digits after others)
// known is false, and the general matcher, which is linear, has to answer.
func (r *rowPattern) find(s string, from int, m *rowMatch, work *int) (found, known bool) {
	first := &r.items[0]
	for p := from; p < len(s); {
		if r.begin && p > 0 {
			return false, true
		}
		if first.min > 0 && !r.begin { // on to a character it may begin with
			for p < len(s) {
				if c := s[p]; c < utf8.RuneSelf {
					if first.set.ascii[c>>6]&(1<<(c&63)) != 0 {
						break
					}
					p++
					continue
				}
				c, n := utf8.DecodeRuneInString(s[p:])
				if first.set.has(c) {
					break
				}
				p += n
			}
			if p == len(s) {
				return false, true
			}
		}
		pos, i := p, 0
		for ; i < len(r.items); i++ {
			it := &r.items[i]
			m[i] = pos
			k := 0
			for k != it.max && pos < len(s) {
				if c := s[pos]; c < utf8.RuneSelf {
					if it.set.ascii[c>>6]&(1<<(c&63)) == 0 {
						break
					}
					pos++
				} else {
					c, n := utf8.DecodeRuneInString(s[pos:])
					if !it.set.has(c) {
						break
					}
					pos += n
				}
				k++
			}
			if k < it.min {
				break
			}
		}
		if i == len(r.items) && (!r.end || pos == len(s)) {
			m[i] = pos
			return true, true
		}
		if *work -= pos - p + 1; *work < 0 {
			return false, false
		}
		if i == len(r.items) {
			m[i] = pos
		}
		if first.max < 0 && i > 0 && m[1] > p {
			p = m[1] // a later start in the same run comes to the same place behind it
			continue
		}
		_, n := utf8.DecodeRuneInString(s[p:])
		p += n
	}
	return false, true
}

// rowWork is what find may look at for a text of n bytes, all calls together.
func rowWork(n int) int { return 8*n + 256 }

func (r *rowPattern) match(s string) (found, known bool) {
	var m rowMatch
	work := rowWork(len(s))
	return r.find(s, 0, &m, &work)
}

// all is Regex.FindAll.
func (r *rowPattern) all(s string) (out [][]int, known bool) {
	var m rowMatch
	var few [48]int
	flat := few[:0]
	work := rowWork(len(s))
	for p := 0; ; {
		found, known := r.find(s, p, &m, &work)
		if !known {
			return nil, false
		}
		if !found {
			break
		}
		p = m[len(r.items)]
		flat = append(flat, m[0], p)
		for _, g := range r.groups {
			flat = append(flat, m[g[0]], m[g[1]])
		}
	}
	if len(flat) == 0 {
		return nil, true
	}
	at := make([]int, len(flat)) // in one piece
	copy(at, flat)
	k := 2 * (len(r.groups) + 1)
	out = make([][]int, len(at)/k)
	for i := range out {
		out[i] = at[i*k : (i+1)*k : (i+1)*k]
	}
	return out, true
}

// replace is Regex.replaceAll.
func (r *rowPattern) replace(s, repl string) (string, bool) {
	var m rowMatch
	work := rowWork(len(s))
	found, known := r.find(s, 0, &m, &work)
	if !found {
		return s, known
	}
	plain := !strings.Contains(repl, "$")
	var groups []int
	var b strings.Builder
	b.Grow(len(s) + len(repl))
	prev := 0
	for found {
		b.WriteString(s[prev:m[0]])
		prev = m[len(r.items)]
		if plain {
			b.WriteString(repl)
		} else {
			groups = append(groups[:0], m[0], prev)
			for _, g := range r.groups {
				groups = append(groups, m[g[0]], m[g[1]])
			}
			writeRepl(&b, repl, s, groups)
		}
		if found, known = r.find(s, prev, &m, &work); !known {
			return "", false
		}
	}
	b.WriteString(s[prev:])
	return b.String(), true
}

// tokens is the parts of s between the matches as the value of fn:tokenize; nil if
// the general matcher has to give them.
func (r *rowPattern) tokens(s string) Object {
	var m rowMatch
	var few [16][2]int
	at := few[:0]
	work := rowWork(len(s))
	for p := 0; ; {
		found, known := r.find(s, p, &m, &work)
		if !known {
			return nil
		}
		if !found {
			break
		}
		p = m[len(r.items)]
		at = append(at, [2]int{m[0], p})
	}
	items := make([]Item, len(at)+1)
	var atoms stringAtoms
	prev := 0
	for i, a := range at {
		items[i] = atoms.of(s[prev:a[0]], len(items)-i)
		prev = a[1]
	}
	items[len(at)] = atoms.of(s[prev:], 1)
	return stringItems(items)
}
