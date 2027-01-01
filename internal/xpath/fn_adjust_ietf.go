package xpath

import (
	"fmt"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"math"
	"strings"
	"time"
)

func init() {
	coreFuncs["adjust-dateTime-to-timezone"] = dtAdjustToTimezone(XSdateTime)
	coreFuncs["adjust-date-to-timezone"] = dtAdjustToTimezone(XSdate)
	coreFuncs["adjust-time-to-timezone"] = dtAdjustToTimezone(XStime)
	coreFuncs["parse-ietf-date"] = fnParseIetfDate
}

// dtAdjustToTimezone implements fn:adjust-{dateTime,date,time}-to-timezone.
//
//	1-arg: adjust to the implicit timezone (we use UTC).
//	2-arg with $tz = (): remove the timezone.
//	2-arg with a dayTimeDuration: adjust to that offset.
func dtAdjustToTimezone(def AtomType) coreFunc {
	return func(c *Context, a []Object) (Object, error) {
		o := arg(a, 0)
		if dtIsEmpty(o) {
			return emptySeq, nil
		}
		tm, hasTZ, typ, err := dtParseDT(o, def)
		if err != nil {
			return nil, fmt.Errorf("err:FORG0001: %v", err)
		}
		hasTarget := true
		off := 0
		if len(a) >= 2 {
			if dtIsEmpty(arg(a, 1)) {
				hasTarget = false
			} else {
				dur, err := dtParseDur(arg(a, 1))
				if err != nil {
					return nil, err
				}
				// Range and whole-minute checks on the exact value: a fractional
				// second (PT14H0M0.001S, K-AdjDateToTimezoneFunc-8) must not be
				// truncated away before the test.
				if dur.Secs > 14*3600 || dur.Secs < -14*3600 || math.Mod(dur.Secs, 60) != 0 {
					return nil, fmt.Errorf("err:FODT0003: timezone offset out of range")
				}
				off = int(dur.Secs)
			}
		}
		ntm, nTZ := adjustTZ(tm, hasTZ, hasTarget, off)
		if typ == XStime {
			// A time carries no date: the instant shift may have rolled the
			// internal reference day, which would make 03:00:00+10:00 unequal
			// to xs:time("03:00:00+10:00") (K-AdjTimeToTimezoneFunc-16,
			// fo-test-fn-adjust-time-to-timezone-007). Rebuild on the
			// reference date every xs:time is parsed onto.
			h, mi, s := ntm.Clock()
			ntm = time.Date(1972, 12, 31, h, mi, s, ntm.Nanosecond(), ntm.Location())
		}
		if typ == XSdate {
			// A date carries no time of day: drop the clock the instant shift
			// left behind so the result compares equal to the xs:date with the
			// same day and zone (K-AdjDateToTimezoneFunc-10/12).
			y, mo, d := ntm.Date()
			ntm = time.Date(y, mo, d, 0, 0, 0, 0, ntm.Location())
		}
		return NewDateTime(dtPrim(typ), ntm, nTZ), nil // always xs:dateTime, never a TZ-less dateTimeStamp
	}
}

func adjustTZ(tm time.Time, hasTZ, hasTarget bool, off int) (time.Time, bool) {
	if !hasTarget { // remove the timezone, keeping the local components
		if !hasTZ {
			return tm, false
		}
		y, mo, d := tm.Date()
		h, mi, s := tm.Clock()
		return time.Date(y, mo, d, h, mi, s, tm.Nanosecond(), time.UTC), false
	}
	loc := time.FixedZone("", off)
	if !hasTZ { // attach: reinterpret the local components in the new zone
		y, mo, d := tm.Date()
		h, mi, s := tm.Clock()
		return time.Date(y, mo, d, h, mi, s, tm.Nanosecond(), loc), true
	}
	return tm.In(loc), true // same instant, displayed in the new zone
}

// --- parse-ietf-date --------------------------------------------------------

const (
	ietfMonths = "jan feb mar apr may jun jul aug sep oct nov dec "
	ietfDays   = " mon tue wed thu fri sat sun monday tuesday wednesday thursday friday saturday sunday "
)

// ietfZones are the zones with a name, in hours from UTC.
var ietfZones = map[string]int{
	"gmt": 0, "ut": 0, "utc": 0, "est": -5, "edt": -4, "cst": -6, "cdt": -5, "mst": -7, "mdt": -6, "pst": -8, "pdt": -7,
}

func fnParseIetfDate(c *Context, a []Object) (Object, error) {
	o := arg(a, 0)
	if dtIsEmpty(o) {
		return emptySeq, nil
	}
	tm, err := parseIETF(itemString(firstItem(o)))
	if err != nil {
		return nil, fmt.Errorf("err:FORG0010: %v", err)
	}
	return NewDateTime(XSdateTime, tm, true), nil
}

// parseIETF reads the grammar of fn:parse-ietf-date (F&O 3.1 §9.9.1), such as
// "Wed, 20 Aug 2014 19:36:01 GMT" or "Aug 20 19:36 -0500 2014":
//
//	input    ::= S? (dayname ","? S)? ((datespec S time) | asctime) S?
//	datespec ::= daynum dsep monthname dsep year
//	asctime  ::= monthname dsep daynum S time S year
//	dsep     ::= S | (S? "-" S?)
func parseIETF(s string) (time.Time, error) {
	p := &ietfScanner{s: strings.ToLower(s)}
	p.space()
	w := p.word()
	if w != "" && strings.Contains(ietfDays, " "+w+" ") {
		p.take(',')
		p.need(p.space())
		w = p.word()
	}
	month, day, year := 0, 0, 0
	if w == "" {
		day = p.number(1, 2)
		p.dsep()
		month = p.month(p.word())
		p.dsep()
		year = p.year()
		p.need(p.space())
	} else {
		month = p.month(w)
		p.dsep()
		day = p.number(1, 2)
		p.need(p.space())
	}
	// time ::= hours ":" minutes (":" seconds)? (S? timezone)?
	hour := p.number(1, 2)
	p.need(p.take(':'))
	minute, sec, nsec := p.number(2, 2), 0, 0
	if p.take(':') {
		sec = p.number(2, 2)
		if p.take('.') {
			at := p.i
			p.digits()
			p.need(p.i > at)
			_, nsec = parseSecFraction("0." + p.s[at:p.i])
		}
	}
	off := p.zone()
	if w != "" {
		p.need(p.space())
		year = p.year()
	}
	p.space()
	if p.bad || p.i < len(p.s) {
		return time.Time{}, fmt.Errorf("%q is no date and time in IETF format", s)
	}
	// 24:00:00 is the end of the day, as for xs:dateTime.
	if day < 1 || day > daysInMonth(year, month) || hour > 24 || hour == 24 && minute+sec+nsec > 0 || minute > 59 || sec > 59 || off > 14*60 || off < -14*60 {
		return time.Time{}, fmt.Errorf("%q is no valid date and time", s)
	}
	return time.Date(year, time.Month(month), day, hour, minute, sec, nsec, time.FixedZone("", off*60)), nil
}

// An ietfScanner reads s from i on; bad once something was not there.
type ietfScanner struct {
	s   string
	i   int
	bad bool
}

func (p *ietfScanner) need(ok bool) { p.bad = p.bad || !ok }

func (p *ietfScanner) take(c byte) bool {
	if p.i < len(p.s) && p.s[p.i] == c {
		p.i++
		return true
	}
	return false
}

func (p *ietfScanner) space() bool {
	at := p.i
	for p.i < len(p.s) && xmltree.IsSpace(p.s[p.i]) {
		p.i++
	}
	return p.i > at
}

func (p *ietfScanner) dsep() {
	space := p.space()
	if p.take('-') {
		p.space()
	} else {
		p.need(space)
	}
}

func (p *ietfScanner) digits() {
	for p.i < len(p.s) && isDigit(p.s[p.i]) {
		p.i++
	}
}

// number reads all digits that follow, from least to most of them.
func (p *ietfScanner) number(least, most int) int {
	at := p.i
	p.digits()
	if n := p.i - at; n < least || n > most {
		p.bad = true
		return 0
	}
	return atoiDigits(p.s[at:p.i])
}

// year ::= digit digit (digit digit)?, one of two digits in the 20th century.
func (p *ietfScanner) year() int {
	at := p.i
	y := p.number(2, 4)
	switch p.i - at {
	case 2:
		return 1900 + y
	case 3:
		p.bad = true
	}
	return y
}

func (p *ietfScanner) word() string {
	at := p.i
	for p.i < len(p.s) && p.s[p.i] >= 'a' && p.s[p.i] <= 'z' {
		p.i++
	}
	return p.s[at:p.i]
}

// month is the number of the month w names, 1 if there is none.
func (p *ietfScanner) month(w string) int {
	i := strings.Index(ietfMonths, w+" ")
	p.need(len(w) == 3 && i >= 0)
	return i/4 + 1
}

// zone reads (S? timezone)? and gives the minutes from UTC.
//
//	timezone ::= tzname | tzoffset (S? "(" S? tzname S? ")")?
//	tzoffset ::= ("+"|"-") hours ":"? minutes?
func (p *ietfScanner) zone() int {
	at := p.i
	p.space()
	if w := p.word(); w != "" {
		h, ok := ietfZones[w]
		p.need(ok)
		return h * 60
	}
	minus := p.take('-')
	if !minus && !p.take('+') {
		p.i = at // no zone: UTC
		return 0
	}
	from := p.i
	p.digits()
	d := p.s[from:p.i]
	off := 0
	switch len(d) {
	case 1, 2:
		off = atoiDigits(d) * 60
		if p.take(':') && p.i < len(p.s) && isDigit(p.s[p.i]) {
			m := p.number(2, 2)
			p.need(m < 60)
			off += m
		}
	case 3, 4: // HMM, HHMM
		m := atoiDigits(d[len(d)-2:])
		p.need(m < 60)
		off = atoiDigits(d[:len(d)-2])*60 + m
	default:
		p.bad = true
	}
	if minus {
		off = -off
	}
	at = p.i
	p.space()
	if !p.take('(') {
		p.i = at
		return off
	}
	p.space()
	_, ok := ietfZones[p.word()]
	p.space()
	p.need(ok && p.take(')'))
	return off
}
