package xpath

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// matches is MatchString for a pattern within the bounds.
func (r *Regex) matches(s string) bool {
	ok, err := r.MatchString(s)
	if err != nil {
		panic(err)
	}
	return ok
}

// TestBacktrackerMatchesRE2 runs random patterns without a back-reference
// through both matchers: as they are, and with an empty group referred to,
// which takes the counted loops of the program instead of the plain ones. Which
// match comes first is left open where a repeated group can take nothing: there
// only whether the whole text matches is compared.
func TestBacktrackerMatchesRE2(t *testing.T) {
	seed := uint32(3)
	pick := func(n int) int { seed = seed*1664525 + 1013904223; return int(seed>>8) % n }
	atoms := []string{"a", "b", "[ab]", "[^a]", ".", "é", `\n`, "c", "^", "$", ""}
	quants := []string{"", "", "", "", "*", "+", "?", "*?", "+?", "??", "{2}", "{1,2}", "{0,2}?", "{2,}", "{0}"}
	var gen func(depth int) string
	gen = func(depth int) string {
		var b strings.Builder
		for i := range 1 + pick(3) {
			if i > 0 && pick(3) == 0 {
				b.WriteByte('|')
			}
			q := quants[pick(len(quants))]
			switch {
			case depth < 3 && pick(3) == 0:
				b.WriteString("(" + gen(depth+1) + ")" + q)
			case depth < 3 && pick(6) == 0:
				b.WriteString("(?:" + gen(depth+1) + ")" + q)
			default:
				a := atoms[pick(len(atoms))]
				if a == "" || a == "^" || a == "$" {
					q = ""
				}
				b.WriteString(a + q)
			}
		}
		return b.String()
	}
	emptyLoop := func(pat string) bool {
		var open []int
		for i := 0; i < len(pat); i++ {
			switch pat[i] {
			case '\\':
				i++
			case '(':
				open = append(open, i)
			case ')':
				from := open[len(open)-1]
				open = open[:len(open)-1]
				if i+1 < len(pat) && strings.IndexByte("*+{", pat[i+1]) >= 0 &&
					regexp.MustCompile(strings.NewReplacer("^", "", "$", "").Replace(strings.ReplaceAll(pat[from:i+1], "[^a]", "b"))).MatchString("") {
					return true
				}
			}
		}
		return false
	}
	texts := make([]string, 40)
	for i := range texts {
		for range pick(9) {
			texts[i] += string([]rune("aaabbcé\n")[pick(8)])
		}
	}
	for range 8000 {
		pat := gen(0)
		whole := emptyLoop(pat)
		if whole {
			pat = "^(?:" + pat + ")$"
		}
		for _, flags := range []string{"", "s", "m"} {
			if whole && flags == "m" {
				continue // "^" and "$" would not mean the whole text
			}
			goPat := pat
			if flags != "" {
				goPat = "(?" + flags + ")" + pat
			}
			re, err := regexp.Compile(goPat)
			if err != nil {
				continue
			}
			trans := pat
			if flags != "s" {
				trans = strings.ReplaceAll(pat, ".", `[^\n]`)
			}
			plain, err := compileBackref(trans, flags)
			if err != nil {
				t.Fatalf("%q: %v", pat, err)
			}
			counted, err := compileBackref("()(?:"+trans+`)\1`, flags)
			if err != nil {
				t.Fatalf("%q: %v", pat, err)
			}
			for _, s := range texts {
				if flags == "m" && strings.HasSuffix(s, "\n") {
					continue // F&O and RE2 differ
				}
				want := spans(re.FindAllStringSubmatchIndex(s, -1))
				for i, bt := range []*backtracker{plain, counted} {
					if i == 1 && len(pat) > 24 {
						break // nested counted loops are tried in every way there is
					}
					got, err := bt.find(s, 0, -1)
					if err != nil {
						t.Fatalf("%q on %q: %v", goPat, s, err)
					}
					if g := spans(got); g != want {
						t.Fatalf("matcher %d, %q on %q: %s, RE2 %s", i, goPat, s, g, want)
					}
				}
			}
		}
	}
}

// spans writes where each match is.
func spans(ms [][]int) string {
	var b strings.Builder
	for _, m := range ms {
		fmt.Fprintf(&b, "%d-%d ", m[0], m[1])
	}
	return b.String()
}

// TestMultilineAnchorsAtTheEnd: under "m" neither "^" nor "$" matches behind a
// newline that ends the string (F&O 3.1 §5.6.2), and that newline is a character
// like any other.
func TestMultilineAnchorsAtTheEnd(t *testing.T) {
	const nl = "codepoints-to-string(10)"
	for _, c := range []struct{ expr, want string }{
		{`matches('a'||` + nl + `,'a\n','m')`, "true"},
		{`matches('a'||` + nl + `,'^a\s$','m')`, "false"},
		{`matches('a'||` + nl + `,'\n^','m')`, "false"},
		{`matches('a'||` + nl + `||'b','\n^','m')`, "true"},
		{`matches('a'||` + nl + `,'\n$','m')`, "false"},
		{`matches('a'||` + nl + `,'a$','m')`, "true"},
		{`matches('a'||` + nl + `,'^b?$','m')`, "false"},
		{`matches(` + nl + `,'^$','m')`, "true"},
		{`matches('','^$','m')`, "true"},
		{`count(tokenize('a'||` + nl + `,'.+^','sm'))`, "1"},
		{`translate(replace('xab'||` + nl + `,'(a)|\n^','-','m'),` + nl + `,'~')`, "x-b~"},
		{`count(analyze-string('xab'||` + nl + `,'b\n^|\n|a','m')/*:match)`, "2"},
		{`matches('aa'||` + nl + `,'(a)\1\n^','m')`, "false"},
	} {
		if got, err := rxEval(c.expr); err != nil || got != c.want {
			t.Errorf("%s = %q, %v, want %q", c.expr, got, err, c.want)
		}
	}
}

// TestBacktrackerBounds: a long text neither overflows the goroutine's stack nor
// takes for ever; beyond the bounds there is an error, not a wrong answer.
func TestBacktrackerBounds(t *testing.T) {
	long := strings.Repeat("a", 1_000_000)
	for _, c := range []struct {
		pat, in string
		want    bool
	}{
		{`^(b)?a*\1$`, long, true},
		{`^(b)?(a)*\1$`, long, true},
		{`^(b)?(?:a|c)*?\1$`, long, true},
		{`(a)\1b`, long, false},
		{`^\w{5000}$`, long[:5000], true},
		{`^\w{5000}$`, long[:4999], false},
		{`^(ab|a){3000}$`, long[:3000], true},
		{`^a{2147483647}$`, long, false},
		{`^a{99999999999999999999}$`, long, false},
		{`^a{0,99999999999999999999}$`, long, true},
	} {
		re, err := compileRegex(c.pat, "")
		if err != nil {
			t.Errorf("%s: %v", c.pat, err)
			continue
		}
		if got, err := re.MatchString(c.in); err != nil || got != c.want {
			t.Errorf("%s: %v, %v, want %v", c.pat, got, err, c.want)
		}
	}
	re, err := compileRegex(`^((a|aa)+)+\1c$`, "")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := re.MatchString(strings.Repeat("a", 60)); err == nil || !strings.Contains(err.Error(), "XPDY0130") {
		t.Errorf("exponential pattern: %v, %v", ok, err)
	}
	if _, err := compileRegex(strings.Repeat("(", 100_000)+"a"+strings.Repeat(")", 100_000)+`\1`, ""); err == nil {
		t.Error("a pattern nested 100,000 deep is accepted")
	}
}
