package xsd

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// assertGen writes schemas with assertions, type alternatives and identity constraints,
// and documents for them.
type assertGen struct {
	r      *rand.Rand
	narrow bool
}

func (g *assertGen) p(s ...string) string { return s[g.r.Intn(len(s))] }
func (g *assertGen) name() string         { return g.p("a", "b", "c", "p:a", "*", "s", "p:*", "*:a") }
func (g *assertGen) step() string {
	if g.narrow {
		return g.p("@k", "@n", "@*", "a", "b", "s", "*", "a", "b", "s")
	}
	switch g.r.Intn(14) {
	case 0:
		return "@k"
	case 1:
		return "@*"
	case 2:
		return "@n"
	case 3:
		return "text()"
	case 4:
		return "."
	case 5:
		return "node()"
	case 6:
		return "descendant::" + g.name()
	case 7:
		return ".."
	case 8:
		return "self::" + g.name()
	case 9:
		return "following-sibling::*"
	case 10:
		return "element(" + g.p("a", "b", "*") + ")"
	}
	return g.name()
}
func (g *assertGen) path(d int) string {
	n := 1 + g.r.Intn(3)
	var b []string
	for i := 0; i < n; i++ {
		s := g.step()
		if d > 0 && g.r.Intn(4) == 0 {
			s += "[" + g.pred(d-1) + "]"
		}
		b = append(b, s)
	}
	sep := "/"
	if !g.narrow && g.r.Intn(12) == 0 {
		sep = "//"
	}
	s := strings.Join(b, sep)
	if !g.narrow && g.r.Intn(15) == 0 {
		s = ".//" + s
	}
	if g.r.Intn(20) == 0 {
		s = "(" + s + ")[" + g.pred(0) + "]"
	}
	return s
}
func (g *assertGen) pred(d int) string {
	switch g.r.Intn(4) {
	case 0:
		return strconv.Itoa(1 + g.r.Intn(3))
	case 1:
		return "last()"
	case 2:
		return "position() " + g.p("<", ">", "=") + " " + strconv.Itoa(1+g.r.Intn(3))
	}
	return g.test(d)
}
func (g *assertGen) val(d int) string {
	switch g.r.Intn(16) {
	case 0:
		return strconv.Itoa(g.r.Intn(6))
	case 1:
		return g.p("1.5", "2.0", "3e0", "'x'", "'5'", "xs:date('2024-01-01')")
	case 2:
		return "count(" + g.path(d) + ")"
	case 3:
		return "sum(" + g.path(d) + ")"
	case 4:
		return "string(" + g.path(d) + ")"
	case 5:
		return "string()"
	case 6:
		return "$value"
	case 7:
		return "name(" + g.p("", "*[1]", ".") + ")"
	case 8:
		return "string-join(" + g.path(d) + ", '|')"
	case 9:
		return "(" + g.path(d) + " | " + g.path(d) + ")"
	case 10:
		return "(for $x in " + g.path(d) + " return " + g.p("$x", "$x/@k", "$x/b", "count($x/*)", "name($x)", "$x/..") + ")"
	case 11:
		return "xs:" + g.p("integer", "decimal", "string", "date", "double") + "(" + g.path(0) + ")"
	case 12:
		return "max(" + g.path(d) + ")"
	case 13:
		return "distinct-values(" + g.path(d) + ")"
	}
	return g.path(d)
}
func (g *assertGen) test(d int) string {
	if d < 0 {
		d = 0
	}
	if g.narrow {
		switch g.r.Intn(9) {
		case 0, 1:
			return "count(" + g.path(d) + ") " + g.p("=", "<", ">") + " " + strconv.Itoa(g.r.Intn(3))
		case 2, 3:
			return g.p("exists(", "not(", "empty(") + g.path(d) + ")"
		case 4:
			return g.path(d) + " " + g.p("=", "!=", "<") + " " + g.p("5", "'x'", "1.5", g.path(0))
		case 5:
			return "count(" + g.path(d) + ") = count(" + g.path(d) + ")"
		case 6:
			return g.path(d)
		case 7:
			return "some $x in " + g.path(d) + " satisfies " + g.p("$x/@k", "$x/a", "$x = 5", "count($x/*) > 1", "$x/@n = 5")
		}
		if d > 0 {
			return "(" + g.test(d-1) + " " + g.p("and", "or") + " " + g.test(d-1) + ")"
		}
		return "@k"
	}
	switch g.r.Intn(12) {
	case 0:
		return "exists(" + g.path(d) + ")"
	case 1:
		return "not(" + g.path(d) + ")"
	case 2:
		return g.path(d)
	case 3:
		if d > 0 {
			return "(" + g.test(d-1) + " " + g.p("and", "or") + " " + g.test(d-1) + ")"
		}
	case 4:
		return g.p("some", "every") + " $x in " + g.path(d) + " satisfies $x " + g.p("=", "!=", "<", "eq") + " " + g.val(0)
	case 5:
		if d > 0 {
			return "if (" + g.test(d-1) + ") then " + g.test(d-1) + " else " + g.test(d-1)
		}
	case 6:
		return "contains(string(" + g.path(0) + "), 'x')"
	case 7:
		return "empty(" + g.path(d) + ")"
	case 8:
		return g.path(0) + " " + g.p("is", "<<", ">>") + " " + g.path(0)
	case 9:
		return "(" + g.path(d) + " ! " + g.p("string(.)", "@k", "b", ".", "name()", "..") + ") = " + g.val(0)
	}
	return g.val(d) + " " + g.p("=", "!=", "<", "<=", ">", ">=", "eq", "ne", "lt", "le", "gt", "ge") + " " + g.val(d)
}
func escTest(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", "\"", "&quot;").Replace(s)
}
func (g *assertGen) asserts() string {
	s := ""
	for i := g.r.Intn(3); i > 0; i-- {
		s += `<xs:assert test="` + escTest(g.test(2)) + `"/>`
	}
	return s
}
func (g *assertGen) simple() string {
	return g.p("xs:string", "xs:integer", "xs:decimal", "xs:date", "xs:QName", "t:list", "t:uni", "xs:positiveInteger", "xs:double", "xs:boolean", "xs:token")
}
func (g *assertGen) attrs() string {
	s := ""
	for _, n := range []string{"k", "n"} {
		if g.r.Intn(4) > 0 {
			s += `<xs:attribute name="` + n + `" type="` + g.simple() + `"`
			if g.r.Intn(5) == 0 {
				s = strings.TrimSuffix(s, `"`)
				i := strings.LastIndex(s, `"`)
				s = s[:i] + `"xs:string" default="x"`
			}
			if n == "k" && g.r.Intn(4) == 0 {
				s += ` inheritable="true"`
			}
			s += "/>"
		}
	}
	return s
}
func (g *assertGen) field() string {
	return g.p("@k", "@n", "a", "b", ".", "*", "p:a", "s/@k", "a|b", "child::a", "attribute::k", "./a", "@*", ".//b", ".//p:a", "a|p:a", ".//@k", "p:*", ".//@*", "b|@k", "s/a", "./@k")
}
func (g *assertGen) sel() string {
	return g.p("s", "a", "*", ".", "s/a", ".//s", ".//a", "a|s", "b", "p:a", ".//*")
}
func (g *assertGen) keys() string {
	s := ""
	if g.r.Intn(2) == 0 {
		return ""
	}
	n := 1 + g.r.Intn(2)
	f := func() string {
		x := ""
		for i := 0; i < n; i++ {
			x += `<xs:field xpath="` + g.field() + `"/>`
		}
		return x
	}
	s += `<xs:` + g.p("key", "unique") + ` name="K"><xs:selector xpath="` + g.sel() + `"/>` + f() + `</xs:K>`
	if strings.Contains(s, "<xs:key") {
		s = strings.Replace(s, "</xs:K>", "</xs:key>", 1)
	} else {
		s = strings.Replace(s, "</xs:K>", "</xs:unique>", 1)
	}
	if g.r.Intn(3) > 0 {
		s += `<xs:keyref name="R" refer="t:K"><xs:selector xpath="` + g.sel() + `"/>` + f() + `</xs:keyref>`
	}
	if g.r.Intn(3) == 0 {
		s += `<xs:unique name="U"><xs:selector xpath="` + g.sel() + `"/>` + f() + `</xs:unique>`
	}
	return s
}
func (g *assertGen) schema() string {
	el := func(n string) string {
		x := `<xs:element name="` + n + `" minOccurs="0" maxOccurs="unbounded"`
		if g.r.Intn(4) == 0 {
			x += ` nillable="true"`
		}
		if g.r.Intn(3) == 0 {
			return x + `><xs:complexType><xs:simpleContent><xs:extension base="` + g.simple() + `">` + g.attrs() + g.asserts() + `</xs:extension></xs:simpleContent></xs:complexType></xs:element>`
		}
		if g.r.Intn(5) == 0 {
			return x + ` type="xs:string" default="x5"/>`
		}
		if g.r.Intn(6) == 0 {
			return x + ` type="xs:anyType"/>`
		}
		return x + ` type="` + g.simple() + `"/>`
	}
	wild := ""
	if g.r.Intn(3) == 0 {
		wild = `<xs:any namespace="##other" processContents="` + g.p("skip", "lax") + `" minOccurs="0" maxOccurs="unbounded"/>`
	}
	alt := ""
	if g.r.Intn(3) == 0 {
		alt = `<xs:alternative test="` + escTest(g.p("@k='x'", "@n=1", "@k", "count(@*)=1", "not(@k)", "exists(*)", "string(@n)='5'")) + `" type="t:D"/>`
	}
	mixed := ""
	if g.r.Intn(4) == 0 {
		mixed = ` mixed="true"`
	}
	return `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:t="t" xmlns:p="p" targetNamespace="t">
<xs:simpleType name="list"><xs:list itemType="xs:integer"/></xs:simpleType><xs:simpleType name="uni"><xs:union memberTypes="xs:integer t:list xs:string"/></xs:simpleType>
<xs:complexType name="S"` + mixed + `><xs:sequence><xs:choice minOccurs="0" maxOccurs="unbounded">` + el("a") + el("b") + `<xs:element name="s" type="t:S">` + alt + strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(g.keys(), `"t:K"`, `"t:K2"`), `"K"`, `"K2"`), `"R"`, `"R2"`), `"U"`, `"U2"`) + `</xs:element>` + wild + `</xs:choice></xs:sequence>` + g.attrs() + g.asserts() + `</xs:complexType>
<xs:complexType name="D"><xs:complexContent><xs:extension base="t:S"><xs:sequence/>` + g.asserts() + `</xs:extension></xs:complexContent></xs:complexType>
<xs:element name="s" type="t:S">` + g.keys() + `</xs:element></xs:schema>`
}
func (g *assertGen) v() string {
	return g.p("5", "1", "x", "2024-01-01", "1 2 3", " 5 ", "p:x", "1.50", "1.5", "true", "", "07", "+5", "x5", "a:b", "123456789012345678901")
}
func (g *assertGen) inst(d int) string {
	at := ""
	if g.r.Intn(2) == 0 {
		at += ` k="` + g.v() + `"`
	}
	if g.r.Intn(2) == 0 {
		at += ` n="` + g.v() + `"`
	}
	s := "s"
	if d == 0 {
		s = "t:s"
		at += ` xmlns:t="t" xmlns:p="p" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xs="http://www.w3.org/2001/XMLSchema"`
	} else if g.r.Intn(12) == 0 {
		at += ` xsi:type="t:D"`
	} else if g.r.Intn(10) == 0 {
		at += ` xmlns:q="q` + strconv.Itoa(d) + `"`
	}
	b := "<" + s + at + ">"
	for i := g.r.Intn(5); i > 0; i-- {
		switch g.r.Intn(8) {
		case 0, 1, 2:
			n := g.p("a", "b")
			a := ""
			if g.r.Intn(6) == 0 {
				a = ` k="` + g.v() + `"`
			}
			if g.r.Intn(8) == 0 {
				a += ` xsi:type="xs:` + g.p("string", "integer", "anyType", "int", "NMTOKENS") + `"`
			}
			if g.r.Intn(12) == 0 {
				b += "<" + n + a + ` xsi:nil="true"/>`
			} else {
				b += "<" + n + a + ">" + g.v() + "</" + n + ">"
			}
		case 3:
			b += " <!--c--> "
		case 4:
			b += `<p:a k="5"><s>` + g.v() + `</s></p:a>`
		default:
			if d < 6 {
				b += g.inst(d + 1)
			}
		}
	}
	return b + "</" + s + ">"
}

// What an assertion is evaluated on holds only what its test can read (xpath.ReadsOf).
// Every verdict and message must be the one that a copy of the whole element gives.
// ASSERT_GEN=20000 ASSERT_SEED=n for more.
func TestAssertionCopiesMatchWholeOnes(t *testing.T) {
	n, seed := 1200, 1
	if v, err := strconv.Atoi(os.Getenv("ASSERT_GEN")); err == nil {
		n = v
	}
	if v, err := strconv.Atoi(os.Getenv("ASSERT_SEED")); err == nil {
		seed = v
	}
	defer func() { disableReads = false }()
	report := func(s *Schema, in string) string {
		r, err := s.ValidateOpts(in, "en", 0)
		if err != nil {
			return "error: " + err.Error()
		}
		var b strings.Builder
		fmt.Fprintln(&b, r.Valid)
		for _, e := range r.Errors {
			fmt.Fprintln(&b, e.Line, e.Col, e.Code, e.Path, e.Kind, e.Message)
		}
		return b.String()
	}
	valid, invalid := 0, 0
	for i := range n {
		g := &assertGen{r: rand.New(rand.NewSource(int64(seed + i))), narrow: i%3 > 0}
		text := g.schema()
		s, err := Compile([]string{text}, "", Version11)
		if err != nil {
			continue // two generated keys of one name, a test that is a static error
		}
		for range 6 {
			in := g.inst(0)
			disableReads = true
			want := report(s, in)
			disableReads = false
			if got := report(s, in); got != want {
				t.Fatalf("seed %d\n%s\n%s\ngot  %s\nwant %s", seed+i, text, in, got, want)
			}
			if strings.HasPrefix(want, "true") {
				valid++
			} else {
				invalid++
			}
		}
	}
	if valid < n/20 || invalid < n {
		t.Errorf("%d valid documents and %d invalid ones: too few", valid, invalid)
	}
}
