package xpath

import (
	"math"
	"math/big"
	"testing"
)

// format-integer has a way of its own for integers of the machine's size, and
// remembers its last picture: held against the way through big.Int.
func TestFormatIntegerSmallMatchesBig(t *testing.T) {
	ctx := &Context{ArgStack: &ArgStack{}}
	for _, pic := range []string{"1", "001", "#,##0", "#'##0,00", "00,00,00", "٠٠١", "#.##0;o", "1;o", "a", "A", "i", "I", "w", "Ww;o", "W", "①", "Α", "α", "#a", "()Ww;o", "0#", "1,", "あ"} {
		for _, n := range []int64{0, 1, -1, 7, 12, -13, 99, 100, 1234, -98765, 4999, 5000, 1 << 40, math.MaxInt64, math.MinInt64 + 1, math.MinInt64} {
			small := NewInteger(n)
			large := &Atomic{T: XSinteger, i: big.NewInt(n)}
			got, err1 := numFormatInteger(ctx, []Object{small, pic})
			want, err2 := numFormatInteger(&Context{}, []Object{large, pic})
			if (err1 == nil) != (err2 == nil) || err1 == nil && ToString(got) != ToString(want) || err1 != nil && err1.Error() != err2.Error() {
				t.Errorf("format-integer(%d, %q): %v %v, through big.Int %v %v", n, pic, got, err1, want, err2)
			}
		}
	}
}
