package xpath

import (
	"reflect"
	"slices"
	"testing"
)

// TestCheckCallMatchesHasAndCheck pins SigCatalog.CheckCall to Has followed
// by Check, on every catalogued name at every arity around its range, with
// arguments that pass, convert and fail, in and out of 1.0 compatibility.
func TestCheckCallMatchesHasAndCheck(t *testing.T) {
	cat, err := NewSigCatalog("fn:one($a as xs:string) as xs:string\nfn:two($a as xs:integer, $b as xs:string*) as item()*\nfn:var($a as xs:double, $b as xs:double, ...) as item()*\nfn:none() as xs:string\n")
	if err != nil {
		t.Fatal(err)
	}
	argSets := [][]Object{
		nil, {NewString("s")}, {NewUntyped("3")}, {NewInteger(3)}, {NewDouble(2)}, {"x"}, {3.5},
		{NewInteger(1), NewString("a")}, {NewUntyped("1"), Sequence{NewString("a"), NewString("b")}}, {NewString("x"), NewString("y")},
		{NewInteger(1), NewString("a"), NewInteger(2)}, {Sequence{NewInteger(1), NewInteger(2)}},
	}
	for _, name := range []string{"one", "two", "var", "none", "unknown"} {
		for _, args := range argSets {
			for _, bc := range []bool{false, true} {
				ctx := &Context{BC10: bc}
				wantKnown, wantArity := cat.Has(name, len(args))
				wantArgs, wantErr := cat.Check(name, args, ctx)
				gotArgs, known, arity, gotErr := cat.CheckCall(name, args, ctx)
				if known != wantKnown || arity != wantArity || (gotErr == nil) != (wantErr == nil) || !slices.EqualFunc(gotArgs, wantArgs, func(a, b Object) bool { return formText(a) == formText(b) }) { // (as written: NaN is NaN)
					t.Errorf("CheckCall(%s, %#v, bc=%v) = (%#v, %v, %v, %v); Has/Check = (%#v, %v, %v, %v)", name, args, bc, gotArgs, known, arity, gotErr, wantArgs, wantKnown, wantArity, wantErr)
				}
				if gotErr != nil && wantErr != nil && gotErr.Error() != wantErr.Error() {
					t.Errorf("CheckCall(%s, %#v) error %q, Check %q", name, args, gotErr, wantErr)
				}
			}
		}
	}
	// nil catalogue
	var none *SigCatalog
	if a, k, ok, err := none.CheckCall("one", argSets[1], nil); k || ok || err != nil || !reflect.DeepEqual(a, argSets[1]) {
		t.Errorf("nil catalogue: %#v %v %v %v", a, k, ok, err)
	}
}
