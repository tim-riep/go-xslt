package engine_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

// A call that waits for the network ends with its context, not with the time limit of
// the retrieval: the server cancels it and answers no more.
func TestCancelledWhileRetrieving(t *testing.T) {
	var cancel context.CancelFunc
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	}))
	defer srv.Close()
	sec := engine.Security{AllowNetwork: true}
	main := func(body string) string {
		return sheet(`<xsl:template name="xsl:initial-template">` + body + `</xsl:template>`)
	}
	const xs = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">`
	diags := map[string]func(context.Context) []engine.Diagnostic{
		"doc": func(c context.Context) []engine.Diagnostic {
			return engine.TransformContext(c, engine.Request{Stylesheet: main(`<xsl:value-of select="doc('` + srv.URL + `/a.xml')"/>`), Security: sec}).Diagnostics
		},
		"doc-available": func(c context.Context) []engine.Diagnostic {
			return engine.TransformContext(c, engine.Request{Stylesheet: main(`<xsl:value-of select="doc-available('` + srv.URL + `/a.xml')"/>`), Security: sec}).Diagnostics
		},
		"xsl:include": func(c context.Context) []engine.Diagnostic {
			_, d := engine.CompileContext(c, engine.Request{Stylesheet: sheet(`<xsl:include href="` + srv.URL + `/a.xsl"/>`), Security: sec})
			return d
		},
		"XPath": func(c context.Context) []engine.Diagnostic {
			return engine.EvalXPathContext(c, engine.XPathRequest{Expression: `unparsed-text('` + srv.URL + `/a.txt')`, Security: sec}).Diagnostics
		},
		"xs:include": func(c context.Context) []engine.Diagnostic {
			_, d := engine.CompileSchemaContext(c, engine.ValidateRequest{Schemas: []string{xs + `<xs:include schemaLocation="` + srv.URL + `/a.xsd"/></xs:schema>`}, Security: sec})
			return d
		},
		"Validate": func(c context.Context) []engine.Diagnostic {
			return engine.ValidateContext(c, engine.ValidateRequest{Instance: "<a/>", Schemas: []string{xs + `<xs:include schemaLocation="` + srv.URL + `/a.xsd"/></xs:schema>`}, Security: sec}).Diagnostics
		},
		"schemaLocation": func(c context.Context) []engine.Diagnostic {
			return engine.ValidateContext(c, engine.ValidateRequest{Instance: `<a xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:noNamespaceSchemaLocation="` + srv.URL + `/a.xsd"/>`, Schemas: []string{xs + `</xs:schema>`}, Security: sec}).Diagnostics
		},
	}
	for name, run := range diags {
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		d := run(ctx)
		cancel()
		if len(d) == 0 || !strings.Contains(d[0].Message, "canceled") {
			t.Errorf("%s: %v", name, d)
		}
	}
}
