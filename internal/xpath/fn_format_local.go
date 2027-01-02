package xpath

import (
	"fmt"
	"strings"
	"time"

	"github.com/tim-riep/go-xslt/internal/calendar"
	"github.com/tim-riep/go-xslt/internal/cldr"
	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// What the $language and $calendar of fn:format-date and its relatives ask for (F&O 3.1
// §9.8.4.8): the names and numbers of the languages of package cldr, and the calendars of
// package calendar. English and the Gregorian calendar need none of it.

// dtOptions carries the $language/$calendar decisions across a picture.
type dtOptions struct {
	calPrefix string   // "[Calendar: AD]" for a known but unsupported calendar
	usedLang  bool     // English was written where another language was asked for
	zoned     bool     // an Olson $place moved the value: [ZN] shows the zone's abbreviation
	local     *dtLocal // nil for English and the calendar AD
}

type dtLocal struct {
	lang    string      // the language asked for, "" for English
	builtin bool        // German, whose months and days are below
	known   *cldr.Names // the names of the language, nil if there are none
	loaded  bool        // known is looked up

	// The calendar: kind, letter and name of its own where it is not AD.
	kind   calendar.Kind
	letter cldr.Calendar
	code   string
	dated  bool // date holds the value in that calendar
	date   calendar.Date
	alone  bool // the picture has no day of the month
}

func (o *dtOptions) use() *dtLocal {
	if o.local == nil {
		o.local = &dtLocal{letter: cldr.Gregorian}
	}
	return o.local
}

func (o *dtOptions) setLanguage(lang string) {
	l := o.use()
	l.lang = lang
	switch strings.ToLower(xmltree.TrimSpace(lang)) {
	case "de", "de-de":
		l.builtin = true
	}
}

func (o *dtOptions) lang() string {
	if o.local == nil {
		return ""
	}
	return o.local.lang
}

// english notes that something is written in English, for want of the language.
func (o *dtOptions) english() { o.usedLang = o.usedLang || o.lang() != "" }

// calendars are those of the designators of F&O 3.1 §9.8.4.8 that are there.
var calendars = map[string]struct {
	kind   calendar.Kind
	letter cldr.Calendar
}{
	"CE":  {calendar.Gregorian, cldr.Gregorian},
	"ISO": {calendar.Gregorian, cldr.Gregorian},
	"OS":  {calendar.Julian, cldr.Gregorian},
	"AM":  {calendar.Hebrew, cldr.Hebrew},
	"AH":  {calendar.Islamic, cldr.Islamic},
	"AP":  {calendar.Persian, cldr.Persian},
	"SH":  {calendar.Persian, cldr.Persian},
	"SE":  {calendar.Indian, cldr.Indian},
	"EE":  {calendar.Ethiopic, cldr.Ethiopic},
	"BE":  {calendar.Buddhist, cldr.Buddhist},
	"JE":  {calendar.Japanese, cldr.Japanese},
}

// otherCalendars are the designators of the specification without a calendar here: AD
// takes their place, and the result says so.
var otherCalendars = map[string]bool{
	"AME": true, "AS": true, "CB": true, "CL": true, "CS": true, "FE": true, "KE": true, "KY": true,
	"ME": true, "MS": true, "NS": true, "RS": true, "SS": true, "TE": true, "VE": true, "VS": true,
}

// setCalendar takes the $calendar argument, a lexical QName or Q{uri}local. A name in no
// namespace outside the list of the specification, and what is no QName, is FOFD1340
// (format-date-en152/155/156/157/158).
func (o *dtOptions) setCalendar(cal string, c *Context) error {
	uri, local, ok := expandName(xmltree.TrimSpace(cal), c)
	if !ok {
		return fmt.Errorf("err:FOFD1340: invalid calendar name %q", cal)
	}
	if uri != "" {
		o.calPrefix = "[Calendar: AD]"
		return nil
	}
	if local == "AD" {
		return nil
	}
	if k, ok := calendars[local]; ok {
		l := o.use()
		l.kind, l.letter, l.code = k.kind, k.letter, local
		return nil
	}
	if otherCalendars[local] {
		o.calPrefix = "[Calendar: AD]"
		return nil
	}
	return fmt.Errorf("err:FOFD1340: unknown calendar %q", cal)
}

// begin prepares for a value and a picture.
func (l *dtLocal) begin(at *Atomic, tm time.Time, picture string) {
	l.alone = true
	for i := 0; i+1 < len(picture); i++ {
		if picture[i] == '[' && strings.HasPrefix(strings.TrimLeft(picture[i+1:], " \t\r\n"), "D") {
			l.alone = false
		}
	}
	if l.kind != calendar.Gregorian && at.T != XStime {
		l.date = calendar.Of(l.kind, calendar.DayNumber(tm.Year(), int(tm.Month()), tm.Day()))
		l.dated = true
	}
}

// number is a component of the date in the calendar; n is that of the calendar AD.
func (l *dtLocal) number(comp rune, n int) int {
	switch comp {
	case 'Y':
		if l.kind == calendar.Ethiopic && l.date.Era == 1 {
			return 5501 - l.date.Year // the years before count from the Creation
		}
		return l.date.Year
	case 'M':
		return l.date.Month
	case 'D':
		return l.date.Day
	case 'd':
		return l.date.YearDay
	case 'W':
		return l.date.Week
	case 'w':
		return l.date.MonthWeek
	}
	return n
}

var monthNamesDE = []string{"Januar", "Februar", "März", "April", "Mai", "Juni",
	"Juli", "August", "September", "Oktober", "November", "Dezember"}
var weekdayNamesDE = []string{"Montag", "Dienstag", "Mittwoch", "Donnerstag",
	"Freitag", "Samstag", "Sonntag"} // ISO order: 1=Montag

// source is where the names of the language are, nil if it is English or has none.
func (l *dtLocal) source() *cldr.Names {
	if !l.loaded {
		l.loaded = true
		if l.lang != "" {
			l.known = cldr.For(l.lang)
		}
	}
	return l.known
}

// names gives the wide and the abbreviated name of a component that has one, or "" where
// the English one of the calendar AD is right.
func (l *dtLocal) names(comp rune, tm time.Time, o *dtOptions) (full, short string) {
	switch comp {
	case 'M', 'F', 'P', 'E', 'C':
	default:
		return "", ""
	}
	gregorian := !l.dated || l.letter == cldr.Gregorian || l.letter == cldr.Buddhist || l.letter == cldr.Japanese
	if l.builtin && gregorian {
		switch comp {
		case 'M':
			if l.dated {
				return monthNamesDE[l.date.Name-1], ""
			}
			return monthNamesDE[tm.Month()-1], ""
		case 'F':
			return weekdayNamesDE[(int(tm.Weekday())+6)%7], ""
		}
	}
	n := l.source()
	if n == nil {
		o.english()
		if comp == 'M' && !gregorian || comp == 'E' || comp == 'C' {
			n = cldr.For("en") // (it has the names of the other calendars)
		}
	}
	switch comp {
	case 'M':
		month := int(tm.Month())
		if l.dated {
			month = l.date.Name
		}
		if gregorian && n == nil {
			return monthNames[month-1], ""
		}
		full, short = n.Month(l.letter, month, true, l.alone), n.Month(l.letter, month, false, l.alone)
		if full == "" { // (a calendar without names in this language)
			o.english()
			n = cldr.For("en")
			full, short = n.Month(l.letter, month, true, l.alone), n.Month(l.letter, month, false, l.alone)
		}
	case 'F':
		day := (int(tm.Weekday())+6)%7 + 1
		full, short = n.Day(day, true, l.alone), n.Day(day, false, l.alone)
	case 'P':
		full = n.Half(tm.Hour() >= 12)
	case 'E':
		return l.era(n, tm), ""
	case 'C':
		return l.calendarName(n), ""
	}
	return full, strings.TrimSuffix(short, ".")
}

// era is the name of the era of the value.
func (l *dtLocal) era(n *cldr.Names, tm time.Time) string {
	before := tm.Year() < 0
	if l.dated {
		before = l.date.Era == 1
	}
	if l.code == "ISO" { // §9.8.4.8
		if before {
			return "-"
		}
		return ""
	}
	i := 0
	letter := l.letter
	switch {
	case letter == cldr.Japanese && l.date.Era > 0:
		i = l.date.Era - 1
	case letter == cldr.Gregorian || letter == cldr.Japanese:
		if letter = cldr.Gregorian; !before || l.letter == cldr.Japanese && tm.Year() > 0 {
			i = 1
		}
	case letter == cldr.Ethiopic:
		if !before {
			i = 1
		}
	case before:
		i = 1
	}
	if name := n.Era(letter, i); name != "" {
		return name
	}
	if letter != cldr.Gregorian {
		return cldr.For("en").Era(letter, i)
	}
	english := [2]string{"BC", "AD"}
	if l.code == "CE" {
		english = [2]string{"BCE", "CE"}
	}
	return english[i]
}

// calendarName is the name of the calendar.
func (l *dtLocal) calendarName(n *cldr.Names) string {
	english := n == nil || cldr.IsEnglish(n.Tag)
	switch {
	case l.code == "ISO":
		return "ISO 8601"
	case l.kind == calendar.Julian:
		return "Julian" // (the CLDR has no name for it)
	case english && l.letter == cldr.Gregorian:
		return "Gregorian"
	}
	name := n.CalendarName(l.letter)
	if name == "" {
		name = cldr.For("en").CalendarName(l.letter)
	}
	if name == "" {
		name = "Gregorian"
	}
	return strings.TrimSuffix(name, " Calendar")
}

// dottedI reports whether the capital letter of i has a dot in a language, as in Turkish.
func dottedI(lang string) bool {
	base, _, _ := strings.Cut(strings.ToLower(xmltree.TrimSpace(lang)), "-")
	return base == "tr" || base == "az"
}

// dotI gives the i of a name in such a language its capital letter: every one, or those
// at the beginning of a word.
func dotI(s string, all bool) string {
	if all {
		return strings.ReplaceAll(s, "i", "İ")
	}
	words := strings.Split(s, " ")
	for k, w := range words {
		if strings.HasPrefix(w, "i") {
			words[k] = "İ" + w[1:]
		}
	}
	return strings.Join(words, " ")
}
