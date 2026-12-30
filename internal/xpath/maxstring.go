package xpath

import (
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// maxJoined is the greatest number of items of a sequence put together of others.
// (A range has at most rangeMaterializeLimit; what a path selects has no limit of its own.)
var maxJoined = 1 << 25

// LimitError is the panic of such a limit.
type LimitError = xmltree.LimitError

func checkString(n int) { xmltree.CheckString(n) }

// checkJoined panics for a sequence that is to have n items, too many.
func checkJoined(n int) {
	if n > maxJoined || n < 0 {
		panic(LimitError{Msg: fmt.Sprintf("err:XPDY0130: a sequence of more than %d items", maxJoined)})
	}
}

// growString is checkString for a string being built, before n bytes more.
func growString(b *strings.Builder, n int) { checkString(b.Len() + n) }

// maxNumberBits bounds the size of an xs:integer that a multiplication gives (more than a
// million digits), and a sixteenth of it that of an xs:decimal's operands, whose arithmetic
// is slower:
// a few squarings in a row take a time without end, which no cancellation interrupts. F&O
// 3.1 §4.2 has FOAR0002 for a number beyond what a processor supports.
const maxNumberBits = 1 << 22

var errNumberTooLong = errors.New("err:FOAR0002: the result has more digits than this processor supports")

// ratBits is the size of a decimal's numerator and denominator.
func ratBits(r *big.Rat) int { return r.Num().BitLen() + r.Denom().BitLen() }
