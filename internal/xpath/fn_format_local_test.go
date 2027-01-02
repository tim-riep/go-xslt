package xpath

import (
	"sync"
	"testing"
	"time"
)

// Names and calendars other than English ones of the calendar AD (F&O 3.1 §9.8.4.8).
func TestFormatDateLanguages(t *testing.T) {
	d := func(lang, cal, picture, date, want string) dtfCase {
		return dtfCase{expr: "format-date(xs:date('" + date + "'), '" + picture + "', '" + lang + "', " + cal + ", ())", want: want}
	}
	const long = "[FNn], [D] [MNn] [Y]"
	dtfRun(t, []dtfCase{
		d("sv", "()", "[Fn], [D] [Mn] [Y]", "2002-12-31", "tisdag, 31 december 2002"),
		d("fr", "()", "[Fn] [D1o] [Mn]", "2024-02-01", "jeudi 1er février"),
		d("es-MX", "()", "[D] de [Mn] de [Y]", "2024-02-01", "1 de febrero de 2024"),
		d("nl", "()", long, "2024-03-05", "Dinsdag, 5 Maart 2024"),
		d("nb", "()", "[Fn] [D1o] [Mn]", "2024-03-05", "tirsdag 5. mars"),
		// A month beside a day has another case than one by itself.
		d("pl", "()", "[D] [Mn] [Y]", "2024-01-05", "5 stycznia 2024"),
		d("pl", "()", "[Mn] [Y]", "2024-01-05", "styczeń 2024"),
		d("ru", "()", "[D] [Mn]", "2024-05-09", "9 мая"),
		d("ru", "()", "[Mn]", "2024-05-09", "май"),
		d("cs", "()", "[D1o] [Mn]", "2024-01-05", "5. ledna"),
		d("el", "()", "[D] [MNn]", "2024-08-15", "15 Αυγούστου"),
		d("zh-CN", "()", "[Y]年[MNn][D]日[FNn]", "2024-08-15", "2024年八月15日星期四"),
		d("zh-TW", "()", "[FNn]", "2024-08-15", "星期四"),
		d("ja", "()", "[Y]年[MNn][D]日([FNn,1-1])", "2024-08-15", "2024年8月15日(木)"),
		// Turkish has an i with a dot in both cases.
		d("tr", "()", "[FN]/[FNn]/[MN]", "2024-06-25", "SALI/Salı/HAZİRAN"),
		// Abbreviations are those of the language where they fit.
		d("nl", "()", "[MNn,3-3]", "2024-03-05", "Mrt"),
		d("sv", "()", "[FNn,3-3]", "2024-03-05", "Tis"),
		d("de", "()", "[FNn,2-2]", "2024-03-05", "Di"),
		// Words and eras.
		d("it", "()", "[Dwo] [Mn]", "2024-02-01", "primo febbraio"),
		d("fr", "()", "[E]", "-0043-03-13", "av. J.-C."),
		d("de", "()", "[Y] [E]", "2024-03-13", "2024 n. Chr."),
		d("de", "()", "[D1o] [MNn]", "2024-03-13", "13. März"),

		// The calendars.
		d("en", "'CE'", "[Y] [E] [C]", "2024-03-05", "2024 CE Gregorian"),
		d("en", "'ISO'", "[Y][E] [C]", "2024-03-05", "2024 ISO 8601"),
		d("en", "'ISO'", "[E][Y]", "-0043-03-13", "-43"),
		d("en", "'OS'", long+" [C]", "1917-11-07", "Wednesday, 25 October 1917 Julian"),
		d("en", "'AM'", long+" [E]", "2024-10-03", "Thursday, 1 Tishri 5785 AM"),
		d("he", "'AM'", "[D] [MNn] [Y]", "2024-10-03", "1 תשרי 5785"),
		d("en", "'AM'", "[M] [MNn]", "2024-03-25", "7 Adar II"),
		d("en", "'AM'", "[M] [MNn]", "2025-03-14", "6 Adar"),
		d("en", "'AH'", "[D] [MNn] [Y] [E]", "2000-04-06", "1 Muharram 1421 AH"),
		d("ar", "'AH'", "[D] [MNn] [Y]", "2000-04-06", "1 محرم 1421"),
		d("en", "'SH'", "[D] [MNn] [Y]", "2024-03-20", "1 Farvardin 1403"),
		d("fa", "'AP'", "[D] [MNn] [Y]", "2024-03-20", "1 فروردین 1403"),
		d("en", "'SE'", "[D] [MNn] [Y]", "2024-03-21", "1 Chaitra 1946"),
		d("en", "'EE'", "[D] [MNn] [Y] [d]", "2023-09-11", "6 Pagumen 2015 366"),
		d("th", "'BE'", "[D] [MNn] [E] [Y]", "2024-02-29", "29 กุมภาพันธ์ พ.ศ. 2567"),
		d("ja", "'JE'", "[E][Y]年[M]月[D]日", "2019-05-01", "令和1年5月1日"),
		d("en", "'JE'", "[D] [MNn] [E] [Y]", "1989-01-07", "7 January Shōwa 64"),
		d("de", "'BE'", "[D]. [MNn] [Y]", "2024-02-29", "29. Februar 2567"),
		d("de", "'OS'", "[D]. [MNn] [Y]", "1917-11-07", "25. Oktober 1917"),

		// What is not there says what took its place.
		d("xib", "()", "[MNn]", "2024-02-29", "[Language: en]February"),
		d("en", "'CB'", "[Y]", "2024-02-29", "[Calendar: AD]2024"),

		{expr: "format-time(xs:time('15:00:00'), '[h]:[m] [P]', 'el', (), ())", want: "3:00 μ.μ."},
		{expr: "format-time(xs:time('15:00:00'), '[h] [Pn]', 'en', 'AH', ())", want: "3 pm"},
	})
}

func TestFormatIntegerLanguages(t *testing.T) {
	dtfRun(t, []dtfCase{
		{expr: "format-integer(21, 'w', 'es')", want: "veintiuno"},
		{expr: "format-integer(21, 'Ww', 'nl')", want: "Eenentwintig"},
		{expr: "format-integer(3, 'w;o', 'pl')", want: "trzeci"},
		{expr: "format-integer(3, 'w;o(%spellout-ordinal-feminine)', 'pl')", want: "trzecia"},
		{expr: "format-integer(3, 'w;o(-ie)', 'pl')", want: "trzecie"},
		{expr: "format-integer(1234, 'w', 'ja')", want: "千二百三十四"},
		{expr: "format-integer(1, 'W', 'tr')", want: "BİR"},
		{expr: "format-integer(-5, 'w', 'da')", want: "-fem"},
		{expr: "format-integer(1, '1;o', 'fr')", want: "1er"},
		{expr: "format-integer(2, '1;o', 'fr')", want: "2e"},
		{expr: "format-integer(2, '1;o', 'sv')", want: "2:a"},
		{expr: "format-integer(2, '1;o', 'de')", want: "2."},
		{expr: "format-integer(2, '1;o', 'zh')", want: "第2"},
		{expr: "format-integer(2, '1;o', 'en')", want: "2nd"},
		{expr: "format-integer(21, 'w', 'xib')", want: "twenty-one"},
	})
}

// The data are read at the first use, which may be that of several runs at once (-race).
func TestLanguagesConcurrently(t *testing.T) {
	var w sync.WaitGroup
	for range 8 {
		w.Go(func() {
			for _, lang := range []string{"ru", "ja", "he", "de", "fr"} {
				for _, expr := range []string{
					"format-date(xs:date('2024-01-05'), '[D1o] [MNn] [Dwo] [E] [C]', '" + lang + "', 'AM', ())",
					"format-integer(21, 'w;o', '" + lang + "')",
					"compare('a', 'б', 'http://www.w3.org/2013/collation/UCA?reorder=Cyrl;lang=" + lang + "')",
				} {
					if _, err := dtfEval(expr, time.Time{}); err != nil {
						t.Errorf("%s: %v", expr, err)
					}
				}
			}
		})
	}
	w.Wait()
}
