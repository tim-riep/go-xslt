package xpath

import "testing"

// TestAggregateTable is F&O 3.1 §14.4: count, avg, max, min and sum over every type
// they take and the ones they refuse.
func TestAggregateTable(t *testing.T) {
	specCheck(t, false, []specCase{
		{"sum((xs:yearMonthDuration('P768614336404564650Y'), xs:yearMonthDuration('P768614336404564650Y')))", "!FODT0002"},
		{"sum((xs:dayTimeDuration('P1D'), xs:yearMonthDuration('P1Y')))", "!FORG0006"},
		{"avg((xs:dayTimeDuration('P1D'), xs:dayTimeDuration('P2D')))", "xs:dayTimeDuration P1DT12H|"},
		{"avg((xs:yearMonthDuration('P1Y'), xs:yearMonthDuration('P2Y')))", "xs:yearMonthDuration P1Y6M|"},
		{"avg((xs:yearMonthDuration('P1Y'), 1))", "!FORG0006"},
		{"max((xs:QName('a'), xs:QName('b')))", "!FORG0006"},
		{"max((1, 'a'))", "!FORG0006"},
		{"max((xs:date('2024-01-01'), 1))", "!FORG0006"},
		{"max((xs:date('2024-01-01'), xs:date('2025-01-01')))", "xs:date 2025-01-01|"},
		{"min((xs:dayTimeDuration('P1D'), xs:dayTimeDuration('P2D')))", "xs:dayTimeDuration P1D|"},
		{"max((true(), false()))", "xs:boolean true|"},
		{"max((xs:anyURI('a'), 'b'))", "xs:string b|"},
		{"max(('a', 'B'), 'http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive')", "xs:string B|"},
		{"max(('a', 'B'), 'urn:none')", "!FOCH0002"},
		{"max((1, xs:double('NaN'), 2))", "xs:double NaN|"},
		{"max((xs:float(1.5), 1))", "xs:float 1.5|"},
		{"min((1.5, 1))", "xs:integer 1|"},
		{"min((xs:hexBinary('00'), xs:hexBinary('01')))", "xs:hexBinary 00|"},
		{"max((xs:gYear('2000'), xs:gYear('2001')))", "!FORG0006"},
		{"max(xs:duration('P1Y'))", "!FORG0006"},
		{"max(map{})", "!FOTY0013"},
		{"avg((xs:date('2024-01-01')))", "!FORG0006"},
		{"avg((1.5, 2))", "xs:decimal 1.75|"},
		{"avg((xs:float(1), 2))", "xs:float 1.5|"},
		{"avg(())", ""},
		{"sum(('a'))", "!FORG0006"},
		{"sum((true()))", "!FORG0006"},
		{"sum((), 'x')", "xs:string x|"},
		{"sum((), ())", ""},
		{"sum((1, xs:untypedAtomic('2')))", "xs:double 3|"},
		{"sum((1, xs:untypedAtomic('z')))", "!FORG0001"},
		{"sum(a/@k)", "xs:double 3|"},
		{"max(a/@k)", "xs:double 2|"},
		{"max(a)", "!FORG0001"},
	})
}

// TestSequenceTable is F&O 3.1 §14.1 to §14.3: positions, cardinality and
// deep-equal.
func TestSequenceTable(t *testing.T) {
	specCheck(t, false, []specCase{
		{"index-of((1,2), (1,2))", "!XPTY0004"},
		{"index-of((1, 'a', 1.0, xs:double('NaN')), 1)", "xs:integer 1|xs:integer 3|"},
		{"index-of(('a', 'A'), 'a', 'http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive')", "xs:integer 1|xs:integer 2|"},
		{"subsequence((1,2,3), xs:double('NaN'))", ""},
		{"subsequence((1,2,3), 2, xs:double('NaN'))", ""},
		{"subsequence((1,2,3), xs:double('-INF'), xs:double('INF'))", ""},
		{"subsequence((1,2,3), xs:double('-INF'))", "xs:integer 1|xs:integer 2|xs:integer 3|"},
		{"subsequence((1,2,3), 1.5, 1)", "xs:integer 2|"},
		{"insert-before((1,2), -5, 9)", "xs:integer 9|xs:integer 1|xs:integer 2|"},
		{"insert-before((1,2), 5, 9)", "xs:integer 1|xs:integer 2|xs:integer 9|"},
		{"remove((1,2), 0)", "xs:integer 1|xs:integer 2|"},
		{"exactly-one(())", "!FORG0005"},
		{"exactly-one((1,2))", "!FORG0005"},
		{"zero-or-one((1,2))", "!FORG0003"},
		{"one-or-more(())", "!FORG0004"},
		{"deep-equal((1,2), (1,2))", "xs:boolean true|"},
		{"deep-equal(map{1:2}, map{1:2.0})", "xs:boolean true|"},
		{"deep-equal(map{1:2}, map{2:2})", "xs:boolean false|"},
		{"deep-equal(map{1:2}, map{1:2,3:4})", "xs:boolean false|"},
		{"deep-equal(map{1:2}, [2])", "xs:boolean false|"},
		{"deep-equal([1,2], [1,2])", "xs:boolean true|"},
		{"deep-equal([1,2], [1,3])", "xs:boolean false|"},
		{"deep-equal([1,2], [1])", "xs:boolean false|"},
		{"deep-equal(abs#1, abs#1)", "!FOTY0015"},
		{"deep-equal(1, a[1])", "xs:boolean false|"},
		{"deep-equal(a[1], a[2])", "xs:boolean false|"},
		{"deep-equal(a[1], a[1])", "xs:boolean true|"},
		{"deep-equal(a[1]/@k, a[1])", "xs:boolean false|"},
		{"deep-equal(a[1]/@k, a[2]/@k)", "xs:boolean false|"},
		{`deep-equal(parse-xml('<a x="1"><b/>c</a>'), parse-xml('<a x="1"><!--n--><b/>c</a>'))`, "xs:boolean true|"},
		{`deep-equal(parse-xml('<a x="1"/>'), parse-xml('<a x="2"/>'))`, "xs:boolean false|"},
		{`deep-equal(parse-xml('<a x="1"/>'), parse-xml('<a y="1"/>'))`, "xs:boolean false|"},
		{`deep-equal(parse-xml('<a x="1"/>'), parse-xml('<a/>'))`, "xs:boolean false|"},
		{"deep-equal(parse-xml('<?p a?><a/>')/node()[1], parse-xml('<?p b?><a/>')/node()[1])", "xs:boolean false|"},
		{"deep-equal(parse-xml('<?p a?><a/>')/node()[1], parse-xml('<?p a?><a/>')/node()[1])", "xs:boolean true|"},
		{"deep-equal(parse-xml('<a><!--x--></a>')/a/node(), parse-xml('<a><!--x--></a>')/a/node())", "xs:boolean true|"},
		{"deep-equal(namespace::p, namespace::p)", "xs:boolean true|"},
		{"deep-equal('a', 'A', 'http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive')", "xs:boolean true|"},
	})
}
