package xpath

import "testing"

// TestDatePictureCorrections: F&O 3.1 §9.8.4.1.
func TestDatePictureCorrections(t *testing.T) {
	const dt = `xs:dateTime('2024-02-29T23:59:59.567Z')`
	tyCheck(t, []tyCase{
		{`format-date(xs:date('2024-02-29'), ']')`, "!FOFD1340"}, // a bracket must be doubled
		{`format-date(xs:date('2024-02-29'), '[[[D]]]')`, "[29]"},
		{`format-dateTime(` + dt + `, '[P]|[PN]|[PNn]|[P1]|[P01]|[PW]|[PNo]')`, "pm|PM|Pm|pm|pm|pm|PM"}, // a name has no number
		{`format-dateTime(` + dt + `, '[f1o]|[f001c]|[f1]')`, "567|567|567"},
	})
}
