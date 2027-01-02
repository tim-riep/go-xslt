package xpath

import (
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/cldr"
)

// The words of German, French and Italian that are written here are those of the CLDR,
// but for what has two spellings: the hyphens of the French reform of 1990, and how
// Italian joins words above 100.
func TestWordsMatchCLDR(t *testing.T) {
	for lang, limit := range map[string]int64{"de": 1_000_000, "fr": 1_000_000, "it": 100} {
		wl := wordLangFor(lang)
		for n := int64(1); n < limit; n += 1 + n/200 {
			for _, ordinal := range []bool{false, true} {
				w := wl.cardinal(n)
				if ordinal {
					w = wl.ordinal(n, "")
				}
				c, _ := cldr.Spell(lang, n, ordinal, "")
				if c = strings.NewReplacer("-et-", " et ", "mille et un", "mille un").Replace(c); c != w {
					t.Errorf("%s %d %v: %q, CLDR %q", lang, n, ordinal, w, c)
				}
			}
		}
	}
}
