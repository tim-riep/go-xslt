package xpath

import (
	"strings"
	"testing"
)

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

// TestCompat10StaticCallsOnly: 1.0 compatibility mode "has no effect on dynamic
// function calls, […] partial function application, or implicit function calls
// that occur when evaluating functions such as fn:for-each and fn:filter"
// (XPath 3.1 §3.1.5.2, the note after the conversions). Each static call is the
// control of the lines below it.
func TestCompat10StaticCallsOnly(t *testing.T) {
	specCheck(t, true, []specCase{
		{"upper-case(12)", "xs:string 12|"},
		{"12 => upper-case()", "xs:string 12|"},
		{"upper-case#1(12)", "!XPTY0004"},
		{"12 => (upper-case#1)()", "!XPTY0004"},
		{"upper-case(?)(12)", "!XPTY0004"},
		{"fn:upper-case(?)(12)", "!XPTY0004"},
		{"for-each((1, 2), upper-case#1)", "!XPTY0004"},
		{"filter((1, 2), contains(?, '1'))", "!XPTY0004"},
		{"function-lookup(xs:QName('fn:upper-case'), 1)(12)", "!XPTY0004"},
		{"contains(12, 1)", "xs:boolean true|"},
		{"let $f := contains#2 return $f(12, 1)", "!XPTY0004"},
		{"contains(12, ?)('1')", "!XPTY0004"},
		{"(12 => contains(?))('1')", "!XPTY0004"},
		{"upper-case(('a', 'b'))", "xs:string A|"},
		{"upper-case#1(('a', 'b'))", "!XPTY0004"},
		{"abs#1('4')", "!XPTY0004"},
		{"concat(//a, 'z')", "xs:string xz|"},
		{"concat#2(//a, 'z')", "!XPTY0004"},
		{"concat(//a, ?)('z')", "!XPTY0004"},
		{"math:sqrt('4')", "xs:double 2|"},
		{"math:sqrt#1('4')", "!XPTY0004"},
		{"compare((12, 'x'), '12')", "xs:integer 0|"},
		{"compare#2((12, 'x'), '12')", "!XPTY0004"},
		{"upper-case#1('a')", "xs:string A|"},
	})
}

// TestCompat10EmptyArguments: only "an argument that is not of the expected
// type" is converted (XPath 3.1 §3.1.5.2), and the empty sequence is of the
// type xs:string? or xs:double?. Where exactly one string or number is asked
// for, it becomes fn:string(()) or fn:number(()).
func TestCompat10EmptyArguments(t *testing.T) {
	both := []specCase{
		{"resolve-uri((), 'http://a/b')", ""},
		{"parse-xml(())", ""},
		{"codepoint-equal((), '')", ""},
		{"math:exp(())", ""},
		{"upper-case(())", "xs:string |"},
		{"concat((), 'a')", "xs:string a|"},
		{"count(node-name(()))", "xs:integer 0|"},
		{"format-date(xs:date('2006-03-01'), '[MNn]', 'en', (), ())", "xs:string March|"},
	}
	specCheck(t, true, both)
	specCheck(t, false, both)
	specCheck(t, true, []specCase{
		{"translate('abc', (), 'x')", "xs:string abc|"},
		{"tokenize('a b', (), '')", "!FORX0003"},
		{"substring('abc', ())", "xs:string |"},
	})
	specCheck(t, false, []specCase{
		{"translate('abc', (), 'x')", "!XPTY0004"},
		{"substring('abc', ())", "!XPTY0004"},
	})
}

// TestTranslateTableMatchesSearch compares the table fn:translate fills for a
// long string with the definition (F&O 3.1 §5.4.9).
func TestTranslateTableMatchesSearch(t *testing.T) {
	all := make([]byte, 0, 256)
	for i := 0; i < 256; i++ {
		all = append(all, byte(i&0x7F))
	}
	for _, m := range [][2]string{{"", ""}, {"abc", ""}, {"abc", "x"}, {"aba", "xyz"}, {"ab", "xyz"}, {"ab", "ba"}, {string(all[:128]), "q"}, {"\x00\x7f", "\x7f\x00"}} {
		want := make([]byte, 0, len(all))
		for _, ch := range all {
			switch i := strings.IndexByte(m[0], ch); {
			case i < 0:
				want = append(want, ch)
			case i < len(m[1]):
				want = append(want, m[1][i])
			}
		}
		if got := translateASCII(string(all), m[0], m[1]); got != string(want) {
			t.Errorf("translate(…, %q, %q) = %q, want %q", m[0], m[1], got, want)
		}
	}
}
