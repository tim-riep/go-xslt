package xpath

import (
	"fmt"
	"testing"
)

// A pattern that is a plain text is looked for as one, and gives what the regular
// expression would.
func TestPlainTextPatterns(t *testing.T) {
	pats := []string{"a", "ab", "aa", `\.`, `\\`, "é", "€x", "[b]", "a{2}", "(?:ab)", " ", `\$`, "x", "^a", "a$", "^a$", "(a)", ".", "a|b", "a+", `\n`, "-", ","}
	texts := []string{"", "a", "aaa", "aaaa", "abab", "b", "a.b.c", `a\b\\`, "éa€x€", "x$y$", "a\nb\n", "a, b,c", "-a-", "aab b"}
	repls := []string{"", "x", "aa", `\\`, `\$`, "$0", "[$0$0]", "$1", "$12", `a\$1`, "é$0"}
	found := 0
	for _, flags := range []string{"", "i", "m", "s", "q", "x"} {
		for _, pat := range pats {
			re, err := compileRegex(pat, flags)
			if err != nil {
				continue
			}
			if re.text == "" {
				continue
			}
			found++
			general := *re
			general.text = ""
			for _, s := range texts {
				m1, _ := re.MatchString(s)
				m2, _ := general.MatchString(s)
				p1, _ := re.Split(s)
				p2, _ := general.Split(s)
				if m1 != m2 || fmt.Sprintf("%q", p1) != fmt.Sprintf("%q", p2) {
					t.Errorf("%q %q in %q: %v %q, want %v %q", pat, flags, s, m1, p1, m2, p2)
				}
				for _, r := range repls {
					r := xpathReplToGo(r, 0)
					if g, _ := re.replaceAll(s, r); true {
						if w, _ := general.replaceAll(s, r); g != w {
							t.Errorf("replace(%q, %q, %q, %q) = %q, want %q", s, pat, r, flags, g, w)
						}
					}
				}
			}
		}
	}
	if found < 40 {
		t.Error("only", found, "patterns are plain texts")
	}
	for _, pat := range []string{"^a", "a$", "^a$", "(a)", ".", "a|b", "a+", "", `\s`, "a?"} {
		if re, err := compileRegex(pat, ""); err == nil && re.text != "" {
			t.Errorf("%q taken for the text %q", pat, re.text)
		}
	}
}
