package xmltree

import "testing"

// Prefixes in the output: an element without one keeps none though another
// prefix has its namespace; and under undeclare-prefixes of XML 1.1 a prefix that
// is not in scope for an element is undeclared (Serialization 3.1 §5.1.8).
func TestPrefixesInOutput(t *testing.T) {
	const ns = "http://default.com/"
	doc := &Node{Kind: KindDocument}
	out := NewElement(Name{Local: "out", Space: ns})
	inner := NewElement(Name{Local: "inner", Space: ns})
	inner.AddNS(&Node{Kind: KindNamespace, NameRef: &Name{Local: "p"}, Value: ns})
	inner.SetAttr(Name{Local: "a", Space: ns, Prefix: "p"}, "1")
	apart := NewElement(Name{Local: "apart", Space: ns})
	apart.SetNSBarrier(true)
	inner.Append(apart)
	out.Append(inner)
	doc.Append(out)
	AssignOrder(doc)
	for _, c := range []struct {
		o    SerializeOptions
		want string
	}{
		{SerializeOptions{Method: "xml", OmitXMLDeclaration: true}, `<out xmlns="http://default.com/"><inner xmlns:p="http://default.com/" p:a="1"><apart/></inner></out>`},
		{SerializeOptions{Method: "xml", OmitXMLDeclaration: true, XMLVersion: "1.1"}, `<out xmlns="http://default.com/"><inner xmlns:p="http://default.com/" p:a="1"><apart/></inner></out>`},
		{SerializeOptions{Method: "xml", OmitXMLDeclaration: true, XMLVersion: "1.1", UndeclarePrefixes: true}, `<out xmlns="http://default.com/"><inner xmlns:p="http://default.com/" p:a="1"><apart xmlns:p=""/></inner></out>`},
		{SerializeOptions{Method: "xml", OmitXMLDeclaration: true, UndeclarePrefixes: true}, `<out xmlns="http://default.com/"><inner xmlns:p="http://default.com/" p:a="1"><apart/></inner></out>`},
	} {
		if got := Serialize(doc, c.o); got != c.want {
			t.Errorf("%+v:\n got  %s\n want %s", c.o, got, c.want)
		}
	}
}

// The head element of the xhtml method in no namespace is an HTML element
// under HTML 5 only (Serialization 3.1 §6, §6.1.14).
func TestContentTypeMetaOfXHTML(t *testing.T) {
	const meta = `<meta http-equiv="Content-Type" content="text/html; charset=UTF-8" />`
	for _, c := range []struct{ ns, version, want string }{
		{"", "5.0", "<!DOCTYPE html><html><head>" + meta + "</head></html>"},
		{"", "", "<html><head></head></html>"},
		{"", "4.0", "<html><head></head></html>"},
		{"http://www.w3.org/1999/xhtml", "", `<html xmlns="http://www.w3.org/1999/xhtml"><head>` + meta + "</head></html>"},
		{"urn:x", "5.0", `<html xmlns="urn:x"><head></head></html>`},
	} {
		doc := &Node{Kind: KindDocument}
		html, head := NewElement(Name{Local: "html", Space: c.ns}), NewElement(Name{Local: "head", Space: c.ns})
		html.Append(head)
		doc.Append(html)
		AssignOrder(doc)
		o := SerializeOptions{Method: "xhtml", OmitXMLDeclaration: true, HTMLVersion: c.version, IncludeContentType: true}
		if got := Serialize(doc, o); got != c.want {
			t.Errorf("namespace %q, html-version %q:\n got  %s\n want %s", c.ns, c.version, got, c.want)
		}
	}
}

// Every Content-Type meta element a head already has gives way to the one of the
// serializer, which comes first (Serialization 3.1 §7.4.13); without
// include-content-type it stays.
func TestContentTypeMetaIsReplaced(t *testing.T) {
	doc, err := Parse(`<html><head><title/><meta http-equiv=" content-TYPE " content="old" media-type="x"/><meta name="a"/><meta http-equiv="Content-Type"/></head><body><meta http-equiv="Content-Type"/></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	const body = `</head><body><meta http-equiv="Content-Type"></body></html>`
	for with, want := range map[bool]string{
		true:  `<html><head><meta http-equiv="Content-Type" content="text/html; charset=UTF-8"><title></title><meta name="a">` + body,
		false: `<html><head><title></title><meta http-equiv=" content-TYPE " content="old" media-type="x"><meta name="a"><meta http-equiv="Content-Type">` + body,
	} {
		if got := Serialize(doc, SerializeOptions{Method: "html", IncludeContentType: with, HTMLVersion: "4.0"}); got != want {
			t.Errorf("include-content-type %v:\n got  %s\n want %s", with, got, want)
		}
	}
}
