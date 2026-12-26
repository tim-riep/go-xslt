package xpath

import (
	"math"
	"math/big"
	"math/bits"
	"strconv"
)

// A quotient that does not end (a price divided by three) is held as a
// big.Rat. Its numerator and denominator are nearly always small: this file
// divides, rounds and writes such a value in 64 bits, where big.Int took a
// dozen values of its own for each.

// quoRat is (ma/10^sa) / (mb/10^sb) in lowest terms, as big.Rat's Quo of the
// two gives it; nil where 64 bits do not suffice or mb is zero.
func quoRat(ma int64, sa int, mb int64, sb int) *big.Rat {
	if mb == 0 {
		return nil
	}
	n, d := absU64(ma), absU64(mb)
	g := gcd64(n, d)
	n, d = n/g, d/g
	// times 10^(sb-sa), reduced against the other side first
	p := &n
	q := &d
	if sb < sa {
		p, q = q, p
	}
	k := sb - sa
	if k < 0 {
		k = -k
	}
	if k > decMaxScale {
		return nil
	}
	f := uint64(pow10i64[k])
	g = gcd64(*q, f)
	*q /= g
	hi, lo := bits.Mul64(*p, f/g)
	if hi != 0 {
		return nil
	}
	*p = lo
	r := new(big.Rat).SetInt64(1)
	num := r.Num()
	num.SetUint64(n)
	if (ma < 0) != (mb < 0) {
		num.Neg(num)
	}
	if n != 0 && d != 1 {
		r.Denom().SetUint64(d) // coprime to n: the lowest terms (see ratFromDec)
	}
	return r
}

func absU64(m int64) uint64 {
	if m < 0 {
		return -uint64(m)
	}
	return uint64(m)
}

// smallRat takes r apart into 64 bits; ok is false where they do not suffice.
func smallRat(r *big.Rat) (neg bool, n, d uint64, ok bool) {
	num, den := r.Num(), r.Denom()
	if num.BitLen() > 63 || den.BitLen() > 64 {
		return false, 0, 0, false
	}
	v := num.Int64()
	return v < 0, absU64(v), den.Uint64(), true
}

// endless reports whether the decimal digits of a fraction in lowest terms
// with the denominator d never end.
func endless(d uint64) bool {
	d >>= uint(bits.TrailingZeros64(d))
	for d%5 == 0 {
		d /= 5
	}
	return d != 1
}

// scaledQuo is n/d split at p digits after the point: the integer part, the
// digits, and what is left of d.
func scaledQuo(n, d uint64, p int) (whole, frac, rem uint64) {
	hi, lo := bits.Mul64(n%d, uint64(pow10i64[p]))
	frac, rem = bits.Div64(hi, lo, d) // hi < d, since n%d < d and 10^p < 2^64
	return n / d, frac, rem
}

// formatQuotient is formatDecimal for a fraction of 64 bits whose digits
// never end: rounded to repeatingDigits places, a half away from zero.
func formatQuotient(r *big.Rat) (string, bool) {
	neg, n, d, ok := smallRat(r)
	if !ok || !endless(d) {
		return "", false
	}
	whole, frac, rem := scaledQuo(n, d, repeatingDigits)
	if rem >= d-rem {
		if frac++; frac == uint64(pow10i64[repeatingDigits]) {
			frac = 0
			if whole++; whole == 0 {
				return "", false
			}
		}
	}
	var buf [48]byte
	b := buf[:0]
	if neg && whole|frac != 0 {
		b = append(b, '-')
	}
	b = strconv.AppendUint(b, whole, 10)
	if frac != 0 {
		b = append(b, '.')
		at := len(b)
		b = append(b, "000000000000000000"...)
		for i := at + repeatingDigits - 1; i >= at; i-- {
			b[i] = byte('0' + frac%10)
			frac /= 10
		}
		for b[len(b)-1] == '0' {
			b = b[:len(b)-1]
		}
	}
	return string(b), true
}

// roundQuotient is ratRoundScaledDec for a fraction of 64 bits and p >= 0:
// the mantissa of the value rounded to p places, a half towards +INF.
func roundQuotient(r *big.Rat, p int) (int64, bool) {
	neg, n, d, ok := smallRat(r)
	if !ok {
		return 0, false
	}
	whole, frac, rem := scaledQuo(n, d, p)
	if rem > d-rem || rem == d-rem && !neg {
		frac++
	}
	hi, lo := bits.Mul64(whole, uint64(pow10i64[p]))
	sum, carry := bits.Add64(lo, frac, 0)
	if hi != 0 || carry != 0 || sum > math.MaxInt64 {
		return 0, false
	}
	if neg {
		return -int64(sum), true
	}
	return int64(sum), true
}
