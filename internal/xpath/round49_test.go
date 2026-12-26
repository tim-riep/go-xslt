package xpath

import (
	"math"
	"math/big"
	"math/rand"
	"testing"
)

// TestPowOfRoots compares powers to halves, quarters, … with square roots of
// 200 bits: at most one unit in the last place, and exact where the result is.
func TestPowOfRoots(t *testing.T) {
	for _, c := range [][3]float64{{100, 2.5, 100000}, {9, 1.5, 27}, {10000, 0.25, 10}, {1e6, 1.5, 1e9}, {4, -0.5, 0.5},
		{0, 0.5, 0}, {0, -1.5, math.Inf(1)}, {math.Inf(1), 0.5, math.Inf(1)}, {1, 0.75, 1}, {1.001, 3000, math.Pow(1.001, 3000)}, {1.001, -2500.5, math.Pow(1.001, -2500.5)}, {-1, 2001, -1}, {-2, 3, -8}, {256, 0.0625, math.Sqrt(2)}} {
		if got := pow(c[0], c[1]); got != c[2] {
			t.Errorf("pow(%v, %v) = %v, want %v", c[0], c[1], got, c[2])
		}
	}
	if !math.IsNaN(pow(-4, 0.5)) || !math.IsNaN(pow(math.NaN(), 0.5)) {
		t.Error("the root of a negative number or NaN is not NaN")
	}
	r := rand.New(rand.NewSource(2))
	for i := 0; i < 20000; i++ {
		x := math.Exp(r.Float64()*20 - 10)
		k := 1 + r.Intn(4)
		n := 1 + r.Intn(300)
		y := math.Ldexp(float64(n), -k)
		root := new(big.Float).SetPrec(200).SetFloat64(x)
		for j := 0; j < k; j++ {
			root.Sqrt(root)
		}
		want := new(big.Float).SetPrec(200).SetInt64(1)
		for j := 0; j < n; j++ {
			want.Mul(want, root)
		}
		if i%2 == 1 {
			y = -y
			want.Quo(big.NewFloat(1).SetPrec(200), want)
		}
		w, _ := want.Float64()
		if w > 1e270 || w < 1e-270 { // math.Pow's own result
			continue
		}
		if got := pow(x, y); got != w && got != math.Nextafter(w, math.Inf(1)) && got != math.Nextafter(w, 0) {
			t.Fatalf("pow(%v, %v) = %v, want %v", x, y, got, w)
		}
	}
}

// Serialization 3.1 §2: atomic values and separators become text nodes.
func TestSerializeAtomicsAsText(t *testing.T) {
	jsnRun(t, `<r><a>x&amp;y</a><b/></r>`, nil, []jsnCase{
		{`serialize('a&b<c')`, `a&amp;b&lt;c`},
		{`serialize('a&b<c', map{'method':'html'})`, `a&amp;b&lt;c`},
		{`serialize('a&b<c', map{'method':'text'})`, `a&b<c`},
		{`serialize((1, 'a&b', /r/a, 'c', 2))`, `1 a&amp;b<a>x&amp;y</a>c 2`},
		{`serialize((1, /r/b, 2), map{'item-separator':'<&'})`, `1&lt;&amp;<b/>&lt;&amp;2`},
		{`matches(serialize((), map{'omit-xml-declaration':false()}), '^<\?xml .*\?>\s*$')`, `true`},
		{`serialize((), map{'omit-xml-declaration':true()})`, ``},
		{`serialize(1, map{'method':'text', 'standalone':true()})`, `1`},
		{`serialize(/r, map{'doctype-system':'s.dtd', 'doctype-public':'-//X//Y'}) => normalize-space() => substring-before('<a>')`, `<!DOCTYPE r PUBLIC "-//X//Y" "s.dtd"><r>`},
		{`string-to-codepoints(serialize(codepoints-to-string((101, 769)), map{'normalization-form':'NFC'}))`, `233`},
		{`serialize('', map{'doctype-system':'s'})`, ``},
		{`serialize(['a', ('<', '>')])`, `a &lt; &gt;`},
		{`serialize('')`, ``},
		{`serialize('axb', map{'method':'xml', 'use-character-maps':map{'x':'<'}})`, `a<b`},
		{`serialize(/r/a, map{'use-character-maps':map{'&':'&', 'x':'<br>'}})`, `<a><br>&y</a>`},
		{`serialize('axb', map{'method':'text', 'use-character-maps':map{'x':'--'}})`, `a--b`},
		{`serialize((/r/b, /r/b), map{'omit-xml-declaration':false()}) => replace('^<\?xml[^>]*\?>\s*', '')`, `<b/><b/>`},
	})
	// §5.1.7: a document without a declaration can say nothing about standalone.
	jsnRunErr(t, `<r/>`, nil, []jsnErrCase{
		{`serialize(/r, map{'omit-xml-declaration':true(), 'standalone':true()})`, "SEPM0009"},
		{`serialize((/r, 1), map{'omit-xml-declaration':false(), 'standalone':true()})`, "SEPM0004"},
		{`serialize((/r, /r), map{'doctype-system':'s'})`, "SEPM0004"},
		{`serialize(/r, map{'doctype-public':'a"b'})`, "SEPM0016"},
		{`serialize(/r, map{'normalization-form':'NFX'})`, "SESU0011"},
	})
}

// The digits behind a back-reference that name no group are characters,
// however many there are (F&O 3.1 section 5.6.1.4).
func TestBackReferenceBeforeManyDigits(t *testing.T) {
	for _, digits := range []string{"0", "000000000", "00000000000000000000000000000000"} {
		re, err := CompileRegexStrict("^(a)\\1"+digits+"$", "")
		if err != nil {
			t.Fatal(err)
		}
		for text, want := range map[string]bool{"aa" + digits: true, "aa" + digits + "0": false, "a" + digits: false} {
			if got, err := re.MatchString(text); err != nil || got != want {
				t.Errorf("%q against the digits %q: %v, %v, want %v", text, digits, got, err, want)
			}
		}
	}
}
