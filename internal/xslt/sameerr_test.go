package xslt

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

// sameErrGeneral is sameErr's answer by the general rule alone: identity
// when the two dynamic types are the same and comparable, recovering from
// a comparison that panics.
func sameErrGeneral(a, b error) (same bool) {
	if a == nil || b == nil {
		return false
	}
	ta := reflect.TypeOf(a)
	if ta != reflect.TypeOf(b) || !ta.Comparable() {
		return false
	}
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

type ifaceErr struct{ v any }

func (ifaceErr) Error() string { return "iface" }

type valueErr struct{ n int }

func (valueErr) Error() string { return "value" }

// TestSameErrMatchesGeneral checks sameErr's shortcuts (the control signals
// by type assertion, a pointer type compared without the deferred
// recovery) against the general rule for every pair of a set of errors.
func TestSameErrMatchesGeneral(t *testing.T) {
	n1, n2 := &itrNext{}, &itrNext{}
	c1, c2 := &CompileError{Msg: "a"}, &CompileError{Msg: "a"}
	e1 := errors.New("x")
	errs := []error{
		nil, n1, n2, n1, itrBreak{}, &itrBreak{}, c1, c2, e1, errors.New("x"),
		fmt.Errorf("wrapped: %w", e1), ifaceErr{[]int{1}}, ifaceErr{1}, ifaceErr{1},
		valueErr{1}, valueErr{2}, valueErr{1},
	}
	for i, a := range errs {
		for j, b := range errs {
			if got, want := sameErr(a, b), sameErrGeneral(a, b); got != want {
				t.Errorf("sameErr(errs[%d], errs[%d]) = %v, general %v (%v, %v)", i, j, got, want, a, b)
			}
		}
	}
	if !sameErr(n1, n1) || sameErr(n1, n2) || !sameErr(c1, c1) || sameErr(c1, c2) || !sameErr(itrBreak{}, itrBreak{}) {
		t.Error("identity answers wrong")
	}
}
