package xpath

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The parameter reorder of a UCA collation (F&O 3.1 §5.3.3; UTS 10 §3.3, "Collation
// Reordering"): groups of characters, or scripts, in the order the URI names them. Those of
// space, punct, symbol, currency and digit that it does not name come before all it names,
// the scripts it does not name after them, as the CLDR has it.

// Groups of characters. Scripts follow, in the order of scriptNames.
const (
	groupSpace = iota
	groupPunct
	groupSymbol
	groupCurrency
	groupDigit
	groupOther // a character without a script
	firstScript
)

var reorderGroups = map[string]int{"space": groupSpace, "punct": groupPunct, "symbol": groupSymbol, "currency": groupCurrency, "digit": groupDigit, "zzzz": groupOther}

// scriptNames are the codes of ISO 15924 and the names package unicode has for them.
const scriptNames = `Adlm Adlam Aghb Caucasian_Albanian Ahom Ahom Arab Arabic Armi Imperial_Aramaic Armn Armenian
Avst Avestan Bali Balinese Bamu Bamum Bass Bassa_Vah Batk Batak Beng Bengali Bhks Bhaiksuki Bopo Bopomofo Brah Brahmi
Brai Braille Bugi Buginese Buhd Buhid Cakm Chakma Cans Canadian_Aboriginal Cari Carian Cham Cham Cher Cherokee
Chrs Chorasmian Copt Coptic Cpmn Cypro_Minoan Cprt Cypriot Cyrl Cyrillic Deva Devanagari Diak Dives_Akuru Dogr Dogra
Dsrt Deseret Dupl Duployan Egyp Egyptian_Hieroglyphs Elba Elbasan Elym Elymaic Ethi Ethiopic Geor Georgian
Glag Glagolitic Gong Gunjala_Gondi Gonm Masaram_Gondi Goth Gothic Gran Grantha Grek Greek Gujr Gujarati Guru Gurmukhi
Hang Hangul Hani Han Hano Hanunoo Hatr Hatran Hebr Hebrew Hira Hiragana Hluw Anatolian_Hieroglyphs Hmng Pahawh_Hmong
Hmnp Nyiakeng_Puachue_Hmong Hung Old_Hungarian Ital Old_Italic Java Javanese Kali Kayah_Li Kana Katakana Kawi Kawi
Khar Kharoshthi Khmr Khmer Khoj Khojki Kits Khitan_Small_Script Knda Kannada Kthi Kaithi Lana Tai_Tham Laoo Lao
Latn Latin Lepc Lepcha Limb Limbu Lina Linear_A Linb Linear_B Lisu Lisu Lyci Lycian Lydi Lydian Mahj Mahajani
Maka Makasar Mand Mandaic Mani Manichaean Marc Marchen Medf Medefaidrin Mend Mende_Kikakui Merc Meroitic_Cursive
Mero Meroitic_Hieroglyphs Mlym Malayalam Modi Modi Mong Mongolian Mroo Mro Mtei Meetei_Mayek Mult Multani
Mymr Myanmar Nagm Nag_Mundari Nand Nandinagari Narb Old_North_Arabian Nbat Nabataean Newa Newa Nkoo Nko Nshu Nushu
Ogam Ogham Olck Ol_Chiki Orkh Old_Turkic Orya Oriya Osge Osage Osma Osmanya Ougr Old_Uyghur Palm Palmyrene
Pauc Pau_Cin_Hau Perm Old_Permic Phag Phags_Pa Phli Inscriptional_Pahlavi Phlp Psalter_Pahlavi Phnx Phoenician
Plrd Miao Prti Inscriptional_Parthian Rjng Rejang Rohg Hanifi_Rohingya Runr Runic Samr Samaritan
Sarb Old_South_Arabian Saur Saurashtra Sgnw SignWriting Shaw Shavian Shrd Sharada Sidd Siddham Sind Khudawadi
Sinh Sinhala Sogd Sogdian Sogo Old_Sogdian Sora Sora_Sompeng Soyo Soyombo Sund Sundanese Sylo Syloti_Nagri Syrc Syriac
Tagb Tagbanwa Takr Takri Tale Tai_Le Talu New_Tai_Lue Taml Tamil Tang Tangut Tavt Tai_Viet Telu Telugu Tfng Tifinagh
Tglg Tagalog Thaa Thaana Thai Thai Tibt Tibetan Tirh Tirhuta Tnsa Tangsa Toto Toto Ugar Ugaritic Vaii Vai Vith Vithkuqi
Wara Warang_Citi Wcho Wancho Xpeo Old_Persian Xsux Cuneiform Yezi Yezidi Yiii Yi Zanb Zanabazar_Square`

// scriptTables gives the characters of every script, and the group of every code.
var scriptTables = sync.OnceValues(func() (tables []*unicode.RangeTable, codes map[string]int) {
	codes = map[string]int{"hans": 0, "hant": 0, "hrkt": 0}
	f := strings.Fields(scriptNames)
	for i := 0; i+1 < len(f); i += 2 {
		codes[strings.ToLower(f[i])] = firstScript + i/2
		tables = append(tables, unicode.Scripts[f[i+1]])
	}
	// (Hiragana and Katakana have the same weights.)
	codes["kana"], codes["hrkt"] = codes["hira"], codes["hira"]
	codes["hans"], codes["hant"] = codes["hani"], codes["hani"]
	return tables, codes
})

// parseReorder gives the place of every group named in the value of the parameter; false
// for an unknown code and one that is named twice.
func parseReorder(v string) (places map[int]int, ok bool) {
	_, scripts := scriptTables()
	places = map[int]int{}
	for i, code := range strings.Split(v, ",") {
		code = strings.ToLower(code)
		g, known := reorderGroups[code]
		if !known {
			g, known = scripts[code]
		}
		if _, twice := places[g]; twice || !known {
			return nil, false
		}
		places[g] = i
	}
	return places, true
}

// weightGroups says to which groups the primary weights of a collation belong: from[i] is
// the first one of a run of group[i].
type weightGroups struct {
	from  []int
	group []int
}

var weightCache struct {
	sync.Mutex
	m map[string]*weightGroups
}

// maxWeightCache is how many languages are remembered.
const maxWeightCache = 16

// weightGroupsOf finds them out by asking the collation for the weights of all characters.
func weightGroupsOf(tag language.Tag) *weightGroups {
	key := tag.String()
	weightCache.Lock()
	defer weightCache.Unlock()
	if g := weightCache.m[key]; g != nil {
		return g
	}
	tables, scripts := scriptTables()
	col := collate.New(tag, collate.Loose)
	var buf collate.Buffer
	type weight struct{ w, group int }
	var all []weight
	last := 0
	add := func(r rune, group int) {
		buf.Reset()
		k := col.KeyFromString(&buf, string(r))
		if w, n := nextPrimary(k); w > 0 && n == len(k) {
			all = append(all, weight{w, group})
		}
	}
	for _, t := range []*unicode.RangeTable{unicode.L, unicode.N, unicode.P, unicode.S, unicode.Z, unicode.Cc, unicode.M} {
		each := func(r rune) {
			group := groupOther
			switch {
			case unicode.Is(unicode.Z, r) || unicode.Is(unicode.Cc, r):
				group = groupSpace
			case unicode.Is(unicode.P, r):
				group = groupPunct
			case unicode.Is(unicode.Sc, r):
				group = groupCurrency
			case unicode.Is(unicode.S, r):
				group = groupSymbol
			case unicode.Is(unicode.Nd, r) || unicode.Is(unicode.No, r):
				group = groupDigit
			case last < len(tables) && unicode.Is(tables[last], r):
				group = firstScript + last
			default:
				for i, s := range tables {
					if unicode.Is(s, r) {
						last, group = i, firstScript+i
						break
					}
				}
			}
			if group == scripts["hang"] && r >= 0xAC00 {
				return // (made of the weights of its letters)
			}
			if group == firstScript+slices.Index(tables, unicode.Katakana) {
				group = scripts["hira"]
			}
			add(r, group)
		}
		for _, x := range t.R16 {
			for r := rune(x.Lo); r <= rune(x.Hi); r += rune(x.Stride) {
				each(r)
			}
		}
		for _, x := range t.R32 {
			for r := rune(x.Lo); r <= rune(x.Hi); r += rune(x.Stride) {
				each(r)
			}
		}
	}
	// Of several characters with one weight the first counts.
	slices.SortStableFunc(all, func(a, b weight) int { return cmp.Compare(a.w, b.w) })
	g := &weightGroups{}
	w := -1
	for _, x := range all {
		if x.w != w && (len(g.group) == 0 || g.group[len(g.group)-1] != x.group) {
			g.from = append(g.from, x.w)
			g.group = append(g.group, x.group)
		}
		w = x.w
	}
	if weightCache.m == nil || len(weightCache.m) >= maxWeightCache {
		weightCache.m = map[string]*weightGroups{}
	}
	weightCache.m[key] = g
	return g
}

// nextPrimary reads the first of the primary weights in a key of the package collate:
// two octets, or three with the highest bit set.
func nextPrimary(k []byte) (w, n int) {
	switch {
	case len(k) >= 2 && k[0] < 0x80:
		return int(k[0])<<8 | int(k[1]), 2
	case len(k) >= 3:
		return int(k[0]&0x7F)<<16 | int(k[1])<<8 | int(k[2]), 3
	}
	return 0, len(k)
}

// reordered compares two strings by the order of the groups, and what has the same primary
// weights by rest.
func reordered(tag language.Tag, opts []collate.Option, places map[int]int, rest func(a, b string) int) func(a, b string) int {
	groups := weightGroupsOf(tag)
	place := make([]int, len(groups.group))
	for i, g := range groups.group {
		at, named := places[g]
		switch {
		case named:
			at += groupOther
		case g < groupOther:
			at = g
		default: // the other scripts, where "Zzzz" says or at the end
			if at, named = places[groupOther]; named {
				at += groupOther
			} else {
				at = groupOther + len(places)
			}
		}
		place[i] = at
	}
	placeOf := func(w int) int {
		i, found := slices.BinarySearch(groups.from, w)
		if !found {
			i--
		}
		if i < 0 {
			return -1 // how many digits a number has, for numeric=yes
		}
		return place[i]
	}
	col := collate.New(tag, append(slices.Clone(opts), collate.Loose)...)
	var bufA, bufB collate.Buffer
	return func(a, b string) int {
		bufA.Reset()
		bufB.Reset()
		ka, kb := col.KeyFromString(&bufA, a), col.KeyFromString(&bufB, b)
		for len(ka) > 0 && len(kb) > 0 {
			wa, na := nextPrimary(ka)
			wb, nb := nextPrimary(kb)
			if wa != wb {
				if c := cmp.Compare(placeOf(wa), placeOf(wb)); c != 0 {
					return c
				}
				return cmp.Compare(wa, wb)
			}
			ka, kb = ka[na:], kb[nb:]
		}
		if c := cmp.Compare(len(ka), len(kb)); c != 0 {
			return c
		}
		return rest(a, b)
	}
}
