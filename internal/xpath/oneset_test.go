package xpath

import (
	"runtime"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

func TestOneSet(t *testing.T) {
	var all []Object
	for range 10000 {
		all = append(all, setOf(&xmltree.Node{Kind: xmltree.KindText, Value: "x"}))
	}
	runtime.GC()
	for range 10000 {
		_ = make([]byte, 32)
	}
	runtime.GC()
	for _, o := range all {
		ns, ok := o.(NodeSet)
		if !ok || len(ns) != 1 || cap(ns) != 1 || ns[0].Value != "x" {
			t.Fatal("not the set of its node")
		}
	}
	n := &xmltree.Node{}
	if a := testing.AllocsPerRun(100, func() { all[0] = setOf(n) }); a != 1 {
		t.Error(a, "allocations")
	}
}
