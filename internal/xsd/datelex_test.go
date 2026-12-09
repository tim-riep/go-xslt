package xsd

import (
	"fmt"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xpath"
)

// TestDateLexicalFastMatchesXPath checks that every value dateLexicalFast
// handles gets the verdict xpath.CheckDateTimeLexical gives it, and that it
// handles the shapes it is meant for.
func TestDateLexicalFastMatchesXPath(t *testing.T) {
	check := func(prim xpath.AtomType, v string, want bool) {
		handled, valid := dateLexicalFast(prim, v)
		if handled != want {
			t.Errorf("%s %q: handled %v, want %v", prim.String(), v, handled, want)
			return
		}
		if !handled {
			return
		}
		h, err := xpath.CheckDateTimeLexical(prim, v)
		if !h {
			t.Fatalf("CheckDateTimeLexical does not handle %s", prim.String())
		}
		if valid != (err == nil) {
			t.Errorf("%s %q: fast %v, general %v (%v)", prim.String(), v, valid, err == nil, err)
		}
	}
	years := []int{0, 1, 4, 100, 400, 1900, 1972, 2000, 2023, 2024, 2100, 9999}
	for _, y := range years {
		for mo := 0; mo <= 13; mo++ {
			for dy := 0; dy <= 32; dy++ {
				d := fmt.Sprintf("%04d-%02d-%02d", y, mo, dy)
				check(xpath.XSdate, d, true)
				check(xpath.XSdateTime, d, false)
				for _, hh := range []int{0, 1, 12, 23, 24, 25, 99} {
					for _, mm := range []int{0, 1, 59, 60, 99} {
						for _, ss := range []int{0, 30, 59, 60, 99} {
							dt := fmt.Sprintf("%sT%02d:%02d:%02d", d, hh, mm, ss)
							check(xpath.XSdateTime, dt, true)
							check(xpath.XSdateTime, dt+"Z", true)
							check(xpath.XSdate, dt, false)
						}
					}
				}
			}
		}
	}
	// Shapes left to the general path.
	for _, v := range []string{
		"", "2024", "2024-04-1", "2024-04-16 ", " 2024-04-16", "-2024-04-16", "02024-04-16",
		"2024-04-16Z", "2024-04-16+01:00", "2024/04/16", "2024-04-16T", "2024-04-16T09:30",
		"2024-04-16T09:30:00.5", "2024-04-16T09:30:00+01:00", "2024-04-16T09:30:00z",
		"2024-04-16t09:30:00", "2024-04-16T09.30.00", "２024-04-16", "2024-0a-16", "20a4-04-16",
	} {
		check(xpath.XSdate, v, false)
		check(xpath.XSdateTime, v, false)
	}
	for _, prim := range []xpath.AtomType{xpath.XSdateTimeStamp, xpath.XStime, xpath.XSgYear, xpath.XSstring} {
		check(prim, "2024-04-16", false)
		check(prim, "2024-04-16T09:30:00", false)
	}
}
