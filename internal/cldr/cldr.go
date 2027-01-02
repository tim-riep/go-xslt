// Package cldr gives the names of months, days and eras and the numbers in words of many
// languages, from the Unicode CLDR (data.txt.gz, made by scripts/cldrdata; its license is
// in licenses/). English has only the names of other calendars than the Gregorian one: the
// rest the engine has itself.
package cldr

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"strings"
	"sync"
)

//go:embed data.txt.gz
var packed []byte

// Calendar is the letter of a calendar in the data.
type Calendar byte

const (
	Gregorian Calendar = 'g'
	Hebrew    Calendar = 'h'
	Islamic   Calendar = 'i'
	Persian   Calendar = 'p'
	Indian    Calendar = 's'
	Ethiopic  Calendar = 't'
	Buddhist  Calendar = 'b'
	Japanese  Calendar = 'j'
)

// Names are the names of one locale. Nothing in it changes once it is there.
type Names struct {
	Tag    string // as in the CLDR
	parent *Names
	items  map[string]string
}

var data struct {
	once    sync.Once
	names   map[string]*Names // by the tag in lower case
	rules   map[string]*numberRules
	plurals map[string][]string // by "de cardinal"
}

// load takes the data apart at their first use.
func load() {
	data.names, data.rules, data.plurals = map[string]*Names{}, map[string]*numberRules{}, map[string][]string{}
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		panic(err) // (the data are part of the program)
	}
	b, err := io.ReadAll(z)
	if err != nil {
		panic(err)
	}
	var at *Names
	var in *numberRules
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSuffix(line, "\n")
		kind, rest, _ := strings.Cut(line, "\t")
		switch {
		case kind == "L":
			tag, parent, _ := strings.Cut(rest, "\t")
			at = &Names{Tag: tag, parent: data.names[strings.ToLower(parent)], items: map[string]string{}}
			data.names[strings.ToLower(tag)] = at
		case kind == "D":
			key, v, _ := strings.Cut(rest, "\t")
			at.items[key] = v
		case kind == "P":
			f := strings.Split(rest, "\t")
			data.plurals[f[0]+" "+f[1]] = f[2:]
		case kind == "R":
			in = &numberRules{lang: rest}
			data.rules[strings.ToLower(rest)] = in
		case kind != "V" && in != nil:
			in.text = append(in.text, line)
		}
	}
}

// aliases are tags the CLDR has under another name, and regions that say the script.
var aliases = map[string]string{"nb": "no", "iw": "he", "in": "id", "tl": "fil", "mo": "ro", "sh": "sr-latn",
	"zh-tw": "zh-hant", "zh-hk": "zh-hant-hk", "zh-mo": "zh-hant-mo", "zh-cn": "zh", "zh-sg": "zh-hans-sg"}

// find looks a language tag up (BCP 47, lookup of RFC 4647 §3.4): the longest beginning
// of it that is there.
func find[T any](m map[string]T, tag string) (v T, ok bool) {
	tag = strings.ReplaceAll(strings.ToLower(strings.Trim(tag, " \t\r\n")), "_", "-")
	for tag != "" {
		if a := aliases[tag]; a != "" {
			tag = a
		} else if base, rest, more := strings.Cut(tag, "-"); more && aliases[base] != "" {
			tag = aliases[base] + "-" + rest
		}
		if v, ok = m[tag]; ok {
			return v, true
		}
		tag = tag[:max(strings.LastIndexByte(tag, '-'), 0)]
	}
	return v, false
}

// baseOf is the language of a tag without region and script, in lower case.
func baseOf(tag string) string {
	tag = strings.ToLower(strings.Trim(tag, " \t\r\n"))
	return tag[:len(tag)-len(strings.TrimLeft(tag, "abcdefghijklmnopqrstuvwxyz"))]
}

// IsEnglish reports whether a tag is one of English, or none.
func IsEnglish(tag string) bool {
	if tag == "en" {
		return true
	}
	b := baseOf(tag)
	return b == "en" || b == ""
}

// For returns the names of a language, nil where there are none.
func For(tag string) *Names {
	data.once.Do(load)
	n, _ := find(data.names, tag)
	return n
}

func (n *Names) item(key string) string {
	for ; n != nil; n = n.parent {
		if v, ok := n.items[key]; ok {
			return v
		}
	}
	return ""
}

// pick is the i-th (from 1) value of an item. alone: as it stands by itself.
func (n *Names) pick(c Calendar, key string, alone bool, i int) string {
	v := ""
	if alone {
		v = n.item(string(c) + "." + key + "s")
	}
	if v == "" {
		v = n.item(string(c) + "." + key)
	}
	for ; i > 1 && v != ""; i-- {
		_, v, _ = strings.Cut(v, "\t")
	}
	v, _, _ = strings.Cut(v, "\t")
	return v
}

// Month is the name of the i-th month, wide or abbreviated; alone where no day stands
// beside it, which is another case in many languages. In the Hebrew calendar, 6 is Adar I,
// 7 Adar and 14 Adar II. Buddhist and Japanese dates have the Gregorian months.
func (n *Names) Month(c Calendar, i int, wide, alone bool) string {
	if c == Buddhist || c == Japanese {
		c = Gregorian
	}
	return n.pick(c, width("m", wide), alone, i)
}

// Day is the name of a day of the week, 1 for Monday.
func (n *Names) Day(i int, wide, alone bool) string {
	return n.pick(Gregorian, width("d", wide), alone, i)
}

func width(key string, wide bool) string {
	if wide {
		return key + "w"
	}
	return key + "a"
}

// Half is the name of the half of a day, am or pm.
func (n *Names) Half(pm bool) string {
	i := 1
	if pm {
		i = 2
	}
	return n.pick(Gregorian, "p", false, i)
}

// Era is the abbreviated name of the i-th era (from 0) of a calendar.
func (n *Names) Era(c Calendar, i int) string { return n.pick(c, "e", false, i+1) }

// CalendarName is the name of a calendar.
func (n *Names) CalendarName(c Calendar) string { return n.pick(c, "n", false, 1) }
