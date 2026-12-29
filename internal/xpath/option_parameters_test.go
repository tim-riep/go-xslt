package xpath

import "testing"

// TestOptionParameterErrors checks the values of option maps (F&O 3.1 §1.5: the
// function conversion rules, XPTY0004 for a value of another type), the domains of
// serialization parameters (Serialization 3.1 §3, SEPM0016; §5.1.8, SEPM0010), what
// a fallback function of parse-json returns (§17.5.1: one xs:string) and the width
// modifier of a date picture, which stands after the last comma (§9.8.4.1, FOFD1340).
func TestOptionParameterErrors(t *testing.T) {
	specCheck(t, false, []specCase{
		{`json-to-xml('{"a":1}', map{'duplicates':1})`, "!XPTY0004"},
		{`parse-json('1', map{'duplicates':()})`, "!XPTY0004"},
		{`map:merge(map{1:2}, map{'duplicates':1})`, "!XPTY0004"},
		{`map:merge(map{1:2}, map{'duplicates':('use-any','use-last')})`, "!XPTY0004"},
		{`map:merge((map{1:2}, map{1:3}), map{'duplicates':xs:untypedAtomic('use-last')})?1`, "xs:integer 3|"},
		{`parse-json('1', map{'fallback':()})`, "!XPTY0004"},
		{`parse-json('1', map{'fallback':(string#1, string#1)})`, "!XPTY0004"},
		{`parse-json('"\u0001"', map{'fallback':map{'\u0001':'x'}})`, "xs:string x|"},
		{`parse-json('"\u0001"', map{'fallback':string#1, 'escape':xs:untypedAtomic('false')})`, `xs:string \u0001|`},
		{`parse-json('1', map{'fallback':string#1, 'escape':true()})`, "!FOJS0005"},
		{`parse-json('"\u0001"', map{'fallback':function($s){1}})`, "!XPTY0004"},
		{`parse-json('"a"', map{'fallback':function($s){1}})`, "xs:string a|"},
		{`parse-json('{"a":1,"a":2}', map{'duplicates':1})`, "!XPTY0004"},
		{`parse-json('{"a":true}', map{'liberal':xs:untypedAtomic('true')})?a`, "xs:boolean true|"},
		{"serialize(/r, map{'json-node-output-method':'json'})", "!SEPM0016"},
		{"serialize(/r, map{'method':QName('urn:x','p:foo')}) instance of xs:string", "xs:boolean true|"},
		{"serialize(/r, map{'undeclare-prefixes':true(),'method':'text'})", "xs:string xyt|"},
		{"serialize(/r, map{'undeclare-prefixes':true(),'method':'xhtml'})", "!SEPM0010"},
		{"serialize(/r/a, map{'indent':xs:untypedAtomic('true')})", `xs:string <a xmlns:p="urn:p" k="1">x</a><a xmlns:p="urn:p" k="2">y<!--c--><?pi d?></a>|`},
		{"serialize(/r/a, map{'method':'foo'})", "!SEPM0016"},
		{"serialize(/r/a, map{'method':xs:QName('foo')})", "!SEPM0016"},
		{"serialize(/r/a[1], map{'undeclare-prefixes':true(),'version':'1.1'})", `xs:string <a xmlns:p="urn:p" k="1">x</a>|`},
		{"serialize(/r/a[1], map{'undeclare-prefixes':true()})", "!SEPM0010"},
		{"serialize(/r, map{'json-node-output-method':'foo'})", "!SEPM0016"},
		{"serialize(/r, map{'json-node-output-method':'html'}) instance of xs:string", "xs:boolean true|"},
		{`parse-json('{"a":true}', map{'liberal':xs:untypedAtomic('maybe')})`, "!FORG0001"},
		{`parse-json('"\u0001"', map{'fallback':function($s){'a','b'}})`, "!XPTY0004"},
		{`parse-json('"\u0001"', map{'fallback':function($s){()}})`, "!XPTY0004"},
		{`parse-json('"\u0001"', map{'fallback':function($s){abs#1}})`, "!FOTY0013"},
		{`parse-json('"\u0001"', map{'fallback':function($s){xs:untypedAtomic($s)}})`, `xs:string \u0001|`},
		{`parse-json('"\u0001"', map{'fallback':function($s){xs:NCName('a')}})`, "xs:string a|"},
		{"format-date(xs:date('2024-01-02'), '[M,x]')", "!FOFD1340"},
		{"format-date(xs:date('2024-01-02'), '[MNn,]')", "!FOFD1340"},
		{"format-date(xs:date('2024-01-02'), '[Y9,999,*]')", "xs:string 2,024|"},
		{"format-date(xs:date('2024-01-02'), '[Y9,999,1-]')", "!FOFD1340"},
	})
}
