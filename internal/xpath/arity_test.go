package xpath

import "testing"

// fn:concat exists with every arity. A reference to it must not cost memory in
// proportion to the number written.
func TestHugeArity(t *testing.T) {
	for _, c := range []struct{ expr, want string }{
		{"function-arity(concat#99999999999)", "99999999999"},
		{"function-arity(function-lookup(xs:QName('fn:concat'), 99999999999))", "99999999999"},
		{"concat#99999999999 instance of function(*)", "true"},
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
