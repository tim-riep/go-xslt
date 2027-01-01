package xmltree

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func genFormatted(r *rand.Rand, b *strings.Builder, d int) {
	names := []string{"div", "p", "PRE", "pre", "b", "table", "td", "x", "style", "span"}
	n := names[r.Intn(len(names))]
	b.WriteString("<" + n)
	switch r.Intn(9) {
	case 0:
		b.WriteString(` xml:space="preserve"`)
	case 1:
		b.WriteString(` xml:space="default"`)
	}
	b.WriteString(">")
	for k := r.Intn(4); k > 0 && d < 5; k-- {
		switch r.Intn(6) {
		case 0:
			b.WriteString("t ")
		case 1:
			b.WriteString(" \n ")
		case 2:
			b.WriteString("<!--c-->")
		default:
			genFormatted(r, b, d+1)
		}
	}
	b.WriteString("</" + n + ">")
}

// walk: a is written without, b with indentation
func sameButIndentation(a, b *Node, fixed bool, html bool) string {
	if a.Kind == KindElement {
		if v, ok := localAttr(a, "space"); ok {
			fixed = v == "preserve"
		}
		if html && isHTMLFormatted(strings.ToLower(a.Local())) {
			fixed = true
		}
	}
	mixed := false
	for _, c := range a.Children {
		mixed = mixed || c.Kind == KindText && TrimSpace(c.Value) != ""
	}
	i := 0
	for _, c := range b.Children {
		if i < len(a.Children) && c.Kind == a.Children[i].Kind && (c.Kind != KindText || c.Value == a.Children[i].Value || !fixed && !mixed && TrimSpace(c.Value) == "") {
			if s := sameButIndentation(a.Children[i], c, fixed, html); s != "" {
				return s
			}
			i++
			continue
		}
		if c.Kind != KindText || TrimSpace(c.Value) != "" {
			return "changed in " + b.Local()
		}
		if fixed || mixed {
			return fmt.Sprintf("space added in %s fixed=%v", b.Local(), fixed)
		}
	}
	if i != len(a.Children) {
		return "lost in " + b.Local()
	}
	return ""
}

func localAttr(n *Node, l string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Local() == l {
			return a.Value, true
		}
	}
	return "", false
}

// Indentation adds white space nowhere but where Serialization 3.1 §5.1.4, §6.1.4 and
// §7.4.3 allow it: not beside text, below xml:space="preserve" or in a formatted element.
func TestIndentationKeepsContent(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	bad := 0
	for i := 0; i < 5000 && bad < 8; i++ {
		var b strings.Builder
		genFormatted(r, &b, 0)
		d, err := Parse(b.String())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range []SerializeOptions{{Method: "xml"}, {Method: "html"}, {Method: "xhtml", HTMLVersion: "5"}} {
			m.OmitXMLDeclaration = true
			p := Serialize(d, m)
			m.Indent = true
			q := Serialize(d, m)
			x, e1 := Parse(p)
			y, e2 := Parse(q)
			if e1 != nil || e2 != nil {
				t.Fatal(e1, e2, q)
			}
			if s := sameButIndentation(x, y, false, m.Method != "xml"); s != "" {
				bad++
				t.Errorf("%s: %s\n%s\n%s", m.Method, s, p, q)
			}
		}
	}
}

// What an output encoding can carry is what its encoder takes.
func TestEncodableMatchesEncoder(t *testing.T) {
	for _, n := range []string{"shift_jis", "euc-jp", "iso-2022-jp", "gb18030", "gbk", "big5", "euc-kr", "windows-1252", "koi8-r", "iso-8859-15"} {
		e, ok := lookupOutEncoding(n)
		if !ok {
			t.Errorf("%s is not known", n)
			continue
		}
		c := 0
		for r := rune(0x80); r < 0x20000; r += 1 + r>>14*7 {
			if r >= 0xD800 && r < 0xE000 {
				continue
			}
			_, err := e.enc.NewEncoder().String(string(r))
			if e.fits(r) != (err == nil) {
				t.Fatalf("%s %x", n, r)
			}
			if err == nil {
				c++
			}
		}
		if c < 90 {
			t.Errorf("%s has %d characters", n, c)
		}
	}
}
