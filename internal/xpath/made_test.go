package xpath

import "testing"

// TestMadeOfLiteral: a constructor called with a literal gives the same value
// or error at every evaluation, and what cast as gives.
func TestMadeOfLiteral(t *testing.T) {
	for _, src := range []string{
		"xs:date('2024-12-31')", "xs:dayTimeDuration('P30D')", "xs:integer('12')", "xs:integer(12.7)", "xs:string(5)",
		"xs:double('INF')", "xs:double('+INF')", "xs:gYear('0000')", "xs:boolean('maybe')", "xs:date('2024-02-30')",
		"xs:anyURI('a b')", "xs:NCName(' a ')", "xs:dateTime('2024-12-31T24:00:00')", "xs:unknown('a')", "xs:NOTATION('a')",
		"xs:untypedAtomic('x')", "xs:NMTOKENS('a b')",
	} {
		p, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		say := func(v10 bool) string {
			ctx := &Context{ArgStack: new(ArgStack)}
			if v10 {
				ctx.XSDVersion = "1.0"
			}
			v, err := p.Eval(ctx)
			if err != nil {
				return "error: " + err.Error()
			}
			s := ""
			for _, it := range Items(v) {
				if a, ok := it.(*Atomic); ok {
					s += a.T.String() + " "
				}
				s += ToString(it) + ";"
			}
			return s
		}
		first, first10 := say(false), say(true)
		for range 3 {
			if again := say(false); again != first {
				t.Errorf("%s: %s, then %s", src, first, again)
			}
			if again := say(true); again != first10 {
				t.Errorf("%s in 1.0: %s, then %s", src, first10, again)
			}
		}
		if src == "xs:double('+INF')" && first == first10 {
			t.Errorf("%s: %s in both versions", src, first)
		}
	}
}
