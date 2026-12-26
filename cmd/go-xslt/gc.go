package main

import (
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync/atomic"
)

// nodeSize is what a counted node of a parsed document takes: 120 bytes with
// its place in the list it stands in, and something for the white space
// between elements, which is not counted.
const nodeSize = 140

// treeSize estimates from the markup what the parsed tree of source takes:
// elements, attributes and texts other than white space (which a stylesheet
// may strip). A large document is judged by one part in sixteen.
func treeSize(source string) int {
	const part, step = 64 << 10, 1 << 20
	nodes, seen := 0, 0
	for at := 0; at < len(source); at += step {
		s := source[at:min(at+part, len(source))]
		if len(source) < 2*step {
			s = source[at:min(at+step, len(source))]
		}
		seen += len(s)
		nodes += strings.Count(s, "</") + strings.Count(s, "=\"")
		for i := strings.IndexByte(s, '>'); i >= 0; {
			if i > 0 && s[i-1] == '/' {
				nodes++
			}
			if i+1 < len(s) && s[i+1] > ' ' && s[i+1] != '<' {
				nodes++
			}
			next := strings.IndexByte(s[i+1:], '>')
			if next < 0 {
				break
			}
			i += 1 + next
		}
	}
	return int(float64(nodes) / float64(max(seen, 1)) * float64(len(source)) * nodeSize)
}

// expectTree puts the next garbage collection off until the heap has the size
// the tree of source has: while a document is parsed everything made
// is still in use, so each of the collections on the way there (at 4 MB, 8 MB,
// 16 MB …) goes through the whole tree and frees nothing. The heap reaches that
// size in any case, so this takes no more memory; from the first collection on
// the usual rule (GOGC=100) holds. A GOGC or GOMEMLIMIT of the user's own is
// left alone.
//
// Only this program does so, for its one document: the setting belongs to the
// whole process, so a library must not touch it.
func expectTree(source string) {
	if os.Getenv("GOGC") != "" || os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	live := []metrics.Sample{{Name: "/gc/heap/live:bytes"}} // what the last collection left
	metrics.Read(live)
	percent := gcPercentFor(uint64(len(source)+treeSize(source)), live[0].Value.Uint64())
	if percent <= 100 {
		return
	}
	old := debug.SetGCPercent(percent)
	// The first collection finds this object unused and puts the rule back.
	mark := new(gcMark)
	runtime.SetFinalizer(mark, func(*gcMark) {
		debug.SetGCPercent(old)
		gcRestored.Store(true)
	})
}

// gcMark is larger than what the allocator puts together with other objects.
type gcMark struct{ _ [4]*byte }

// gcRestored says that the usual rule holds again (for the test).
var gcRestored atomic.Bool

// gcPercentFor is the GOGC value under which the next collection starts at a
// heap of size bytes, when the last one left live: at live·(1+p/100), and not
// before 4 MB·p/100.
func gcPercentFor(size, live uint64) int {
	const minHeap = 4 << 20
	percent := size * 100 / minHeap
	if live > 0 {
		if size <= live {
			return 0
		}
		percent = min(percent, (size-live)*100/live)
	}
	return int(min(percent, 1<<20))
}
