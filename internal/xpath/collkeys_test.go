package xpath

import (
	"math/rand"
	"strings"
	"testing"
)

// TestCollationKeysCompareLikeStrings compares the order of the keys of a
// collation with that of the strings they are made of.
func TestCollationKeysCompareLikeStrings(t *testing.T) {
	const uca = collUCA + "?"
	uris := []string{"", collCodepoint, uca + "lang=de", uca + "lang=sv", uca + "lang=da", uca + "lang=cs", uca + "lang=ja",
		uca + "lang=de-u-co-phonebk", uca + "lang=en;strength=primary", uca + "lang=en;strength=secondary", uca + "lang=en;numeric=yes",
		uca + "lang=en;caseFirst=lower", uca + "strength=tertiary;lang=es", uca + "lang=ko", uca + "lang=ar", uca + "lang=hu;strength=1"}
	alphabet := []string{"a", "A", "ä", "a\u0308", "b", "B", "c", "ch", "Ch", "å", "aa", "Aa", "z", "ø", "ß", "ss", "é", "e\u0301", "\u0301", "1", "2", "10", "007",
		" ", "-", "_", ".", "", "あ", "ア", "ｱ", "漢", "한", "\u1112\u1161", "ا", "ب", "\u064e", "😀", "\xff", "\u200d", "dz", "Dž", "ﬀ", "Ⅳ", "²", "\u0000", "\t", "cs", "ny"}
	r := rand.New(rand.NewSource(3))
	word := func() string {
		var b strings.Builder
		for range r.Intn(6) {
			b.WriteString(alphabet[r.Intn(len(alphabet))])
		}
		return b.String()
	}
	for _, uri := range uris {
		compare, keys, err := ResolveCollatorKeys(uri)
		if err != nil || keys == nil {
			t.Fatalf("%s: no keys: %v", uri, err)
		}
		strs := make([]string, 3000)
		for i := range strs {
			if i > 0 && r.Intn(3) == 0 {
				strs[i] = strs[i-1] + word()
			} else {
				strs[i] = word()
			}
		}
		made := append([]string{}, strs...)
		keys(made)
		for i := 0; i < 20000; i++ {
			a, b := r.Intn(len(strs)), r.Intn(len(strs))
			if i < len(strs)-1 {
				a, b = i, i+1
			}
			if want, got := sign(compare(strs[a], strs[b])), strings.Compare(made[a], made[b]); want != got {
				t.Fatalf("%s: %q and %q compare as %d, their keys as %d", uri, strs[a], strs[b], want, got)
			}
		}
	}
	for _, uri := range []string{collHTMLCase, uca + "strength=quaternary", uca + "strength=identical", uca + "caseFirst=upper", uca + "caseLevel=yes",
		uca + "backwards=yes", uca + "alternate=shifted", uca + "lang=fr-CA"} {
		if _, keys, err := ResolveCollatorKeys(uri); err != nil || keys != nil {
			t.Errorf("%s: keys that do not tell all of it (%v)", uri, err)
		}
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
