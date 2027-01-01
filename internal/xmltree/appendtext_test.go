package xmltree

import (
	"strings"
	"testing"
	"unsafe"
)

// TestNodeExtSizeStaysInItsAllocatorClass pins the side struct at 128 bytes,
// the end of its allocation class.
func TestNodeExtSizeStaysInItsAllocatorClass(t *testing.T) {
	if s := unsafe.Sizeof(nodeExt{}); s != 128 && unsafe.Sizeof(uintptr(0)) == 8 {
		t.Errorf("nodeExt is %d bytes, want 128", s)
	}
}

// TestAppendTextMatchesConcatenation compares AppendText and AppendSpaced
// with plain string concatenation, keeps every value handed out on the way,
// and appends to copies that share or duplicate the side struct.
func TestAppendTextMatchesConcatenation(t *testing.T) {
	n := NewText("")
	want := ""
	var seen, seenWant []string
	for i := 0; i < 3000; i++ {
		piece := strings.Repeat(string(rune('a'+i%26)), i%7)
		if i%3 == 0 {
			n.AppendSpaced(piece)
			want += " " + piece
		} else {
			n.AppendText(piece)
			want += piece
		}
		if n.Value != want {
			t.Fatalf("after %d pieces: value differs", i)
		}
		if i%97 == 0 {
			seen, seenWant = append(seen, n.Value), append(seenWant, strings.Clone(want))
			// A copy with n's side struct appends into a buffer of its own.
			c := &Node{Kind: KindText, Value: n.Value, extPtr: n.extPtr}
			c.AppendText("copy")
			d := &Node{Kind: KindText, Value: n.Value}
			if n.extPtr != nil {
				e := *n.extPtr
				d.extPtr = &e
			}
			d.AppendText("dup")
			if c.Value != want+"copy" || d.Value != want+"dup" || n.Value != want {
				t.Fatalf("after %d pieces: a copy's append shows in another node", i)
			}
			if i%194 == 0 {
				n.Value = strings.Clone(n.Value) // replaced by someone else
			}
		}
	}
	for i := range seen {
		if seen[i] != seenWant[i] {
			t.Fatalf("a value handed out earlier changed")
		}
	}
}
