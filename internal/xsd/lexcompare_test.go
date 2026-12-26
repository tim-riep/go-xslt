package xsd

import (
	"regexp"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

var lexSamples = map[string][]string{
	"number": {"", "0", "-0", "+0", "00", "1", "01", "+1", "-1", "1.", "1.0", ".5", "-.5", "+.50", "0.5", "10", "9.99", "9.990", "10.0",
		"127", "128", "-128", "-129", "255", "256", "32768", "65536", "2147483648", "4294967296", "999999999999999999", "1000000000000000000",
		"9223372036854775807", "9223372036854775808", "-9223372036854775808", "0.000000000000000001", "0.0000000000000000001",
		"123456789.123456789", "123456789.1234567890", "999999999999999999.9", "1e3", "1E3", "1e-3", "1000", "1e400", "-1e400", "1e-400", "INF", "+INF", "-INF", "NaN",
		".", "-", "1.2.3", "1 ", " 1", "1/2", "0x10", "1_000", "١", "e5", "infinity", "+-1", "1+2"},
	"date": {"2024-04-16", "2024-04-17", "2024-02-30", "0000-01-01", "2024-04-16Z", "2024-04-16+01:00", "-2024-04-16", "12024-04-16", "+2024-04-16",
		"2024-04-16T09:30:00", "2024-04-16T09:30:00Z", "2024-04-16T09:30:01Z", "2024-04-16T24:00:00", "2024-04-17T00:00:00", "2024-04-16T09:30:00.5",
		"2024-04-16T09:30:00+01:00", "09:30:00", "09:30:00Z", "2024", "2023", "0000", "02024", "2024Z", "2024-04", "--04-16", "---16", "--04", "x", "", " 2024-04-16", "2024-04-16 "},
	"other": {"true", "false", "1", "0", "TRUE", " true", "true ", "", "yes", "P1Y", "P12M", "PT1S", "abc"},
}

// Where the lexical forms decide, the casts give the same order; and a value a
// union passes over is one its member refuses.
func TestLexicalCompareMatchesCast(t *testing.T) {
	prims := []xpath.AtomType{
		xpath.XSdecimal, xpath.XSdouble, xpath.XSfloat, xpath.XSboolean, xpath.XSstring, xpath.XStoken, xpath.XSduration, xpath.XSdate, xpath.XSdateTime,
		xpath.XSdateTimeStamp, xpath.XStime, xpath.XSgYear, xpath.XSgYearMonth, xpath.XSgMonth, xpath.XSgMonthDay, xpath.XSgDay,
		xpath.XSinteger, xpath.XSnonNegativeInteger, xpath.XSpositiveInteger, xpath.XSnonPositiveInteger, xpath.XSnegativeInteger, xpath.XSlong,
		xpath.XSint, xpath.XSshort, xpath.XSbyte, xpath.XSunsignedLong, xpath.XSunsignedInt, xpath.XSunsignedShort, xpath.XSunsignedByte,
	}
	decided, out := 0, 0
	for _, prim := range prims {
		var all []string
		for _, s := range lexSamples {
			all = append(all, s...)
		}
		for _, a := range all {
			refused := checkPrimitiveLexical(prim, a) != nil
			if lexicallyOut(prim, a) {
				out++
				if !refused {
					t.Errorf("%s %q: passed over, but valid", prim, a)
				}
			}
			if refused {
				continue
			}
			for _, b := range all {
				if checkPrimitiveLexical(prim, b) != nil {
					continue
				}
				c, ok := lexicalCompare(a, b, prim)
				if !ok {
					continue
				}
				decided++
				x, err1 := xpath.CastTo(xpath.NewString(a), prim)
				y, err2 := xpath.CastTo(xpath.NewString(b), prim)
				if err1 != nil || err2 != nil {
					t.Errorf("%s %q, %q: %v, %v", prim, a, b, err1, err2)
					continue
				}
				if want, ok := xpath.CompareAtomic(x, y); !ok || c != want {
					t.Errorf("%s %q, %q: %d, casts %d (%v)", prim, a, b, c, want, ok)
				}
			}
		}
	}
	t.Logf("%d pairs decided, %d values passed over", decided, out)
	if decided < 2000 || out < 500 {
		t.Error("the short way is hardly taken")
	}
	re := regexp.MustCompile(`(Z|[+-][0-9]{2}:[0-9]{2})$`)
	for _, v := range append(lexSamples["date"], "Z", "+01:00", "01:00", "x+0a:00", "x+01:0", " 09:30:00-05:00 ") {
		if want := re.MatchString(xmltree.TrimSpace(v)); lexicalHasTZ(v) != want {
			t.Errorf("timezone of %q: %v, want %v", v, !want, want)
		}
	}
}

// The four bounds, met and missed, through the short way and the general one.
func TestBoundsShortAndGeneral(t *testing.T) {
	for _, c := range []struct{ typ, lo, hi, in, out string }{
		{"xs:decimal", "0.5", "9.99", "0.5 .50 9.99 9.990 3 0.50000000000000000000", "0.4 0.49999999999999999999 9.991 10 -1"},
		{"xs:int", "-5", "12", "-5 012 +7", "-6 13"},
		{"xs:double", "-1e2", "1.5", "-100 1.5 15e-1 0", "-100.5 1.6 INF -INF NaN"},
		{"xs:float", "-1", "1.5", "-1 1.5", "-1.1 INF NaN"},
		{"xs:date", "2024-01-01", "2024-12-31", "2024-01-01 2024-12-31 2024-06-01Z", "2023-12-31 2025-01-01 2024-01-01Z 12024-06-01"},
		{"xs:dateTime", "2024-01-01T00:00:00Z", "2024-12-31T00:00:00Z", "2024-01-01T00:00:00Z 2024-12-30T24:00:00Z 2024-01-01T01:00:00+01:00", "2023-12-31T23:59:59Z 2024-12-31T24:00:00Z 2024-01-01T00:00:00"},
		{"xs:duration", "P1D", "P1M", "P1D P27D P1M", "PT23H P32D P30D"},
	} {
		for _, form := range []string{"minInclusive/maxInclusive", "minExclusive/maxExclusive"} {
			lo, hi, _ := strings.Cut(form, "/")
			s, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"><xs:element name="v"><xs:simpleType><xs:restriction base="` + c.typ + `"><xs:` + lo + ` value="` + c.lo + `"/><xs:` + hi + ` value="` + c.hi + `"/></xs:restriction></xs:simpleType></xs:element></xs:schema>`}, "", Version11)
			if err != nil {
				t.Fatal(err)
			}
			check := func(v string, want bool) {
				res, err := s.Validate("<v>" + v + "</v>")
				if err != nil || res.Valid != want {
					t.Errorf("%s %s %s..%s: %q valid=%v, want %v (%v)", c.typ, form, c.lo, c.hi, v, res.Valid, want, err)
				}
			}
			for _, v := range strings.Fields(c.out) {
				check(v, false)
			}
			if lo == "minInclusive" {
				for _, v := range strings.Fields(c.in) {
					check(v, true)
				}
			} else {
				check(c.lo, false)
				check(c.hi, false)
			}
		}
	}
}

// The key of a value written directly is the key of its cast.
func TestCanonLexicalShortForms(t *testing.T) {
	short := 0
	for _, prim := range []xpath.AtomType{xpath.XSdecimal, xpath.XSdate, xpath.XSdateTime, xpath.XSgYear, xpath.XSdouble} {
		for _, list := range lexSamples {
			for _, v := range list {
				if checkPrimitiveLexical(prim, v) != nil {
					continue
				}
				got, ok := appendCanonLexical([]byte("x"), prim, nil, v)
				a, err := xpath.CastTo(xpath.NewString(v), prim)
				if !ok && err != nil {
					continue // (a double that overflows)
				}
				if !ok || err != nil {
					t.Fatalf("%s %q: %v %v", prim, v, ok, err)
				}
				want := "x" + a.Lexical()
				if dateTimePrim(prim) {
					if _, _, ok := shortDecimal(v); !ok && plainDate(v, prim) {
						short++
					}
					if tm, tz := a.TimeValue(); tz {
						want = "xZ:" + tm.UTC().Format("2006-01-02T15:04:05.999999999")
					} else {
						want = "x-:" + a.Lexical()
					}
				} else if _, _, ok := shortDecimal(v); ok {
					short++
				}
				if prim == xpath.XSdouble && a.Float() == 0 {
					want = "x0" // -0 is the same value
				}
				if string(got) != want {
					t.Errorf("%s %q: key %q, want %q", prim, v, got, want)
				}
			}
		}
	}
	if short < 50 {
		t.Errorf("only %d values in a short form", short)
	}
}
