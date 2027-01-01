package xpath

import (
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// FacetPattern is the compiled value of a pattern facet of XML Schema: it matches a
// value as a whole.
//
// The value is first matched by RE2 (or the backtracker, for a repetition RE2
// does not count). A pattern in frequent use gets a table of states, one step
// per character and no other work, unless it needs too many of them.
type FacetPattern struct {
	re   *Regex
	src  string // translated
	pat  string // as CompileFacetPattern got it
	uses atomic.Int32
	dfa  atomic.Pointer[patternDFA]
}

// patternWarm is the number of matches after which the table is made: the table
// saves nine tenths of a match, and making it costs what fifty to five hundred
// matches do.
const patternWarm = 512

// CompileFacetPattern compiles a pattern facet, in which "^" and "$" have been
// escaped (they are ordinary characters in XML Schema).
func CompileFacetPattern(pattern string) (*FacetPattern, error) {
	k := regexKey{pattern: pattern, flags: "facet"}
	if v, ok := patternCache.Load(k); ok {
		return v.(*FacetPattern), nil
	}
	src, _, err := xsdRegexToGo(pattern, false, false, false, false)
	if err != nil {
		return nil, err
	}
	p := &FacetPattern{src: src, pat: pattern}
	if re, err := regexp.Compile(`\A(?:` + src + `)\z`); err == nil {
		p.re = &Regex{re: re}
	} else if !beyondRE2(err) {
		return nil, err
	} else if p.re, err = backrefRegex("^(?:"+src+")$", ""); err != nil {
		return nil, err
	}
	if patternCount.Add(1) > regexCacheMax {
		patternCache.Clear()
		patternCount.Store(1)
	}
	patternCache.Store(k, p)
	return p, nil
}

// Pattern is the pattern as a schema has it (a "^" or "$" written with a backslash
// comes without).
func (p *FacetPattern) Pattern() string {
	return strings.NewReplacer(`\\`, `\\`, `\^`, `^`, `\$`, `$`).Replace(p.pat)
}

var (
	patternCache sync.Map // regexKey -> *FacetPattern
	patternCount atomic.Int64
)

// Match reports whether the whole of v matches.
func (p *FacetPattern) Match(v string) (bool, error) {
	if d := p.dfa.Load(); d != nil {
		if ok, known := d.match(v); known {
			return ok, nil
		}
	} else if p.uses.Load() < patternWarm && p.uses.Add(1) == patternWarm {
		d := &patternDFA{}
		if bt, err := compileBackref(p.src, ""); err == nil {
			d = newPatternDFA(bt)
		}
		p.dfa.Store(d)
	}
	return p.re.MatchString(v)
}

// patternDFA is a pattern as a table: next[state*classes+class] is the state
// after a character of the class, 0 the state in which nothing matches any more.
// One without a table knows no answer.
type patternDFA struct {
	classes int
	next    []uint16
	accept  []bool
	ascii   [utf8.RuneSelf]uint8
	from    []rune // the first characters of the ranges from 0x80 on
	class   []uint8
	done    int // a state nothing leaves, 0 for none (findDone)
}

const (
	maxDFAStates = 1000
	maxDFAWork   = 200_000 // places in the program looked at while making it
)

func (d *patternDFA) match(v string) (ok, known bool) {
	if d.next == nil {
		return false, false
	}
	s := 1
	for i := 0; i < len(v); {
		var c uint8
		if b := v[i]; b < utf8.RuneSelf {
			c = d.ascii[b]
			i++
		} else {
			r, n := utf8.DecodeRuneInString(v[i:])
			i += n
			lo, hi := 0, len(d.from) // the last range that begins at or before r
			for lo < hi {
				if m := int(uint(lo+hi) >> 1); d.from[m] <= r {
					lo = m + 1
				} else {
					hi = m
				}
			}
			c = d.class[lo-1]
		}
		if s = int(d.next[s*d.classes+int(c)]); s == 0 || s == d.done {
			return s != 0, true
		}
	}
	return d.accept[s], true
}

// newPatternDFA makes the table of bt's program, or one without an answer where
// that takes too much or the program is no plain one.
func newPatternDFA(bt *backtracker) *patternDFA {
	none := &patternDFA{}
	if !bt.plain {
		return none
	}
	// The classes: characters no set of the program tells apart.
	var sets []*runeSet
	at := make([]int, len(bt.prog)) // of an instruction, its set
	base := make([]int, len(bt.prog)+1)
	for pc := range bt.prog {
		i := &bt.prog[pc]
		places := 1
		switch i.op {
		case btSet, btRun:
			at[pc] = slices.IndexFunc(sets, func(s *runeSet) bool { return slices.Equal(s.ranges, i.set.ranges) })
			if at[pc] < 0 {
				at[pc] = len(sets)
				if sets = append(sets, i.set); len(sets) > 64 {
					return none
				}
			}
			if i.op == btRun {
				places = int(max(i.min, i.max)) + 1 // one for each number of characters
			}
		case btBegin, btEnd, btBackref, btInit, btLoop, btAgain:
			return none
		}
		if base[pc+1] = base[pc] + places; base[pc+1] > maxDFAWork {
			return none
		}
	}
	bounds := []rune{0}
	for _, s := range sets {
		for i, r := range s.ranges {
			if r += rune(i & 1); r <= unicode.MaxRune {
				bounds = append(bounds, r)
			}
		}
	}
	for r := rune(1); r <= utf8.RuneSelf; r++ {
		bounds = append(bounds, r)
	}
	slices.Sort(bounds)
	bounds = slices.Compact(bounds)
	d := &patternDFA{}
	var members []uint64 // of a class, the sets that hold it
	for _, r := range bounds {
		var in uint64
		for i, s := range sets {
			if s.has(r) {
				in |= 1 << i
			}
		}
		c := slices.Index(members, in)
		if c < 0 {
			if c = len(members); c > 255 {
				return none
			}
			members = append(members, in)
		}
		if r < utf8.RuneSelf {
			d.ascii[r] = uint8(c)
		} else if n := len(d.class); n == 0 || d.class[n-1] != uint8(c) {
			d.from = append(d.from, r)
			d.class = append(d.class, uint8(c))
		}
	}
	d.classes = len(members)

	// The states: sets of places in the program from which a character is read,
	// place being base[pc] plus, in a run, the characters it has taken.
	type place struct{ pc, taken int32 }
	work := 0
	mark := make([]int32, base[len(bt.prog)])
	gen := int32(0)
	var state []place
	accepting := false
	var reach func(pc, taken int32)
	reach = func(pc, taken int32) {
		for {
			if m := &mark[base[pc]+int(taken)]; *m == gen {
				return
			} else {
				*m = gen
			}
			work++
			i := &bt.prog[pc]
			switch i.op {
			case btMatch:
				accepting = true
				return
			case btSet:
				state = append(state, place{pc, 0})
				return
			case btRun:
				if i.max < 0 || taken < i.max {
					state = append(state, place{pc, taken})
				}
				if taken < i.min {
					return
				}
				pc++
			case btAlt:
				reach(pc+1, 0)
				pc = i.x
			case btJump:
				pc = i.x
			default: // a group: which one is not asked
				pc++
			}
			taken = 0
		}
	}
	known := map[string]uint16{}
	places := [][]place{nil}
	d.next, d.accept = make([]uint16, d.classes), []bool{false}
	var key strings.Builder
	// add files the state gathered and returns its number, 0 for too many.
	add := func() uint16 {
		if len(state) == 0 && !accepting {
			return 0
		}
		slices.SortFunc(state, func(a, b place) int {
			return base[a.pc] + int(a.taken) - base[b.pc] - int(b.taken)
		})
		key.Reset()
		key.WriteByte(byte(len(state)))
		if accepting {
			key.WriteByte(1)
		}
		for _, p := range state {
			n := base[p.pc] + int(p.taken)
			key.Write([]byte{byte(n), byte(n >> 8), byte(n >> 16)})
		}
		n, ok := known[key.String()]
		if !ok {
			n = uint16(len(places))
			known[key.String()] = n
			places = append(places, slices.Clone(state))
			d.accept = append(d.accept, accepting)
			d.next = append(d.next, make([]uint16, d.classes)...)
		}
		return n
	}
	gen++
	reach(0, 0)
	add()
	for s := 1; s < len(places); s++ {
		for c, in := range members {
			gen++
			state, accepting = state[:0], false
			work += len(places[s])
			for _, p := range places[s] {
				if in&(1<<at[p.pc]) == 0 {
					continue
				}
				if i := &bt.prog[p.pc]; i.op == btSet {
					reach(p.pc+1, 0)
				} else if i.max < 0 {
					reach(p.pc, min(p.taken+1, i.min))
				} else {
					reach(p.pc, p.taken+1)
				}
			}
			d.next[s*d.classes+c] = add()
			if len(places) > maxDFAStates || work > maxDFAWork {
				return none
			}
		}
	}
	if len(places) == 1 {
		// Nothing matches; state 1 is asked for all the same.
		d.accept = append(d.accept, false)
		d.next = append(d.next, make([]uint16, d.classes)...)
	}
	return d
}
