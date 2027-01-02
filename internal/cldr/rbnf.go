package cldr

import (
	"bytes"
	"iter"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// The rules for numbers of the CLDR (Unicode Technical Standard 35, part 3, Rule-Based
// Number Formatting), as far as whole numbers that are not negative need them.

// numberRules are the rules of one language, taken apart when they are first used.
type numberRules struct {
	lang string
	text []string
	once sync.Once
	sets map[string]*ruleSet
	list []string // the names of the public ones, in the order of the CLDR
}

type ruleSet struct{ rules []numberRule } // by base

type numberRule struct {
	base, divisor int64
	// What is written; what stands in brackets only, where the number is no multiple
	// of the divisor, or without.
	with, without []part
}

// part is a text, or the value of something in words.
type part struct {
	kind byte   // 0 a text, else '<', '>', '=', '$', or 'p' for ">>>"
	text string // or the name of the set of rules, "" the same one; "#" the number in digits
	// for '$': cardinal or ordinal, and the text for each category
	forms map[string]string
}

// maxNumber is the largest number that is put into words: the rules end below 10^18.
const maxNumber = 999_999_999_999_999_999

// number stands for the digits of the number itself, see OrdinalMarks.
const number = "\x00"

func (r *numberRules) parse() {
	r.sets = map[string]*ruleSet{}
	var in *ruleSet
	next := int64(0)
	for _, line := range r.text {
		if strings.HasPrefix(line, "%") {
			name := strings.TrimSuffix(strings.TrimSpace(line), ":")
			in, next = &ruleSet{}, 0
			r.sets[name] = in
			if !strings.HasPrefix(name, "%%") {
				r.list = append(r.list, name)
			}
			continue
		}
		head, body, _ := strings.Cut(line, ":")
		base, radixText, hasRadix := strings.Cut(strings.TrimSpace(head), "/")
		b, err := strconv.ParseInt(base, 10, 64)
		if err != nil {
			continue
		}
		radix := int64(10)
		if hasRadix {
			radix, _ = strconv.ParseInt(radixText, 10, 64)
		}
		next = b
		div := int64(1)
		for radix > 1 && div <= next/radix {
			div *= radix
		}
		body = strings.TrimPrefix(strings.TrimSuffix(strings.TrimLeft(body, " "), ";"), "'")
		with, without := body, body
		if i, j := strings.IndexByte(body, '['), strings.IndexByte(body, ']'); i >= 0 && j > i {
			in, or, _ := strings.Cut(body[i+1:j], "|")
			with = body[:i] + in + body[j+1:]
			without = body[:i] + or + body[j+1:]
			if next%div != 0 {
				without = with
			}
		}
		rule := numberRule{base: next, divisor: div, with: parts(with)}
		rule.without = rule.with
		if without != with {
			rule.without = parts(without)
		}
		in.rules = append(in.rules, rule)
	}
	r.text = nil
}

// parts takes the text of a rule apart.
func parts(s string) []part {
	var out []part
	lit := func(t string) {
		if t != "" {
			out = append(out, part{text: t})
		}
	}
	for {
		i := strings.IndexAny(s, "<>=$")
		if i < 0 {
			lit(s)
			return out
		}
		c := s[i]
		if c == '$' {
			end := strings.Index(s[i:], ")$")
			if !strings.HasPrefix(s[i:], "$(") || end < 0 {
				lit(s[:i+1])
				s = s[i+1:]
				continue
			}
			lit(s[:i])
			kind, rest, _ := strings.Cut(s[i+2:i+end], ",")
			p := part{kind: '$', text: kind, forms: map[string]string{}}
			for rest != "" {
				name, more, ok := strings.Cut(rest, "{")
				if !ok {
					break
				}
				p.forms[name], rest, _ = strings.Cut(more, "}")
			}
			out = append(out, p)
			s = s[i+end+2:]
			continue
		}
		lit(s[:i])
		if strings.HasPrefix(s[i:], ">>>") {
			out = append(out, part{kind: 'p'})
			s = s[i+3:]
			continue
		}
		end := strings.IndexByte(s[i+1:], c)
		if end < 0 {
			return out // (no rule is written so)
		}
		name := s[i+1 : i+1+end]
		if name != "" && name[0] != '%' {
			name = "#"
		}
		out = append(out, part{kind: c, text: name})
		s = s[i+end+2:]
	}
}

// write appends n by the rules of the set; false if they do not say how.
func (r *numberRules) write(b []byte, set *ruleSet, n int64, depth int) ([]byte, bool) {
	if set == nil {
		return b, false
	}
	k, found := slices.BinarySearchFunc(set.rules, n, func(x numberRule, n int64) int {
		switch {
		case x.base < n:
			return -1
		case x.base > n:
			return 1
		}
		return 0
	})
	if !found {
		k--
	}
	if k < 0 {
		return b, false
	}
	// A rule for what remains is not one for a number of which nothing does.
	if x := set.rules[k]; k > 0 && n%x.divisor == 0 && x.base%x.divisor != 0 &&
		slices.ContainsFunc(x.with, func(p part) bool { return p.kind == '>' || p.kind == 'p' }) {
		k--
	}
	return r.apply(b, set, k, n, depth)
}

func (r *numberRules) apply(b []byte, set *ruleSet, k int, n int64, depth int) ([]byte, bool) {
	if depth > 64 {
		return b, false
	}
	x := set.rules[k]
	ps := x.with
	if n%x.divisor == 0 {
		ps = x.without
	}
	ok := true
	for _, p := range ps {
		v := n
		switch p.kind {
		case 0:
			b = append(b, p.text...)
			continue
		case '$':
			form, has := p.forms[pluralCategory(r.lang, p.text, n/x.divisor)]
			if !has {
				form = p.forms["other"]
			}
			b = append(b, form...)
			continue
		case '<':
			v = n / x.divisor
		case '>', 'p':
			v = n % x.divisor
		}
		switch {
		case p.text == "#" && p.kind == '=':
			b = append(b, number...)
		case p.text == "#":
			b = strconv.AppendInt(b, v, 10)
		case p.kind == 'p' && k > 0:
			b, ok = r.apply(b, set, k-1, v, depth+1)
		case p.text == "":
			b, ok = r.write(b, set, v, depth+1)
		default:
			b, ok = r.write(b, r.sets[p.text], v, depth+1)
		}
		if !ok {
			return b, false
		}
	}
	return b, true
}

func (r *numberRules) format(name string, n int64) (string, bool) {
	set := r.sets[name]
	if set == nil {
		return "", false
	}
	b, ok := r.write(nil, set, n, 0)
	return string(b), ok && len(b) > 0 && (strings.HasPrefix(name, "%digits-") || bytes.IndexByte(b, 0) < 0)
}

// choose finds the rules for a use of numbers, whose names begin with prefix. variant is
// what the picture says in parentheses: the name of a rule, or "-" and how the number
// ends ("-er" in German). usual are the names looked for without it.
func (r *numberRules) choose(n int64, variant, prefix string, usual ...string) (string, bool) {
	if strings.HasPrefix(variant, "%") {
		if s, ok := r.format(variant, n); ok && strings.HasPrefix(variant, prefix) {
			return s, true
		}
	}
	if end, ok := strings.CutPrefix(variant, "-"); ok && end != "" {
		for _, name := range r.list {
			if strings.HasPrefix(name, prefix) {
				if s, ok := r.format(name, n); ok && strings.HasSuffix(s, end) {
					return s, true
				}
			}
		}
	}
	for _, name := range usual {
		if r.sets[name] != nil {
			return r.format(name, n)
		}
	}
	for _, name := range r.list {
		if strings.HasPrefix(name, prefix) {
			return r.format(name, n)
		}
	}
	return "", false
}

// rulesFor gives the rules for a language tag, and then those of the language alone: some
// regions have a few of their own only.
func rulesFor(lang string) iter.Seq[*numberRules] {
	return func(yield func(*numberRules) bool) {
		if IsEnglish(lang) {
			return
		}
		data.once.Do(load)
		for r, _ := find(data.rules, lang); r != nil; r, _ = find(data.rules, parentTag(r.lang)) {
			r.once.Do(r.parse)
			if !yield(r) {
				return
			}
		}
	}
}

func parentTag(tag string) string { return tag[:max(strings.LastIndexByte(tag, '-'), 0)] }

// Spells reports whether there are words for the numbers of a language.
func Spells(lang string) bool {
	for r := range rulesFor(lang) {
		if slices.ContainsFunc(r.list, func(s string) bool { return strings.HasPrefix(s, "%spellout-") }) {
			return true
		}
	}
	return false
}

// Spell writes n, which is not negative, in words; ordinal: as "first". ok is false for a
// language or a number without words. A language that has no ordinal numbers in words
// here gives the cardinal one.
func Spell(lang string, n int64, ordinal bool, variant string) (s string, ok bool) {
	if n < 0 || n > maxNumber {
		return "", false
	}
	if ordinal {
		for r := range rulesFor(lang) {
			if s, ok = r.choose(n, variant, "%spellout-ordinal", "%spellout-ordinal", "%spellout-ordinal-masculine"); ok {
				return s, true
			}
		}
	}
	for r := range rulesFor(lang) {
		if s, ok = r.choose(n, variant, "%spellout-cardinal", "%spellout-numbering", "%spellout-cardinal", "%spellout-cardinal-masculine"); ok {
			return s, true
		}
	}
	return "", false
}

// withPeriod are languages that write an ordinal number with a period, which the CLDR has
// no rules for.
var withPeriod = []string{"bs", "cs", "da", "de", "et", "eu", "fi", "fo", "hr", "hu", "is", "lb", "lv",
	"nb", "nn", "no", "pl", "se", "sk", "sl", "sr", "tr", "dsb", "hsb"}

// OrdinalMarks is what stands before and after the digits of the ordinal number n: "" and
// "." in German.
func OrdinalMarks(lang string, n int64, variant string) (before, after string, ok bool) {
	if n < 0 {
		return "", "", false
	}
	for r := range rulesFor(lang) {
		if s, ok := r.choose(n, variant, "%digits-ordinal", "%digits-ordinal", "%digits-ordinal-masculine"); ok && strings.Count(s, number) == 1 {
			before, after, _ = strings.Cut(s, number)
			return before, after, true
		}
	}
	if slices.Contains(withPeriod, baseOf(lang)) {
		return "", ".", true
	}
	return "", "", false
}

// pluralCategory is the category of the whole number n: one, few, … (UTS 35, part 3,
// Language Plural Rules).
func pluralCategory(lang, kind string, n int64) string {
	base, _, _ := strings.Cut(lang, "-")
	for _, rule := range data.plurals[base+" "+kind] {
		name, cond, _ := strings.Cut(rule, ": ")
		if holds(cond, n) {
			return name
		}
	}
	return "other"
}

func holds(cond string, n int64) bool {
	for _, or := range strings.Split(cond, " or ") {
		all := true
		for _, and := range strings.Split(or, " and ") {
			all = all && relation(and, n)
		}
		if all {
			return true
		}
	}
	return false
}

// relation is one of the form "n % 10 = 2..4,7"; n and i are the number, the other
// operands are about decimals and exponents and 0.
func relation(s string, n int64) bool {
	left, right, neg := strings.Cut(s, " != ")
	if !neg {
		left, right, _ = strings.Cut(s, " = ")
	}
	operand, mod, hasMod := strings.Cut(left, " % ")
	v := int64(0)
	if operand == "n" || operand == "i" {
		v = n
	}
	if hasMod {
		m, _ := strconv.ParseInt(mod, 10, 64)
		v %= max(m, 1)
	}
	in := false
	for _, r := range strings.Split(right, ",") {
		lo, hi, isRange := strings.Cut(r, "..")
		a, _ := strconv.ParseInt(lo, 10, 64)
		z := a
		if isRange {
			z, _ = strconv.ParseInt(hi, 10, 64)
		}
		in = in || a <= v && v <= z
	}
	return in != neg
}
