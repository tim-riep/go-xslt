package cldr

import (
	"strings"
	"testing"
)

// Every public rule of every language writes every whole number, or there is a reason.
func TestEveryRuleWrites(t *testing.T) {
	data.once.Do(load)
	if len(data.names) < 300 || len(data.rules) < 90 {
		t.Fatalf("%d locales, %d languages with rules", len(data.names), len(data.rules))
	}
	numbers := []int64{0, 1, 2, 3, 5, 9, 10, 11, 12, 19, 20, 21, 22, 75, 99, 100, 101, 110, 111, 121, 200, 999, 1000, 1001, 1100, 1999, 2000,
		10_000, 12_345, 100_000, 999_999, 1_000_000, 1_234_567, 2_000_000, 999_999_999, 1_000_000_001, 1_000_000_000_000, 123_456_789_012_345, maxNumber}
	for tag, r := range data.rules {
		r.once.Do(r.parse)
		for _, name := range r.list {
			for _, n := range numbers {
				s, ok := r.format(name, n)
				if strings.Contains(s, number) && (n > 9999 || strings.HasSuffix(name, "-latn")) {
					continue // (no words for it: the rule writes digits)
				}
				if !ok || strings.ContainsAny(s, "<>[]|%") || strings.TrimSpace(s) == "" {
					t.Errorf("%s %s: %d gives %q, %v", tag, name, n, s, ok)
				}
			}
		}
	}
}

func TestSpell(t *testing.T) {
	for _, c := range []struct {
		lang, variant string
		n             int64
		ordinal       bool
		want          string
	}{
		{"ru", "", 2_000_001, false, "два миллиона один"},
		{"ru", "", 5_000, false, "пять тысяч"},
		{"ar", "", 21, false, "واحد وعشرون"},
		{"hi", "", 21, false, "इक्कीस"},
		{"ko", "", 21, false, "이십일"},
		{"zh-Hant-TW", "", 10_001, false, "一萬零一"},
		{"zh", "", 105, false, "一百〇五"},
		{"da", "", 50, false, "halvtreds"},
		{"sr", "", 3, false, "три"},
		{"sr-Latn", "", 3, false, "tri"},
		{"es", "-a", 1, true, "primera"},
		{"pt", "%spellout-cardinal-feminine", 2, false, "duas"},
	} {
		if got, _ := Spell(c.lang, c.n, c.ordinal, c.variant); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	if _, ok := Spell("en", 1, false, ""); ok {
		t.Error("English has its own words")
	}
	if _, ok := Spell("de", maxNumber+1, false, ""); ok {
		t.Error("a number too large")
	}
}

func TestNames(t *testing.T) {
	for tag, want := range map[string]string{"de-AT": "Jänner", "de": "Januar", "nb": "januar", "no-NO": "januar", "pt-PT": "janeiro",
		"zh-HK": "1月", "FR_ca": "janvier", "iw": "ינואר", "sr-Latn-RS": "januar", "tl": "Enero"} {
		if got := For(tag).Month(Gregorian, 1, true, false); got != want {
			t.Errorf("%s: %q, want %q", tag, got, want)
		}
	}
	for _, tag := range []string{"", "xib", "-", "123"} {
		if n := For(tag); n != nil {
			t.Errorf("%q: %s", tag, n.Tag)
		}
	}
	// Nothing is missing that a language must have.
	for tag, n := range data.names {
		if tag == "en" {
			continue
		}
		for i := 1; i <= 12; i++ {
			for _, alone := range []bool{false, true} {
				if n.Month(Gregorian, i, true, alone) == "" || i <= 7 && n.Day(i, true, alone) == "" {
					t.Errorf("%s has no name %d", tag, i)
				}
			}
		}
	}
}
