package xpath

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Regex is a compiled regular expression of the XPath functions: an RE2
// program, or for what RE2 cannot say a backtracker.
type Regex struct {
	re *regexp.Regexp
	bt *backtracker // nil unless re is
	// lineEnds is the backtracker of a pattern with an anchor under the "m"
	// flag, made when first needed; nil for any other. F&O 3.1 §5.6.2 lets
	// neither "^" nor "$" match behind a newline that ends the string, RE2
	// lets both. Only a match that reaches the end of such a string can have
	// used one of them there; it is looked for again.
	lineEnds func() *backtracker
	// text is what the pattern matches if that is one string and nothing else, as in
	// replace($s, '_', '-') or tokenize($s, ','); "" for any other.
	text string
	one  *setPattern  // nil for a pattern that is more than a set of characters
	any  *searchTable // for MatchString, nil where RE2 may answer wrongly
	// row is the pattern as a row of sets of characters, if it is one.
	row *rowPattern
}

// findText sets text. (LiteralPrefix would not do: "^b$" is complete to it.)
func (r *Regex) findText() {
	p, err := syntax.Parse(r.re.String(), syntax.Perl)
	if err != nil || r.lineEnds != nil {
		return
	}
	if p.Op == syntax.OpLiteral && p.Flags&syntax.FoldCase == 0 {
		if t := string(p.Rune); !strings.ContainsRune(t, utf8.RuneError) {
			r.text = t
			return
		}
	} else {
		r.one = findSetPattern(p)
	}
	r.row = newRowPattern(p)
}

// backrefRegex compiles a translated pattern that RE2 does not take.
func backrefRegex(pattern, goFlags string) (*Regex, error) {
	bt, err := compileBackref(pattern, goFlags)
	if err != nil {
		return nil, err
	}
	return &Regex{bt: bt}, nil
}

// hasAnchor reports whether a translated pattern holds a "^" or "$" outside a
// class expression.
func hasAnchor(p string) bool {
	inClass := false
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '^', '$':
			if !inClass {
				return true
			}
		}
	}
	return false
}

// strict returns the backtracker if s is one for which RE2 may answer wrongly.
func (r *Regex) strict(s string) *backtracker {
	if r.lineEnds == nil || !strings.HasSuffix(s, "\n") {
		return nil
	}
	return r.lineEnds()
}

// NumSubexp is the number of capturing groups.
func (r *Regex) NumSubexp() int {
	if r.re != nil {
		return r.re.NumSubexp()
	}
	return r.bt.ngroup
}

// MatchString reports whether s holds a match.
func (r *Regex) MatchString(s string) (bool, error) {
	if r.text != "" {
		return strings.Contains(s, r.text), nil
	}
	if r.one != nil {
		from, _ := r.one.next(s, 0)
		return from >= 0, nil
	}
	if r.row != nil {
		if found, known := r.row.match(s); known {
			return found, nil
		}
	}
	if r.re == nil {
		m, err := r.bt.find(s, 0, 1)
		return len(m) > 0, err
	}
	if r.any != nil {
		if ok, known := r.any.match(s); known {
			return ok, nil
		}
	}
	bt := r.strict(s)
	if bt == nil {
		return r.re.MatchString(s), nil
	}
	loc := r.re.FindStringIndex(s)
	if loc == nil || loc[1] < len(s) {
		return loc != nil, nil
	}
	m, err := bt.find(s, loc[0], 1)
	return len(m) > 0, err
}

// FindAll returns the matches in s, each with the byte offsets of the whole and
// of every group (-1 for one that took no part).
func (r *Regex) FindAll(s string) ([][]int, error) {
	if r.re == nil {
		return r.bt.find(s, 0, -1)
	}
	if r.row != nil {
		if m, known := r.row.all(s); known {
			return m, nil
		}
	}
	m := r.re.FindAllStringSubmatchIndex(s, -1)
	last := len(m) - 1
	if last < 0 || m[last][1] < len(s) {
		return m, nil
	}
	bt := r.strict(s)
	if bt == nil {
		return m, nil
	}
	tail, err := bt.find(s, m[last][0], -1)
	return append(m[:last], tail...), err
}

// Split returns the parts of s between the matches, none of them empty.
func (r *Regex) Split(s string) ([]string, error) {
	if r.text != "" {
		return strings.Split(s, r.text), nil
	}
	if r.one != nil {
		return r.one.split(s), nil
	}
	if r.re != nil && r.strict(s) == nil {
		return r.re.Split(s, -1), nil
	}
	ms, err := r.FindAll(s)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ms)+1)
	prev := 0
	for _, m := range ms {
		out = append(out, s[prev:m[0]])
		prev = m[1]
	}
	return append(out, s[prev:]), nil
}

// replaceAll replaces the matches in s by repl, written as RE2 wants it.
func (r *Regex) replaceAll(s, repl string) (string, error) {
	// No result is longer than this: one that may be too long is put together
	// below, where the length is looked at.
	most := float64(len(s))*float64(1+strings.Count(repl, "$")) + float64(len(s)+1)*float64(len(repl))
	if most > float64(xmltree.MaxString) {
		return r.replaceFound(s, repl)
	}
	if r.text != "" {
		if strings.Contains(repl, "$") {
			repl = expandRepl(repl, r.text, []int{0, len(r.text)})
		}
		return strings.ReplaceAll(s, r.text, repl), nil
	}
	if r.one != nil {
		return r.one.replaceAll(s, repl), nil
	}
	if r.row != nil {
		if out, known := r.row.replace(s, repl); known {
			return out, nil
		}
	}
	if r.re != nil && r.strict(s) == nil {
		return r.re.ReplaceAllString(s, repl), nil
	}
	return r.replaceFound(s, repl)
}

// replaceFound is replaceAll by the list of the matches.
func (r *Regex) replaceFound(s, repl string) (string, error) {
	ms, err := r.FindAll(s)
	if err != nil {
		return "", err
	}
	if len(ms) == 0 {
		return s, nil
	}
	var b strings.Builder
	prev, refs := 0, strings.Count(repl, "$")
	for _, m := range ms {
		growString(&b, m[0]-prev+len(repl)+refs*(m[1]-m[0]))
		b.WriteString(s[prev:m[0]])
		writeRepl(&b, repl, s, m)
		prev = m[1]
	}
	b.WriteString(s[prev:])
	return b.String(), nil
}

// ---- the sets of characters ------------------------------------------------

// runeSet is a set of characters: a bit for each below 0x80, sorted ranges.
type runeSet struct {
	ascii  [2]uint64
	ranges []rune // pairs
}

func newRuneSet(re *syntax.Regexp) (*runeSet, bool) {
	for re.Op == syntax.OpCapture || re.Op == syntax.OpConcat && len(re.Sub) == 1 {
		re = re.Sub[0]
	}
	s := &runeSet{}
	switch re.Op {
	case syntax.OpAnyChar:
		s.ranges = []rune{0, unicode.MaxRune}
	case syntax.OpAnyCharNotNL:
		s.ranges = []rune{0, '\n' - 1, '\n' + 1, unicode.MaxRune}
	case syntax.OpNoMatch:
	case syntax.OpCharClass:
		s.ranges = re.Rune
	case syntax.OpLiteral:
		if len(re.Rune) != 1 {
			return nil, false
		}
		set := [][2]rune{{re.Rune[0], re.Rune[0]}}
		if re.Flags&syntax.FoldCase != 0 {
			for x := unicode.SimpleFold(re.Rune[0]); x != re.Rune[0]; x = unicode.SimpleFold(x) {
				set = append(set, [2]rune{x, x})
			}
		}
		for _, r := range mergeRanges(set) {
			s.ranges = append(s.ranges, r[0], r[1])
		}
	default:
		return nil, false
	}
	for i := 0; i < len(s.ranges); i += 2 {
		for r := s.ranges[i]; r <= s.ranges[i+1] && r < utf8.RuneSelf; r++ {
			s.ascii[r>>6] |= 1 << (r & 63)
		}
	}
	return s, true
}

func (s *runeSet) has(r rune) bool {
	if r < utf8.RuneSelf {
		return s.ascii[r>>6]&(1<<(r&63)) != 0
	}
	lo, hi := 0, len(s.ranges)/2
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if s.ranges[2*m+1] < r {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo < len(s.ranges)/2 && s.ranges[2*lo] <= r
}

// step returns the length of the character at s[pos:] if it is in the set,
// else 0.
func (s *runeSet) step(in string, pos int) int {
	if pos >= len(in) {
		return 0
	}
	r, n := rune(in[pos]), 1
	if r >= utf8.RuneSelf {
		r, n = utf8.DecodeRuneInString(in[pos:])
	}
	if s.has(r) {
		return n
	}
	return 0
}

// ---- the program -----------------------------------------------------------

type btOp uint8

const (
	btSet     btOp = iota // one character of set
	btRun                 // min to max characters of set
	btAlt                 // go on here, else at x; the other way round if not greedy
	btJump                // go on at x
	btOpen                // group n begins
	btClose               // group n ends
	btBackref             // what group n matched
	btBegin               // ^
	btEnd                 // $
	btInit                // loop n: no iteration yet
	btLoop                // loop n: another iteration, at the next instruction, or on at x
	btAgain               // loop n: an iteration ends; back to its btLoop at x
	btMatch
)

type btIns struct {
	op       btOp
	greedy   bool
	ci       bool
	n        int32
	x        int32
	min, max int32 // max < 0: no bound
	set      *runeSet
}

// backtracker runs a program with a stack of its own: a long text cannot make
// the goroutine's stack grow.
type backtracker struct {
	prog   []btIns
	ngroup int
	loops  int
	multi  bool
	// plain: no back-reference, and counted repetitions written out, so whether a match goes on
	// from a place in the program and the text depends on the two alone, and
	// one that was tried need not be tried again. That also ends a loop whose
	// iterations take nothing.
	plain bool
}

func newBacktracker(root brNode, ngroup int, multi bool) *backtracker {
	b := &backtracker{ngroup: ngroup, multi: multi, plain: plainSize(root) <= maxPlain}
	b.add(root)
	b.emit(btIns{op: btMatch})
	return b
}

// maxPlain bounds the instructions of a plain program.
const maxPlain = 20_000

// plainSize is about the number of instructions n takes in a plain program,
// where counted repetitions are written out, and more than maxPlain for one
// that is to have none.
func plainSize(n brNode) int {
	size := 2
	switch v := n.(type) {
	case *brSeq:
		for _, x := range v.items {
			size = min(size+plainSize(x), maxPlain+1)
		}
	case *brAlt:
		for _, x := range v.alts {
			size = min(size+2+plainSize(x), maxPlain+1)
		}
	case *brGroup:
		size += plainSize(v.body)
	case *brRepeat:
		if _, run := theOne(v.item).(*brLeaf); !run {
			times := max(v.min, v.max, 1)
			if times > maxPlain {
				return maxPlain + 1
			}
			size += times * (2 + plainSize(v.item))
		}
	case *brBackref:
		return maxPlain + 1
	}
	return min(size, maxPlain+1)
}

// theOne takes away what groups nothing.
func theOne(n brNode) brNode {
	for {
		if g, ok := n.(*brGroup); ok && g.idx == 0 {
			n = g.body
		} else if s, ok := n.(*brSeq); ok && len(s.items) == 1 {
			n = s.items[0]
		} else {
			return n
		}
	}
}

func (b *backtracker) emit(i btIns) int {
	b.prog = append(b.prog, i)
	return len(b.prog) - 1
}

func (b *backtracker) here() int32 { return int32(len(b.prog)) }

func (b *backtracker) add(n brNode) {
	switch v := n.(type) {
	case *brSeq:
		for _, x := range v.items {
			b.add(x)
		}
	case *brAlt:
		var ends []int
		for i, x := range v.alts {
			if i == len(v.alts)-1 {
				b.add(x)
				break
			}
			alt := b.emit(btIns{op: btAlt, greedy: true})
			b.add(x)
			ends = append(ends, b.emit(btIns{op: btJump}))
			b.prog[alt].x = b.here()
		}
		for _, e := range ends {
			b.prog[e].x = b.here()
		}
	case *brGroup:
		if v.idx > 0 {
			b.emit(btIns{op: btOpen, n: int32(v.idx)})
		}
		b.add(v.body)
		if v.idx > 0 {
			b.emit(btIns{op: btClose, n: int32(v.idx)})
		}
	case *brLeaf:
		b.emit(btIns{op: btSet, set: v.set})
	case *brAnchor:
		if v.end {
			b.emit(btIns{op: btEnd})
		} else {
			b.emit(btIns{op: btBegin})
		}
	case *brBackref:
		b.emit(btIns{op: btBackref, n: int32(v.n), ci: v.ci})
	case *brRepeat:
		b.addRepeat(v)
	}
}

func (b *backtracker) addRepeat(v *brRepeat) {
	min, max := int32(v.min), int32(v.max)
	item := theOne(v.item)
	if l, ok := item.(*brLeaf); ok {
		b.emit(btIns{op: btRun, set: l.set, min: min, max: max, greedy: v.greedy})
		return
	}
	opt := btIns{op: btAlt, greedy: v.greedy}
	switch {
	case min == 1 && max == 1:
		b.add(item)
		return
	case min == 0 && max == 1:
		alt := b.emit(opt)
		b.add(item)
		b.prog[alt].x = b.here()
		return
	case b.plain:
		// As in RE2: x{2,4} is xx(x(x)?)?, x{2,} is xx+ and x* is (x+)?.
		for range min - 1 {
			b.add(item)
		}
		if max >= 0 {
			if min > 0 {
				b.add(item)
			}
			var alts []int
			for range max - min {
				alts = append(alts, b.emit(opt))
				b.add(item)
			}
			for _, a := range alts {
				b.prog[a].x = b.here()
			}
			return
		}
		skip := -1
		if min == 0 {
			skip = b.emit(opt)
		}
		loop := b.here()
		b.add(item)
		opt.x = b.here() + 2
		b.emit(opt)
		b.emit(btIns{op: btJump, x: loop})
		if skip >= 0 {
			b.prog[skip].x = b.here()
		}
		return
	}
	n := int32(b.loops)
	b.loops++
	b.emit(btIns{op: btInit, n: n})
	loop := b.emit(btIns{op: btLoop, n: n, min: min, max: max, greedy: v.greedy})
	b.add(item)
	b.emit(btIns{op: btAgain, n: n, x: int32(loop)})
	b.prog[loop].x = b.here()
}

// ---- the machine -----------------------------------------------------------

// btUndo is an entry of the machine's stack: a place to go on from (pc >= 0),
// or a value to put back on the way there.
type btUndo struct {
	pc, n int32
	a, b  int
}

const (
	undoGroup = -1 - iota // group n was a to b
	undoOpen              // group n began at a
	undoLoop              // loop n had a iterations, the last from b
	undoRun               // a greedy run of instruction n, from a (its least end) to b
	undoMore              // a reluctant run of instruction n, which has b characters up to a
)

const (
	maxBacktrackSteps = 1 << 28
	maxBacktrackStack = 1 << 23
)

var errBacktrack = errors.New("err:XPDY0130: matching the regular expression takes more steps than this processor allows")

type btRunState struct {
	*backtracker
	in    string
	caps  []int
	open  []int
	count []int
	from  []int
	stack []btUndo
	seen  []uint64 // plain: the pairs of program and text tried
	base  int      // where in the text seen begins
	far   int      // and the last place in it that is set
	steps int
}

// find returns up to n (all if n < 0) matches from the byte offset at on.
func (b *backtracker) find(in string, at, n int) ([][]int, error) {
	m := &btRunState{
		backtracker: b, in: in, base: at,
		caps: make([]int, 2*(b.ngroup+1)), open: make([]int, b.ngroup+1),
		count: make([]int, b.loops), from: make([]int, b.loops),
	}
	if size := len(b.prog) * (len(in) - at + 1); b.plain && size < 1<<30 {
		m.seen = make([]uint64, size/64+1)
	}
	var out [][]int
	end := -1 // of the match before
	for pos := at; pos <= len(in) && (n < 0 || len(out) < n); {
		to, err := m.run(pos)
		if err != nil {
			return nil, err
		}
		if to >= 0 && (to > pos || pos != end) {
			c := append([]int(nil), m.caps...)
			c[0], c[1] = pos, to
			out = append(out, c)
			end = to
			if m.seen != nil { // the places of the match are to be tried again
				from, far := (pos-at)*len(b.prog), (m.far+1-at)*len(b.prog)-1
				clear(m.seen[from>>6 : far>>6+1])
			}
			m.far = to
		}
		if to > pos {
			pos = to
		} else if pos < len(in) {
			_, w := utf8.DecodeRuneInString(in[pos:])
			pos += w
		} else {
			break
		}
	}
	return out, nil
}

// run looks for a match that begins at pos and returns its end, or -1.
func (m *btRunState) run(pos int) (int, error) {
	for i := range m.caps {
		m.caps[i] = -1
	}
	m.stack = m.stack[:0]
	in, pc := m.in, int32(0)
	for {
		if m.steps++; m.steps > maxBacktrackSteps || len(m.stack) > maxBacktrackStack {
			return -1, errBacktrack
		}
		i := &m.prog[pc]
		pc++
		ok := true
		if m.seen != nil {
			bit := (pos-m.base)*len(m.prog) + int(pc) - 1
			if m.seen[bit>>6]&(1<<(bit&63)) != 0 {
				ok = false
			}
			m.seen[bit>>6] |= 1 << (bit & 63)
			m.far = max(m.far, pos)
		}
		if ok {
			switch i.op {
			case btMatch:
				return pos, nil
			case btSet:
				w := i.set.step(in, pos)
				pos += w
				ok = w > 0
			case btRun:
				pos, ok = m.runOf(i, pc-1, pos)
			case btAlt:
				if i.greedy {
					m.stack = append(m.stack, btUndo{pc: i.x, a: pos})
				} else {
					m.stack = append(m.stack, btUndo{pc: pc, a: pos})
					pc = i.x
				}
			case btJump:
				pc = i.x
			case btOpen:
				m.stack = append(m.stack, btUndo{pc: undoOpen, n: i.n, a: m.open[i.n]})
				m.open[i.n] = pos
			case btClose:
				c := m.caps[2*i.n : 2*i.n+2]
				m.stack = append(m.stack, btUndo{pc: undoGroup, n: i.n, a: c[0], b: c[1]})
				c[0], c[1] = m.open[i.n], pos
			case btBackref:
				var w int
				w, ok = m.again(i, pos)
				pos += w
			case btBegin:
				ok = pos == 0 || m.multi && in[pos-1] == '\n' && pos < len(in)
			case btEnd:
				if pos == len(in) {
					ok = !m.multi || pos == 0 || in[pos-1] != '\n'
				} else {
					ok = m.multi && in[pos] == '\n'
				}
			case btInit:
				m.saveLoop(i.n)
				m.count[i.n] = 0
			case btLoop:
				c := m.count[i.n]
				switch {
				case c < int(i.min):
					m.enter(i.n, pos)
				case i.max >= 0 && c >= int(i.max):
					pc = i.x
				case i.greedy:
					m.stack = append(m.stack, btUndo{pc: i.x, a: pos})
					m.enter(i.n, pos)
				default:
					m.stack = append(m.stack, btUndo{pc: pc - 1, n: 1, a: pos})
					pc = i.x
				}
			case btAgain:
				pc = i.x
				// One that took nothing beyond the least number leads nowhere new.
				ok = pos != m.from[i.n] || m.count[i.n] <= int(m.prog[pc].min)
			}
		}
		if !ok {
			if pc, pos = m.back(); pc < 0 {
				return -1, nil
			}
		}
	}
}

func (m *btRunState) saveLoop(n int32) {
	m.stack = append(m.stack, btUndo{pc: undoLoop, n: n, a: m.count[n], b: m.from[n]})
}

// enter begins an iteration of loop n.
func (m *btRunState) enter(n int32, pos int) {
	m.saveLoop(n)
	m.count[n]++
	m.from[n] = pos
}

// runOf takes a run of characters of one set.
func (m *btRunState) runOf(i *btIns, pc int32, pos int) (int, bool) {
	least, n := pos, int32(0)
	for ; n < i.min; n++ {
		w := i.set.step(m.in, least)
		if w == 0 {
			return pos, false
		}
		least += w
	}
	m.steps += int(n) >> 4
	if !i.greedy {
		if i.max < 0 || n < i.max {
			m.stack = append(m.stack, btUndo{pc: undoMore, n: pc, a: least, b: int(n)})
		}
		return least, true
	}
	end := least
	for ; i.max < 0 || n < i.max; n++ {
		w := i.set.step(m.in, end)
		if w == 0 {
			break
		}
		end += w
	}
	m.steps += (end - least) >> 4
	if end > least {
		m.stack = append(m.stack, btUndo{pc: undoRun, n: pc, a: least, b: end})
	}
	return end, true
}

// again matches what group i.n matched, and the zero-length string for one
// that matched nothing (F&O 3.1 §5.6.1).
func (m *btRunState) again(i *btIns, pos int) (int, bool) {
	s, e := m.caps[2*i.n], m.caps[2*i.n+1]
	if s < 0 {
		return 0, true
	}
	want, rest := m.in[s:e], m.in[pos:]
	m.steps += len(want) >> 4
	if strings.HasPrefix(rest, want) {
		return len(want), true
	}
	if !i.ci {
		return 0, false
	}
	n := 0
	for _, w := range want {
		r, size := utf8.DecodeRuneInString(rest[n:])
		if size == 0 || !caseEqual(w, r) {
			return 0, false
		}
		n += size
	}
	return n, true
}

// back undoes what was done since the last place with another way to go on, and
// returns that way.
func (m *btRunState) back() (int32, int) {
	for len(m.stack) > 0 {
		t := len(m.stack) - 1
		u := &m.stack[t]
		switch u.pc {
		case undoGroup:
			m.caps[2*u.n], m.caps[2*u.n+1] = u.a, u.b
		case undoOpen:
			m.open[u.n] = u.a
		case undoLoop:
			m.count[u.n], m.from[u.n] = u.a, u.b
		case undoRun:
			_, w := utf8.DecodeLastRuneInString(m.in[:u.b])
			u.b -= w
			pc, pos := u.n+1, u.b
			if u.b <= u.a {
				m.stack = m.stack[:t]
			}
			return pc, pos
		case undoMore:
			i := &m.prog[u.n]
			pc, w := u.n+1, i.set.step(m.in, u.a)
			if w == 0 {
				break
			}
			u.a += w
			u.b++
			pos := u.a
			if i.max >= 0 && u.b >= int(i.max) {
				m.stack = m.stack[:t]
			}
			return pc, pos
		default:
			pc, pos, lazy := u.pc, u.a, u.n == 1
			m.stack = m.stack[:t]
			if lazy { // of a reluctant loop: one more iteration
				i := &m.prog[pc]
				pc++
				m.enter(i.n, pos)
			}
			return pc, pos
		}
		m.stack = m.stack[:t]
	}
	return -1, 0
}
