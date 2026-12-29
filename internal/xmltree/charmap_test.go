package xmltree

import (
	"math/rand"
	"strings"
	"testing"
)

// TestMapCharsMatchesDefinition compares mapChars with what a character map says
// (Serialization 3.1 §11): a mapped character is written as its replacement, what
// stands between two of them is normalized and escaped by itself.
func TestMapCharsMatchesDefinition(t *testing.T) {
	alphabet := []rune("ab0<&é\u00a0\U0001F600e\u0301\u007f")
	maps := []map[rune]string{
		{'0': "&zero;"}, {'<': "[", '&': ""}, {'é': "e'", 'a': "A"},
		{'\u00a0': "&nbsp;"}, {'\U0001F600': ":)", '\u0301': "'"}, {'\u007f': "DEL", 'b': "<b>"},
	}
	esc := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "&", "&amp;"), "<", "&lt;") }
	rnd := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		m := maps[i%len(maps)]
		opts := SerializeOptions{CharacterMap: m}
		if i%3 == 0 {
			opts.NormalizationForm = "NFC"
		}
		s := newSerializer(new(textOut), opts)
		in := make([]rune, rnd.Intn(8))
		for k := range in {
			in[k] = alphabet[rnd.Intn(len(alphabet))]
		}
		want, run := "", ""
		for _, r := range append(in[:len(in):len(in)], -1) {
			rep, mapped := m[r]
			if r >= 0 && !mapped {
				run += string(r)
				continue
			}
			if run != "" {
				want += esc(s.normalize(run))
			}
			want, run = want+rep, ""
		}
		if got := s.mapChars(string(in), esc); got != want {
			t.Fatalf("%q with %v: %q, want %q", string(in), m, got, want)
		}
	}
}
