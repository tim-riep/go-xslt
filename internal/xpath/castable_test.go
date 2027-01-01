package xpath

import (
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What castable and cast say of a plain node by its text is what CastTo gives.
func TestCastablePlainMatchesGeneral(t *testing.T) {
	texts := []string{"", " ", "x", "1", "01", "+1", "-1", "--1", "1.", ".", ".5", "1.5", "1.5.2", "1e3", "INF", "-INF", "+INF", "NaN", "0x1", "1_0", "127", "128", "-128", "-129", "255", "256", "65535", "65536", "2147483647", "2147483648", "9223372036854775807", "9223372036854775808", "18446744073709551615", "18446744073709551616", "123456789012345678901234567890", "-0", "+0", "true", "TRUE", " true ", "\u00a01", "1 2", "2024-05-17", "2024-02-30", "2024-13-01", "0000-01-01", "-0001-01-01", "2024-05-17Z", "2024-05-17+14:00", "2024-05-17+15:00", "2024-05-17T10:00:00", "2024-05-17T24:00:00", "2024-05-17T24:00:01", "2024-05-17T10:00:00Z", "10:00:00", "24:00:00", "25:00:00", "99999999999-01-01", "1234567890123456789.5", "0.0000000000000000000001", "\n5\t"}
	r := rand.New(rand.NewSource(1))
	const letters = "0123456789+-.:TZeE INFax"
	for range 4000 {
		b := []byte(texts[r.Intn(len(texts))])
		if p := r.Intn(len(b) + 1); p < len(b) && r.Intn(2) == 0 {
			b[p] = letters[r.Intn(len(letters))]
		} else {
			b = append(b[:p], append([]byte{letters[r.Intn(len(letters))]}, b[p:]...)...)
		}
		texts = append(texts, string(b))
	}
	answers := 0
	for _, s := range texts {
		nd := xmltree.NewText(s)
		for typ := range atomTypeNames {
			want, werr := CastTo(nd, typ)
			if yes, sure := castableLexical(s, typ); sure {
				answers++
				if yes != (werr == nil) {
					t.Errorf("%q castable as %v: %v, but the cast %v", s, typ, yes, werr)
				}
			}
			got, ok, err := castLexical(s, typ)
			switch {
			case !ok:
			case (err == nil) != (werr == nil) || err != nil && err.Error() != werr.Error():
				t.Errorf("%q as %v: %v, want %v", s, typ, err, werr)
			case err == nil && got.Lexical() != want.Lexical():
				t.Errorf("%q as %v: %s, want %s", s, typ, got.Lexical(), want.Lexical())
			}
		}
	}
	if answers < 40000 {
		t.Errorf("only %d answers", answers)
	}
}
