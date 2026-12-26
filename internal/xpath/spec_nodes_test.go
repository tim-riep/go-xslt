package xpath

import "testing"

// TestNodeFunctionTable is F&O 3.1 §2 and §13: functions of nodes, on every kind of node
// and on a context item that is none (XPTY0004).
func TestNodeFunctionTable(t *testing.T) {
	specCheck(t, false, []specCase{
		{"node-name(a[2]/comment())", ""},
		{"node-name(/)", ""},
		{"name(a[2]/processing-instruction())", "xs:string pi|"},
		{"local-name(a[2]/processing-instruction())", "xs:string pi|"},
		{"namespace-uri(*[3])", "xs:anyURI urn:p|"},
		{"namespace-uri(a[1])", "xs:anyURI |"},
		{"namespace-uri(a[1]/text())", "xs:anyURI |"},
		{"node-name(namespace::p)", "xs:QName p|"},
		{"1 ! base-uri()", "!XPTY0004"},
		{"1 ! nilled()", "!XPTY0004"},
		{"1 ! data()", "xs:integer 1|"},
		{"1 ! lang('en')", "!XPTY0004"},
		{"1 ! name()", "!XPTY0004"},
		{"1 ! root()", "!XPTY0004"},
		{"1 ! path()", "!XPTY0004"},
		{"1 ! has-children()", "!XPTY0004"},
		{"1 ! generate-id()", "!XPTY0004"},
		{"1 ! id('a')", "!XPTY0004"},
		{"1 ! /a", "!XPTY0020"},
		{"lang('en')", "xs:boolean true|"},
		{"lang('EN', a[1])", "xs:boolean true|"},
		{"lang('en-GB')", "xs:boolean false|"},
		{"nilled(a[1])", "xs:boolean false|"},
		{"nilled(a[1]/@k)", ""},
		{"a[1]/@k/path()", "xs:string /Q{}r[1]/Q{}a[1]/@k|"},
		{"a[2]/node()/path()", "xs:string /Q{}r[1]/Q{}a[2]/text()[1]|xs:string /Q{}r[1]/Q{}a[2]/comment()[1]|xs:string /Q{}r[1]/Q{}a[2]/processing-instruction(pi)[1]|"},
		{"path(namespace::p)", "xs:string /Q{}r[1]/namespace::p|"},
		{"path(a[1])", "xs:string /Q{}r[1]/Q{}a[1]|"},
		{"Q{urn:p}b/path()", "xs:string /Q{}r[1]/Q{urn:p}b[1]|"},
		{"/path()", "xs:string /|"},
		{"parse-xml-fragment('<a/>x')/a/path()", "xs:string /Q{}a[1]|"},
		{"parse-xml('<a><b/></a>')/a/path(b)", "xs:string /Q{}a[1]/Q{}b[1]|"},
		{"has-children(/)", "xs:boolean true|"},
		{"has-children(a[1]/@k)", "xs:boolean false|"},
	})
}
