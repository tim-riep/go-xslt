package xmltree

import (
	"slices"
	"strings"
	"testing"
	"unicode"
)

// TestSpaceIsXMLs compares the white space helpers with the four characters of
// XML's production S, for every character unicode.IsSpace takes for a space.
func TestSpaceIsXMLs(t *testing.T) {
	isS := func(r rune) bool { return strings.ContainsRune(" \t\r\n", r) }
	n := 0
	for r := rune(1); r < 0x3100; r++ {
		if !unicode.IsSpace(r) && r > ' ' {
			continue
		}
		n++
		c := string(r)
		for _, s := range []string{c, c + "a", "a" + c, c + " a b" + c + " ", "a" + c + "b", " " + c + c + "\n"} {
			if got, want := TrimSpace(s), strings.TrimFunc(s, isS); got != want {
				t.Errorf("TrimSpace(%q) = %q, want %q", s, got, want)
			}
			if got, want := Fields(s), strings.FieldsFunc(s, isS); !slices.Equal(got, want) {
				t.Errorf("Fields(%q) = %q, want %q", s, got, want)
			}
		}
	}
	if n < 40 {
		t.Fatalf("only %d characters compared", n)
	}
}
