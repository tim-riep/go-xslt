package xsd

import "github.com/tim-riep/go-xslt/internal/xpath"

// dateLexicalFast decides the common xs:date and xs:dateTime lexical forms
// without the general parser: a four-digit year and no timezone (xs:date
// "2024-04-16"), or that date with a time of whole seconds and "Z" or no
// timezone (xs:dateTime "2024-04-16T09:30:00Z"), and an xs:gYear of four
// digits. handled reports whether
// the value has one of these shapes; valid is then exactly the verdict
// xpath.CheckDateTimeLexical reaches for it (TestDateLexicalFastMatchesXPath
// compares the two over every month, day and time field value): the month
// in 1..12, the day in the month (proleptic Gregorian, year 0000 a leap
// year like xpath's buildTime), the hour below 24 or 24:00:00 exactly,
// minute and second below 60. Anything else — a sign, a longer year, an
// offset, a fraction, white space — is left to the general path. Every
// date and dateTime an instance holds went through the general parser,
// which matched the grammar, converted every field through strconv and
// built a time.Time it then discarded (3 % of an XSD validation of a
// document with one date per record).
func dateLexicalFast(prim xpath.AtomType, v string) (handled, valid bool) {
	switch prim {
	case xpath.XSdate, xpath.XSdateTime:
	case xpath.XSgYear:
		if len(v) != 4 {
			return false, false
		}
		_, ok1 := twoDigits(v, 0)
		_, ok2 := twoDigits(v, 2)
		return ok1 && ok2, true
	default:
		return false, false
	}
	if len(v) < 10 || v[4] != '-' || v[7] != '-' {
		return false, false
	}
	y, ok1 := twoDigits(v, 0)
	y2, ok2 := twoDigits(v, 2)
	mo, ok3 := twoDigits(v, 5)
	dy, ok4 := twoDigits(v, 8)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return false, false
	}
	year := y*100 + y2
	if prim == xpath.XSdate {
		if len(v) != 10 {
			return false, false
		}
		return true, dayOK(year, mo, dy)
	}
	// xs:dateTime: "Thh:mm:ss" and an optional "Z".
	if len(v) != 19 && !(len(v) == 20 && v[19] == 'Z') {
		return false, false
	}
	if v[10] != 'T' || v[13] != ':' || v[16] != ':' {
		return false, false
	}
	hh, ok1 := twoDigits(v, 11)
	mm, ok2 := twoDigits(v, 14)
	ss, ok3 := twoDigits(v, 17)
	if !ok1 || !ok2 || !ok3 {
		return false, false
	}
	if !dayOK(year, mo, dy) || mm > 59 || ss > 59 {
		return true, false
	}
	if hh > 24 || hh == 24 && (mm != 0 || ss != 0) {
		return true, false
	}
	return true, true
}

// twoDigits is the value of the two ASCII digits at v[i:i+2], which must
// exist; ok is false when either byte is not a digit.
func twoDigits(v string, i int) (n int, ok bool) {
	a, b := v[i]-'0', v[i+1]-'0'
	return int(a)*10 + int(b), a <= 9 && b <= 9
}

// dayOK reports whether month mo and day dy name a day of year (the
// proleptic Gregorian calendar, as xpath's daysInMonth has it).
func dayOK(year, mo, dy int) bool {
	if mo < 1 || mo > 12 || dy < 1 {
		return false
	}
	switch mo {
	case 4, 6, 9, 11:
		return dy <= 30
	case 2:
		if (year%4 == 0 && year%100 != 0) || year%400 == 0 {
			return dy <= 29
		}
		return dy <= 28
	}
	return dy <= 31
}
