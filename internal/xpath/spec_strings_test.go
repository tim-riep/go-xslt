package xpath

import "testing"

// TestCollationTable is F&O 3.1 §5.3: the collations and what fn:compare and
// fn:distinct-values do under them.
func TestCollationTable(t *testing.T) {
	specCheck(t, false, []specCase{
		{"default-collation()", "xs:string http://www.w3.org/2005/xpath-functions/collation/codepoint|"},
		{"compare('a','B','http://www.w3.org/2010/09/qt-fots-catalog/collation/caseblind')", "xs:integer -1|"},
		{"compare('a','B','http://www.w3.org/2013/collation/UCA?fallback=maybe')", "!FOCH0002"},
		{"compare('a','B','http://www.w3.org/2013/collation/UCA?lang=de;reorder=digit;fallback=no')", "!FOCH0002"},
		{"compare('a','B','http://www.w3.org/2013/collation/UCA?version=6.0')", "xs:integer -1|"},
		{"compare('a','B','http://www.w3.org/2013/collation/UCA?version=abc;fallback=no')", "!FOCH0002"},
		{"compare('a','B','http://www.w3.org/2013/collation/UCA?version=123;fallback=no')", "!FOCH0002"},
		{"compare('a-b','ab','http://www.w3.org/2013/collation/UCA?alternate=shifted;strength=quaternary')", "xs:integer -1|"},
		{"compare('a-b','a-','http://www.w3.org/2013/collation/UCA?alternate=shifted;strength=quaternary')", "xs:integer 1|"},
		{"compare('ab-','ab--','http://www.w3.org/2013/collation/UCA?alternate=shifted;strength=quaternary')", "xs:integer -1|"},
		{"compare('ab--','ab-','http://www.w3.org/2013/collation/UCA?alternate=shifted;strength=quaternary')", "xs:integer 1|"},
		{"distinct-values(('a','A','b',1,xs:untypedAtomic('B'),1.0),'http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive')", "xs:string a|xs:string b|xs:integer 1|"},
		{"distinct-values((xs:QName('a'),xs:QName('a'),xs:gDay('---01'),xs:gDay('---01'),true(),true()),'http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive')", "xs:QName a|xs:gDay ---01|xs:boolean true|"},
	})
}
