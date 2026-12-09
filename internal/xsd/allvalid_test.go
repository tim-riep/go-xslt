package xsd

import (
	"strings"
	"testing"
)

// TestCollapseWhiteSpaceMatchesReference checks collapseWhiteSpace's fast
// loop (one comparison per byte, the C0 range looked at) against a plain
// implementation of the whiteSpace="collapse" rule over every byte class.
func TestCollapseWhiteSpaceMatchesReference(t *testing.T) {
	ref := func(s string) string {
		var b []byte
		pending := false
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				pending = len(b) > 0
				continue
			}
			if pending {
				b = append(b, ' ')
				pending = false
			}
			b = append(b, c)
		}
		return string(b)
	}
	cases := []string{"", " ", "a", " a", "a ", "a b", "a  b", "a\tb", "a\nb", "a\rb", "\ta",
		"a\t", "  a  b  ", "a\x00b", "a\x01b", "a\x1fb", "a\x7fb", "a\x80b", "a\xffb", "ab=c+/",
		"2024-01-05", " 2024-01-05", "12.5\n", "\v", "\f", "a\vb", "a\fb", "\u0085", " a"}
	for _, s := range cases {
		for _, pre := range []string{"", " ", "\n", "x"} {
			for _, post := range []string{"", " ", "\t", "y"} {
				v := pre + s + post
				if got, want := collapseWhiteSpace(v), ref(v); got != want {
					t.Errorf("collapseWhiteSpace(%q) = %q, want %q", v, got, want)
				}
			}
		}
	}
	// The whole byte range, each byte between two letters and alone.
	for c := 0; c < 256; c++ {
		for _, v := range []string{string(rune(c)), "a" + string([]byte{byte(c)}) + "b", string([]byte{byte(c), byte(c)})} {
			if got, want := collapseWhiteSpace(v), ref(v); got != want {
				t.Errorf("collapseWhiteSpace(%q) = %q, want %q", v, got, want)
			}
		}
	}
}

// TestAllValidMatchesCheck checks SimpleType.allValid: a type that carries
// it must accept every value through the general path too, and the types
// it is meant for carry it while a constrained one does not.
func TestAllValidMatchesCheck(t *testing.T) {
	const schema = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:t" xmlns:t="urn:t">
  <xs:simpleType name="plain"><xs:restriction base="xs:string"/></xs:simpleType>
  <xs:simpleType name="plain2"><xs:restriction base="t:plain"/></xs:simpleType>
  <xs:simpleType name="tok"><xs:restriction base="xs:token"/></xs:simpleType>
  <xs:simpleType name="norm"><xs:restriction base="xs:normalizedString"><xs:whiteSpace value="collapse"/></xs:restriction></xs:simpleType>
  <xs:simpleType name="bounded"><xs:restriction base="xs:string"><xs:maxLength value="3"/></xs:restriction></xs:simpleType>
  <xs:simpleType name="bounded2"><xs:restriction base="t:bounded"/></xs:simpleType>
  <xs:simpleType name="pat"><xs:restriction base="xs:token"><xs:pattern value="[a-z]+"/></xs:restriction></xs:simpleType>
  <xs:simpleType name="enum"><xs:restriction base="xs:string"><xs:enumeration value="a"/></xs:restriction></xs:simpleType>
  <xs:simpleType name="nmtok"><xs:restriction base="xs:NMTOKEN"/></xs:simpleType>
  <xs:simpleType name="lang"><xs:restriction base="xs:language"/></xs:simpleType>
  <xs:simpleType name="uri"><xs:restriction base="xs:anyURI"/></xs:simpleType>
  <xs:simpleType name="num"><xs:restriction base="xs:decimal"/></xs:simpleType>
  <xs:simpleType name="lst"><xs:list itemType="xs:string"/></xs:simpleType>
  <xs:simpleType name="uni"><xs:union memberTypes="xs:string xs:int"/></xs:simpleType>
  <xs:element name="e" type="t:plain"/>
</xs:schema>`
	const asserted = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" targetNamespace="urn:a" xmlns:a="urn:a">
  <xs:simpleType name="ass"><xs:restriction base="xs:string"><xs:assertion test="string-length($value) lt 3"/></xs:restriction></xs:simpleType>
  <xs:simpleType name="ass2"><xs:restriction base="a:ass"/></xs:simpleType>
  <xs:simpleType name="free"><xs:restriction base="xs:string"/></xs:simpleType>
</xs:schema>`
	values := []string{"", " ", "a", "  a  b ", "abcd", "A1", "1", "-1.5", "x y\tz\n", "en", "fr-CA",
		"http://x/", "\x01", "é", "a:b", ":", "1 2 3", strings.Repeat("w", 100)}
	want := map[string]bool{"plain": true, "plain2": true, "tok": true, "norm": true,
		"bounded": false, "bounded2": false, "pat": false, "enum": false, "nmtok": false,
		"lang": false, "uri": false, "num": false, "lst": false, "uni": false,
		"ass": false, "ass2": false, "free": true}
	for _, tc := range []struct {
		v   Version
		src string
	}{{Version10, schema}, {Version11, schema}, {Version11, asserted}} {
		s, err := Compile([]string{tc.src}, "", tc.v)
		if err != nil {
			t.Fatalf("compile %v: %v", tc.v, err)
		}
		seen := 0
		for name, typ := range s.types {
			st, ok := typ.(*SimpleType)
			if !ok {
				continue
			}
			if w, known := want[name.Local]; known && name.Space != xsNS {
				seen++
				if st.allValid != w {
					t.Errorf("%v %s: allValid %v, want %v", tc.v, name.Local, st.allValid, w)
				}
			}
			if !st.allValid {
				continue
			}
			if !st.cacheOK {
				t.Errorf("%v %s: allValid without cacheOK", tc.v, name.Local)
			}
			// The general path: the same type with the shortcut off.
			general := *st
			general.allValid = false
			for _, v := range values {
				if err := general.validateIn(v, nil); err != nil {
					t.Errorf("%v %s: allValid, but the general path rejects %q: %v", tc.v, name.Local, v, err)
				}
				if err := st.validateIn(v, nil); err != nil {
					t.Errorf("%v %s: validateIn(%q) = %v", tc.v, name.Local, v, err)
				}
			}
		}
		if seen == 0 {
			t.Errorf("%v: no type of the schema was checked", tc.v)
		}
	}
}
