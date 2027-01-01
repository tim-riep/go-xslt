package xpath

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// expandReplByRune is expandRepl written character by character, the reference.
func expandReplByRune(repl, src string, m []int) string {
	var b strings.Builder
	for i := 0; i < len(repl); {
		r, sz := utf8.DecodeRuneInString(repl[i:])
		i += sz
		if r != '$' {
			b.WriteRune(r)
			continue
		}
		if i < len(repl) && repl[i] == '$' {
			b.WriteByte('$')
			i++
			continue
		}
		braced := false
		if i < len(repl) && repl[i] == '{' {
			braced = true
			i++
		}
		start := i
		for i < len(repl) && repl[i] >= '0' && repl[i] <= '9' {
			i++
		}
		if start == i {
			b.WriteByte('$')
			if braced {
				b.WriteByte('{')
			}
			continue
		}
		num, _ := strconv.Atoi(repl[start:i])
		if braced && i < len(repl) && repl[i] == '}' {
			i++
		}
		if num < len(m) && 2*num+1 < len(m) && m[2*num] >= 0 {
			b.WriteString(src[m[2*num]:m[2*num+1]])
		}
	}
	return b.String()
}

func TestExpandReplMatchesByRune(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	parts := []string{"$", "$$", "{", "}", "0", "1", "2", "12", "99999999999", "a", "ü", "\\", " ", "😀"}
	src := "abcdefgh"
	m := []int{0, 8, 1, 3, -1, -1, 4, 4}
	for i := 0; i < 200000; i++ {
		var s string
		for n := rnd.Intn(7); n > 0; n-- {
			s += parts[rnd.Intn(len(parts))]
		}
		if got, want := expandRepl(s, src, m), expandReplByRune(s, src, m); got != want {
			t.Fatalf("%q: %q, want %q", s, got, want)
		}
	}
}
