package xpath

import (
	"slices"
	"strings"
	"testing"
	"unicode"
)

func TestCollationReorder(t *testing.T) {
	words := strings.Fields("Zug αβγ ابجد 42 ёж _x €5 apple ελλάς Éa かな 漢字 カナ 7 אבג")
	for query, want := range map[string]string{
		"":                                  "_x €5 42 7 apple Éa Zug αβγ ελλάς ёж אבג ابجد かな カナ 漢字",
		"reorder=Grek,Latn":                 "_x €5 42 7 αβγ ελλάς apple Éa Zug ёж אבג ابجد かな カナ 漢字",
		"reorder=digit,Grek,Latn":           "_x €5 42 7 αβγ ελλάς apple Éa Zug ёж אבג ابجد かな カナ 漢字",
		"reorder=Latn,digit":                "_x €5 apple Éa Zug 42 7 αβγ ελλάς ёж אבג ابجد かな カナ 漢字",
		"reorder=Hani,Kana,Zzzz,Latn":       "_x €5 42 7 漢字 かな カナ αβγ ελλάς ёж אבג ابجد apple Éa Zug",
		"reorder=Cyrl,punct":                "€5 42 7 ёж _x apple Éa Zug αβγ ελλάς אבג ابجد かな カナ 漢字",
		"reorder=digit,punct;numeric=yes":   "€5 7 42 _x apple Éa Zug αβγ ελλάς ёж אבג ابجد かな カナ 漢字",
		"reorder=arab,hebr;caseFirst=upper": "_x €5 42 7 ابجد אבג apple Éa Zug αβγ ελλάς ёж かな カナ 漢字",
		"lang=sv;reorder=Cyrl":              "_x €5 42 7 ёж apple Éa Zug αβγ ελλάς אבג ابجد かな カナ 漢字",
		"reorder=Cyrl,Cyrl":                 "_x €5 42 7 apple Éa Zug αβγ ελλάς ёж אבג ابجد かな カナ 漢字",
	} {
		compare, err := resolveCollator(collUCA + "?" + query)
		if err != nil {
			t.Fatal(err)
		}
		got := slices.Clone(words)
		slices.SortStableFunc(got, compare)
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s:\n got %s\nwant %s", query, s, want)
		}
	}
	for _, v := range []string{"Z,digit", "digits", "Cyrl,Cyrl", "Kana,Hira", "", "Latn,"} {
		if _, err := resolveCollator(collUCA + "?fallback=no;reorder=" + v); err == nil {
			t.Errorf("reorder=%s is accepted", v)
		}
	}
	// Strings are equal as they are without it.
	a, _ := resolveCollator(collUCA + "?strength=primary")
	b, _ := resolveCollator(collUCA + "?strength=primary;reorder=Grek,digit")
	for _, x := range append(words, "ÉA", "APPLE", "ea", "") {
		for _, y := range append(words, "ÉA", "APPLE", "ea", "") {
			if (a(x, y) == 0) != (b(x, y) == 0) || b(x, y) != -b(y, x) {
				t.Errorf("%q and %q: %d, reordered %d and %d", x, y, a(x, y), b(x, y), b(y, x))
			}
		}
	}
}

// Every script of package unicode has its code.
func TestScriptCodes(t *testing.T) {
	f := strings.Fields(scriptNames)
	for i := 1; i < len(f); i += 2 {
		if unicode.Scripts[f[i]] == nil || len(f[i-1]) != 4 {
			t.Errorf("%s %s", f[i-1], f[i])
		}
	}
	for name := range unicode.Scripts {
		if name != "Common" && name != "Inherited" && !slices.Contains(f, name) {
			t.Errorf("no code for %s", name)
		}
	}
}

func BenchmarkWeightGroups(b *testing.B) {
	for b.Loop() {
		weightCache.m = nil
		if _, err := resolveCollator(collUCA + "?reorder=Grek"); err != nil {
			b.Fatal(err)
		}
	}
}
