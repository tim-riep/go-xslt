// Package calendar converts dates of the Gregorian calendar into other ones. Days are
// counted from 1 January of the year 1, which is day 1. The rules are the usual
// arithmetical ones, so a day may differ from one that is fixed by observing the moon or
// the sun.
package calendar

// Kind is a calendar.
type Kind int

const (
	Gregorian Kind = iota
	Julian         // the Old Style
	Hebrew         // the Jewish calendar
	Islamic        // the tabular one: leap years 2, 5, 7, 10, 13, 16, 18, 21, 24, 26 and 29 of 30
	Persian        // the solar Hijri calendar of Iran and Afghanistan, by its cycle of 33 years
	Indian         // the national calendar of India, in the Saka era
	Ethiopic       // in the era of the Incarnation
	Buddhist       // that of Thailand: Gregorian dates, years from 543 BC on
	Japanese       // Gregorian dates, years of the emperors' reigns from Meiji on
)

// Date is a day in a calendar.
type Date struct {
	// Year is counted in the era, from 1 on.
	Year int
	// Era is 0 for the one that counts on, 1 for the one before it, which counts back.
	// In the Japanese calendar it is 1 (Meiji) to 5 (Reiwa), and 0 before Meiji, where
	// the years are those of the Gregorian calendar.
	Era int
	// Month is the place of the month in its year. Name is its number among the names:
	// another one only in the Hebrew calendar, where the names are Tishri, Heshvan,
	// Kislev, Tevet, Shevat, Adar I, Adar, Nisan, Iyar, Sivan, Tammuz, Av, Elul, and, as
	// number 14, Adar II.
	Month, Name int
	Day         int
	YearDay     int // from 1 on
	Week        int // of the year: the first one is that with its first Thursday
	MonthWeek   int // of the month, in the same way
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func mod(a, b int64) int64 { return a - b*floorDiv(a, b) }

// system is a calendar: the day on which a month begins. months is how many a year has.
type system struct {
	months func(y int64) int64
	start  func(y, m int64) int64
	about  func(day int64) int64 // a year near that of the day
}

func twelve(int64) int64 { return 12 }

// Of gives the day number day in the calendar k. Day numbers are those of a date of the
// year -2^31 to 2^31.
func Of(k Kind, day int64) Date {
	s := systemOf(k)
	y := s.about(day)
	for s.start(y, 1) > day {
		y--
	}
	for s.start(y+1, 1) <= day {
		y++
	}
	m := int64(1)
	for m < s.months(y) && s.start(y, m+1) <= day {
		m++
	}
	d := Date{Month: int(m), Name: int(m), Day: int(day-s.start(y, m)) + 1, YearDay: int(day-s.start(y, 1)) + 1}
	// The week is that of its Thursday.
	thursday := day - mod(day-1, 7) + 3
	wy := y
	if thursday < s.start(y, 1) {
		wy--
	} else if thursday >= s.start(y+1, 1) {
		wy++
	}
	d.Week = int(thursday-s.start(wy, 1))/7 + 1
	first := s.start(y, m)
	switch {
	case thursday < first && m > 1:
		first = s.start(y, m-1)
	case thursday < first:
		first = s.start(y-1, s.months(y-1))
	case m < s.months(y) && thursday >= s.start(y, m+1):
		first = s.start(y, m+1)
	case m == s.months(y) && thursday >= s.start(y+1, 1):
		first = s.start(y+1, 1)
	}
	d.MonthWeek = int(thursday-first)/7 + 1

	switch k {
	case Hebrew:
		if leapHebrew(y) {
			if m == 7 {
				d.Name = 14
			}
		} else if m >= 6 {
			d.Name = int(m) + 1
		}
	case Japanese:
		for i := len(reigns) - 1; i >= 0; i-- {
			if day >= reigns[i].from {
				d.Era, d.Year = i+1, int(y-reigns[i].year)+1
				return d
			}
		}
	case Buddhist:
		y += 543
	}
	if y > 0 {
		d.Year = int(y)
	} else {
		d.Year, d.Era = int(1-y), 1
	}
	if k == Japanese {
		d.Era = 0
	}
	return d
}

// reigns are the eras of Japan since it has the Gregorian calendar, and that in which it
// came: their first day and the year that is their first.
var reigns = [...]struct{ from, year int64 }{
	{gregorian(1868, 10, 23), 1868}, {gregorian(1912, 7, 30), 1912}, {gregorian(1926, 12, 25), 1926},
	{gregorian(1989, 1, 8), 1989}, {gregorian(2019, 5, 1), 2019},
}

func leapGregorian(y int64) bool { return mod(y, 4) == 0 && mod(y, 100) != 0 || mod(y, 400) == 0 }

// gregorian is the day number of a Gregorian date, the year counted with a year 0.
func gregorian(y, m, d int64) int64 {
	p := y - 1
	n := 365*p + floorDiv(p, 4) - floorDiv(p, 100) + floorDiv(p, 400) + (367*m-362)/12 + d
	if m > 2 {
		if n--; !leapGregorian(y) {
			n--
		}
	}
	return n
}

// DayNumber is the number of a day given in the Gregorian calendar; the year before the
// year 1 is 0.
func DayNumber(year, month, day int) int64 {
	return gregorian(int64(year), int64(month), int64(day))
}

func julian(y, m, d int64) int64 {
	p := y - 1
	n := -2 + 365*p + floorDiv(p, 4) + (367*m-362)/12 + d
	if m > 2 {
		if n--; mod(y, 4) != 0 {
			n--
		}
	}
	return n
}

func leapHebrew(y int64) bool { return mod(7*y+1, 19) < 7 }

// hebrewYear is the day before which 1 Tishri of the year y stands, from the epoch on,
// with the postponements.
func hebrewElapsed(y int64) int64 {
	months := floorDiv(235*y-234, 19)
	parts := 12084 + 13753*months
	day := 29*months + floorDiv(parts, 25920)
	if mod(3*(day+1), 7) < 3 {
		day++
	}
	return day
}

func hebrewNewYear(y int64) int64 {
	before, at, after := hebrewElapsed(y-1), hebrewElapsed(y), hebrewElapsed(y+1)
	n := int64(-1373427) - 1 + at + 1
	if after-at == 356 {
		n += 2
	} else if at-before == 382 {
		n++
	}
	return n
}

func hebrewStart(y, m int64) int64 {
	day := hebrewNewYear(y)
	length := hebrewNewYear(y+1) - day
	leap := leapHebrew(y)
	for i := int64(1); i < m; i++ {
		n := i // as in a year with 13 months
		if !leap && i >= 6 {
			n++
		}
		switch n {
		case 2: // Heshvan, long in a year of 355 or 385 days
			day += 29
			if length%10 == 5 {
				day++
			}
		case 3: // Kislev, short in one of 353 or 383
			day += 30
			if length%10 == 3 {
				day--
			}
		case 1, 5, 6, 8, 10, 12:
			day += 30
		default:
			day += 29
		}
	}
	return day
}

func systemOf(k Kind) system {
	switch k {
	case Julian:
		return system{twelve, func(y, m int64) int64 { return julian(y, m, 1) },
			func(d int64) int64 { return floorDiv(4*(d+1)+1464, 1461) }}
	case Hebrew:
		return system{func(y int64) int64 {
			if leapHebrew(y) {
				return 13
			}
			return 12
		}, hebrewStart, func(d int64) int64 { return floorDiv((d+1373427)*98496, 35975351) + 1 }}
	case Islamic:
		return system{twelve, func(y, m int64) int64 {
			return 227015 + 354*(y-1) + floorDiv(3+11*y, 30) + 29*(m-1) + m/2
		}, func(d int64) int64 { return floorDiv(30*(d-227015)+10646, 10631) }}
	case Persian:
		return system{twelve, func(y, m int64) int64 {
			n := 226895 + 365*(y-1) + floorDiv(8*y+21, 33) + 31*(m-1)
			if m > 7 {
				n -= m - 7
			}
			return n
		}, func(d int64) int64 { return floorDiv(33*(d-226895)+3, 12053) + 1 }}
	case Indian:
		return system{twelve, func(y, m int64) int64 {
			g := y + 78
			if m == 1 {
				if leapGregorian(g) {
					return gregorian(g, 3, 21)
				}
				return gregorian(g, 3, 22)
			}
			n := gregorian(g, 4, 21) + 31*(m-2)
			if m > 7 {
				n -= m - 7
			}
			return n
		}, func(d int64) int64 { return floorDiv(400*d, 146097) - 78 }}
	case Ethiopic:
		return system{func(int64) int64 { return 13 }, func(y, m int64) int64 {
			return 2796 + 365*(y-1) + floorDiv(y, 4) + 30*(m-1)
		}, func(d int64) int64 { return floorDiv(4*(d-2796)+1463, 1461) }}
	}
	return system{twelve, func(y, m int64) int64 { return gregorian(y, m, 1) },
		func(d int64) int64 { return floorDiv(400*d, 146097) + 1 }}
}
