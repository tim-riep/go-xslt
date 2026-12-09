package xpath

import (
	"testing"
	"unicode/utf8"
)

// TestNameByteASCIIMatchesIsNameChar pins the lexer's ASCII name-byte table
// to isNameChar: name() reads the table for a byte below utf8.RuneSelf
// instead of decoding the rune, which is the same decision only while the
// two agree for every such byte.
func TestNameByteASCIIMatchesIsNameChar(t *testing.T) {
	for c := 0; c < utf8.RuneSelf; c++ {
		if nameByteASCII[c] != isNameChar(rune(c)) {
			t.Errorf("byte %q: table %v, isNameChar %v", c, nameByteASCII[c], isNameChar(rune(c)))
		}
	}
}

// TestLexerDispatchTokens checks the byte switch of run against the tokens
// the cases must produce, the two-byte operators and the name/number/literal
// starts included, and the errors for a character that starts nothing.
func TestLexerDispatchTokens(t *testing.T) {
	src := `(a)[1]@b,c|d||e+f-g=h=>i$j?k#l{m}!n!=o<p<=q<<r>s>=t>>u/v//w::x:=y:z .1 .. 's' "d" 0.5*Q{u}n é`
	tp, err := lex(src)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseTokens(tp)
	want := []string{"(", "a", ")", "[", "1", "]", "@", "b", ",", "c", "|", "d", "||", "e", "+", "f-g", "=", "h", "=>", "i", "$", "j", "?", "k", "#", "l", "{", "m", "}", "!", "n", "!=", "o", "<", "p", "<=", "q", "<<", "r", ">", "s", ">=", "t", ">>", "u", "/", "v", "//", "w", "::", "x", ":=", "y:z", ".1", "..", "s", "d", "0.5", "*", "Q{u}n", "é", ""}
	toks := *tp
	if len(toks) != len(want) {
		t.Fatalf("got %d tokens, want %d: %v", len(toks), len(want), toks)
	}
	for i, w := range want {
		if toks[i].text != w {
			t.Errorf("token %d: %q, want %q", i, toks[i].text, w)
		}
	}
	for _, bad := range []string{"µ", "%", "1 µ"} {
		if _, err := lex(bad); err == nil {
			t.Errorf("lex(%q) accepted", bad)
		}
	}
}

// TestSplitTopLevelUnionNoBar pins splitTopLevelUnion's shortcut for a
// pattern without a '|' (one part, trimmed) to the walk it skips.
func TestSplitTopLevelUnionNoBar(t *testing.T) {
	walk := func(s string) []string {
		var parts []string
		depth, start := 0, 0
		for i := 0; i < len(s); i++ {
			switch s[i] {
			case '[', '(':
				depth++
			case ']', ')':
				depth--
			case '|':
				if depth == 0 {
					parts = append(parts, trimSpace(s[start:i]))
					start = i + 1
				}
			}
		}
		return append(parts, trimSpace(s[start:]))
	}
	for _, s := range []string{"", " ", "a", " a/b[c] ", "a|b", " a | b[c|d] ", "(a|b)/c", "a[@x='|']", "\ta\n"} {
		got, want := splitTopLevelUnion(s), walk(s)
		if len(got) != len(want) {
			t.Fatalf("%q: %q, want %q", s, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%q: %q, want %q", s, got, want)
			}
		}
	}
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n' || s[0] == '\r') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t' || s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

// TestNonChainingLevelsParseLikeStacked pins the one-function form of the
// cast/castable/treat/instance levels to the stacked grammar: each operator
// applies at most once, in that order, the lower level's result being the
// next one's operand, and an operator out of that order is left unconsumed
// (a syntax error), as the four separate functions left it.
func TestNonChainingLevelsParseLikeStacked(t *testing.T) {
	var shape func(e Expr) string
	shape = func(e Expr) string {
		switch x := e.(type) {
		case *InstanceOfExpr:
			return "instance(" + shape(x.X) + ")"
		case *TreatExpr:
			return "treat(" + shape(x.X) + ")"
		case *CastExpr:
			if x.Castable {
				return "castable(" + shape(x.X) + ")"
			}
			return "cast(" + shape(x.X) + ")"
		default:
			return "x"
		}
	}
	ok := map[string]string{
		"1":                        "x",
		"1 cast as xs:integer":     "cast(x)",
		"1 castable as xs:integer": "castable(x)",
		"1 treat as xs:integer":    "treat(x)",
		"1 instance of xs:integer": "instance(x)",
		"1 cast as xs:integer castable as xs:integer":                                    "castable(cast(x))",
		"1 cast as xs:integer treat as xs:integer instance of xs:integer":                "instance(treat(cast(x)))",
		"1 castable as xs:integer instance of xs:boolean":                                "instance(castable(x))",
		"1 cast as xs:integer castable as xs:integer treat as item() instance of item()": "instance(treat(castable(cast(x))))",
		"(1 instance of xs:integer) cast as xs:string":                                   "cast(instance(x))",
		"1 + 2 cast as xs:integer":                                                       "x",
	}
	for src, want := range ok {
		pe, err := Parse(src)
		if err != nil {
			t.Errorf("%q: %v", src, err)
			continue
		}
		if got := shape(pe.root); got != want {
			t.Errorf("%q: %s, want %s", src, got, want)
		}
	}
	for _, src := range []string{
		"1 instance of xs:integer cast as xs:string",
		"1 treat as xs:integer castable as xs:string",
		"1 castable as xs:integer cast as xs:string",
		"1 instance of xs:integer treat as xs:string",
		"1 cast as xs:integer cast as xs:string",
		"1 cast xs:integer",
		"1 instance xs:integer",
	} {
		if _, err := Parse(src); err == nil {
			t.Errorf("%q: parsed", src)
		}
	}
}

// TestUsesFunctionMemoMatchesWalk pins UsesFunction's "no unprefixed call
// anywhere" memo to the walk it skips: for every pattern and name the
// answer is exprUsesFunc's over the alternatives, asked in any order.
func TestUsesFunctionMemoMatchesWalk(t *testing.T) {
	pats := []string{"a", "a/b[c]", "@*|node()", "key('k', 'v')", "a[current-group()]", "*[fn:current-group()]",
		"doc('x')//a", "a[count(b) > 1] | c[key('k', @x)]", "id('i')", "/a[position() = last()]", "$v//a"}
	names := []string{"current-group", "current-grouping-key", "key", "count", "position", "id", "doc", "last"}
	for _, src := range pats {
		pat, err := ParsePattern(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		for round := 0; round < 2; round++ {
			for _, name := range names {
				want := false
				for _, alt := range pat.alts {
					want = want || exprUsesFunc(alt, name)
				}
				for _, alt := range pat.exprAlts {
					want = want || exprUsesFunc(alt, name)
				}
				if got := pat.UsesFunction(name); got != want {
					t.Errorf("%s uses %s: %v, want %v", src, name, got, want)
				}
			}
		}
	}
}
