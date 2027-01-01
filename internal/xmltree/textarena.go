package xmltree

import "unsafe"

// TextArena holds the short text values of a result that are put together from
// pieces. A value that is the last thing in the block grows where it stands; any
// other is copied behind it. What was handed out is never written again, so an
// earlier value of a node stays what it was. A block lives as long as a value in it:
// for trees that are dropped as a whole.
type TextArena struct{ b []byte }

const (
	// TextArenaValue bounds the values in an arena; a longer one gets a buffer of its
	// own (AppendText).
	TextArenaValue = 1 << 10

	textArenaMin  = 512
	textArenaMax  = 4 << 10
	textArenaRoom = 64 // left behind a value that is put into a new block, at least
)

// Append is n.AppendText(s) for a text node.
func (a *TextArena) Append(n *Node, s string) {
	v := n.Value
	size := len(v) + len(s)
	if len(v) == 0 || size > TextArenaValue {
		n.AppendText(s)
		return
	}
	at := len(a.b) - len(v)
	if at < 0 || unsafe.StringData(v) != unsafe.SliceData(a.b[at:]) || size > cap(a.b)-at {
		if size > cap(a.b)-len(a.b) {
			a.b = make([]byte, 0, max(size+textArenaRoom, min(textArenaMax, max(textArenaMin, 2*cap(a.b)))))
		}
		at = len(a.b)
		a.b = append(a.b, v...)
	}
	a.b = append(a.b, s...)
	n.Value = unsafe.String(&a.b[at], size)
}

// Last reports whether v is the last value of the arena, which grows in place.
func (a *TextArena) Last(v string) bool {
	at := len(a.b) - len(v)
	return at >= 0 && len(v) != 0 && unsafe.StringData(v) == unsafe.SliceData(a.b[at:])
}
