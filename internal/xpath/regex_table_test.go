package xpath

import (
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A hyphen beside an escape in a class expression: what the pattern given to RE2 matches is the class as classSet reads it.

func TestClassHyphens(t *testing.T) {
	escs := strings.Fields(`\s \S \d \D \w \W \i \I \c \C \p{L} \P{L} \p{C} \P{C} \p{Cn} \P{Cn} \p{IsBasicLatin} \P{IsBasicLatin} \p{IsGreek} \P{IsGreek} \p{Zs} \p{IsThai} \P{IsThai} \n \t \\ \. \} } a a-c`)
	n := 0
	for _, a := range append([]string{"", "^"}, "x", "^x-z") {
		for _, e := range escs {
			for _, d := range []string{"-", "--", "-.", "-~", "-=B", "-é", "-\\p{L}", "-\\s", "-\\-", "-\\.", "\\-a"} {
				c := "[" + a + e + d + "]"
				if ValidateRegexGrammar(c, GrammarXPath) != nil {
					continue
				}
				g, _, err := xsdRegexToGo(c, false, false, false, false)
				if err != nil {
					t.Error(c, err)
					continue
				}
				re, err := regexp.Compile("^(?:" + g + ")$")
				if err != nil {
					t.Error(c, g, err)
					continue
				}
				set, _, ok := classSet([]rune(c), 0, false)
				if !ok {
					t.Error("set", c)
					continue
				}
				n++
				bad := 0
				for r := rune(0); r < 0x400; r++ {
					w := false
					for _, q := range set {
						if r >= q[0] && r <= q[1] {
							w = true
						}
					}
					if re.MatchString(string(r)) != w {
						bad++
						if bad == 1 {
							t.Errorf("%s: %q want %v (%s)", c, r, w, g[:min(len(g), 60)])
						}
					}
				}
			}
		}
	}
	if n < 1000 {
		t.Error(n)
	}
}

// The tables a much used expression gets answer as RE2 does.
func TestRegexTablesMatchRE2(t *testing.T) {
	R := rand.New(rand.NewSource(3))
	at := []string{"a", "b", `\d`, `\s`, `[a-c]`, `[^a]`, `.`, `\p{L}`, `\w`, "-", "^", "$", "(a|b)", "(?:ab|c)", "(^a|b$)", `\$`, `\\`, "é", "[$^]", "(a|bc)"}
	q := []string{"", "", "", "", "*", "+", "?", "{2}", "{1,3}", "*?", "+?"}
	cs := []rune("abc12 \n-$^\\éxİ\u2028😀\x00")
	n, tab, one := 0, 0, 0
	for k := 0; k < 3000; k++ {
		p := ""
		for j := 1 + R.Intn(4); j > 0; j-- {
			p += at[R.Intn(len(at))] + q[R.Intn(len(q))]
			if R.Intn(9) == 0 {
				p += "|"
			}
		}
		re, err := compileRegexOpts(p, "", true, true, GrammarXPath)
		if err != nil || re.re == nil {
			continue
		}
		if re.one == nil && re.any != nil {
			d := &patternDFA{}
			if bt, err := compileBackref(wholePattern(re.any.src), ""); err == nil {
				d = newPatternDFA(bt)
			}
			d.findDone()
			re.any.dfa.Store(d)
			if d.next != nil {
				tab++
			}
		} else if re.one != nil {
			one++
		}
		n++
		for i := 0; i < 25; i++ {
			var b strings.Builder
			for j := R.Intn(9); j > 0; j-- {
				b.WriteRune(cs[R.Intn(len(cs))])
			}
			s := b.String()
			if i%8 == 7 {
				s += "\xff" + s
			}
			g, _ := re.MatchString(s)
			if w := re.re.MatchString(s); g != w {
				t.Fatalf("%q %q %v want %v", p, s, g, w)
			}
			if re.one != nil {
				for _, rp := range []string{"X", "", "[${0}]", "$$"} {
					x, _ := re.replaceAll(s, rp)
					if w := re.re.ReplaceAllString(s, rp); x != w {
						t.Fatalf("%q %q %q want %q", p, s, x, w)
					}
				}
				x, _ := re.Split(s)
				if w := re.re.Split(s, -1); !slices.Equal(x, w) {
					t.Fatalf("split %q %q %q want %q", p, s, x, w)
				}
			}
		}
	}
	if tab < 100 || one < 100 {
		t.Errorf("%d expressions, %d tables, %d single sets", n, tab, one)
	}
}
