package xpath

import (
	"fmt"
	"math/rand"
	"regexp"
	"testing"
	"time"
)

// scanDuration accepts and finds what the regular expression of the lexical
// form does.
func TestScanDurationMatchesPattern(t *testing.T) {
	re := regexp.MustCompile(`^(-)?P(?:(\d+)Y)?(?:(\d+)M)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+(?:\.\d+)?)S)?)?$`)
	r := rand.New(rand.NewSource(5))
	parts := []string{"-", "P", "T", "1Y", "12M", "3D", "4H", "5M", "6S", "7.25S", "1", ".", "S", "M", "0Y", "1.5D", "+", " ", ".5S", "6.S", "é", "999999999999999999999Y"}
	valid := 0
	check := func(s string) {
		m := re.FindStringSubmatch(s)
		want := m != nil
		if want {
			some, inTime := false, false
			for i, x := range m[2:] {
				some = some || x != ""
				inTime = inTime || i >= 3 && x != ""
			}
			want = some && (inTime || !containsT(s))
		}
		got, ok := scanDuration(s)
		if ok != want {
			t.Fatalf("scanDuration(%q) = %v, want %v", s, ok, want)
		}
		if !ok {
			return
		}
		valid++
		for i := range got {
			if got[i] != m[i+1] {
				t.Fatalf("scanDuration(%q) = %q, want %q", s, got, m[1:])
			}
		}
	}
	for i := 0; i < 200000; i++ {
		s := ""
		if i%2 == 0 { // nearly one
			for _, p := range []string{"-", "P", "1Y", "2M", "3D", "T", "4H", "5M", "6.5S"} {
				if r.Intn(3) > 0 || p == "P" {
					s += p
				}
			}
		} else {
			for n := r.Intn(8); n >= 0; n-- {
				s += parts[r.Intn(len(parts))]
			}
		}
		check(s)
	}
	if valid < 10000 {
		t.Errorf("only %d valid durations", valid)
	}
}

func containsT(s string) bool {
	for _, c := range s {
		if c == 'T' {
			return true
		}
	}
	return false
}

// The dates, times and durations are written as fmt and time.Format write them.
func TestDateTimeTextMatchesFormat(t *testing.T) {
	year := func(y int) string {
		if y < 0 {
			return fmt.Sprintf("-%04d", -y)
		}
		return fmt.Sprintf("%04d", y)
	}
	zone := func(off int) string {
		switch {
		case off == 0:
			return "Z"
		case off < 0:
			return fmt.Sprintf("-%02d:%02d", -off/3600, -off%3600/60)
		}
		return fmt.Sprintf("+%02d:%02d", off/3600, off%3600/60)
	}
	for _, y := range []int{0, 1, 9, 10, 99, 100, 999, 1000, 2024, 9999, 10000, 123456, -1, -12, -999, -1000, -20000} {
		if got := string(appendYear(nil, y)); got != year(y) {
			t.Errorf("year %d: %q, want %q", y, got, year(y))
		}
		for _, off := range []int{0, 3600, -3600, 14 * 3600, -14 * 3600, 5*3600 + 1800, -34200, 60, -60} {
			for _, ns := range []int{0, 500000000, 1, 123456789} {
				tm := time.Date(y, 3, 7, 13, 5, 9, ns, time.FixedZone("", off))
				month, day := int(tm.Month()), tm.Day()
				for typ, want := range map[AtomType]string{
					XSdateTime: tm.Format("2006-01-02T15:04:05.999999999"), XSdate: tm.Format("2006-01-02"), XStime: tm.Format("15:04:05.999999999"),
					XSgYear: year(y), XSgYearMonth: fmt.Sprintf("%s-%02d", year(y), month), XSgMonth: fmt.Sprintf("--%02d", month),
					XSgMonthDay: fmt.Sprintf("--%02d-%02d", month, day), XSgDay: fmt.Sprintf("---%02d", day),
				} {
					if got := formatDateTime(typ, tm, false); got != want {
						t.Errorf("%s: %q, want %q", typ, got, want)
					}
					if got := formatDateTime(typ, tm, true); got != want+zone(off) {
						t.Errorf("%s: %q, want %q", typ, got, want+zone(off))
					}
				}
			}
		}
	}
}
