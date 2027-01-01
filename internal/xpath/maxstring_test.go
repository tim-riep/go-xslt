package xpath

import (
	"errors"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What puts strings or sequences together stops at a limit (MaxString, maxJoined), before
// the result is built.
func TestLongestString(t *testing.T) {
	oldS, oldJ := xmltree.MaxString, maxJoined
	defer func() { xmltree.MaxString, maxJoined = oldS, oldJ }()
	xmltree.MaxString, maxJoined = 1000, 500
	eval := func(src string) (out string, err error) {
		defer func() {
			if r := recover(); r != nil {
				le, ok := r.(LimitError)
				if !ok {
					panic(r)
				}
				err = le
			}
		}()
		e, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		v, err := e.Eval(&Context{ArgStack: NewArgStack()})
		return ToString(v), err
	}
	twice := func(n, body, first string) string {
		return "fold-left(1 to " + n + ", " + first + ", function($s, $i) { " + body + " })"
	}
	for _, c := range []struct{ body, first, size string }{
		{"$s || $s", "'x'", "string-length"},
		{"'' || $s || $s", "'x'", "string-length"},
		{"concat($s, $s)", "'x'", "string-length"},
		{"string-join(($s, $s))", "'x'", "string-length"},
		{"string-join(('a', 'b'), $s) || $s", "'x'", "string-length"},
		{"replace($s, 'x', 'xx')", "'x'", "string-length"},
		{"replace($s, 'x+', '$0$0')", "'x'", "string-length"},
		{"replace($s, '(x)', '$1$1')", "'x'", "string-length"},
		{"replace($s, 'x|y', 'xx')", "'x'", "string-length"},
		{"($s, $s)", "1", "count"},
		{"array:join(($s, $s))", "[1]", "array:size"},
	} {
		small := c.size + "(" + twice("8", c.body, c.first) + ")"
		if got, err := eval(small); err != nil || got == "0" {
			t.Errorf("%s: %s, %v", small, got, err)
		}
		big := c.size + "(" + twice("40", c.body, c.first) + ")"
		_, err := eval(big)
		var le LimitError
		if !errors.As(err, &le) || !strings.Contains(err.Error(), "XPDY0130") {
			t.Errorf("%s: %v, want the limit", big, err)
		}
	}
	// A replacement that might be too long and is not is that of the other ways.
	xmltree.MaxString = 100
	s := strings.Repeat("ab.c", 20)
	for _, c := range [][2]string{{"b", "$0$0"}, {"[bc]", "x$0"}, {"(a)(b)", "$2$1"}, {`\.`, ""}, {"z", "yyyy"}, {"b.", "-"}} {
		re, err := compileRegex(c[0], "")
		if err != nil {
			t.Fatal(err)
		}
		got, err := func() (out string, err error) {
			defer func() {
				if recover() != nil {
					out = "limit"
				}
			}()
			return re.replaceAll(s, c[1])
		}()
		xmltree.MaxString = oldS
		want, _ := re.replaceAll(s, c[1])
		xmltree.MaxString = 100
		if err != nil || got != want && !(got == "limit" && len(want) > 100-10) {
			t.Errorf("%s -> %s: %q, %v; want %q", c[0], c[1], got, err, want)
		}
	}
}

// A recursion through a typed parameter goes as deep as one without, and an endless one
// ends with an error in both.
func TestDepthThroughTypedFunctions(t *testing.T) {
	const typed = "let $f := function($f as function(item(), item()) as item(), $n as item()) as item() { if ($n = 0) then 0 else 1 + $f($f, $n - 1) } return $f($f, %s)"
	for n, want := range map[string]string{"100": "100", "9000": "9000", "-1": ""} {
		e, err := Parse(strings.Replace(typed, "%s", n, 1))
		if err != nil {
			t.Fatal(err)
		}
		v, err := e.Eval(&Context{ArgStack: NewArgStack()})
		if want == "" {
			if err == nil || !strings.Contains(err.Error(), "XPDY0130") {
				t.Errorf("an endless recursion: %v", err)
			}
		} else if err != nil || ToString(v) != want {
			t.Errorf("%s levels: %v, %v", n, ToString(v), err)
		}
	}
}

// A number that grows without end is an overflow (F&O 3.1 §4.2).
func TestLongestNumber(t *testing.T) {
	for _, c := range []struct {
		src  string
		want string
	}{
		{"fold-left(1 to 60, 3, function($a, $i) { $a * $a })", ""},
		{"fold-left(1 to 60, 1.1, function($a, $i) { $a * $a })", ""},
		{"fold-left(1 to 60, -0.7, function($a, $i) { $a * $a })", ""},
		{"fold-left(1 to 60, 3.0, function($a, $i) { $a + 1 div $a })", ""},
		{"string-length(string(fold-left(1 to 12, 3, function($a, $i) { $a * $a })))", "1955"},
		{"string-length(string(fold-left(1 to 10, 1.1, function($a, $i) { $a * $a })))", "1068"},
	} {
		e, err := Parse(c.src)
		if err != nil {
			t.Fatal(err)
		}
		v, err := e.Eval(&Context{ArgStack: NewArgStack()})
		if c.want == "" {
			if err == nil || !strings.Contains(err.Error(), "FOAR0002") {
				t.Errorf("%s: %v, want FOAR0002", c.src, err)
			}
		} else if err != nil || ToString(v) != c.want {
			t.Errorf("%s: %s, %v; want %s", c.src, ToString(v), err, c.want)
		}
	}
}
