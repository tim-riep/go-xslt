package xmltree

import (
	"encoding/xml"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"testing"
)

// The names of the nodes are those encoding/xml's Decoder resolves, whatever
// name came after which before, in both readers: the same names as elements and
// as attributes, prefixes and default namespaces bound anew, more names than
// the table holds.
func TestKnownNamesMatchDecoder(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	for round := 0; round < 300; round++ {
		names := []string{"a", "b", "ab", "abc", "a-b", "id", "space", "é", "aé"}
		size := 40
		if round == 0 { // twice the table
			for i := 0; i < 2*maxKnownNames; i++ {
				names = append(names, fmt.Sprintf("n%d", i))
			}
			size = 30000
		}
		uris := []string{"u:1", "u:2", "u:3"}
		var b strings.Builder
		n := 0
		var write func(depth int, scope map[string]bool)
		write = func(depth int, scope map[string]bool) {
			n++
			in := map[string]bool{}
			for p := range scope {
				in[p] = true
			}
			decl := ""
			for _, p := range []string{"", "p", "a", "xs"} {
				if r.Intn(6) == 0 {
					u := uris[r.Intn(len(uris))]
					if p == "" {
						if r.Intn(3) == 0 {
							u = ""
						}
						decl += ` xmlns="` + u + `"`
					} else {
						decl += ` xmlns:` + p + `="` + u + `"`
						in[p] = true
					}
				}
			}
			pick := func() string {
				s := names[r.Intn(len(names))]
				if p := []string{"p", "a", "xs"}[r.Intn(3)]; in[p] && r.Intn(3) == 0 {
					return p + ":" + s
				}
				return s
			}
			tag := pick()
			b.WriteString("<" + tag + decl)
			seen := map[string]bool{}
			for i := r.Intn(3); i > 0; i-- {
				a := pick()
				if local := a[strings.IndexByte(a, ':')+1:]; !seen[local] { // two prefixes may be one namespace
					seen[local] = true
					b.WriteString(" " + a + `="v"`)
				}
			}
			if depth > 6 || n > size {
				b.WriteString("/>")
				return
			}
			b.WriteString(">")
			for i := r.Intn(6); i > 0 || depth == 0 && n < size; i-- {
				write(depth+1, in)
			}
			b.WriteString("</" + tag + ">")
		}
		write(0, nil)
		src := b.String()

		var want []string
		for d := xml.NewDecoder(strings.NewReader(src)); ; {
			tok, err := d.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if st, ok := tok.(xml.StartElement); ok {
				want = append(want, "<"+st.Name.Space+"|"+st.Name.Local)
				for _, a := range st.Attr {
					if a.Name.Space != "xmlns" && a.Name.Local != "xmlns" {
						want = append(want, "@"+a.Name.Space+"|"+a.Name.Local)
					}
				}
			}
		}
		doc, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		check := func(reader string, root *Node) {
			i := 0
			next := func(got string) {
				if i >= len(want) || got != want[i] {
					t.Fatalf("round %d, %s: name %d is %q, want %q\n%.2000s", round, reader, i, got, want[min(i, len(want)-1)], src)
				}
				i++
			}
			var walk func(*Node)
			walk = func(n *Node) {
				if n.Kind == KindElement {
					next("<" + n.Space() + "|" + n.Local())
					for _, a := range n.Attrs {
						next("@" + a.Space() + "|" + a.Local())
					}
				}
				for _, c := range n.Children {
					walk(c)
				}
			}
			walk(root)
			if i != len(want) {
				t.Fatalf("round %d, %s: %d names, want %d", round, reader, i, len(want))
			}
		}
		check("parser", doc)
		sr, err := NewStreamReader(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		for {
			ev, err := sr.Advance()
			if err != nil {
				t.Fatal(err)
			}
			if ev.Kind == StreamEOF {
				break
			}
		}
		check("stream", sr.Doc())
	}
}
