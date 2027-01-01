package xslt

import (
	"strings"
	"testing"
)

// TestAVTParts: the literal texts of a template, doubled braces and expressions
// that hold nothing included.
func TestAVTParts(t *testing.T) {
	long := strings.Repeat("a{{b}}", 5000)
	for _, c := range []struct{ src, want string }{
		{"", ""}, {"abc", "abc"}, {"{{", "{"}, {"}}", "}"}, {"a{{b}}c", "a{b}c"}, {"{1}", "<1>"},
		{"a{1}b", "a|<1>|b"}, {"{{{1}}}", "{|<1>|}"}, {"x{}y{(: c :)}z", "x|y|z"}, {"{1}{2}", "<1>|<2>"},
		{"a{'}'}{{", "a|<'}'>|{"}, {"é{1}é}}", "é|<1>|é}"}, {long, strings.Repeat("a{b}", 5000)},
	} {
		a, err := parseAVTFor(nil, c.src)
		if err != nil {
			t.Fatal(c.src, err)
		}
		var got []string
		for _, p := range a.parts {
			if p.expr != nil {
				got = append(got, "<"+p.expr.Text()+">")
			} else {
				got = append(got, p.literal)
			}
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%.40q: %.80q", c.src, strings.Join(got, "|"))
		}
	}
	for _, src := range []string{"}", "a}b", "{1", "{'}", "{(: }"} {
		if _, err := parseAVTFor(nil, src); err == nil {
			t.Errorf("%q accepted", src)
		}
	}
}
