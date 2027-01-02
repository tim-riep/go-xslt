// Command cldrdata makes internal/cldr/data.txt.gz, the language data of fn:format-date,
// fn:format-integer and xsl:number, from the Unicode CLDR as it is published on npm.
//
//	go run ./scripts/cldrdata DIR
//
// DIR holds the unpacked packages cldr-core, cldr-dates-full, cldr-localenames-full,
// cldr-rbnf and cldr-cal-{buddhist,ethiopic,hebrew,indian,islamic,japanese,persian}-full,
// each in a directory of its name, all of one version. The license (Unicode-3.0) is in
// licenses/extra.json; the version there is to be changed with the data.
//
// What comes out is text, compressed, one item a line, the fields separated by a tab:
//
//	V  version
//	P  language  kind  rule…                   plural rules, for cardinal or ordinal
//	L  locale  parent                          what follows belongs to this locale
//	D  calendar.item  value…                   names, where they differ from the parent's
//	R  locale                                  what follows are its rules for numbers
//	%name | base: rule                         (Rule-Based Number Format, as in the CLDR)
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// calendars are those of internal/cldr with the package and file of each; n is the
// number of their months.
var calendars = []struct {
	key, pkg, file string
	n              int
}{
	{"g", "cldr-dates-full", "gregorian", 12},
	{"h", "cldr-cal-hebrew-full", "hebrew", 13},
	{"i", "cldr-cal-islamic-full", "islamic-civil", 12},
	{"p", "cldr-cal-persian-full", "persian", 12},
	{"s", "cldr-cal-indian-full", "indian", 12},
	{"t", "cldr-cal-ethiopic-full", "ethiopic", 13},
	{"b", "cldr-cal-buddhist-full", "buddhist", 0},
	{"j", "cldr-cal-japanese-full", "japanese", 0},
}

var displayNames = map[string]string{"g": "gregorian", "h": "hebrew", "i": "islamic", "p": "persian",
	"s": "indian", "t": "ethiopic", "b": "buddhist", "j": "japanese"}

type object = map[string]any

func load(path string) (o object, ok bool) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false
	}
	if err == nil {
		err = json.Unmarshal(b, &o)
	}
	if err != nil {
		log.Fatal(err)
	}
	return o, true
}

// at follows the keys; text is what is there, or "".
func at(v any, keys ...string) any {
	for _, k := range keys {
		o, _ := v.(object)
		v = o[k]
	}
	return v
}

func text(v any, keys ...string) string {
	s, _ := at(v, keys...).(string)
	return s
}

func list(v any, keys ...string) string {
	var out []string
	some := false
	for _, k := range keys {
		s := text(v, k)
		some = some || s != ""
		out = append(out, s)
	}
	if !some {
		return ""
	}
	return strings.Join(out, "\t")
}

func numbers(n int) []string {
	var out []string
	for i := range n {
		out = append(out, strconv.Itoa(i+1))
	}
	return out
}

func main() {
	log.SetFlags(0)
	if len(os.Args) != 2 {
		log.Fatal("usage: cldrdata DIR")
	}
	dir := os.Args[1]
	pkg, ok := load(filepath.Join(dir, "cldr-core/package.json"))
	if !ok {
		log.Fatal("no cldr-core in ", dir)
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "V\t%s\n", text(pkg, "version"))
	plurals(&out, dir)
	names(&out, dir)
	rules(&out, dir)

	var z bytes.Buffer
	w, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
	w.Write(out.Bytes())
	if err := w.Close(); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("internal/cldr/data.txt.gz", z.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d bytes, %d compressed\n", out.Len(), z.Len())
}

// plurals writes the rules of the languages whose number rules ask for them.
func plurals(out *bytes.Buffer, dir string) {
	for _, kind := range []string{"cardinal", "ordinal"} {
		file := map[string]string{"cardinal": "plurals", "ordinal": "ordinals"}[kind]
		o, _ := load(filepath.Join(dir, "cldr-core/supplemental", file+".json"))
		all := at(o, "supplemental", "plurals-type-"+kind).(object)
		for _, lang := range sorted(all) {
			used := false
			for _, f := range []string{"Spellout", "Ordinal"} {
				b, _ := os.ReadFile(filepath.Join(dir, "cldr-rbnf/rbnf", lang+"-"+f+"Rules.txt"))
				used = used || bytes.Contains(b, []byte("$("+kind+","))
			}
			if !used {
				continue
			}
			fmt.Fprintf(out, "P\t%s\t%s", lang, kind)
			for _, c := range []string{"zero", "one", "two", "few", "many"} {
				if r := text(all[lang], "pluralRule-count-"+c); r != "" {
					cond, _, _ := strings.Cut(r, "@")
					fmt.Fprintf(out, "\t%s: %s", c, strings.TrimSpace(cond))
				}
			}
			out.WriteByte('\n')
		}
	}
}

func sorted(o object) []string {
	var keys []string
	for k := range o {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// names writes the names of every locale whose data are complete enough to be used
// (coverage moderate or modern); of English only those of other calendars.
func names(out *bytes.Buffer, dir string) {
	cov, _ := load(filepath.Join(dir, "cldr-core/coverageLevels.json"))
	par, _ := load(filepath.Join(dir, "cldr-core/supplemental/parentLocales.json"))
	parents := at(par, "supplemental", "parentLocales", "parentLocale").(object)
	done := map[string]map[string]string{}
	levels := at(cov, "effectiveCoverageLevels").(object)
	for _, loc := range sorted(levels) { // (a parent comes before what is derived from it)
		if l := levels[loc]; l != "modern" && l != "moderate" || loc == "und" || strings.HasPrefix(loc, "en-") || loc == "hi-Latn" {
			continue
		}
		have := localeNames(dir, loc)
		if len(have) == 0 {
			continue
		}
		parent := text(parents, loc)
		if i := strings.LastIndexByte(loc, '-'); parent == "" && i > 0 {
			parent = loc[:i]
		}
		if done[parent] == nil {
			parent = "" // (root: another script, or a parent that is not complete)
		}
		done[loc] = have
		fmt.Fprintf(out, "L\t%s\t%s\n", loc, parent)
		var keys []string
		for k := range have {
			keys = append(keys, k)
		}
		for k := range done[parent] {
			if _, ok := have[k]; !ok {
				keys = append(keys, k) // (not inherited)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			if have[k] != done[parent][k] {
				fmt.Fprintf(out, "D\t%s\t%s\n", k, have[k])
			}
		}
	}
}

func localeNames(dir, loc string) map[string]string {
	have := map[string]string{}
	put := func(key, v string) {
		if v != "" {
			have[key] = v
		}
	}
	local, ok := load(filepath.Join(dir, "cldr-localenames-full/main", loc, "localeDisplayNames.json"))
	if !ok {
		return nil
	}
	for _, c := range calendars {
		if loc == "en" && c.key == "g" {
			continue
		}
		o, ok := load(filepath.Join(dir, c.pkg, "main", loc, "ca-"+c.file+".json"))
		if !ok {
			continue
		}
		cal := at(o, "main", loc, "dates", "calendars", c.file)
		months := func(use, width string) string {
			keys := numbers(c.n)
			if c.key == "h" {
				keys = append(keys, "7-yeartype-leap")
			}
			return list(at(cal, "months", use, width), keys...)
		}
		// Names as they stand in a date, and standing alone; those only where they differ.
		pair := func(key string, get func(use, width string) string) {
			for _, width := range []string{"wide", "abbreviated"} {
				f, a := get("format", width), get("stand-alone", width)
				put(c.key+"."+key+width[:1], f)
				if a != f {
					put(c.key+"."+key+width[:1]+"s", a)
				}
			}
		}
		if c.n > 0 {
			pair("m", months)
		}
		if c.key == "g" {
			pair("d", func(use, width string) string {
				return list(at(cal, "days", use, width), "mon", "tue", "wed", "thu", "fri", "sat", "sun")
			})
			put("g.p", list(at(cal, "dayPeriods", "format", "abbreviated"), "am", "pm"))
		}
		eras := []string{"0", "1"}
		if c.key == "j" {
			eras = []string{"232", "233", "234", "235", "236"}
		}
		put(c.key+".e", list(at(cal, "eras", "eraAbbr"), eras...))
		put(c.key+".n", text(local, "main", loc, "localeDisplayNames", "types", "calendar", displayNames[c.key]))
	}
	return have
}

// rules copies the rules for numbers in words and for ordinal numbers.
func rules(out *bytes.Buffer, dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "cldr-rbnf/rbnf/*-SpelloutRules.txt"))
	more, _ := filepath.Glob(filepath.Join(dir, "cldr-rbnf/rbnf/*-OrdinalRules.txt"))
	byLoc := map[string][]string{}
	for _, f := range append(files, more...) {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatal(err)
		}
		name := filepath.Base(f)
		loc := strings.ReplaceAll(name[:strings.LastIndexByte(name, '-')], "_", "-")
		if loc == "en" || strings.HasPrefix(loc, "en-") || loc == "root" || loc == "und" {
			continue
		}
		// (A soft hyphen or a space without a width shows where a line may be broken.)
		s := strings.NewReplacer("\u00AD", "", "\u200B", "").Replace(strings.TrimSpace(string(b)))
		for _, line := range strings.Split(s, "\n") {
			base, _, _ := strings.Cut(line, ":")
			if !strings.HasPrefix(line, "%") && (base == "" || base[0] < '0' || base[0] > '9') {
				continue // what is no whole number, and the minus sign
			}
			byLoc[loc] = append(byLoc[loc], line)
		}
	}
	for _, loc := range sorted(func() object {
		o := object{}
		for k := range byLoc {
			o[k] = nil
		}
		return o
	}()) {
		fmt.Fprintf(out, "R\t%s\n%s\n", loc, strings.Join(byLoc[loc], "\n"))
	}
}
