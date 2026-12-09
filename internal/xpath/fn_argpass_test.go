package xpath

import "testing"

// TestLiteralPassBitsMatchFast pins the plan's pass bits: a bit is set for
// a literal argument exactly when argSpec.fast (or a parameter with nothing
// to check) accepts its value, for nothing else, and argsPass answers the
// same with and without them for the evaluated arguments.
func TestLiteralPassBitsMatchFast(t *testing.T) {
	ensureCatalog()
	exprs := []string{
		"concat('a', 1, 2.5, 1e0, true(), 'b')",
		"substring('abc', 1, 2)",
		"substring('abc', 1.5)",
		"string-join(('a', 'b'), ',')",
		"string-join('a', 1)",
		"format-number(1, '#.0')",
		"round(1.5, 1)",
		"round('1.5')",
		"translate('a', 'b', 'c')",
		"tokenize('a b', ' ')",
		"codepoints-to-string(65)",
		"codepoints-to-string('A')",
		"substring-after('a', 'b')",
		"matches('a', 'b', 'i')",
		"compare('a', 'b')",
		"starts-with('a', 1)",
		"contains(1, 'a')",
		"upper-case(1)",
		"abs(-1)",
		"abs('x')",
		"string-length('abc')",
		"normalize-space(' a ')",
		"escape-html-uri('a b')",
		"boolean('x')",
		"exactly-one('x')",
		"subsequence(('a', 'b'), 1, 1)",
		"index-of(('a', 'b'), 'b')",
		"format-integer(5, 'w')",
		"xs:integer('5')",
		"string(1)",
		"count('a')",
	}
	for _, src := range exprs {
		p, err := Parse(src)
		if err != nil {
			t.Fatalf("Parse(%q): %v", src, err)
		}
		n, ok := p.root.(*FuncCall)
		if !ok {
			t.Fatalf("%q: root is %T", src, p.root)
		}
		ctx := &Context{}
		plan := n.fnPlan(ctx)
		if n.Prefix != "" {
			if n.pass.Load() != 0 {
				t.Errorf("%q: a prefixed call has pass bits %b", src, n.pass.Load())
			}
			continue
		}
		sig := n.sig.Load()
		if sig == nil || sig == &noFnSig {
			t.Fatalf("%q: no signature", src)
		}
		f := sig.form(len(n.Args))
		bits := n.pass.Load()
		if plan&(planSetFunc|planBareArg) != 0 || f == nil {
			if bits != 0 {
				t.Errorf("%q: pass bits %b on a call argsPass never sees", src, bits)
			}
			continue
		}
		var args []Object
		for i, a := range n.Args {
			v, err := evalExpr(a, ctx)
			if err != nil {
				t.Fatalf("%q: argument %d: %v", src, i, err)
			}
			args = append(args, v)
			want := false
			if lit, isLit := a.(*LiteralExpr); isLit {
				sp := f.spec(i)
				want = sp == nil || sp.skip || sp.fast(lit.Val)
			}
			if got := bits&(1<<i) != 0; got != want {
				t.Errorf("%q: argument %d: pass bit %v, want %v", src, i, got, want)
			}
		}
		if a, b := f.argsPass(args, 0), f.argsPass(args, bits); a != b {
			t.Errorf("%q: argsPass %v without the bits, %v with %b", src, a, b, bits)
		}
	}
}
