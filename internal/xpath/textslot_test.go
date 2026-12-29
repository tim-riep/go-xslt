package xpath

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// randText writes a call of a string function whose arguments are such calls.
func randText(r *rand.Rand, d int) string {
	if d == 0 {
		return []string{"@k", ".", "'Ab c'", "' x  y '", "''", "/r/a[2]", "string(@k)", "string()", "name()", "'\u00e9\u00c4z'", "//a/@k", "()", "12", "$v", "$l"}[r.Intn(15)]
	}
	a := func() string { return randText(r, r.Intn(d)) }
	switch r.Intn(15) {
	case 0, 1:
		return fmt.Sprintf("concat(%s, %s, %s)", a(), a(), a())
	case 2:
		return fmt.Sprintf("substring(%s, %d, %d)", a(), r.Intn(4), 1+r.Intn(5))
	case 3:
		return fmt.Sprintf("substring-before(%s, %s)", a(), a())
	case 4:
		return fmt.Sprintf("substring-after(%s, ' ')", a())
	case 5:
		return fmt.Sprintf("normalize-space(%s)", a())
	case 6:
		return fmt.Sprintf("translate(%s, %s, %s)", a(), a(), a())
	case 7:
		return fmt.Sprintf("upper-case(%s)", a())
	case 8:
		return fmt.Sprintf("lower-case(%s)", a())
	case 9:
		return fmt.Sprintf("string-join((%s, %s), %s)", a(), a(), a())
	case 10:
		return fmt.Sprintf("string-join(%s, %s)", a(), a())
	case 11:
		return fmt.Sprintf("replace(%s, 'x', %s)", a(), a())
	case 12:
		return fmt.Sprintf("(%s, %s)", a(), a())
	case 13:
		return fmt.Sprintf("format-number(string-length(%s), concat('0', %s))", a(), a())
	}
	return fmt.Sprintf("tokenize(%s, %s)", a(), a())
}

// TestTextSlotsMatchPlain evaluates nested string functions with a stack, where
// their results go through text slots, and without.
func TestTextSlotsMatchPlain(t *testing.T) {
	doc, err := xmltree.Parse(`<r><a k="one two">x y</a><a k="é">zz</a><a k="">` + strings.Repeat("long x ", 60) + `</a></r>`)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []*xmltree.Node
	for _, a := range doc.Children[0].Children {
		nodes = append(nodes, a, a.Attrs[0])
	}
	vars := mapVars{"v": NewString("Var x"), "l": Sequence{NewString("l1"), NewString("l 2")}}
	show := func(v Object, err error) string {
		if err != nil {
			return err.Error()
		}
		var b strings.Builder
		for _, it := range Items(v) {
			fmt.Fprintf(&b, "%s|", ToString(it))
		}
		return b.String()
	}
	r := rand.New(rand.NewSource(1))
	slots := 0
	minStr := callMemoMinStr
	defer func() { callMemoMinStr = minStr }()
	for i := range 4000 {
		if i == 2000 {
			callMemoMinStr = 5 // (memos of long values take part)
		}
		src := randText(r, 4)
		p, err := Parse(src)
		if err != nil {
			t.Fatal(src, err)
		}
		for _, bc := range []bool{false, true} {
			stack := &ArgStack{}
			var kept []Object
			var want []string
			for range 2 {
				for _, n := range nodes {
					plain, perr := p.Eval(&Context{Node: n, Pos: 1, Size: 1, Vars: vars, BC10: bc})
					w := show(plain, perr)
					ctx := &Context{Node: n, Pos: 1, Size: 1, Vars: vars, BC10: bc, ArgStack: stack}
					v, err := p.Eval(ctx)
					if got := show(v, err); got != w {
						t.Fatalf("%s at %s (1.0: %v): %q, plain %q", src, n.StringValue(), bc, got, w)
					}
					kept, want = append(kept, v), append(want, w) // (a value handed out stays as it is)
					ns, v, isNodes, _, err := p.EvalNodesInto(ctx, nil, true)
					if isNodes {
						v = ns
					}
					if got := show(v, err); got != w {
						t.Fatalf("EvalNodesInto %s at %s (1.0: %v): %q, plain %q", src, n.StringValue(), bc, got, w)
					}
					if len(stack.buf) != 0 || stack.out != nil {
						t.Fatalf("%s leaves something on the stack", src)
					}
				}
			}
			for i, v := range kept {
				if v != nil {
					if got := show(v, nil); got != want[i] {
						t.Fatalf("%s: a value changed from %q to %q", src, want[i], got)
					}
				}
			}
			slots += len(stack.texts)
		}
	}
	if slots < 4000 {
		t.Errorf("only %d slots", slots)
	}
}
