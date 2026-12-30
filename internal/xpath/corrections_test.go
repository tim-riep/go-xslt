package xpath

import (
	"math"
	"math/big"
	"math/rand"
	"strconv"
	"testing"
)

// TestCastCorrections: F&O 3.1 §19.
func TestCastCorrections(t *testing.T) {
	tyCheck(t, []tyCase{
		// §19.3.4: every value that casts to xs:string casts to the types derived from it.
		{`12 cast as xs:token`, "12"},
		{`true() cast as xs:NMTOKEN`, "true"},
		{`1.5e0 cast as xs:Name`, "!FORG0001"},
		{`xs:date('2000-01-01') cast as xs:normalizedString`, "2000-01-01"},
		// §19.3.6: a list type takes strings and untyped values only.
		{`xs:NMTOKENS('a b')[2]`, "b"},
		{`xs:NMTOKENS(12)`, "!XPTY0004"},
		// §19.3.5: no member type of the union takes the value.
		{`xs:numeric('x')`, "!FORG0001"},
		{`xs:numeric(xs:date('2000-01-01'))`, "!FORG0001"},
		{`xs:numeric('1') instance of xs:double`, "true"},
		// Atomization (XPath 3.1 §2.4.2): an array gives its members, a map or a function none.
		{`xs:integer([12])`, "12"},
		{`count(xs:integer([]))`, "0"},
		{`xs:integer([1, 2])`, "!XPTY0004"},
		{`xs:integer(map{})`, "!FOTY0013"},
		{`string-length(abs#1)`, "!FOTY0013"},
		{`xs:string(map{})`, "!FOTY0013"},
		// Binary types: white space around the value only.
		{`xs:hexBinary(' 0b ')`, "0B"},
		{`xs:hexBinary('0 b')`, "!FORG0001"},
		{`xs:QName('a b')`, "!FORG0001"},
		{`xs:QName(12)`, "!XPTY0004"},
	})
}

// TestArithmeticCorrections: F&O 3.1 §8.4, §9.6, XPath 3.1 §3.5.
func TestArithmeticCorrections(t *testing.T) {
	tyCheck(t, []tyCase{
		{`count('' mod ())`, "0"},
		{`'' mod 1`, "!XPTY0004"},
		{`xs:dayTimeDuration('P1D') * xs:double('NaN')`, "!FOCA0005"},
		{`xs:dayTimeDuration('P1D') * 1e30`, "!FODT0002"},
		{`xs:yearMonthDuration('P1Y') * 1e30`, "!FODT0002"},
		{`xs:yearMonthDuration('P1Y') div 0`, "!FODT0002"},
		{`string(-1 div 3 * 0)`, "0"},
		{`string(round(-0.1))`, "0"},
	})
}

// TestTypeAndNameErrors: what F&O 3.1 §19.1 and XPath 3.1 §2.3 say is an error,
// with its code.
func TestTypeAndNameErrors(t *testing.T) {
	tyCheck(t, []tyCase{
		// Only strings, untyped values and numbers cast to xs:boolean, whatever
		// the lexical form of the others.
		{`xs:boolean(xs:anyURI('true'))`, "!XPTY0004"},
		{`xs:base64Binary('true') cast as xs:boolean`, "!XPTY0004"},
		{`xs:anyURI('1') castable as xs:boolean`, "false"},
		{`xs:boolean(xs:untypedAtomic(' true '))`, "true"},
		// The key of an array lookup is an xs:integer.
		{`['a', 'b']?('1')`, "!XPTY0004"},
		{`['a', 'b']?(true())`, "!XPTY0004"},
		{`['a', 'b']?first`, "!XPTY0004"},
		{`['a', 'b']?(xs:untypedAtomic('2'))`, "b"},
		{`['a', 'b']?3`, "!FOAY0001"},
		// Functions of the context item.
		{`1 ! path()`, "!XPTY0004"},
		{`1 ! document-uri()`, "!XPTY0004"},
		{`1 ! generate-id()`, "!XPTY0004"},
		{`1 ! has-children()`, "!XPTY0004"},
		{`xs:error('a')`, "!FORG0001"},
		{`xs:NOTATION('a')`, "!XPST0017"},
		{`xs:anyAtomicType('a')`, "!XPST0017"},
		{`xs:duration('P999999999999999999999Y')`, "!FODT0002"},
		{`xs:double('INF') idiv 0`, "!FOAR0001"},
		{`item()`, "!XPST0003"},
		{`switch(1)`, "!XPST0003"},
		{`node#0`, "!XPST0003"},
		{`1 instance of document()`, "!XPST0003"},
		{`1 cast as element()`, "!XPST0003"},
		{`1 castable as map(*)`, "!XPST0003"},
		{`1 cast as xs:integer()?`, "!XPST0003"},
		{`1 cast as xs:none`, "!XPST0051"},
		{`Q{http://www.w3.org/2005/xpath-functions/math pi()`, "!XPST0003"},
		{`Q{{u}pi()`, "!XPST0003"},
		{`Q{urn:u}pi()`, "!XPST0017"},
	})
}

// TestPowMatchesExact compares pow for whole exponents with the exact product.
func TestPowMatchesExact(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 10000; i++ {
		x := r.Float64() * 20
		if i%2 == 0 {
			x = float64(r.Intn(2000)) / 100
		}
		n := 1 + r.Intn(40)
		e, p := new(big.Rat).SetInt64(1), new(big.Rat).SetFloat64(x)
		for k := 0; k < n; k++ {
			e.Mul(e, p)
		}
		want, _ := e.Float64()
		if got := pow(x, float64(n)); got != want {
			t.Fatalf("pow(%v, %d) = %v, want %v", x, n, got, want)
		}
		if e.Sign() == 0 {
			continue
		}
		want, _ = e.Inv(e).Float64()
		if got := pow(x, float64(-n)); got != want {
			t.Fatalf("pow(%v, -%d) = %v, want %v", x, n, got, want)
		}
	}
	for n := -323; n <= 308; n++ {
		x, _ := new(big.Rat).SetString("1e" + strconv.Itoa(n))
		f, _ := x.Float64()
		if n >= -307 && log10(f) != float64(n) {
			t.Errorf("log10(1e%d) = %v", n, log10(f))
		}
		if got := pow(10, float64(n)); got != f {
			t.Errorf("pow(10, %d) = %v, want %v", n, got, f)
		}
	}
	for i := 0; i < 20000; i++ {
		x := math.Exp(r.Float64()*1400 - 700)
		if g, w := log10(x), math.Log10(x); math.Abs(g-w) > 4e-16*math.Abs(w)+1e-17 {
			t.Fatalf("log10(%v) = %v, math.Log10 %v", x, g, w)
		}
	}
}

// Regular expressions, averages, serialization: found by comparing with a second processor.
func TestFunctionCorrections(t *testing.T) {
	tyCheck(t, []tyCase{
		// F&O 3.1 §5.6.4: N is the number all the digits form.
		{`replace('ab', '(a)', '[$01]')`, "[a]b"},
		{`replace('ab', '(a)', '[$00]')`, "[a]b"},
		{`replace('ab', '(a)(b)', '$002$001')`, "ba"},
		// XSD 1.1 Part 2 §G.4.2.1: behind an escape a hyphen is a hyphen.
		{`replace('a!b (1)#-.', '[^\w\s-.]', '')`, "ab 1-."},
		{`matches('0', '^[\s-=B]$')`, "false"},
		{`matches('x', '[\s-\p{L}]')`, "true"},
		// §14.4.2, §8.4.4: rounded like fn:round.
		{`avg((xs:yearMonthDuration('-P3M'), xs:yearMonthDuration('P0M')))`, "-P1M"},
		{`avg((xs:yearMonthDuration('P3M'), xs:yearMonthDuration('P0M')))`, "P2M"},
		// §14.7.1: a string has no encoding any more.
		{`string(parse-xml('<?xml version="1.0" encoding="ISO-8859-1"?><a>é</a>'))`, "é"},
		{`string(parse-xml('<?xml version="1.0" encoding="UTF-16"?><a>é</a>'))`, "é"},
		{`string(parse-xml-fragment('<?xml encoding="utf-16"?><a>é</a>b'))`, "éb"},
		{`parse-xml-fragment('<?xmlfoo ?><a/>')/processing-instruction()/name()`, "xmlfoo"},
		{`string(parse-xml-fragment('<a><![CDATA[<!DOCTYPE]]></a>'))`, "<!DOCTYPE"},
		{`parse-xml-fragment('<!DOCTYPE a><a/>')`, "!FODC0006"},
		{`parse-xml-fragment('<?xml version="1.0" encoding="utf-8" foo?><a/>')`, "!FODC0006"},
		// Serialization 3.1 §7.4.6: one DOCTYPE, before the first element.
		{`serialize((parse-xml('<html/>'), parse-xml('<html/>')), map{'method':'html'})`, "<!DOCTYPE html><html></html><html></html>"},
		{`serialize(('a', parse-xml('<html/>')), map{'method':'html'})`, "a<html></html>"},
		// §5.1.4, §7.4.3: nothing is added below xml:space="preserve" or in a formatted element.
		{`serialize(parse-xml('<b xml:space="preserve"><c/><d/></b>')/*, map{'indent':true()})`, `<b xml:space="preserve"><c/><d/></b>`},
		{`serialize(parse-xml('<pre><p/><p/></pre>')/*, map{'indent':true(), 'method':'html', 'html-version':4})`, `<pre><p></p><p></p></pre>`},
		{`serialize(parse-xml('<A><p/></A>')/*, map{'indent':true(), 'method':'html', 'html-version':4, 'suppress-indentation':xs:QName('a')})`, `<A><p></p></A>`},
		// §11: what a character map puts in is written as it is.
		{`serialize('b', map{'encoding':'us-ascii', 'use-character-maps':map{'b':'é'}})`, "!SERE0008"},
		// §7.3.
		{`serialize(parse-xml('<a>&#x85;</a>'), map{'method':'html', 'html-version':4})`, "!SERE0014"},
		{`serialize(parse-xml('<a xmlns="http://www.w3.org/1999/xhtml"><source/><frame/></a>')/*, map{'method':'xhtml', 'html-version':5, 'omit-xml-declaration':true()})`,
			`<a xmlns="http://www.w3.org/1999/xhtml"><source /><frame></frame></a>`},
		// Nesting is limited, not the stack.
		{`serialize(fold-left(1 to 20000, [], function($a, $i) {[$a]}), map{'method':'json'})`, "!XPDY0130"},
		{`serialize(fold-left(1 to 20000, [], function($a, $i) {[$a]}), map{'method':'adaptive'})`, "!XPDY0130"},
		{`string-length(serialize((1 to 30000) ! string(.)))`, "168893"},
	})
}
