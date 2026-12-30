package xpath

import (
	"math"
	"math/rand"
	"testing"
)

// What Added says is new is what the known value does not hold.
func TestAddedToMatchesPointers(t *testing.T) {
	r := rand.New(rand.NewSource(5))
	for i := 0; i < 200000; i++ {
		full := make(Sequence, 400)
		for j := range full {
			full[j] = nil
		}
		a := r.Intn(200)
		b := a + 1 + r.Intn(180)
		c := r.Intn(200)
		d := c + 1 + r.Intn(180)
		known, whole := full[a:b], full[c:d]
		if r.Intn(4) == 0 {
			whole = append(Sequence{}, whole...)
			if addedTo(known, whole) != nil {
				t.Fatal("copy")
			}
			continue
		}
		rest := addedTo(known, whole)
		if rest == nil {
			continue
		}
		front := &rest[0] == &whole[0]
		if front && !(c < a && len(rest) == a-c && d == b) { // before
			t.Fatal(a, b, c, d, len(rest), "front")
		}
		if !front && !(c >= a && c < b && d > b && len(rest) == d-b) {
			t.Fatal(a, b, c, d, len(rest), "back")
		}
	}
}

// The part of a string between two positions is what F&O 3.1 §5.4.3 says, character by
// character, also where a byte is no character.
func TestSubstringMatchesDefinition(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	pieces := []string{"a", "ä", "€", "😀", "b", "\xff", "\xe2\x82"}
	num := []float64{math.NaN(), math.Inf(1), math.Inf(-1), 0, 1, 2, 3, 1.5, 2.5, -1, -3.5, 1e18, 0.5, 5, 6, 7}
	for i := range 60000 {
		s, kinds := "", 5
		if i%4 == 0 {
			kinds = 7
		}
		for j := r.Intn(9); j > 0; j-- {
			s += pieces[r.Intn(kinds)]
		}
		a, b := num[r.Intn(len(num))], num[r.Intn(len(num))]
		args, end := []Object{s, a}, math.Inf(1)
		if r.Intn(3) > 0 {
			args, end = append(args, b), roundHalfUp(a)+roundHalfUp(b)
		}
		want := ""
		for i, c := range []rune(s) {
			if p := float64(i + 1); p >= roundHalfUp(a) && p < end {
				want += string(c)
			}
		}
		if v, err := fnSubstring(nil, args); err != nil || ToString(v) != want {
			t.Fatalf("%q %v: %q, want %q, %v", s, args[1:], v, want, err)
		}
	}
}
