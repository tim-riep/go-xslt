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
