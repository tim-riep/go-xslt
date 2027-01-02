package calendar

import (
	"fmt"
	"testing"
	"time"
)

// Days of the calendars that are known from elsewhere: holidays, historical
// dates and the epochs.
func TestKnownDays(t *testing.T) {
	for _, c := range []struct {
		k       Kind
		g, want string
	}{
		{Julian, "1582-10-15", "1582-10-5/0"}, {Julian, "1502-01-11", "1502-1-1/0"}, {Julian, "1917-11-07", "1917-10-25/0"},
		{Julian, "2000-02-29", "2000-2-16/0"}, {Julian, "-0043-03-13", "44-3-15/1"}, {Julian, "0001-01-01", "1-1-3/0"},
		{Hebrew, "2026-09-12", "5787-1-1/0"}, {Hebrew, "1948-05-14", "5708-9-5/0"}, {Hebrew, "2024-02-10", "5784-6-1/0"}, {Hebrew, "2024-03-11", "5784-7-1/0"},
		{Hebrew, "2025-03-14", "5785-6-14/0"}, {Hebrew, "-0586-07-24", "3174-11-10/0"}, {Hebrew, "2024-04-23", "5784-8-15/0"},
		{Islamic, "0622-07-19", "1-1-1/0"}, {Islamic, "0622-07-18", "1-12-29/1"}, {Islamic, "1945-11-12", "1364-12-6/0"}, {Islamic, "2000-04-06", "1421-1-1/0"},
		{Persian, "2024-03-20", "1403-1-1/0"}, {Persian, "2025-03-20", "1403-12-30/0"}, {Persian, "2025-03-21", "1404-1-1/0"}, {Persian, "1979-02-11", "1357-11-22/0"}, {Persian, "1945-11-12", "1324-8-21/0"},
		{Indian, "2024-03-21", "1946-1-1/0"}, {Indian, "2023-03-22", "1945-1-1/0"}, {Indian, "1957-03-22", "1879-1-1/0"}, {Indian, "2024-01-01", "1945-10-11/0"},
		{Ethiopic, "2007-09-12", "2000-1-1/0"}, {Ethiopic, "2023-09-11", "2015-13-6/0"}, {Ethiopic, "2024-01-07", "2016-4-28/0"}, {Ethiopic, "1945-11-12", "1938-3-3/0"},
		{Buddhist, "2024-02-29", "2567-2-29/0"},
		{Japanese, "2019-04-30", "31-4-30/4"}, {Japanese, "2019-05-01", "1-5-1/5"}, {Japanese, "1989-01-07", "64-1-7/3"}, {Japanese, "1989-01-08", "1-1-8/4"},
		{Japanese, "1926-12-25", "1-12-25/3"}, {Japanese, "1912-07-29", "45-7-29/1"}, {Japanese, "1868-10-22", "1868-10-22/0"}, {Japanese, "-0043-03-13", "44-3-13/0"},
		{Gregorian, "2000-02-29", "2000-2-29/0"}, {Gregorian, "0000-12-31", "1-12-31/1"},
	} {
		y, m, d := 0, 0, 0
		if _, err := fmt.Sscanf(c.g, "%d-%d-%d", &y, &m, &d); err != nil {
			t.Fatal(err)
		}
		got := Of(c.k, DayNumber(y, m, d))
		if s := fmt.Sprintf("%d-%d-%d/%d", got.Year, got.Month, got.Day, got.Era); s != c.want {
			t.Errorf("calendar %d, %s: %s, want %s", c.k, c.g, s, c.want)
		}
	}
}

// Every day follows the one before, in every calendar, and the Gregorian one is that of
// package time.
func TestDaysFollow(t *testing.T) {
	longest := map[Kind]int{Julian: 366, Hebrew: 385, Islamic: 355, Persian: 366, Indian: 366, Ethiopic: 366, Gregorian: 366, Buddhist: 366, Japanese: 366}
	for k, year := range longest {
		for _, from := range []int64{-800_000, -600, 226_000, 680_000, 737_000, 5_000_000, 700_000_000_000} {
			last := Of(k, from-1)
			for day := from; day < from+2000; day++ {
				d := Of(k, day)
				switch {
				case d.Month == last.Month && d.Day == last.Day+1 && d.YearDay == last.YearDay+1:
				case d.Day == 1 && d.Month == last.Month+1 && last.Day >= 5 && d.YearDay == last.YearDay+1:
				case d.Day == 1 && d.Month == 1 && d.YearDay == 1 && last.Month >= 12 && last.YearDay >= 353 && last.YearDay <= year:
				default:
					t.Fatalf("calendar %d, day %d: %+v after %+v", k, day, d, last)
				}
				if d.Week < 1 || d.Week > 56 || d.MonthWeek < 1 || d.MonthWeek > 5 || day%7 != 1 && day%7 != -6 && d.Week != last.Week {
					t.Fatalf("calendar %d, day %d: week of %+v after %+v", k, day, d, last)
				}
				last = d
			}
		}
	}
	for tm := time.Date(1995, 1, 1, 0, 0, 0, 0, time.UTC); tm.Year() < 2030; tm = tm.AddDate(0, 0, 1) {
		d := Of(Gregorian, DayNumber(tm.Year(), int(tm.Month()), tm.Day()))
		if _, w := tm.ISOWeek(); d.Year != tm.Year() || d.Month != int(tm.Month()) || d.Day != tm.Day() || d.YearDay != tm.YearDay() || d.Week != w {
			t.Fatalf("%v: %+v", tm, d)
		}
	}
}

func TestHebrewNames(t *testing.T) {
	for day, want := range map[int64]int{DayNumber(2024, 2, 10): 6, DayNumber(2024, 3, 11): 14, DayNumber(2024, 4, 9): 8, DayNumber(2025, 3, 1): 7, DayNumber(2025, 9, 1): 13, DayNumber(2025, 9, 23): 1} {
		if d := Of(Hebrew, day); d.Name != want {
			t.Errorf("%+v, want the name %d", d, want)
		}
	}
}
