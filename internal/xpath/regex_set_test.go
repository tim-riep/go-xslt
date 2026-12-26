package xpath

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestCaseVariantsMatchDefinition compares caseVariants with the definition of
// F&O 3.1 §5.6.2: C2 is a case variant of C1 if fn:lower-case or fn:upper-case
// of the two are equal. The one pair left out is U+037F/U+03F3, which the case
// functions do not map (see mapCase) but Unicode does.
func TestCaseVariantsMatchDefinition(t *testing.T) {
	lower, upper := map[string][]rune{}, map[string][]rune{}
	each := func(f func(r rune, s string)) {
		for r := rune(1); r <= 0x10FFFF; r++ {
			if r < 0xD800 || r > 0xDFFF {
				f(r, string(r))
			}
		}
	}
	each(func(r rune, s string) {
		if l := lowerCaseFull(s); l != s {
			lower[l] = append(lower[l], r)
		}
		if u := upperCaseFull(s); u != s {
			upper[u] = append(upper[u], r)
		}
	})
	each(func(r rune, s string) {
		if r == 0x037F || r == 0x03F3 {
			return
		}
		var want []rune
		for _, m := range []struct {
			key string
			by  map[string][]rune
		}{{lowerCaseFull(s), lower}, {upperCaseFull(s), upper}} {
			want = append(want, m.by[m.key]...)
			if x := []rune(m.key); len(x) == 1 {
				want = append(want, x[0]) // maps to itself
			}
		}
		slices.Sort(want)
		want = slices.DeleteFunc(slices.Compact(want), func(x rune) bool { return x == r })
		var got []rune
		caseVariants(r, func(x rune) { got = append(got, x) })
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%U: variants %U, want %U", r, got, want)
		}
		if len(want) > 0 {
			in := false
			for _, x := range withCaseVariants(nil, r, 0x10FFFF) {
				in = in || x[0] <= want[0] && want[0] <= x[1]
			}
			if !in {
				t.Errorf("%U: a range misses the variant %U", r, want[0])
			}
		}
	})
}

// TestClassSetMatchesReference compares random class expressions, with and
// without the "i" flag, with an evaluation of the grammar character by
// character.
func TestClassSetMatchesReference(t *testing.T) {
	type item struct {
		text string
		in   func(r rune, ci bool) bool
	}
	lit := func(lo, hi rune) func(rune, bool) bool {
		return func(r rune, ci bool) bool {
			in := lo <= r && r <= hi
			if ci && !in {
				caseVariants(r, func(x rune) { in = in || lo <= x && x <= hi })
			}
			return in
		}
	}
	esc := func(e string) func(rune, bool) bool {
		re, err := compileRegex("^"+e+"$", "")
		if err != nil {
			t.Fatal(err)
		}
		return func(r rune, _ bool) bool { return re.matches(string(r)) }
	}
	items := []item{
		{"a", lit('a', 'a')}, {"I", lit('I', 'I')}, {"ſ", lit('ſ', 'ſ')}, {".", lit('.', '.')}, {`\-`, lit('-', '-')},
		{"a-k", lit('a', 'k')}, {"H-Z", lit('H', 'Z')}, {"!-~", lit('!', '~')}, {"é-ü", lit('é', 'ü')}, {"Α-ω", lit('Α', 'ω')},
	}
	for _, e := range []string{`\p{Lu}`, `\P{L}`, `\p{IsGreek}`, `\P{IsBasicLatin}`, `\d`, `\W`, `\w`, `\s`, `\i`, `\C`, `\p{C}`} {
		items = append(items, item{e, esc(e)})
	}
	chars := []rune("abIiıKkK\u017fsSzZéÉüßΑαωΩΩϑϴθ.-~ \n1٣_:µμ\u0301€😀\U00010400\U00010428")
	seed := uint32(7)
	pick := func(n int) int { seed = seed*1664525 + 1013904223; return int(seed>>8) % n }
	var gen func(depth int) (string, func(rune, bool) bool)
	gen = func(depth int) (string, func(rune, bool) bool) {
		var b strings.Builder
		b.WriteByte('[')
		neg := pick(3) == 0
		if neg {
			b.WriteByte('^')
		}
		var parts []item
		for range 1 + pick(3) {
			it := items[pick(len(items))]
			parts = append(parts, it)
			b.WriteString(it.text)
		}
		var sub func(rune, bool) bool
		if depth < 3 && pick(2) == 0 {
			var s string
			s, sub = gen(depth + 1)
			b.WriteString("-" + s)
		}
		b.WriteByte(']')
		return b.String(), func(r rune, ci bool) bool {
			in := false
			for _, p := range parts {
				in = in || p.in(r, ci)
			}
			return in != neg && (sub == nil || !sub(r, ci))
		}
	}
	for range 1500 {
		text, want := gen(0)
		for _, flags := range []string{"", "i"} {
			for _, pat := range []string{"^" + text + "$", "^()" + text + `\1$`} {
				re, err := compileRegex(pat, flags)
				if err != nil {
					t.Fatalf("%s %q: %v", pat, flags, err)
				}
				for _, c := range chars {
					if got := re.matches(string(c)); got != want(c, flags != "") {
						t.Errorf("%s flags %q matches %q: %v", pat, flags, c, got)
					}
				}
			}
		}
	}
}

func TestRegexSetExpressions(t *testing.T) {
	for _, c := range []struct{ expr, want string }{
		{`matches('ı','i','i')`, "true"},
		{`matches('ı','i','qi')`, "true"},
		{`matches('İ','i','i')`, "false"},
		{`matches('$','[!-~-[a-z-[b\$]]]')`, "true"},
		{`matches('1','[é-ü-1]')`, "true"},
		{`matches('iı','^(i)\1$','i')`, "true"},
		{`matches('ϑϴ','^(.)\1$','i')`, "false"},
		{`matches('µ','^\I$','i')`, "true"},
		{`matches('b','[\p{Lu}]','i')`, "false"},
		{`replace('abcdefgh','[a-g-[b-f-[d]]]','-')`, "-bc-ef-h"},
		{`replace('a b','[a -[b-[c]]] ','-','x')`, "--b"},
		{`string-join(tokenize('bk','[\D-[\n|-[{]]]'),',')`, ",,"},
	} {
		if got, err := rxEval(c.expr); err != nil || got != c.want {
			t.Errorf("%s = %q, %v, want %q", c.expr, got, err, c.want)
		}
	}
	if _, err := compileRegex("a{2}{3}", ""); err == nil || !strings.Contains(fmt.Sprint(err), "FORX0002") {
		t.Errorf("a{2}{3}: %v", err)
	}
}
