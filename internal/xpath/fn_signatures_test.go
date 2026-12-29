package xpath

import "testing"

// TestFunctionItemSignatures: a function item made from a constructor function,
// by partial application or by random-number-generator has the signature the
// text gives it (XPath 3.1 §3.1.5.1, F&O 3.1 §4.9.1, §18.1), and a partial
// application converts its fixed arguments at once.
func TestFunctionItemSignatures(t *testing.T) {
	yes, no := "xs:boolean true|", "xs:boolean false|"
	specCheck(t, false, []specCase{
		{"xs:integer#1 instance of function(xs:string) as xs:integer?", yes},
		{"xs:integer#1 instance of function(xs:string) as xs:decimal*", yes},
		{"xs:integer#1 instance of function(xs:string) as xs:integer", no},
		{"xs:integer#1 instance of function(item()) as item()*", no},
		{"xs:integer#1 instance of function(xs:string) as map(*)", no},
		{"function-lookup(xs:QName('xs:date'), 1) instance of function(xs:string) as xs:date?", yes},
		{"function-lookup(xs:QName('xs:date'), 1) instance of function(xs:string) as xs:time?", no},
		{"xs:NMTOKENS#1 instance of function(xs:string) as xs:NMTOKEN*", yes},
		{"xs:NMTOKENS#1 instance of function(xs:string) as xs:NMTOKEN", no},
		{"xs:error#1 instance of function(xs:string) as empty-sequence()", yes},
		{"substring('abc', ?) instance of function(xs:double) as xs:string", yes},
		{"substring('abc', ?) instance of function(item()) as xs:string", no},
		{"substring(?, 2, ?) instance of function(xs:string?, xs:double) as xs:string", yes},
		{"('abc' => substring(?)) instance of function(xs:double) as xs:string", yes},
		{"('abc' => substring(?)) instance of function(xs:double) as xs:integer", no},
		{"xs:date(?) instance of function(xs:string) as xs:date?", yes},
		{"xs:date(?) instance of function(xs:string) as xs:string?", no},
		{"(let $f := function($a as xs:integer, $b as xs:string) as xs:date? {()} return $f(1, ?)) instance of function(xs:string) as xs:date?", yes},
		{"(let $f := function($a as xs:integer, $b as xs:string) as xs:date? {()} return $f(1, ?)) instance of function(xs:integer) as xs:date?", no},
		{"(let $f := function($a, $b) {()} return $f(1, ?)) instance of function(item()*) as item()*", yes},
		{"map{1:2}(?) instance of function(xs:integer) as item()*", yes},
		{"map{1:2}(?) instance of function(item()) as item()*", no},
		{"[1](?) instance of function(xs:integer) as item()*", yes},
		{"[1](?) instance of function(xs:string) as item()*", no},
		{"random-number-generator()?next instance of function() as map(xs:string, item())", yes},
		{"random-number-generator()?next instance of function() as xs:string", no},
		{"random-number-generator()?permute instance of function(item()*) as item()*", yes},
		// The fixed arguments.
		{"let $f := substring(1, ?) return 1", "!XPTY0004"},
		{"let $f := function($a as xs:integer, $b) {$a} return $f('x', ?)", "!XPTY0004"},
		{"let $f := function($a as xs:integer, $b) {$a} return $f(xs:untypedAtomic('x'), ?)", "!FORG0001"},
		{"let $f := function($a as xs:double, $b) {$a} return $f(1, ?)(2)", "xs:double 1|"},
		{"substring('abc', ?)(2)", "xs:string bc|"},
		{"(1 to 3) => for-each(?)", "function/1|"},
		{"for-each(1 to 3, ?)(function($x) {$x + 1})", "xs:integer 2|xs:integer 3|xs:integer 4|"},
		{"[1, 2](?)(2)", "xs:integer 2|"},
		{"map{1:2}(?)(1)", "xs:integer 2|"},
	})
}

// TestCastTargets: a type no value can be cast to is a static error (XPath 3.1
// §3.14.2: XPST0080), also where nothing is evaluated.
func TestCastTargets(t *testing.T) {
	for _, e := range []string{
		"1 cast as xs:anyAtomicType", "() castable as xs:anyAtomicType", "1 cast as xs:NOTATION?",
		"() cast as xs:anySimpleType?", "if (true()) then 1 else 1 castable as xs:NOTATION",
		"1 cast as Q{http://www.w3.org/2001/XMLSchema}anyAtomicType",
	} {
		if _, err := Parse(e); err == nil || tyErrCode(err) != "XPST0080" {
			t.Errorf("Parse(%s): %v, want XPST0080", e, err)
		}
	}
	for _, e := range []string{"1 cast as xs:integer", "1 castable as xs:NMTOKENS", "1 treat as xs:anyAtomicType"} {
		if _, err := Parse(e); err != nil {
			t.Errorf("Parse(%s): %v", e, err)
		}
	}
}
