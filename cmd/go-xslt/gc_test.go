package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestGCPercentFor(t *testing.T) {
	for _, c := range []struct {
		size, live uint64
		want       int
	}{
		{1 << 20, 0, 25},           // a small document: the usual rule stays
		{64 << 20, 0, 1600},        // 4 MB · 16
		{64 << 20, 1 << 20, 1600},  // the smaller of the two bounds
		{400 << 20, 40 << 20, 900}, // 40 MB · (1 + 9)
		{30 << 20, 40 << 20, 0},    // reached already
		{1 << 60, 0, 1 << 20},      // bounded
	} {
		if got := gcPercentFor(c.size, c.live); got != c.want {
			t.Errorf("gcPercentFor(%d, %d) = %d, want %d", c.size, c.live, got, c.want)
		}
	}
}

func TestTreeSize(t *testing.T) {
	small := `<r a="1"><i k="2">text</i><e/><i>` + "\n </i></r>" // r, i, e, i, two attributes, a text
	if got := treeSize(small) / nodeSize; got != 7 {
		t.Errorf("%d nodes, want 7", got)
	}
	big := "<r>" + strings.Repeat(`<i k="2">text</i>`+"\n", 300000) + "</r>"
	if got := treeSize(big) / nodeSize; got < 890000 || got > 910000 {
		t.Errorf("%d nodes of a large document, want about 900,000", got)
	}
	if treeSize("") != 0 || treeSize(">") != 0 {
		t.Error("nodes without markup")
	}
}

// After the first collection the usual rule holds again.
func TestExpectTreeRestoresGC(t *testing.T) {
	t.Setenv("GOGC", "")
	t.Setenv("GOMEMLIMIT", "")
	defer debug.SetGCPercent(debug.SetGCPercent(100))
	gcRestored.Store(false)
	runtime.GC() // (what the tests before left in use would count)
	doc := filepath.Join(t.TempDir(), "d.xml")
	if err := os.WriteFile(doc, []byte("<r>"+strings.Repeat(`<i k="2">text</i>`, 100000)+"</r>"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := run([]string{"xpath", "count(//i)", doc}, strings.NewReader(""), &out, &errs); code != 0 || strings.TrimSpace(out.String()) != "100000" {
		t.Fatalf("exit %d: %s %s", code, out.String(), errs.String())
	}
	for i := 0; i < 1000 && !gcRestored.Load(); i++ {
		runtime.GC()
		runtime.Gosched()
	}
	if !gcRestored.Load() {
		t.Fatal("the GC percentage was not put back")
	}
	if got := debug.SetGCPercent(100); got != 100 {
		t.Errorf("GC percentage %d after the first collection, want 100", got)
	}

	// A setting of the user's own is left alone.
	t.Setenv("GOGC", "300")
	debug.SetGCPercent(300)
	expectTree("<r>" + strings.Repeat("<i/>", 1000000) + "</r>")
	if got := debug.SetGCPercent(100); got != 300 {
		t.Errorf("GC percentage %d, want the user's 300", got)
	}
}
