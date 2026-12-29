package xsd

import (
	"fmt"
	"strings"
	"testing"
)

// TestAnyURIByVersion: under XSD 1.0 a value of xs:anyURI is a URI reference of
// RFC 2396 and 2732 once XLink §5.4 has escaped it (Datatypes 1.0 §3.2.17.1), in an
// instance as in a schema; 1.1 takes every string (Datatypes 1.1 §3.3.17.2).
func TestAnyURIByVersion(t *testing.T) {
	valid := []string{"", "a", "http://a/b?c=d#e", "http://a b/é", "?", "#", "a#", "//h/x", "a/b:c", "a?b:c", "a:b", "x:/",
		"urn:x:y", "mailto:[a]", "%41", "{a}|^`", "http://[::1]/x", "http://u@[2001:db8::7]:80", "http://a?[b]", "a#[b]",
		"http://h:p/", "file:///a"}
	invalid := []string{"%", "a%zz", "a%4", `a\b`, ":", ":a", "1:a", "é:b", "%41:b", "m+:", "file:", "a:#b", "a##b",
		"a#b#c", "[a]", "a[b]c", "http://a/[b]", "http://[", "http://[::1", "http://[]/", "http://[::1]a/", "http://[g]/"}
	body := `<xs:simpleType name="u"><xs:union memberTypes="xs:integer xs:anyURI"/></xs:simpleType>
<xs:simpleType name="l"><xs:list itemType="xs:anyURI"/></xs:simpleType>
<xs:element name="r"><xs:complexType><xs:sequence>
<xs:element name="e" type="xs:anyURI"/><xs:element name="u" type="u"/><xs:element name="l" type="l"/>
</xs:sequence><xs:attribute name="a" type="xs:anyURI"/></xs:complexType></xs:element>`
	for _, ver := range []Version{Version10, Version11} {
		s, err := Compile([]string{`<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema">` + body + `</xs:schema>`}, "", ver)
		if err != nil {
			t.Fatal(err)
		}
		try := func(v string, want bool) {
			t.Helper()
			v = strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;").Replace(v)
			for k, form := range []string{`<r a="x"><e>%s</e><u>1</u><l>x</l></r>`, `<r a="x"><e>x</e><u>%s</u><l>x</l></r>`,
				`<r a="x"><e>x</e><u>1</u><l>x %s y</l></r>`, `<r a="%s"><e>x</e><u>1</u><l>x</l></r>`} {
				if k == 2 && strings.Contains(v, " ") {
					continue
				}
				if res, err := s.Validate(fmt.Sprintf(form, v)); err != nil || res.Valid != want {
					t.Errorf("version %v, form %d, %q: %v, want valid %v", ver, k, v, err, want)
				}
			}
		}
		for _, v := range valid {
			try(v, true)
		}
		for _, v := range invalid {
			try(v, ver == Version11)
		}
	}
}
