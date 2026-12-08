package xpath

import (
	"math/rand"
	"testing"
	"unicode/utf8"
)

// allValidXMLChars reads eight bytes a word; this checks it against the
// rune-by-rune definition over random texts of every length around the
// word boundaries, with the C0 controls, DEL, the surrogate and
// non-character ranges, multi-byte characters and invalid UTF-8 among the
// bytes.
func TestAllValidXMLCharsMatchesRunes(t *testing.T) {
	want := func(s string) bool {
		for i := 0; i < len(s); {
			r, size := utf8.DecodeRuneInString(s[i:])
			if !isValidXMLChar(r) {
				return false
			}
			i += size
		}
		return true
	}
	pieces := []string{"a", " ", "\t", "\n", "\r", "\x00", "\x01", "\x1f", "\x7f", "é", "€", "\U0001F600", "￾", "￿", "�", "\xff", "\xed\xa0\x80", "0123456789abcdef"}
	rnd := rand.New(rand.NewSource(11))
	for trial := 0; trial < 20000; trial++ {
		n := rnd.Intn(24)
		b := make([]byte, 0, 64)
		for i := 0; i < n; i++ {
			p := pieces[0]
			if rnd.Intn(3) == 0 {
				p = pieces[rnd.Intn(len(pieces))]
			}
			b = append(b, p...)
		}
		s := string(b)
		if got := allValidXMLChars(s); got != want(s) {
			t.Fatalf("%q: %v, want %v", s, got, !got)
		}
	}
}
