package xmltree

import "fmt"

// MaxString is the longest string, in bytes, that is put together of others: by the
// functions and operators of XPath, and for the text of a result. A short expression may
// double a string forty times over, and a process that runs out of memory cannot be
// recovered: it is an implementation limit (XPDY0130), which XPath 3.1 §2.3.1 allows.
// A variable for the tests only.
var MaxString = 1 << 30

// A LimitError is the panic of a limit of memory: the facades (internal/engine) make a
// diagnostic of it, and no xsl:try gets hold of it, as of no limit.
type LimitError struct{ Msg string }

func (e LimitError) Error() string { return e.Msg }

// CheckString panics for a string that is to have n bytes, too many.
func CheckString(n int) {
	if n > MaxString || n < 0 { // (below zero: beyond an int of 32 bits)
		panic(LimitError{Msg: fmt.Sprintf("err:XPDY0130: a string of more than %d bytes", MaxString)})
	}
}
