package xpath

import "testing"

// TestFunctionCoercion is XPath 3.1 §3.1.5.2 and §3.1.5.3: what the function conversion
// rules make of an argument and of a result, maps and arrays as functions, and
// the error where they fail.
func TestFunctionCoercion(t *testing.T) {
	specCheck(t, false, []specCase{
		{"function($f as function(xs:integer) as xs:string) { $f(1) }(map{1:2})", "!XPTY0004"},
		{"function($f as function(xs:integer) as xs:string) { $f(1) }([7])", "!XPTY0004"},
		{"function($f as function(xs:integer) as xs:double) { $f(1) }([7])", "xs:double 7|"},
		{"function($f as function(xs:integer) as xs:double) { $f(2) }([7])", "!FOAY0001"},
		{"function($f as function(xs:string) as xs:boolean) { $f('Tuesday') }(map{'Monday': true()})", "!XPTY0004"},
		{"function($f as function(xs:string) as xs:boolean) { $f('Monday') }(map{'Monday': true()})", "xs:boolean true|"},
		{"function($f as function(xs:string) as xs:boolean) { $f instance of map(*) }(map{'Monday': true()})", "xs:boolean false|"},
		{"function($f as function(xs:string) as item()?) { $f instance of map(*) }(map{'Monday': true()})", "xs:boolean true|"},
		{"filter(('Monday', 'Tuesday'), map{'Monday': true()})", "!XPTY0004"},
		{"filter(('Monday', 'Tuesday'), map{'Monday': true(), 'Tuesday': false()})", "xs:string Monday|"},
		{"function($a as xs:integer) { $a }(xs:untypedAtomic('x'))", "!FORG0001"},
		{"function($a as xs:integer) { $a }(xs:untypedAtomic('7'))", "xs:integer 7|"},
		{"function($a as xs:QName) { $a }(xs:untypedAtomic('a'))", "!XPTY0117"},
		{"function($a as xs:string) { $a }(abs#1)", "!FOTY0013"},
		{"function($a as xs:integer+) { $a }((xs:untypedAtomic('1'), xs:untypedAtomic('b')))", "!FORG0001"},
		{"function($a as xs:integer) { $a }((xs:untypedAtomic('1'), xs:untypedAtomic('b')))", "!XPTY0004"},
		{"function($a as xs:integer) { $a }((xs:untypedAtomic('1'), 'x'))", "!XPTY0004"},
		{"function($a) as xs:integer { $a }(xs:untypedAtomic('b'))", "!FORG0001"},
		{"function($a) as xs:date { $a }(xs:untypedAtomic('2020-02-30'))", "!FORG0001"},
		{"function($a) as xs:string { $a }(map{})", "!FOTY0013"},
		{"function($f as function(xs:untypedAtomic) as xs:date) { $f(xs:untypedAtomic('b')) }(function($x) {$x})", "!FORG0001"},
		{"function($f as function(xs:integer) as item()*) { $f(xs:untypedAtomic('b')) }(abs#1)", "!FORG0001"},
		{"function($x as node()) as processing-instruction() {$x} instance of function(attribute()) as processing-instruction(a)", "xs:boolean false|"},
		{"function($x as node()) as processing-instruction(b) {$x} instance of function(attribute()) as processing-instruction(a)", "xs:boolean false|"},
		{"function($x as node()) as processing-instruction(a) {$x} instance of function(attribute()) as processing-instruction(a)", "xs:boolean true|"},
	})
}
