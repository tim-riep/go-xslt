package xpath

import "testing"

// A let expression uses its context and its scopes again: not while a function made in
// it has them.
func TestLetScopesUsedAgain(t *testing.T) {
	for expr, want := range map[string]string{
		`string-join(for $i in 1 to 3 return let $a := $i, $b := $a * 10 return $a + $b, ' ')`:                                                                          "11 22 33",
		`string-join((for $i in 1 to 3 return let $a := $i, $f := function() { $a } return $f) ! string(.()), ' ')`:                                                     "1 2 3",
		`string-join((for $i in 1 to 3 return let $f := function() { $i }, $a := $i * 2 return function() { $a, $f() }) ! .(), ' ')`:                                    "2 1 4 2 6 3",
		`string-join((for $i in 1 to 2 return let $a := $i return (let $b := $a + 1 return function() { $a, $b })) ! .(), ' ')`:                                         "1 2 2 3",
		`let $f := function($n, $g) { if ($n = 0) then 0 else let $m := $n - 1, $r := $g($m, $g), $k := $n return $r + $k - $m } return $f(20, $f)`:                     "20",
		`let $x := 1, $y := (let $x := 2 return $x + 1), $x := $x + $y return $x * 100 + $y`:                                                                            "403",
		`let $s := (let $t := (1, 2, 3) return $t[. > 1]) return (let $u := 9 return string-join(($s, $u), ' '))`:                                                       "2 3 9",
		`string-join((1 to 3) ! (let $p := position(), $l := last() return $p || '/' || $l || '=' || .), ' ')`:                                                          "1/3=1 2/3=2 3/3=3",
		`let $fs := (let $a := 5 return (function() { $a }, let $b := 6 return function() { $a + $b })), $c := 1, $d := 2 return string-join(($fs ! .(), $c, $d), ' ')`: "5 11 1 2",
		`string-join(for $i in (1000 to 1030)[. mod 10 = 0], $j in 1 to 2 return let $z := 1 to $j return sum($z) + $i, ' ')`:                                           "1001 1003 1011 1013 1021 1023 1031 1033",
	} {
		p, err := Parse(expr)
		if err != nil {
			t.Fatalf("%s: %v", expr, err)
		}
		stack := &ArgStack{}
		for range 3 { // the second time with what the first one left
			v, err := p.Eval(&Context{ArgStack: stack})
			if err != nil || ToString(v) != want {
				t.Errorf("%s: %v, %v; want %s", expr, v, err, want)
			}
		}
		if v, err := p.Eval(&Context{}); err != nil || ToString(v) != want {
			t.Errorf("%s without a stack: %v, %v; want %s", expr, v, err, want)
		}
	}
}

// A short range is a part of one shared array: what makes sequences of it must not
// write into that.
func TestSharedRangeStays(t *testing.T) {
	stack := &ArgStack{}
	for _, expr := range []string{`(1 to 5, 9)`, `insert-before(1 to 5, 6, 77)`, `sort((1 to 5), (), function($x) { -$x })`, `reverse(1 to 5)`,
		`remove(1 to 5, 2)`, `for $x in 1 to 5 return $x * 2`, `fold-left(1 to 5, (), function($a, $b) { $a, $b, 0 })`, `array:flatten([1 to 5, 8])`,
		`let $r := 1 to 5 return ($r, $r, $r[. > 2], 11)`, `subsequence(1 to 9, 3), 5`} {
		p, err := Parse(expr)
		if err != nil {
			t.Fatal(expr, err)
		}
		if _, err := p.Eval(&Context{ArgStack: stack}); err != nil {
			t.Fatal(expr, err)
		}
	}
	for i, a := range smallIntItems {
		if n, ok := a.(*Atomic).intFast(); !ok || n != int64(i-16) || a != Item(&smallInts[i]) {
			t.Fatalf("%d is now %v", i-16, a)
		}
	}
}
