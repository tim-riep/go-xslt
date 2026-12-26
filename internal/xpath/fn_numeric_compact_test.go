package xpath

import (
	"math"
	"math/big"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// TestFormatNumberCompactMatchesRat formats many values through the compact
// path and through the Rat path and expects the same text.
func TestFormatNumberCompactMatchesRat(t *testing.T) {
	pictures := []string{"#.##0,00", "0.00", "#,##0.###", "0", "#", "#.#", "000.000", "0.0%", "#‰", "#,###,###.##########",
		"0.000000000000000000", "#.#######################", "00,00,000.00", "#.#,##,#", "0.0e0", "00.000E00", "#0.0#"}
	de := DecimalFormat{DecimalSep: ',', GroupingSep: '.', MinusSign: '-', Percent: '%', PerMille: '‰', ZeroDigit: '0', Digit: '#', PatternSep: ';', Infinity: "Infinity", NaN: "NaN", ExponentSep: 'e'}
	var dfs []DecimalFormat
	dfs = append(dfs, DefaultDecimalFormat(), de)
	for _, l := range decimalLexicals() {
		r, ok := new(big.Rat).SetString(l)
		if !ok {
			continue
		}
		a, _ := NewDecimalFromString(l)
		for _, df := range dfs {
			for _, pic := range pictures {
				if err := validatePicture(pic, df); err != nil {
					continue
				}
				got := formatNumberValue(fmtNumInput(a), pic, df)
				exact := fmtNum{abs: new(big.Rat).Abs(r), neg: r.Sign() < 0}
				want := formatNumberValue(exact, pic, df)
				if got != want {
					t.Errorf("format-number(%s, %q): %q vs %q", l, pic, got, want)
				}
			}
		}
	}
	for _, n := range []int64{0, 1, -1, 7, 12345, -999999, 1 << 62, -(1 << 62)} {
		for _, pic := range pictures {
			a := NewInteger(n)
			got := formatNumberValue(fmtNumInput(a), pic, DefaultDecimalFormat())
			want := formatNumberValue(fmtNum{abs: new(big.Rat).SetInt(new(big.Int).Abs(big.NewInt(n))), neg: n < 0}, pic, DefaultDecimalFormat())
			if got != want {
				t.Errorf("format-number(%d, %q): %q vs %q", n, pic, got, want)
			}
		}
	}
}

// A double formatted from its shortest digits gives what the rational number
// gives, in every picture.
func TestFormatNumberPlainMatchesGeneral(t *testing.T) {
	pictures := []string{"#,##0.00", "0.00", "#,##0.###", "0", "#", "#.#", "a 000.000 b", "0.0%", "#‰", "#.##;(0.0)", "0.0;0.0%",
		"0.000000000000000000", "#.#######################", "00,00,000.00", "#.#,##,#", "0.0e0", "#,#00.0#"}
	arabic := DefaultDecimalFormat()
	arabic.ZeroDigit, arabic.MinusSign = '\u0660', '\u2212'
	r := rand.New(rand.NewSource(7))
	var vals []float64
	for _, v := range []float64{0, 0.5, 0.05, 0.005, 1.005, 2.5, 0.125, 999.995, 1e15, 1e17, 1e18, 1.5e18, 1e-15, 1e-16, 1e300, 5e-324, 123456789012345680, 0.1 + 0.2, 1 << 53, 1<<63 - 1} {
		vals = append(vals, v, -v, math.Nextafter(v, 1e301))
	}
	for i := 0; i < 20000; i++ {
		v := (r.Float64() - 0.5) * math.Pow(10, float64(r.Intn(40)-18))
		if i%2 == 0 {
			v = math.Round(v*1000) / 1000
		}
		vals = append(vals, v)
	}
	rat := func(f float64, bits int) fmtNum {
		abs, _ := new(big.Rat).SetString(strconv.FormatFloat(math.Abs(f), 'e', -1, bits))
		return fmtNum{abs: abs, neg: math.Signbit(f), isFloat: true, f: math.Abs(f), bits: bits}
	}
	for i, v := range vals {
		for _, df := range []DecimalFormat{DefaultDecimalFormat(), arabic} {
			for j, text := range pictures {
				if i > 200 && (i+j)%5 != 0 {
					continue
				}
				if df.ZeroDigit != '0' {
					text = strings.ReplaceAll(text, "0", string(df.ZeroDigit))
				}
				p := parsePicture(text, df)
				one := *p // the same picture for a value scaled already
				mult := p.subs[0].mult
				if p.two && math.Signbit(v) {
					mult = p.subs[1].mult
				}
				one.subs[0].mult, one.subs[1].mult = 1, 1
				for _, bits := range []int{64, 32} {
					f := v
					if bits == 32 {
						f = float64(float32(v))
					}
					if math.IsInf(f*float64(mult), 0) {
						continue
					}
					got, want := p.format(fmtNumFromFloat(f, bits)), one.format(rat(f*float64(mult), bits))
					if got != want {
						t.Fatalf("format-number(%v, %q) of %d bits: %q, want %q", f, text, bits, got, want)
					}
				}
			}
		}
	}
	st := new(ArgStack)
	for _, text := range []string{"0.0", "#", "0.0", "0", "#"} { // the pictures of a run
		p, err := st.picture(text, DefaultDecimalFormat())
		if err != nil || p.text != text {
			t.Fatalf("picture %q: %v %v", text, p, err)
		}
	}
	if _, err := st.picture("0.0.0", DefaultDecimalFormat()); err == nil {
		t.Error("no error for 0.0.0")
	}
}
