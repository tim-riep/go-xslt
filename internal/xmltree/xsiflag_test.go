package xmltree

import (
	"strings"
	"testing"
)

// TestParsedDocumentFlagsNoXSIBinding checks the parser's answer to "is
// anything in this document in the xsi namespace?": set only when no
// declaration anywhere binds it, by whatever route the binding takes.
func TestParsedDocumentFlagsNoXSIBinding(t *testing.T) {
	cases := []struct {
		name, src string
		noXSI     bool
	}{
		{"none", `<a><b c="1"/></a>`, true},
		{"other namespaces", `<a xmlns="urn:x" xmlns:p="urn:y"><p:b/></a>`, true},
		{"xsi-looking prefix bound elsewhere", `<a xmlns:xsi="urn:not-xsi"><b xsi:type="x"/></a>`, true},
		{"on the root", `<a xmlns:xsi="` + XSINS + `"/>`, false},
		{"deep", `<a><b><c xmlns:xsi="` + XSINS + `" xsi:schemaLocation="urn:x x.xsd"/></b></a>`, false},
		{"default namespace", `<a><b xmlns="` + XSINS + `"/></a>`, false},
		{"entity in the value", `<!DOCTYPE a [<!ENTITY u "` + XSINS + `">]><a><b xmlns:xsi="&u;"/></a>`, false},
		{"DTD-defaulted declaration", `<!DOCTYPE a [<!ATTLIST b xmlns:xsi CDATA "` + XSINS + `">]><a><b/></a>`, false},
	}
	for _, c := range cases {
		doc, err := ParseLenient11(c.src)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := doc.BindsNoXSI(); got != c.noXSI {
			t.Errorf("%s: BindsNoXSI = %v, want %v", c.name, got, c.noXSI)
		}
		if RootElement(doc).BindsNoXSI() {
			t.Errorf("%s: the flag is on the root element", c.name)
		}
	}
	// The streaming reader does not decide: its document says nothing.
	r, err := NewStreamReader(strings.NewReader(`<a><b/></a>`))
	if err != nil {
		t.Fatal(err)
	}
	for {
		ev, err := r.Advance()
		if err != nil {
			t.Fatal(err)
		}
		if ev.Kind == StreamEOF {
			break
		}
	}
	if r.Doc().BindsNoXSI() {
		t.Error("a streamed document claims to bind no xsi namespace")
	}
}
