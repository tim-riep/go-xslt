package xpath

import (
	"math/rand"
	"testing"
)

// TestArrayVectorMatchesSlices: arrays changed, lengthened and shortened in any order, from any
// version, have the members the same steps give on lists; and what a MatchMemo knows of one
// version is never taken for another one.
func TestArrayVectorMatchesSlices(t *testing.T) {
	type version struct {
		a    *Array
		want []Object
	}
	st := ParseDeclaredType("array(xs:integer)")
	r := rand.New(rand.NewSource(1))
	for run := 0; run < 200; run++ {
		n := []int{0, 1, 60, 64, 70, 511, 600, 1100}[run%8]
		first := version{want: make([]Object, n)}
		for i := range first.want {
			first.want[i] = NewInteger(int64(i))
		}
		first.a = NewArray(append([]Object(nil), first.want...))
		all := []version{first}
		var memo MatchMemo
		for step := 0; step < 400; step++ {
			from := all[len(all)-1]
			if r.Intn(4) == 0 {
				from = all[r.Intn(len(all))]
			}
			n := len(from.want)
			var v Object = NewInteger(int64(r.Intn(1000)))
			if r.Intn(60) == 0 {
				v = NewString("x")
			}
			var to version
			switch k := r.Intn(10); {
			case k < 5 && n > 0:
				i := 1 + r.Intn(n)
				to = version{from.a.Put(i, v), append([]Object(nil), from.want...)}
				to.want[i-1] = v
			case k < 7 || n == 0:
				to = version{from.a.Append(v), append(append([]Object(nil), from.want...), v)}
			case k < 9:
				to = version{from.a.first(n - 1), from.want[: n-1 : n-1]}
			default:
				m := n - r.Intn(n)
				to = version{from.a.first(m), from.want[:m:m]}
			}
			if r.Intn(10) == 0 {
				to.a.Members()
			}
			all = append(all, to)
			if r.Intn(3) > 0 { // (also what was made without being asked for)
				continue
			}
			if r.Intn(4) == 0 {
				to = all[r.Intn(len(all))]
			}
			if memo.Holds(st, to.a) || memo.Added(st, to.a) != nil && MatchesSeqTypeCtx(st, memo.Added(st, to.a), &Context{}) {
				if !MatchesSeqTypeCtx(st, NewArray(to.want), &Context{}) {
					t.Fatalf("run %d, step %d: a wrong array is taken for one of the type", run, step)
				}
				memo.Record(to.a)
			} else if MatchesSeqTypeCtx(st, to.a, &Context{}) {
				memo.Record(to.a)
			}
		}
		for k, v := range all {
			if v.a.Size() != len(v.want) {
				t.Fatalf("run %d, version %d: %d members, want %d", run, k, v.a.Size(), len(v.want))
			}
			for i := range v.want {
				if v.a.Get(i+1) != v.want[i] {
					t.Fatalf("run %d, version %d: member %d differs", run, k, i+1)
				}
			}
			for i, m := range v.a.Members() {
				if m != v.want[i] {
					t.Fatalf("run %d, version %d: member %d of the list differs", run, k, i+1)
				}
			}
		}
	}
}
