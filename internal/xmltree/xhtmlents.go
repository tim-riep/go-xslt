package xmltree

import (
	"strings"
	"unicode/utf8"
)

// The character entities of XHTML. A document that names one of the XHTML DTDs, or
// one of their entity sets, by its public identifier has them also where the DTD is
// not read: "a processor … may use the public identifier … to generate an alternative
// URI reference" (XML 1.0 §4.2.2), which here is this table. The attribute defaults
// of the DTD are not supplied; a processor that does not validate need not (§5.1).

// xhtmlPublic reports whether the public identifier names a DTD or an entity set
// that declares them.
func xhtmlPublic(public string) bool {
	return strings.HasPrefix(public, "-//W3C//DTD XHTML") ||
		strings.HasPrefix(public, "-//W3C//ENTITIES ") && strings.Contains(public, "for XHTML//")
}

// lookup is the general entity name, nil if there is none.
func (d *dtd) lookup(name string) *entity {
	e := d.entities[name]
	if e == nil && d.xhtml {
		c := xhtmlEntity(name)
		if c == 0 {
			return nil
		}
		e = &entity{name: name, text: string(c), outside: true}
		d.entities[name] = e
		if d.known != nil {
			d.known[name] = ""
		}
	}
	return e
}

// xhtmlEntity is the character of an entity of XHTML 1.0, Appendix A.2, that XML does
// not declare itself, 0 for another name.
func xhtmlEntity(name string) rune {
	name = " " + name + " "
	if i := strings.Index(xhtmlLatin1, name); i >= 0 {
		return 0xA0 + rune(strings.Count(xhtmlLatin1[:i], " "))
	}
	if i := strings.Index(xhtmlSymbols, name); i >= 0 {
		c, _ := utf8.DecodeRuneInString(xhtmlSymbols[i+len(name):])
		return c
	}
	return 0
}

// xhtmlLatin1 names U+00A0 to U+00FF, one after the other.
const xhtmlLatin1 = "" +
	" nbsp iexcl cent pound curren yen brvbar sect uml copy ordf laquo not shy reg macr deg" +
	" plusmn sup2 sup3 acute micro para middot cedil sup1 ordm raquo frac14 frac12 frac34" +
	" iquest Agrave Aacute Acirc Atilde Auml Aring AElig Ccedil Egrave Eacute Ecirc Euml" +
	" Igrave Iacute Icirc Iuml ETH Ntilde Ograve Oacute Ocirc Otilde Ouml times Oslash Ugrave" +
	" Uacute Ucirc Uuml Yacute THORN szlig agrave aacute acirc atilde auml aring aelig ccedil" +
	" egrave eacute ecirc euml igrave iacute icirc iuml eth ntilde ograve oacute ocirc otilde" +
	" ouml divide oslash ugrave uacute ucirc uuml yacute thorn yuml "

// xhtmlSymbols holds the others, each name with its character.
const xhtmlSymbols = " " +
	"OElig \u0152 oelig \u0153 Scaron \u0160 scaron \u0161 Yuml \u0178 fnof \u0192 circ \u02c6 " +
	"tilde \u02dc Alpha \u0391 Beta \u0392 Gamma \u0393 Delta \u0394 Epsilon \u0395 " +
	"Zeta \u0396 Eta \u0397 Theta \u0398 Iota \u0399 Kappa \u039a Lambda \u039b Mu \u039c " +
	"Nu \u039d Xi \u039e Omicron \u039f Pi \u03a0 Rho \u03a1 Sigma \u03a3 Tau \u03a4 " +
	"Upsilon \u03a5 Phi \u03a6 Chi \u03a7 Psi \u03a8 Omega \u03a9 alpha \u03b1 beta \u03b2 " +
	"gamma \u03b3 delta \u03b4 epsilon \u03b5 zeta \u03b6 eta \u03b7 theta \u03b8 iota \u03b9 " +
	"kappa \u03ba lambda \u03bb mu \u03bc nu \u03bd xi \u03be omicron \u03bf pi \u03c0 " +
	"rho \u03c1 sigmaf \u03c2 sigma \u03c3 tau \u03c4 upsilon \u03c5 phi \u03c6 chi \u03c7 " +
	"psi \u03c8 omega \u03c9 thetasym \u03d1 upsih \u03d2 piv \u03d6 ensp \u2002 emsp \u2003 " +
	"thinsp \u2009 zwnj \u200c zwj \u200d lrm \u200e rlm \u200f ndash \u2013 mdash \u2014 " +
	"lsquo \u2018 rsquo \u2019 sbquo \u201a ldquo \u201c rdquo \u201d bdquo \u201e " +
	"dagger \u2020 Dagger \u2021 bull \u2022 hellip \u2026 permil \u2030 prime \u2032 " +
	"Prime \u2033 lsaquo \u2039 rsaquo \u203a oline \u203e frasl \u2044 euro \u20ac " +
	"image \u2111 weierp \u2118 real \u211c trade \u2122 alefsym \u2135 larr \u2190 " +
	"uarr \u2191 rarr \u2192 darr \u2193 harr \u2194 crarr \u21b5 lArr \u21d0 uArr \u21d1 " +
	"rArr \u21d2 dArr \u21d3 hArr \u21d4 forall \u2200 part \u2202 exist \u2203 empty \u2205 " +
	"nabla \u2207 isin \u2208 notin \u2209 ni \u220b prod \u220f sum \u2211 minus \u2212 " +
	"lowast \u2217 radic \u221a prop \u221d infin \u221e ang \u2220 and \u2227 or \u2228 " +
	"cap \u2229 cup \u222a int \u222b there4 \u2234 sim \u223c cong \u2245 asymp \u2248 " +
	"ne \u2260 equiv \u2261 le \u2264 ge \u2265 sub \u2282 sup \u2283 nsub \u2284 sube \u2286 " +
	"supe \u2287 oplus \u2295 otimes \u2297 perp \u22a5 sdot \u22c5 lceil \u2308 rceil \u2309 " +
	"lfloor \u230a rfloor \u230b lang \u2329 rang \u232a loz \u25ca spades \u2660 clubs \u2663 " +
	"hearts \u2665 diams \u2666 "
