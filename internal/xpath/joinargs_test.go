package xpath

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// randParts writes the argument of a string-join: sequences, loops, maps and
// conditions in one another, some of whose parts are errors.
func randParts(r *rand.Rand, depth int) string {
	atoms := []string{`@a`, `b`, `b/@c`, `.`, `$v`, `$l`, `()`, `'x'`, `1.50`, `true()`, `upper-case(@a)`, `concat(@a, '-', b[1])`,
		`string(.)`, `normalize-space(.)`, `tokenize(@a, ' ')`, `string-join(b, '/')`, `string-join((@a, lower-case(@a)), '+')`,
		`xs:date('2020-02-29')`, `[1, 'two']`, `format-number(count(b), '00')`, `b ! string(@c)`, `(1 to 3)`, `$long`, `xs:integer(@c)`, `abs#1`, `position()`, `last()`}
	if depth == 0 || r.Intn(4) == 0 {
		return atoms[r.Intn(len(atoms))]
	}
	p := func() string { return randParts(r, depth-1) }
	switch r.Intn(6) {
	case 0:
		return "(" + p() + ", " + p() + ", " + p() + ")"
	case 1:
		return "(for $v in " + p() + " return " + p() + ")"
	case 2:
		return "(for $v in " + p() + ", $l in " + p() + " return " + p() + ")"
	case 3:
		return "(" + p() + " ! " + p() + ")"
	case 4:
		return "(if (" + []string{`b`, `@a = 'Q r'`, `$v`, `true()`}[r.Intn(4)] + ") then " + p() + " else " + p() + ")"
	}
	return "string-join(" + p() + ", " + []string{`', '`, `$v`, `@c`}[r.Intn(3)] + ")"
}

// string-join over parts gives what it gives with the sequence built first,
// errors included, and leaves nothing on the stack.
func TestJoinPartsMatchPlain(t *testing.T) {
	doc, err := xmltree.Parse(`<r a="Q r"><b c="1">one</b><b c="x">t w o</b><b/><s a="z y x"><b c="2">deep</b></s></r>`)
	if err != nil {
		t.Fatal(err)
	}
	root := doc.Children[0]
	long := make(Sequence, 40)
	for i := range long {
		long[i] = NewInteger(int64(i))
	}
	vars := mapVars{"v": NewString("Var"), "l": Sequence{NewString("l1"), "l 2"}, "long": long}
	r := rand.New(rand.NewSource(7))
	joined, failed := 0, 0
	for range 6000 {
		src := "string-join(" + randParts(r, 3) + ", '" + []string{"", ",", " | "}[r.Intn(3)] + "')"
		p, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		stack := &ArgStack{}
		for range 2 {
			for _, n := range []*xmltree.Node{root, root.Children[3], root.Children[0]} {
				for _, bc := range []bool{false, true} {
					want, werr := p.Eval(&Context{Node: n, Pos: 1, Size: 2, Vars: vars, BC10: bc})
					got, gerr := p.Eval(&Context{Node: n, Pos: 1, Size: 2, Vars: vars, BC10: bc, ArgStack: stack})
					if (werr != nil) != (gerr != nil) {
						t.Fatalf("%s: %v, plain %v", src, gerr, werr)
					}
					if werr != nil {
						failed++
						// (Of two errors, that of a function that cannot be
						// atomized may now be met first.)
						if w, g := strings.Fields(werr.Error())[0], strings.Fields(gerr.Error())[0]; w != g && g != "err:FOTY0013:" {
							t.Fatalf("%s: %v, plain %v", src, gerr, werr)
						}
					} else if ToString(got) != ToString(want) {
						t.Fatalf("%s: %q, plain %q", src, ToString(got), ToString(want))
					}
					if len(stack.buf) != 0 || len(stack.parts) != 0 || stack.out != nil {
						t.Fatalf("%s leaves something on the stack", src)
					}
				}
			}
		}
		if cap(stack.parts) > 0 {
			joined++
			for _, s := range stack.parts[:cap(stack.parts)] {
				if s != "" {
					t.Fatalf("%s: the stack of parts keeps %q", src, s)
				}
			}
		}
	}
	if joined < 3000 || failed < 1000 {
		t.Errorf("%d joined, %d errors", joined, failed)
	}
}
