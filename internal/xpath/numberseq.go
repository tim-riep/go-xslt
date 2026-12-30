package xpath

import (
	"strings"
	"sync"
	"unicode/utf8"
)

// The numbering sequences of format-integer, format-date and xsl:number beyond
// the ones the specifications define (F&O 3.1 §4.6.1: "any other numbering
// sequence"; which there are is up to the processor).

// alphabets are the ones numbers are written in like A, B, … Z, AA, by the token
// that stands for 1. A letter called for by its place in the alphabet only: no
// final sigma. (い is the first letter of the iroha.)
var alphabets = sync.OnceValue(func() map[string][]rune {
	m := map[string][]rune{"Α": greekAlphabet(true), "α": greekAlphabet(false)}
	for _, a := range []string{
		"あいうえおかきくけこさしすせそたちつてとなにぬねのはひふへほまみむめもやゆよらりるれろわゐゑをん",
		"いろはにほへとちりぬるをわかよたれそつねならむうゐのおくやまけふこえてあさきゆめみしゑひもせす",
	} {
		hira := []rune(a)
		kata := make([]rune, len(hira))
		for i, r := range hira {
			kata[i] = r + 'ア' - 'あ'
		}
		m[string(hira[:1])], m[string(kata[:1])] = hira, kata
	}
	return m
})

// NumberInSequence writes n in the numbering sequence token stands for the one
// of; ok is false if there is none, or if it does not go as far as n.
func NumberInSequence(n int64, token string) (s string, ok bool) {
	if len(token) < 2 || token[0] < utf8.RuneSelf {
		return "", false // nearly always
	}
	return numberInSequence(n, token)
}

func numberInSequence(n int64, token string) (s string, ok bool) {
	if n < 1 || len(token) > utf8.UTFMax {
		return "", false
	}
	if token == "一" {
		if n >= 100_000_000 {
			return "", false
		}
		return kanjiNumeral(n), true
	}
	if a := alphabets()[token]; a != nil {
		return alphabetSequence(n, a), true
	}
	if start, length, ok := unicodeNumberSeq(token); ok && n <= int64(length) {
		return string(start + rune(n-1)), true
	}
	return "", false
}

// kanjiNumeral renders 1..99999999 with the Japanese numerals: a unit (千 百 十)
// is written without a leading 一, 万 with it, and empty places are skipped
// (151 → 百五十一, 302 → 三百二, 2025 → 二千二十五, 10001 → 一万一;
// format-integer-052).
func kanjiNumeral(n int64) string {
	digits := []rune("〇一二三四五六七八九")
	var b strings.Builder
	if n >= 10000 {
		b.WriteString(kanjiNumeral(n / 10000))
		b.WriteRune('万')
		n %= 10000
	}
	for _, u := range []struct {
		v    int64
		unit rune
	}{{1000, '千'}, {100, '百'}, {10, '十'}} {
		if d := n / u.v; d > 0 {
			if d > 1 {
				b.WriteRune(digits[d])
			}
			b.WriteRune(u.unit)
		}
		n %= u.v
	}
	if n > 0 {
		b.WriteRune(digits[n])
	}
	return b.String()
}
