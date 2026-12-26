package xpath

import (
	"regexp"
	"strings"
	"testing"
)

// TestFacetPatternTableMatchesRE2 compares the table of states with RE2 over
// random patterns and texts.
func TestFacetPatternTableMatchesRE2(t *testing.T) {
	seed := uint32(5)
	pick := func(n int) int { seed = seed*1664525 + 1013904223; return int(seed>>8) % n }
	atoms := []string{"a", "b", "[ab]", "[^a]", "[a-c]", ".", "é", `\n`, "c", `\p{L}`, `[^\p{Ll}é]`, "€", ""}
	quants := []string{"", "", "", "*", "+", "?", "{2}", "{1,2}", "{0,3}", "{2,}", "{0}", "{0,40}"}
	var gen func(depth int) string
	gen = func(depth int) string {
		var b strings.Builder
		for i := range 1 + pick(3) {
			if i > 0 && pick(3) == 0 {
				b.WriteByte('|')
			}
			if depth < 3 && pick(3) == 0 {
				b.WriteString("(" + gen(depth+1) + ")" + quants[pick(len(quants))])
			} else if a := atoms[pick(len(atoms))]; a != "" {
				b.WriteString(a + quants[pick(len(quants))])
			}
		}
		return b.String()
	}
	texts := make([]string, 60)
	for i := range texts {
		for range pick(9) {
			texts[i] += string([]rune("aaabbcé€\n\xff")[pick(10)])
		}
	}
	tables := 0
	for range 6000 {
		pat := gen(0)
		p, err := CompileFacetPattern(pat)
		if err != nil {
			t.Fatalf("%q: %v", pat, err)
		}
		bt, err := compileBackref(p.src, "")
		if err != nil {
			t.Fatalf("%q: %v", pat, err)
		}
		d := newPatternDFA(bt)
		if d.next != nil {
			tables++
		}
		re, err := regexp.Compile(`\A(?:` + p.src + `)\z`)
		if err != nil {
			continue // more than RE2 counts
		}
		for _, s := range texts {
			want := re.MatchString(s)
			if got, known := d.match(s); known && got != want {
				t.Fatalf("%q on %q: table says %v", pat, s, got)
			}
			if got, err := p.Match(s); err != nil || got != want {
				t.Fatalf("%q on %q: %v, %v", pat, s, got, err)
			}
		}
	}
	if tables < 5000 {
		t.Errorf("only %d of 6000 patterns have a table", tables)
	}
}

// TestFacetPatternBeyondRE2: repetitions RE2 does not count, before and after
// the table would be made.
func TestFacetPatternBeyondRE2(t *testing.T) {
	a := strings.Repeat("a", 6000)
	for _, c := range []struct {
		pat, in string
		want    bool
	}{
		{`[a-z]{1,5000}`, a[:5000], true},
		{`[a-z]{1,5000}`, a[:5001], false},
		{`(a{100}){20}`, a[:2000], true},
		{`(a{100}){20}`, a[:2001], false},
		{`(a|b{2}){0,1500}`, a[:1500], true},
		{`(a|b{2}){0,1500}`, a[:1501], false},
		{`.{0,4000}`, a[:4000] + "\n", false},
		{`(\p{L}{900}){900}`, a, false},
	} {
		p, err := CompileFacetPattern(c.pat)
		if err != nil {
			t.Errorf("%s: %v", c.pat, err)
			continue
		}
		for range patternWarm + 2 {
			if got, err := p.Match(c.in); err != nil || got != c.want {
				t.Fatalf("%s on %d characters: %v, %v", c.pat, len(c.in), got, err)
			}
		}
	}
}

func BenchmarkFacetPattern(b *testing.B) {
	for _, c := range []struct{ name, pat, in string }{
		{"digits", `[0-9]{4}-[0-9]{2}`, "2026-12"},
		{"code", `[A-Z]{2}[0-9]{2}[A-Z0-9]{11,30}`, "DE44500105175407324931"},
		{"name", `\p{L}[\p{L}\p{Nd} .\-]*`, "Müller und Söhne 12"},
		{"alternatives", `red|green|blue|yellow|black|white`, "yellow"},
		{"length", `.{1,200}`, "a text of some length, as in a remark"},
	} {
		p, err := CompileFacetPattern(c.pat)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(c.name+"/first", func(b *testing.B) {
			for b.Loop() {
				p.re.MatchString(c.in)
			}
		})
		b.Run(c.name+"/table", func(b *testing.B) {
			for range patternWarm {
				p.Match(c.in)
			}
			if p.dfa.Load().next == nil {
				b.Fatal("no table")
			}
			for b.Loop() {
				p.Match(c.in)
			}
		})
		b.Run(c.name+"/make", func(b *testing.B) {
			for b.Loop() {
				bt, _ := compileBackref(p.src, "")
				newPatternDFA(bt)
			}
		})
	}
}
