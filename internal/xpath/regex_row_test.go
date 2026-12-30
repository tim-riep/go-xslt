package xpath

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// A pattern taken for a row of sets gives what the regular expression gives.
func TestRowPatternsMatchRE2(t *testing.T) {
	n := 20000
	if v, err := strconv.Atoi(os.Getenv("ROW_GEN")); err == nil {
		n = v
	}
	rnd := rand.New(rand.NewSource(1))
	if v, err := strconv.Atoi(os.Getenv("ROW_SEED")); err == nil {
		rnd = rand.New(rand.NewSource(int64(v)))
	}
	atoms := []string{"a", "b", "ab", `\d`, `\D`, `\s`, `\S`, `[a-c]`, `[^a]`, `[^0-9]`, ".", "é", `[é-ü]`, `\.`, "-", `\w`, `\i`, " ", ",", "[0-9,]", "€", `\p{Lu}`, "[^é]"}
	quant := []string{"", "", "", "", "+", "+", "*", "?", "{2}", "{1,2}", "{2,}", "+?", "{0,1}"}
	chars := []string{"a", "a", "b", "c", "1", "2", "0", " ", " ", ",", "-", ".", "é", "ü", "€", "A", "\n", "\r", "x", "\xff", "_", "\t", "😀"}
	flags := []string{"", "", "", "i", "s", "x", "m"}
	repls := []string{"", "x", "[$0]", "$1", "$2-$1", `\$`, `\\`, "$12", "$3é"}
	pick := func(l []string) string { return l[rnd.Intn(len(l))] }
	rows, hits := 0, 0
	for i := 0; i < n; i++ {
		var b strings.Builder
		if rnd.Intn(5) == 0 {
			b.WriteString("^")
		}
		open := 0
		for k := rnd.Intn(5) + 1; k > 0; k-- {
			if rnd.Intn(6) == 0 {
				b.WriteString("(")
				open++
			}
			b.WriteString(pick(atoms) + pick(quant))
			if open > 0 && rnd.Intn(3) == 0 {
				b.WriteString(")")
				open--
			}
		}
		b.WriteString(strings.Repeat(")", open))
		if rnd.Intn(5) == 0 {
			b.WriteString("$")
		}
		pat, fl := b.String(), pick(flags)
		re, err := compileRegex(pat, fl)
		if err != nil || re.row == nil {
			continue
		}
		rows++
		general := *re
		general.row = nil
		for j := 0; j < 8; j++ {
			var s string
			for k := rnd.Intn(14); k > 0; k-- {
				s += strings.Repeat(pick(chars), 1+rnd.Intn(3)*rnd.Intn(2))
			}
			m1, _ := re.MatchString(s)
			m2, _ := general.MatchString(s)
			f1, _ := re.FindAll(s)
			f2, _ := general.FindAll(s)
			p2, _ := general.Split(s)
			p1 := re.row.tokens(s)
			w := stringsToSeq(p2)
			if m1 {
				hits++
			}
			str := func(o Object) (out string) {
				for _, it := range Items(o) {
					out += fmt.Sprintf("%q,", itemString(it))
				}
				return
			}
			if m1 != m2 || fmt.Sprint(f1) != fmt.Sprint(f2) || p1 != nil && str(p1) != str(w) {
				t.Fatalf("%q %q in %q: %v %v %s, want %v %v %s", pat, fl, s, m1, f1, str(p1), m2, f2, str(w))
			}
			r := xpathReplToGo(pick(repls), re.NumSubexp())
			g, _ := re.replaceAll(s, r)
			if w, _ := general.replaceAll(s, r); g != w {
				t.Fatalf("replace(%q, %q, %q, %q) = %q, want %q", s, pat, r, fl, g, w)
			}
		}
	}
	t.Log(rows, "of", n, "patterns,", hits, "matches")
	if rows < n/5 {
		t.Error("only", rows, "of", n, "patterns are rows")
	}
}

// What could take the square of the length is left to the general matcher.
func TestRowPatternWork(t *testing.T) {
	for _, c := range []struct{ pat, in string }{
		{`[a0]\d+b`, strings.Repeat("0", 1<<17)}, {`\d+$`, strings.Repeat("0", 1<<17) + "x"},
		{`\d{1,9}x`, strings.Repeat("0", 1<<17)}, {`\s*,`, strings.Repeat(" ", 1<<17)},
	} {
		re, err := compileRegex(c.pat, "")
		if err != nil || re.row == nil {
			t.Error(c.pat, "is no row", err)
			continue
		}
		var m rowMatch
		work := rowWork(len(c.in))
		if found, _ := re.row.find(c.in, 0, &m, &work); found {
			t.Error(c.pat, "found")
		}
		if ok, _ := re.MatchString(c.in); ok {
			t.Error(c.pat, "matches")
		}
	}
}

func BenchmarkRowPattern(b *testing.B) {
	for _, c := range []struct{ pat, in string }{{`^o\d+$`, "o1234"}, {`(\d+)-(\d+)-(\d+)`, "2024-11-23"}, {`\s+`, "customer  1234 of the town"}, {`[^0-9]`, "customer 1234"}} {
		re, _ := compileRegex(c.pat, "")
		general := *re
		general.row = nil
		b.Run(c.pat+"/row", func(b *testing.B) {
			for b.Loop() {
				re.replaceAll(c.in, "x")
			}
		})
		b.Run(c.pat+"/re2", func(b *testing.B) {
			for b.Loop() {
				general.replaceAll(c.in, "x")
			}
		})
	}
}
