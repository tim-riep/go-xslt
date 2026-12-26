package engine

import (
	"strings"
	"testing"
)

func TestXPathVariables(t *testing.T) {
	// A variable is found by its expanded name (XPath 3.1 §2.1.1), whichever
	// way the request and the expression write it.
	req := XPathRequest{Namespaces: map[string]string{"p": "urn:p", "q": "urn:p", "r": "urn:r"},
		Variables:     map[string]string{"p:n": "a", "s": "b", "Q{urn:p}t": "c", "Q{}u": "d", "none:v": "e"},
		VariableExprs: map[string]string{"r:n": "1 + 1", "s": "'by expression'"}}
	for expr, want := range map[string]string{
		"$p:n": "a", "$q:n": "a", "$Q{urn:p}n": "a", "$q:t": "c", "$u": "d", "$Q{}u": "d", "$r:n": "2", "$s": "by expression",
	} {
		req.Expression = expr
		checkXPath(t, req, want, "")
	}
	for expr, code := range map[string]string{"$n": "XPST0008", "$p:s": "XPST0008", "$r:t": "XPST0008", "$v": "XPST0008", "$none:v": "XPST0081", "if (true()) then 1 else $n": "XPST0008"} {
		req.Expression = expr
		checkXPath(t, req, "", code)
	}
	for expr, code := range map[string]string{"1 +": "XPST0003", "xs:integer('x')": "FORG0001"} {
		req := XPathRequest{Expression: "$v", VariableExprs: map[string]string{"v": expr}}
		checkXPath(t, req, "", code)
		if d := EvalXPath(req).Diagnostics[0]; !strings.HasPrefix(d.Message, "variable $v: ") {
			t.Errorf("message %q does not name the variable", d.Message)
		}
	}
}
