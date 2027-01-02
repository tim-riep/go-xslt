package xpath

import (
	"bytes"
	"fmt"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// CodepointCollation is the name of the Unicode codepoint collation.
const CodepointCollation = "http://www.w3.org/2005/xpath-functions/collation/codepoint"

const (
	collCodepoint = CodepointCollation
	collUCA       = "http://www.w3.org/2013/collation/UCA"
	collHTMLCase  = "http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"
	// The QT3 catalog's case-blind collation (fn-function-lookup-800): the
	// engine may support any collation URI, and this one is case-insensitive
	// comparison — the same as html-ascii-case-insensitive for our purposes.
	collFOTSCaseBlind = "http://www.w3.org/2010/09/qt-fots-catalog/collation/caseblind"
)

// collValues lists the permitted values of each recognized UCA collation
// keyword; a value outside this set (with fallback=no) is an error.
var collValues = map[string]map[string]bool{
	"fallback":      {"yes": true, "no": true},
	"strength":      {"primary": true, "secondary": true, "tertiary": true, "quaternary": true, "identical": true, "1": true, "2": true, "3": true, "4": true, "5": true},
	"maxVariable":   {"space": true, "punct": true, "symbol": true, "currency": true},
	"alternate":     {"non-ignorable": true, "shifted": true, "shift-trimmed": true, "blanked": true},
	"backwards":     {"yes": true, "no": true},
	"normalization": {"yes": true, "no": true},
	"caseLevel":     {"yes": true, "no": true},
	"caseFirst":     {"upper": true, "lower": true},
	"numeric":       {"yes": true, "no": true},
}

// resolveCollator returns a string comparison function for a collation URI, as
// resolveCollation does.
func resolveCollator(uri string) (func(a, b string) int, error) {
	cmp, _, err := resolveCollation(uri)
	return cmp, err
}

// resolveCollation returns a string comparison function for a collation URI. An
// unsupported collation (or, under fallback=no, an unrecognized keyword/value)
// raises err:FOCH0002. The collator is the one the function compares with, nil where
// that is more than a collator says, or more than its keys do (a strength above the
// tertiary one).
func resolveCollation(uri string) (func(a, b string) int, *collate.Collator, error) {
	uri = xmltree.TrimSpace(uri)
	switch uri {
	case "", collCodepoint:
		return strings.Compare, nil, nil
	case collHTMLCase:
		// Only the ASCII letters fold: "Á" and "á" stay distinct (compare-016).
		return func(a, b string) int { return strings.Compare(asciiFold(a), asciiFold(b)) }, nil, nil
	case collFOTSCaseBlind:
		return func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }, nil, nil
	}
	base, query, _ := strings.Cut(uri, "?")
	if base != collUCA {
		return nil, nil, fmt.Errorf("err:FOCH0002: unsupported collation %q", uri)
	}

	params := map[string]string{}
	for _, kv := range strings.Split(query, ";") {
		if kv == "" {
			continue
		}
		k, v, _ := strings.Cut(kv, "=")
		params[k] = v
	}
	fallback := true
	if v, ok := params["fallback"]; ok {
		if v != "yes" && v != "no" {
			return nil, nil, fmt.Errorf("err:FOCH0002: invalid fallback %q", v)
		}
		fallback = v != "no"
	}

	tag := language.Und
	var opts []collate.Option
	// BCP 47 "u" extension keys the collator reads from the tag: ks (strength
	// levels above tertiary, which the Option API cannot express).
	ext := map[string]string{}
	alternate, level4, identical := "", false, false
	level := 3 // strength as 1..5
	var reorder map[int]int
	caseUpper, caseLevel, backwards, backwardsSet := false, false, false, false
	for k, v := range params {
		if k == "fallback" {
			continue
		}
		if k == "lang" {
			if t, err := language.Parse(v); err == nil {
				tag = t
			} else if !fallback {
				return nil, nil, fmt.Errorf("err:FOCH0002: invalid lang %q", v)
			}
			continue
		}
		if k == "version" {
			// Accepted, not applied — but under fallback=no a UCA version we
			// cannot possibly implement (96.5) is FOCH0002 (UCA-collation-024);
			// with fallback the unknown/odd versions are tolerated
			// (UCA-collation-022a/023).
			if !fallback && !collVersionPlausible(v) {
				return nil, nil, fmt.Errorf("err:FOCH0002: unsupported UCA version %q", v)
			}
			continue
		}
		if k == "reorder" {
			// fallback=yes may ignore what is not known; fallback=no must not
			// (F&O 3.1 §5.3.3): that is FOCH0002.
			places, ok := parseReorder(v)
			if reorder = places; !ok && !fallback {
				return nil, nil, fmt.Errorf("err:FOCH0002: unsupported collation keyword reorder=%s", v)
			}
			continue
		}
		allowed, known := collValues[k]
		if !known || !allowed[v] {
			if !fallback {
				return nil, nil, fmt.Errorf("err:FOCH0002: unsupported collation keyword %s=%s", k, v)
			}
			continue
		}
		switch k {
		case "strength":
			switch v {
			case "primary", "1":
				opts = append(opts, collate.Loose)
				level = 1
			case "secondary", "2":
				opts = append(opts, collate.IgnoreCase, collate.IgnoreWidth)
				level = 2
			case "quaternary", "4":
				ext["ks"] = "level4"
				level4 = true
				level = 4
			case "identical", "5":
				ext["ks"] = "identic"
				level4, identical = true, true
				level = 5
			}
		case "caseLevel":
			caseLevel = v == "yes"
		case "backwards":
			backwards, backwardsSet = v == "yes", true
		case "alternate":
			if v != "non-ignorable" {
				alternate = v
			}
		case "numeric":
			if v == "yes" {
				opts = append(opts, collate.Numeric)
			}
		case "caseFirst":
			// No collate.Option expresses case ordering; the collator reads it
			// from the tag's BCP 47 "kf" extension.
			ext["kf"] = v
			caseUpper = v == "upper"
		}
	}
	// French as written in Canada orders accents from the END of the word
	// unless the URI says otherwise (UCA-misc-lang-003).
	if !backwardsSet {
		if base, _ := tag.Base(); base.String() == "fr" {
			if reg, conf := tag.Region(); conf != 0 && reg.String() == "CA" {
				backwards = true
			}
		}
	}
	for k, v := range ext {
		if t, err := tag.SetTypeForKey(k, v); err == nil {
			tag = t
		}
	}
	col := collate.New(tag, opts...)
	cmp1 := func(a, b string) int { return col.CompareString(a, b) }
	plain := !level4
	if caseUpper || caseLevel || backwards {
		plain = false
		cmp1 = collLayered(tag, numericOpts(params["numeric"]), col, level, caseUpper, caseLevel, backwards)
	}
	if reorder != nil {
		plain = false
		cmp1 = reordered(tag, numericOpts(params["numeric"]), reorder, cmp1)
	}
	if alternate == "" {
		if !plain {
			return cmp1, nil, nil
		}
		return cmp1, col, nil
	}
	// alternate=blanked|shifted|shift-trimmed: the "variable" characters —
	// the maxVariable group and every group before it — are ignorable below
	// the quaternary level (fo-test-fn-contains-004: "-d-e-f-" ⊂ "abcdefghi";
	// UCA-maxVariable-001..016). x/text's collator has a fixed variable top,
	// so the variables are stripped here; under shifted at quaternary/
	// identical strength they then decide an otherwise-equal comparison by
	// position and group (UCA-params-014, UCA-maxVariable-004/009).
	variable := collVariablePred(params["maxVariable"])
	strip := func(s string) string {
		return strings.Map(func(r rune) rune {
			if variable(r) {
				return -1
			}
			return r
		}, s)
	}
	quaternary := level4 && alternate != "blanked"
	return func(a, b string) int {
		if c := cmp1(strip(a), strip(b)); c != 0 {
			return c
		}
		if quaternary {
			if c := collCompareVariables(a, b, variable); c != 0 {
				return c
			}
		}
		if identical {
			return strings.Compare(a, b)
		}
		return 0
	}, nil, nil
}

// collVariableGroup classifies a rune into the UCA reordering groups that the
// maxVariable parameter ranges over: 1 space, 2 punct, 3 symbol, 4 currency;
// 0 for everything else.
func collVariableGroup(r rune) int {
	switch {
	case unicode.IsSpace(r) || unicode.Is(unicode.Z, r):
		return 1
	case unicode.IsPunct(r):
		return 2
	case unicode.Is(unicode.Sc, r):
		return 4
	case unicode.IsSymbol(r):
		return 3
	}
	return 0
}

// collVariablePred returns the predicate for "variable" characters under a
// maxVariable setting (default punct: spaces and punctuation).
func collVariablePred(maxVariable string) func(rune) bool {
	max := 2
	switch maxVariable {
	case "space":
		max = 1
	case "symbol":
		max = 3
	case "currency":
		max = 4
	}
	return func(r rune) bool {
		g := collVariableGroup(r)
		return g > 0 && g <= max
	}
}

// collCompareVariables is the quaternary level of alternate=shifted: every
// non-variable character weighs the maximum, a variable character weighs by
// its group then code point, and the weight sequences compare lexicographically
// — so "data base" < "data-base" < "database".
func collCompareVariables(a, b string, variable func(rune) bool) int {
	weight := func(r rune) int {
		if variable(r) {
			return collVariableGroup(r)<<21 | int(r)
		}
		return 1 << 30
	}
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < len(ra) && i < len(rb); i++ {
		if wa, wb := weight(ra[i]), weight(rb[i]); wa != wb {
			if wa < wb {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(ra) < len(rb):
		return -1
	case len(ra) > len(rb):
		return 1
	}
	return 0
}

// strMatcher performs the collation-aware substring matching of fn:contains,
// starts-with, ends-with, substring-before and substring-after (F&O 3.1
// §5.4.1: the match is on collation units, so characters the collation
// ignores are neither part of the match nor an obstacle to it). A nil matcher
// is the default codepoint collation.
type strMatcher struct {
	fold bool                  // html-ascii-case-insensitive: ASCII case fold
	cmp  func(a, b string) int // any other collation
	// numeric: the collation compares digit runs by value. A substring match
	// may then not cut a digit run in two ("Chapter-10" is not inside
	// "Chapter-100": F&O 3.1 §5.4.1 leaves partial-number matches undefined,
	// and the catalog accepts "no match" or FOCH0004 there).
	numeric bool
	uri     string // the collation, for primaryKeys; "" when it is not known

	primary     func(string) []byte // primaryKeys(uri), once asked for
	primaryDone bool
}

// primaryKeys returns a function giving the primary weights of a string
// under the UCA collation uri as bytes, the weights of ab being those of a
// followed by those of b wherever a ends and b begins with an ASCII
// character; nil for a collation that is not known to have that property:
// one that compares numbers by value or leaves characters out, or a
// language that may treat a sequence of letters as one.
func primaryKeys(uri string) func(string) []byte {
	base, query, _ := strings.Cut(uri, "?")
	if base != collUCA || strings.Contains(query, "numeric") || strings.Contains(query, "alternate") || strings.Contains(query, "reorder") {
		return nil
	}
	tag := language.Und
	for _, kv := range strings.Split(query, ";") {
		if v, ok := strings.CutPrefix(kv, "lang="); ok {
			t, err := language.Parse(v)
			if err != nil || !plainLangs[v] {
				return nil
			}
			tag = t
		}
	}
	col := collate.New(tag, collate.Loose)
	var buf collate.Buffer
	return func(s string) []byte {
		buf.Reset()
		return col.KeyFromString(&buf, s)
	}
}

// plainLangs are the languages known to have no letter of several
// characters (TestPrimaryKeysAdd checks the property for each).
var plainLangs = map[string]bool{"en": true, "en-US": true, "en-GB": true, "de": true, "de-DE": true, "fr": true, "it": true, "nl": true, "pt": true}

// primaryPrefix tells from a span whether a longer one may still equal sub:
// not once its primary weights are no prefix of sub's.
type primaryPrefix struct {
	key func(string) []byte
	sub []byte
}

// primaryMin is the length of a string from which primaryPrefix is used.
const primaryMin = 8

func (m *strMatcher) primaryPrefix(s, sub string) (p primaryPrefix) {
	if m.uri == "" || len(s) < primaryMin || disableLazy {
		return p
	}
	if !m.primaryDone {
		m.primary, m.primaryDone = primaryKeys(m.uri), true
	}
	if p.key = m.primary; p.key != nil {
		p.sub = append([]byte(nil), p.key(sub)...)
	}
	return p
}

// over reports whether no span s[a:c] with c > b equals sub.
func (p *primaryPrefix) over(s string, a, b int) bool {
	return p.key != nil && b < len(s) && s[b-1] < utf8.RuneSelf && s[b] < utf8.RuneSelf && !bytes.HasPrefix(p.sub, p.key(s[a:b]))
}

func isASCIIDigit(b byte) bool { return b >= '0' && b <= '9' }

// splitsNumber reports whether the span s[a:b] begins or ends inside a run of
// digits that continues past it.
func splitsNumber(s string, a, b int) bool {
	if b > a && b < len(s) && isASCIIDigit(s[b-1]) && isASCIIDigit(s[b]) {
		return true
	}
	return b > a && a > 0 && isASCIIDigit(s[a]) && isASCIIDigit(s[a-1])
}

// strMatcherArg resolves the optional $collation argument at index i (an
// absent argument is the codepoint collation; an unknown URI is FOCH0002). A
// relative URI is resolved against the static base URI (fn-substring-before-23:
// "collation/codepoint" under http://www.w3.org/2005/xpath-functions/).
func strMatcherArg(c *Context, a []Object, i int) (*strMatcher, error) {
	if len(a) <= i {
		if coll := ctxCollation(c); coll != nil {
			return &strMatcher{cmp: coll}, nil
		}
		return nil, nil
	}
	uri, err := collationURI(c, arg(a, i))
	if err != nil {
		return nil, err
	}
	switch uri {
	case collCodepoint:
		return nil, nil
	case collHTMLCase, collFOTSCaseBlind:
		return &strMatcher{fold: true}, nil
	}
	nc := namedCollation(c, uri)
	if nc.err != nil {
		return nil, nc.err
	}
	if nc.matcher == nil {
		nc.matcher = &strMatcher{cmp: nc.cmp, numeric: strings.Contains(uri, "numeric=yes"), uri: uri}
	}
	return nc.matcher, nil
}

// asciiFold lowers the ASCII letters of s and nothing else, so byte offsets
// into the folded string are valid in s.
func asciiFold(s string) string {
	i := 0
	for i < len(s) && (s[i] < 'A' || s[i] > 'Z') {
		i++
	}
	if i == len(s) {
		return s
	}
	b := []byte(s)
	for ; i < len(b); i++ {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 'a' - 'A'
		}
	}
	return string(b)
}

// find locates sub within s and returns the byte range of the match; under a
// real collation the range excludes leading and trailing ignorable
// characters (substring-before("abc--d-e-fghi", "--d-e-") is "abc--"). A sub
// with no collation units matches the empty range at the start of s.
func (m *strMatcher) find(s, sub string) (start, end int, ok bool) {
	switch {
	case m == nil:
		i := strings.Index(s, sub)
		return i, i + len(sub), i >= 0
	case m.fold:
		i := strings.Index(asciiFold(s), asciiFold(sub))
		return i, i + len(sub), i >= 0
	}
	if m.cmp("", sub) == 0 {
		return 0, 0, true
	}
	// Rune boundaries of s; a span is tried from every non-ignorable start
	// and ends at the shortest boundary that compares equal to sub.
	bounds := make([]int, 0, len(s)+1)
	for i := range s {
		bounds = append(bounds, i)
	}
	bounds = append(bounds, len(s))
	diverged := m.primaryPrefix(s, sub)
	for ai := 0; ai+1 < len(bounds); ai++ {
		a := bounds[ai]
		if m.cmp(s[a:bounds[ai+1]], "") == 0 {
			continue
		}
		for bi := ai + 1; bi < len(bounds); bi++ {
			if m.cmp(s[a:bounds[bi]], sub) == 0 && !(m.numeric && splitsNumber(s, a, bounds[bi])) {
				return a, bounds[bi], true
			}
			if diverged.over(s, a, bounds[bi]) {
				break
			}
		}
	}
	return 0, 0, false
}

// hasPrefix reports whether s starts with sub (some prefix of s, taken at a
// rune boundary, compares equal to sub).
func (m *strMatcher) hasPrefix(s, sub string) bool {
	switch {
	case m == nil:
		return strings.HasPrefix(s, sub)
	case m.fold:
		return strings.HasPrefix(asciiFold(s), asciiFold(sub))
	}
	if m.cmp("", sub) == 0 {
		return true
	}
	diverged := m.primaryPrefix(s, sub)
	for i := range s {
		if i > 0 && m.cmp(s[:i], sub) == 0 && !(m.numeric && splitsNumber(s, 0, i)) {
			return true
		}
		if i > 0 && diverged.over(s, 0, i) {
			return false
		}
	}
	return m.cmp(s, sub) == 0
}

// hasSuffix reports whether s ends with sub (some suffix of s, taken at a
// rune boundary, compares equal to sub).
func (m *strMatcher) hasSuffix(s, sub string) bool {
	switch {
	case m == nil:
		return strings.HasSuffix(s, sub)
	case m.fold:
		return strings.HasSuffix(asciiFold(s), asciiFold(sub))
	}
	if m.cmp("", sub) == 0 {
		return true
	}
	for i := range s {
		if m.cmp(s[i:], sub) == 0 && !(m.numeric && splitsNumber(s, i, len(s))) {
			return true
		}
	}
	return false
}

// collationArg resolves an explicit $collation argument of a sequence function
// (index-of, deep-equal). The parameter is xs:string, not xs:string?, so the
// empty sequence is XPTY0004 (K-SeqIndexOfFunc-3) and an unknown URI is
// FOCH0002 (K-SeqIndexOfFunc-4). A nil comparator means the default codepoint
// collation, for which callers keep their plain comparison.
// collVersionPlausible reports whether a UCA "version" parameter names a
// version that could exist: "major[.minor[.patch]]" with a major number in
// the range the Unicode Collation Algorithm has been published for.
func collVersionPlausible(v string) bool {
	major, _, _ := strings.Cut(v, ".")
	if major == "" || len(major) > 2 {
		return false
	}
	n := 0
	for _, r := range major {
		if r < '0' || r > '9' {
			return false
		}
		n = n*10 + int(r-'0')
	}
	return n >= 1 && n <= 20
}

// ResolveCollator returns a string comparison function for a collation URI
// ("" = the default codepoint collation), for hosts (the XSLT engine's
// xsl:for-each-group/@collation) that need to resolve a collation outside the
// fn: function-call path. See resolveCollator for the supported URI set.
func ResolveCollator(uri string) (func(a, b string) int, error) {
	return resolveCollator(uri)
}

// ResolveCollationKeyer returns a canonical-key function for a collation URI
// ("" = the default codepoint collation), for hosts (the XSLT engine's
// xsl:key/@collation) that need a string form two values compare equal under
// iff their canonical forms are byte-identical — the shape a hash-map index
// needs, unlike the pairwise ResolveCollator comparator.
func ResolveCollationKeyer(uri string) (func(string) []byte, error) {
	return resolveCollationKeyer(uri)
}

// CollatorForLang returns the collation an xsl:sort or xsl:merge-key with a
// @lang but no @collation asks for: XSLT 3.0 §13.1.3 leaves the choice to the
// processor, and a UCA collator tailored to that language is the only sensible
// one — Swedish sorts å/ä/ö AFTER z, which no untailored comparison does
// (merge-076/078/…/084 merge files pre-sorted in Swedish order and would
// otherwise all be rejected as unsorted). caseOrder is XSLT's own
// "upper-first"/"lower-first" spelling, or "" for the collation's own default.
//
// A language that is not known is looked for without its last subtags; failing
// that the answer is nil, as if there were no @lang (§13.1.3).
func CollatorForLang(lang, caseOrder string) func(a, b string) int {
	compare, _ := CollatorKeysForLang(lang, caseOrder)
	return compare
}

// CollatorKeysForLang is CollatorForLang with the keys of the collation, nil where
// there are none.
func CollatorKeysForLang(lang, caseOrder string) (compare func(a, b string) int, keys CollationKeys) {
	lang = xmltree.TrimSpace(lang)
	for {
		if lang == "" {
			return nil, nil
		}
		if _, err := language.Parse(lang); err == nil {
			break
		}
		lang = lang[:max(strings.LastIndexByte(lang, '-'), 0)]
	}
	uri := collUCA + "?fallback=yes;lang=" + lang
	// The case order is a property of the collation (its caseFirst): it
	// decides between strings that differ in nothing but case.
	switch caseOrder {
	case "upper-first":
		uri += ";caseFirst=upper"
	case "lower-first":
		uri += ";caseFirst=lower"
	}
	compare, keys, err := ResolveCollatorKeys(uri)
	if err != nil {
		return nil, nil
	}
	return compare, keys
}

// CollationKeys puts keys in the place of strings: the keys compare by their
// octets as the strings do by the collation.
type CollationKeys func(strs []string)

// ResolveCollatorKeys is ResolveCollator with the keys of the collation, nil where
// there are none.
func ResolveCollatorKeys(uri string) (compare func(a, b string) int, keys CollationKeys, err error) {
	compare, col, err := resolveCollation(uri)
	if err != nil {
		return nil, nil, err
	}
	if col == nil {
		if u := xmltree.TrimSpace(uri); u == "" || u == collCodepoint {
			return compare, func([]string) {}, nil // each string is its own key
		}
		return compare, nil, nil
	}
	return compare, func(strs []string) {
		var buf collate.Buffer
		var out strings.Builder
		for i, s := range strs {
			key := col.KeyFromString(&buf, s)
			if out.Cap()-out.Len() < len(key) {
				out = strings.Builder{} // the keys made so far keep the old one
				out.Grow(max(4096, len(key)))
			}
			at := out.Len()
			out.Write(key)
			strs[i] = out.String()[at:]
			buf.Reset()
		}
	}, nil
}

func collationArg(c *Context, o Object) (func(a, b string) int, error) {
	uri, err := collationURI(c, o)
	if err != nil || uri == collCodepoint {
		return nil, err
	}
	nc := namedCollation(c, uri)
	return nc.cmp, nc.err
}

// collMemo keeps what the last collations named by an argument were resolved
// to: a collator of golang.org/x/text comes with buffers of 5 KB. Like every
// comparator it belongs to one run.
type collMemo struct {
	next int
	ents [4]*collNamed
}

type collNamed struct {
	uri     string
	cmp     func(a, b string) int
	err     error
	matcher *strMatcher
	keyer   func(string) []byte

	keys     CollationKeys // sortKeys
	keysDone bool
}

// namedCollation resolves the collation uri, once per run while it is among
// the last few.
func namedCollation(c *Context, uri string) *collNamed {
	var m *collMemo
	if c != nil && c.ArgStack != nil {
		if m = c.ArgStack.colls; m == nil {
			m = new(collMemo)
			c.ArgStack.colls = m
		}
		for _, e := range m.ents {
			if e != nil && e.uri == uri {
				return e
			}
		}
	}
	e := &collNamed{uri: uri}
	e.cmp, e.err = resolveCollator(uri)
	if m != nil {
		m.ents[m.next] = e
		m.next = (m.next + 1) % len(m.ents)
	}
	return e
}

// collationURI reads an explicit $collation argument. A relative reference is
// resolved against the static base URI (F&O 3.1 §5.3.5; fn-substring-before-23:
// "collation/codepoint" under http://www.w3.org/2005/xpath-functions/). The
// zero-length string is one, too, and names no collation; within this package it
// stands for the default.
func collationURI(c *Context, o Object) (string, error) {
	uri := xmltree.TrimSpace(ToString(o))
	if uri == "" {
		return "", fmt.Errorf("err:FOCH0002: unsupported collation %q", uri)
	}
	if uri != collCodepoint && c != nil && c.StaticBase() != "" {
		if u, err := url.Parse(uri); err == nil && !u.IsAbs() {
			uri = resolveAgainstBase(c.BaseURI, uri)
		}
	}
	return uri, nil
}

// resolveCollationKeyer returns a sort-key function for a collation URI: two
// strings compare equal under the collation iff their keys are byte-equal
// (fn:collation-key).
func resolveCollationKeyer(uri string) (func(string) []byte, error) {
	uri = xmltree.TrimSpace(uri)
	switch uri {
	case "", collCodepoint:
		return func(s string) []byte { return []byte(s) }, nil
	case collHTMLCase:
		return func(s string) []byte { return []byte(asciiFold(s)) }, nil
	}
	// Validate parameters through the comparator path, then rebuild the
	// collator for key extraction (same parsing, same FOCH0002 behavior).
	if _, err := resolveCollator(uri); err != nil {
		return nil, err
	}
	base, query, _ := strings.Cut(uri, "?")
	_ = base
	tag := language.Und
	var opts []collate.Option
	for _, kv := range strings.Split(query, ";") {
		if kv == "" {
			continue
		}
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "lang":
			if t, err := language.Parse(v); err == nil {
				tag = t
			}
		case "strength":
			switch v {
			case "primary", "1":
				opts = append(opts, collate.IgnoreCase, collate.IgnoreWidth, collate.IgnoreDiacritics)
			case "secondary", "2":
				opts = append(opts, collate.IgnoreCase, collate.IgnoreWidth)
			}
		case "numeric":
			if v == "yes" {
				opts = append(opts, collate.Numeric)
			}
		}
	}
	col := collate.New(tag, opts...)
	var buf collate.Buffer
	if collKeyCaseUpper(query) {
		// caseFirst=upper: x/text cannot order case, so the key is the
		// case-blind key, then one byte per letter (0 upper, 1 lower), then
		// the full key — byte order then equals the layered comparison.
		blind := collate.New(tag, append(append([]collate.Option{}, opts...), collate.IgnoreCase)...)
		return func(s string) []byte {
			out := append([]byte{}, blind.KeyFromString(&buf, s)...)
			buf.Reset()
			out = append(out, 0, 1)
			for _, r := range s {
				if unicode.IsUpper(r) {
					out = append(out, 0)
				} else if unicode.IsLower(r) {
					out = append(out, 1)
				}
			}
			out = append(out, 0, 1)
			out = append(out, col.KeyFromString(&buf, s)...)
			buf.Reset()
			return out
		}, nil
	}
	return func(s string) []byte {
		k := col.KeyFromString(&buf, s)
		out := append([]byte{}, k...)
		buf.Reset()
		return out
	}, nil
}

func collKeyCaseUpper(query string) bool {
	for _, kv := range strings.Split(query, ";") {
		if kv == "caseFirst=upper" {
			return true
		}
	}
	return false
}

func numericOpts(v string) []collate.Option {
	if v == "yes" {
		return []collate.Option{collate.Numeric}
	}
	return nil
}

// collLayered compares in UCA level order for the three parameters x/text's
// collator cannot express — caseFirst=upper, caseLevel=yes and backwards=yes —
// by combining collators that each ignore a different set of differences:
// primary (everything ignored), secondary (accents kept, case ignored), then a
// case comparison, then the full collator. level is the strength (1..5); full
// is the ordinary collator for this URI, consulted last for strength >= tertiary.
func collLayered(tag language.Tag, num []collate.Option, full *collate.Collator, level int, upperFirst, caseLevel, backwards bool) func(a, b string) int {
	primary := collate.New(tag, append([]collate.Option{collate.Loose}, num...)...)
	secondary := collate.New(tag, append([]collate.Option{collate.IgnoreCase, collate.IgnoreWidth}, num...)...)
	return func(a, b string) int {
		if c := primary.CompareString(a, b); c != 0 {
			return c
		}
		if level >= 2 {
			var c int
			if backwards {
				c = secondary.CompareString(collReverse(a), collReverse(b))
			} else {
				c = secondary.CompareString(a, b)
			}
			if c != 0 {
				return c
			}
		}
		if level >= 3 || caseLevel {
			if c := collCaseCompare(a, b, upperFirst); c != 0 {
				return c
			}
		}
		if level >= 3 {
			return full.CompareString(a, b)
		}
		return 0
	}
}

func collReverse(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}

// collCaseCompare orders two strings by the first position at which one has an
// upper-case letter and the other a lower-case one: lower case first by UCA
// default, upper case first under caseFirst=upper.
func collCaseCompare(a, b string, upperFirst bool) int {
	ra, rb := []rune(a), []rune(b)
	for i := 0; i < len(ra) && i < len(rb); i++ {
		ua, ub := unicode.IsUpper(ra[i]), unicode.IsUpper(rb[i])
		if ua == ub {
			continue
		}
		c := 1 // a upper, b lower: lower first => a after b
		if !ua {
			c = -1
		}
		if upperFirst {
			c = -c
		}
		return c
	}
	return 0
}
