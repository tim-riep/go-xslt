package xpath

import (
	"strconv"
	"testing"
)

// fn:concat exists with every arity. A reference to it must not cost memory in
// proportion to the number written.
func TestHugeArity(t *testing.T) {
	huge := strconv.Itoa(1<<(strconv.IntSize-2) - 1)
	for _, c := range []struct{ expr, want string }{
		{"function-arity(concat#" + huge + ")", huge},
		{"function-arity(function-lookup(xs:QName('fn:concat'), " + huge + "))", huge},
		{"concat#" + huge + " instance of function(*)", "true"},
		{"concat#3 instance of function(xs:anyAtomicType?, xs:anyAtomicType?, xs:anyAtomicType?) as xs:string", "true"},
	} {
		p, err := Parse(c.expr)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Eval(&Context{})
		if err != nil || ToString(v) != c.want {
			t.Errorf("%s = %v, %v; want %s", c.expr, v, err, c.want)
		}
	}
}
