package xmltree

import (
	"strings"
	"sync"
)

// textOut gathers the output of a serialization whose result is one string. It
// keeps the text in pieces until its length is known: a string that grows by
// doubling left four times its size behind. What it is made of serves the next
// serialization, together with the serializer's own buffer and maps.
type textOut struct {
	pieces [][]byte // the first full ones have content, then one that is filled
	at     int      // the piece being filled
	size   int      // of the text before it

	buf                []byte // serializer.out
	declared, prefixes map[string]string
	qnames             QNames
	ser                serializer // the zero value while t is free
}

const (
	textPiece = 64 << 10
	// maxKeptPieces bounds what one textOut keeps (4 MB); a longer text gives its
	// other pieces to the garbage collector.
	maxKeptPieces = 64
	// maxKeptBuf bounds the serializer's buffer, which one long value can grow.
	maxKeptBuf = 4 * outFlushSize
)

var textOuts = sync.Pool{New: func() any { return new(textOut) }}

func (t *textOut) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		b := t.room()
		k := min(len(p), cap(*b)-len(*b))
		*b = append(*b, p[:k]...)
		p = p[k:]
	}
	return n, nil
}

func (t *textOut) WriteString(s string) (int, error) {
	n := len(s)
	for len(s) > 0 {
		b := t.room()
		k := min(len(s), cap(*b)-len(*b))
		*b = append(*b, s[:k]...)
		s = s[k:]
	}
	return n, nil
}

// room returns the piece to write to, which has room.
func (t *textOut) room() *[]byte {
	if t.at < len(t.pieces) && len(t.pieces[t.at]) == cap(t.pieces[t.at]) {
		t.size += len(t.pieces[t.at])
		t.at++
	}
	if t.at == len(t.pieces) {
		t.pieces = append(t.pieces, make([]byte, 0, textPiece))
	}
	return &t.pieces[t.at]
}

// finish returns the text, that of the serializer's buffer behind it, and gives t
// back.
func (t *textOut) finish() string {
	var out string
	switch {
	case t.at == len(t.pieces): // nothing was written
	case t.at == 0:
		out = string(t.pieces[0])
	default:
		var b strings.Builder
		b.Grow(t.size + len(t.pieces[t.at]))
		for _, p := range t.pieces[:t.at+1] {
			b.Write(p)
		}
		out = b.String()
	}
	if len(t.pieces) > maxKeptPieces {
		clear(t.pieces[maxKeptPieces:])
		t.pieces = t.pieces[:maxKeptPieces]
	}
	for i := range t.pieces {
		t.pieces[i] = t.pieces[i][:0]
	}
	t.at, t.size = 0, 0
	textOuts.Put(t)
	return out
}

// lend gives s the buffer and the maps of t.
func (t *textOut) lend(s *serializer) {
	if t.buf == nil {
		t.buf = make([]byte, 0, outFlushSize)
		t.declared, t.prefixes = map[string]string{}, map[string]string{}
	}
	s.out, s.declared, s.prefixes, s.qnames = t.buf, t.declared, t.prefixes, &t.qnames
}

// takeBack takes them back when s is done.
func (t *textOut) takeBack(s *serializer) {
	t.qnames = QNames{} // (their names may be those of a ParseMemory)
	t.buf = s.out[:0]
	*s = serializer{}
	if cap(t.buf) > maxKeptBuf {
		t.buf = nil // (and the maps with it)
		return
	}
	clear(t.declared)
	clear(t.prefixes)
}
