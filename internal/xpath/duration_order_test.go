package xpath

import (
	"fmt"
	"testing"
	"time"
)

func TestCompareDurations(t *testing.T) {
	for m := -30000; m < 60000; m += 7 {
		d := firstOfMonth(m+1) - firstOfMonth(m)
		y, mo := floorDiv(m, 12), m-12*floorDiv(m, 12)
		if want := time.Date(y, time.Month(mo+2), 0, 0, 0, 0, 0, time.UTC).Day(); d != want {
			t.Fatalf("%d-%02d has %d days, want %d", y, mo+1, d, want)
		}
	}
	dur := func(s string) *Atomic {
		a, err := CastTo(NewString(s), XSduration)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	compare := func(a, b string, want string) {
		t.Helper()
		got := "<>"
		if c, ok := CompareDurations(dur(a), dur(b)); ok {
			got = [...]string{"<", "=", ">"}[c+1]
		}
		if got != want {
			t.Errorf("%s %s %s, want %s", a, got, b, want)
		}
	}
	// The table of XSD 1.0 Part 2 §3.2.6.2 and the day ranges after it (whose 276
	// days for P9M none of the four dates gives).
	for _, r := range [][3]int{{12, 365, 366}, {1, 28, 31}, {5, 150, 153}, {2, 59, 62}, {3, 89, 92}, {4, 120, 123}, {6, 181, 184}, {7, 212, 215}, {8, 242, 245}, {9, 273, 275}, {10, 303, 306}, {11, 334, 337}, {13, 393, 397}} {
		months := fmt.Sprintf("P%dM", r[0])
		for d := r[1] - 3; d <= r[2]+3; d++ {
			want := "<>"
			if d < r[1] {
				want = ">"
			} else if d > r[2] {
				want = "<"
			}
			compare(months, fmt.Sprintf("P%dD", d), want)
		}
	}
	compare("P1Y", "P12M", "=")
	compare("-P1M", "-P27D", "<")
	compare("P1M", "P27DT23H59M59.9S", ">")
	compare("PT0.1S", "PT0.2S", "<")
	compare("P1DT1S", "PT24H", ">")
}
