package xsd

import (
	"strings"
	"testing"
)

// What the diagnostics say of a content model that a document breaks: the
// kind of each defect, the element concerned and the words.
func TestContentDefectRules(t *testing.T) {
	many := func(n int, sep string) string {
		var b strings.Builder
		for i := range n {
			b.WriteString(`<element name="n` + string(rune('a'+i)) + `" minOccurs="1"/>` + sep)
		}
		return b.String()
	}
	for _, tc := range []struct {
		name, body, doc string
		want            []string // "kind particle: words of the message"
	}{
		{"missing", ruleSeq(ruleA + ruleB), `<t:r><a/></t:r>`, []string{"missing b: element b is missing"}},
		{"missing-one-of-many", ruleChoice(many(8, "")), `<t:r/>`, []string{"missing na: na or nb or nc or nd or ne or nf or …"}},
		{"missing-anything", ruleSeq(ruleA + `<any processContents="skip"/>`), `<t:r><a/></t:r>`, []string{"missing : (any element) is missing"}},
		{"too-many", ruleSeq(`<element name="a" maxOccurs="2"/>`), `<t:r><a/><a/><a/></t:r>`, []string{"too-many a: (maximum 2)"}},
		{"too-many-of-a-choice", ruleSeq(ruleChoice(ruleA+ruleB) + `<element name="c"/>`), `<t:r><a/><b/><c/></t:r>`, []string{"too-many b: the choice of a, b occurs more often than allowed (maximum 1)"}},
		{"too-many-of-a-long-choice", ruleSeq(ruleChoice(many(8, "")) + `<element name="c"/>`), `<t:r><na/><nb/><c/></t:r>`, []string{"too-many nb: the choice of na, nb, nc, nd, ne, nf, … occurs"}},
		{"too-many-of-a-sequence", ruleSeq(`<sequence>` + ruleA + ruleB + `</sequence><element name="c"/>`), `<t:r><a/><b/><a/><b/><c/></t:r>`, []string{"too-many a: the sequence of a, b occurs", "too-many b: element b occurs"}},
		{"nested-names", ruleSeq(ruleChoice(ruleSeq(ruleA+ruleB)+`<element name="x"/>`) + `<element name="c"/>`), `<t:r><a/><b/><x/><c/></t:r>`, []string{"too-many x: the choice of a, b, x occurs"}},
		{"unexpected", ruleSeq(ruleA), `<t:r><z/><a/></t:r>`, []string{"unexpected z: element z is not allowed in"}},
		{"order", ruleSeq(ruleA + ruleB), `<t:r><b/><a/></t:r>`, []string{"order b: not allowed at this position"}},
		{"unexpected-between", ruleSeq(ruleAOpt + ruleBOpt), `<t:r><a/><z/><b/></t:r>`, []string{"unexpected z: element z"}},
		// Too large or of another kind: one error without the particulars.
		{"large-minimum", ruleSeq(`<element name="a" minOccurs="200" maxOccurs="200"/>`), `<t:r><a/></t:r>`, []string{" : "}},
		{"large-range", ruleSeq(`<element name="a" minOccurs="1" maxOccurs="200"/>` + ruleB), `<t:r><a/></t:r>`, []string{"missing b: element b is missing"}},
		{"large-range-too-many", ruleSeq(`<element name="a" maxOccurs="200"/>` + ruleB), `<t:r>` + strings.Repeat("<a/>", 202) + `<z/></t:r>`, []string{"missing b: missing", "too-many a: (maximum 200)", "too-many a: (maximum 200)", "unexpected z: not allowed"}},
		{"large-range-of-a-group", ruleSeq(`<sequence maxOccurs="200">` + ruleA + ruleB + `</sequence>`), `<t:r><a/><b/><a/></t:r>`, []string{"missing b: element b is missing"}},
		{"large-product", ruleSeq(ruleRepeat(ruleRepeat(ruleRepeat(ruleA+ruleB, 50), 50), 50)), `<t:r><a/></t:r>`, []string{" : "}},
		{"all", ruleAll(ruleA + ruleB), `<t:r><b/></t:r>`, []string{"missing a: element a is missing in t:r"}},
		{"all-in-any-order", ruleAll(ruleA + ruleBOpt), `<t:r><b/><z/><a/><b/></t:r>`, []string{"unexpected z: element z is not allowed", "too-many b: more often than allowed (maximum 1)"}},
	} {
		for _, ver := range []Version{Version10, Version11} {
			s, err := Compile([]string{ruleSchema("t", ruleRoot(tc.body))}, "", ver)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			res, err := s.ValidateOpts(ruleInstance(tc.doc), "", 0)
			if err != nil || res.Valid || len(res.Errors) != len(tc.want) {
				t.Errorf("%s: %+v %v", tc.name, res, err)
				continue
			}
			for i, w := range tc.want {
				e := res.Errors[i]
				head, words, _ := strings.Cut(w, ": ")
				if e.Kind+" "+e.Particle != head && head != " " || head == " " && e.Kind != "" || !strings.Contains(e.Message, words) || !strings.HasPrefix(e.Code, "cvc-complex-type.2.4") {
					t.Errorf("%s: got %q %q %q %q, want %q", tc.name, e.Kind, e.Particle, e.Code, e.Message, w)
				}
			}
		}
	}
}

// What open content takes is no defect, what neither it nor the model takes is one.
func TestOpenContentDefects(t *testing.T) {
	open := func(mode, model string) string {
		return `<openContent mode="` + mode + `"><any namespace="u" processContents="lax"/></openContent>` + model
	}
	for _, tc := range []struct{ body, doc, want string }{
		{open("interleave", ruleSeq(ruleA+ruleB)), `<t:r><u:o/><a/><u:o/></t:r>`, "missing b"},
		{open("interleave", ruleSeq(ruleA+ruleB)), `<t:r><u:o/><a/><u:o/><b/><z/></t:r>`, "unexpected z"},
		{open("interleave", ruleAll(ruleA+ruleB)), `<t:r><u:o/><b/><u:o/><z/><b/></t:r>`, "missing a, unexpected z, too-many b"},
		{open("suffix", ruleSeq(ruleA+ruleBOpt)), `<t:r><a/><u:o/><u:o/><b/></t:r>`, "order b"},
		{open("suffix", ruleSeq(ruleA+ruleB)), `<t:r><a/><u:o/></t:r>`, "missing b"},
		{open("suffix", ruleAll(ruleA+ruleBOpt)), `<t:r><a/><u:o/><b/></t:r>`, "order b"},
	} {
		s, err := Compile([]string{ruleSchema("t", ruleRoot(tc.body))}, "", Version11)
		if err != nil {
			t.Fatal(err)
		}
		res, err := s.ValidateOpts(ruleInstance(tc.doc), "", 0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range res.Errors {
			got = append(got, e.Kind+" "+e.Particle)
		}
		if g := strings.Join(got, ", "); g != tc.want {
			t.Errorf("%s: %q, want %q", tc.doc, g, tc.want)
		}
	}
}

// ruleRepeat is a sequence of body that occurs exactly n times.
func ruleRepeat(body string, n int) string {
	c := string(rune('0'+n/10)) + string(rune('0'+n%10))
	return `<sequence minOccurs="` + c + `" maxOccurs="` + c + `">` + body + `</sequence>`
}

// A schema's own messages (msg:message in an appinfo) for a defect: those of the
// element, else those of the innermost group that holds all alternatives.
func TestOwnMessageRules(t *testing.T) {
	note := func(texts ...string) string { // on, text, on, text …
		s := `<annotation><appinfo>`
		for i := 0; i < len(texts); i += 2 {
			on := ""
			if texts[i] != "" {
				on = ` on="` + texts[i] + `"`
			}
			s += `<m:message xmlns:m="` + MessagesNS + `"` + on + `>` + texts[i+1] + `</m:message>`
		}
		return s + `</appinfo></annotation>`
	}
	el := func(name, note string) string { return `<element name="` + name + `">` + note + `</element>` }
	for _, tc := range []struct{ name, body, doc, want string }{
		{"of-the-element", ruleSeq(note("", "group") + el("a", note("missing", "no a"))), `<t:r/>`, "no a"},
		{"for-another-defect", ruleSeq(note("", "group") + el("a", note("too-many", "many a"))), `<t:r/>`, "group"},
		{"of-the-choice", ruleSeq(note("", "outer") + `<choice>` + note("missing", "a or b") + el("a", note("", "a")) + el("b", "") + `</choice>`), `<t:r/>`, "a or b"},
		{"of-the-group-of-both", ruleSeq(note("", "outer") + `<choice><sequence>` + note("", "inner") + ruleA + `</sequence>` + ruleB + `</choice>`), `<t:r/>`, "outer"},
		{"too-many-of-the-element", ruleSeq(el("a", note("missing", "no a", "too-many", "many a"))), `<t:r><a/><a/></t:r>`, "many a"},
		{"too-many-of-the-choice", ruleSeq(`<choice>` + note("missing", "none", "too-many", "one only") + ruleA + ruleB + `</choice><element name="c"/>`), `<t:r><a/><b/><c/></t:r>`, "one only"},
		{"none", ruleSeq(ruleA), `<t:r/>`, "element a is missing in t:r"},
	} {
		s, err := Compile([]string{ruleSchema("t", ruleRoot(tc.body))}, "", Version11)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		res, err := s.ValidateOpts(ruleInstance(tc.doc), "", 0)
		if err != nil || res.Valid || len(res.Errors) != 1 || res.Errors[0].Message != tc.want {
			t.Errorf("%s: %+v %v, want %q", tc.name, res, err, tc.want)
		}
	}
}
