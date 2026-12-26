package xpath

import "testing"

// TestCompat10Arguments covers the conversion of a static call's
// arguments in XPath 1.0 compatibility mode (XPath 3.1 §3.1.5.2): where one item
// is expected the first is taken, where a string is expected the value goes
// through fn:string, where a double is expected through fn:number. A parameter
// that takes a sequence takes all of it.
func TestCompat10Arguments(t *testing.T) {
	specCheck(t, true, []specCase{
		{"concat(//a, 'z')", "xs:string xz|"},
		{"concat('z', //a/@k, 'z')", "xs:string z1z|"},
		{"string(//a)", "xs:string x|"},
		{"number(//a/@k)", "xs:double 1|"},
		{"normalize-space(//a)", "xs:string x|"},
		{"upper-case(//a)", "xs:string X|"},
		{"translate(//a, 'x', 'q')", "xs:string q|"},
		{"string-length(//a)", "xs:integer 1|"},
		{"name(//a)", "xs:string a|"},
		{"local-name(//a)", "xs:string a|"},
		{"generate-id(//a) = generate-id((//a)[1])", "xs:boolean true|"},
		{"encode-for-uri(//a)", "xs:string x|"},
		{"string-to-codepoints(//a)", "xs:integer 120|"},
		{"compare(//a, 'x')", "xs:integer 0|"},
		{"abs(//a/@k)", "xs:double 1|"},
		{"matches('x', //a)", "xs:boolean true|"},
		{"index-of(1, (1, 2))", "xs:integer 1|"},
		{"remove((1,2,3), (2,3))", "xs:integer 1|xs:integer 3|"},
		{"QName('u', //a)", "xs:QName x|"},
		{"codepoint-equal(//a, 'x')", "xs:boolean true|"},
		{"xs:integer(//a/@k)", "xs:integer 1|"},
		{"contains(//a, 'x')", "xs:boolean true|"},
		{"//a/@k to 3", "xs:integer 1|xs:integer 2|xs:integer 3|"},
		{"root(//a)/name(*)", "xs:string r|"},
		{"xs:QName(('a', 'b'))", "xs:QName a|"},
		{"subsequence((1, 2, 3), '2')", "xs:integer 2|xs:integer 3|"},
		{"subsequence((1, 2, 3), 'x')", ""},
		{"subsequence((1, 2, 3), ())", ""},
		{"substring('abc', (2, 9), ('1', '7'))", "xs:string b|"},
		{"substring('abc', ())", "xs:string |"},
		{"math:pow('2', (3, 4))", "xs:double 8|"},
		{"math:sqrt(())", ""},
		{"math:sqrt('x')", "xs:double NaN|"},
		{"matches('a', ())", "xs:boolean true|"},
		{"replace('a', 'a', ())", "xs:string |"},
		{"lang(())", "xs:boolean false|"},
		{"contains(1234, 23)", "xs:boolean true|"},
		{"string(abs#1)", "!FOTY0014"},
		{"contains(abs#1, 'a')", "!FOTY0014"},
		{"concat(abs#1, 'a')", "!FOTY0013"},
		{"upper-case(map{})", "!FOTY0014"},
		{"count(//a)", "xs:integer 2|"},
		{"sum(//a/@k)", "xs:double 3|"},
		{"distinct-values((1, 1))", "xs:integer 1|"},
		{"fn:concat(//a, 'z')", "xs:string xz|"},
		{"normalize-space((1, 2))", "xs:string 1|"},
		{"upper-case((1, 2))", "xs:string 1|"},
		{"upper-case(true())", "xs:string TRUE|"},
		{"translate(123, 2, 4)", "xs:string 143|"},
		{"string-length(1234)", "xs:integer 4|"},
		{"compare(12, '12')", "xs:integer 0|"},
		{"compare((), '12')", ""},
		{"matches(12, 2)", "xs:boolean true|"},
		{"replace(121, 1, 3)", "xs:string 323|"},
		{"string-join(('a', 'b'), 1)", "xs:string a1b|"},
		{"string-join(('a', 'b'), ())", "xs:string ab|"},
	})
}
