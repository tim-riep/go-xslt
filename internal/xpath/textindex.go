package xpath

import (
	"sort"
	"unicode/utf8"
	"unsafe"
)

// substring($s, $i, 1) for one $i after the other, and the recursion that
// takes a string's first character and goes on with the rest, ask the same
// long string for a character by its number again and again. Characters have
// one to four bytes, so each call decoded the string from its start (and
// first looked at all of it to learn whether it is ASCII). A run remembers
// where every 64th character of the last such string begins; a part of that
// string is answered from it as well.

// textIndex is that index for one string.
type textIndex struct {
	s     string
	seen  bool    // asked for before
	valid bool    // UTF-8, and offs made
	ascii bool    // one byte per character: no offs
	offs  []int32 // offs[k] is the byte the character number k*textStep begins at
	n     int     // characters in s
}

const (
	textStep     = 64
	textIndexMin = 256
	textIndexMax = 1 << 31
)

// textIndexOf returns the index of a string str is part of, and the byte str
// begins at in it; nil when there is none (yet).
func (s *ArgStack) textIndexOf(str string) (x *textIndex, at int) {
	if s == nil || len(str) < textIndexMin || disableLazy {
		return nil, 0
	}
	x = s.text
	if x == nil {
		x = new(textIndex)
		s.text = x
	}
	if len(x.s) > 0 {
		p, q := uintptr(unsafe.Pointer(unsafe.StringData(str))), uintptr(unsafe.Pointer(unsafe.StringData(x.s)))
		if p >= q && p+uintptr(len(str)) <= q+uintptr(len(x.s)) {
			at = int(p - q)
			if !x.seen {
				x.seen = true
				x.build()
			}
			if x.valid && (x.ascii || utf8.RuneStart(str[0]) && (at+len(str) == len(x.s) || utf8.RuneStart(x.s[at+len(str)]))) {
				return x, at
			}
			return nil, 0
		}
	}
	if int64(len(str)) >= textIndexMax {
		return nil, 0
	}
	*x = textIndex{s: str}
	return nil, 0
}

func (x *textIndex) build() {
	if isASCII(x.s) {
		x.ascii, x.valid, x.n = true, true, len(x.s)
		return
	}
	if !utf8.ValidString(x.s) {
		return // (each invalid byte is read as one U+FFFD)
	}
	x.valid = true
	x.offs = make([]int32, 0, len(x.s)/textStep+1)
	for i := range x.s {
		if x.n%textStep == 0 {
			x.offs = append(x.offs, int32(i))
		}
		x.n++
	}
}

// charAt is the number of characters before byte at.
func (x *textIndex) charAt(at int) int {
	if x.ascii {
		return at
	}
	if at == len(x.s) {
		return x.n
	}
	k := sort.Search(len(x.offs), func(i int) bool { return int(x.offs[i]) > at }) - 1
	return k*textStep + utf8.RuneCountInString(x.s[x.offs[k]:at])
}

// byteAt is the byte character number c (from 0) begins at.
func (x *textIndex) byteAt(c int) int {
	if x.ascii {
		return c
	}
	if c >= x.n {
		return len(x.s)
	}
	at := int(x.offs[c/textStep])
	for i := c % textStep; i > 0; i-- {
		_, w := utf8.DecodeRuneInString(x.s[at:])
		at += w
	}
	return at
}
