package xmltree

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// streamTokenizer runs the tokenizer of parse.go over an io.Reader, a window
// at a time, for the streaming reader. encoding/xml's RawToken, which the
// reader used before, allocated for every token — the boxed token, a copy of
// every name, attribute value and text run, the attribute slice — and those
// were half of a streamed transformation's allocations; the tokenizer hands
// out substrings of its input and reuses its attribute slice.
//
// The window is the unconsumed rest of the input read so far plus whatever
// the last read brought in. A token is scanned from the window; when it
// reaches the window's end — the tokenizer reports that as an error, or
// hands back a text run that stops exactly there — more input is appended
// and the token is scanned again from its start, so every token the reader
// sees is complete, text runs included (encoding/xml too gave a text run
// whole). A token longer than a chunk grows the window to its own size, as
// the decoder's buffer grew. An error the tokenizer reports before the end
// of the input is retried the same way, since a window cut inside a
// multi-byte character or a reference looks like one; at the end of the
// input the tokenizer's verdict stands.
//
// The strings the tokenizer hands out are substrings of a window, and a node
// keeps its window alive as long as it lives — a bounded amount: the open
// elements and the record being built. What the reader keeps for the whole
// document (interned names, shared whitespace runs) is copied out of the
// window first.
type streamTokenizer struct {
	r     io.Reader
	tz    tokenizer
	base  int  // input offset of tz.s[0]
	eof   bool // r has been read to its end
	chunk int  // bytes read per fill (grown for a token longer than that)
	col   int  // bytes of tz.s[0]'s line that are before it
}

// streamChunk is the size of one read.
const streamChunk = 64 << 10

func newStreamTokenizer(r io.Reader, chunk int) *streamTokenizer {
	if chunk <= 0 {
		chunk = streamChunk
	}
	return &streamTokenizer{r: r, tz: tokenizer{eofErr: io.EOF, noDecode: true, strict: true, normAttr: true}, chunk: chunk}
}

// offset is the input offset just after the last token (the decoder's
// InputOffset).
func (w *streamTokenizer) offset() int { return w.base + w.tz.pos }

// next reads the next token; at the end of the input it returns io.EOF.
func (w *streamTokenizer) next() (tokKind, error) {
	for {
		// Only the position (and the error) is restored for a second scan:
		// needClose and toClose are set at the very end of a start tag read
		// whole and cleared by the end tag it then yields, neither of which
		// is ever scanned again, so a retried scan finds them as it left
		// them.
		start, nl, ls := w.tz.pos, w.tz.nl, w.tz.ls
		kind, err := w.tz.next()
		if err == nil && (kind != tokText || w.tz.pos < len(w.tz.s) || w.eof) {
			return kind, nil
		}
		if w.eof || len(w.tz.s)-w.tz.pos > utf8.UTFMax-1 {
			// The input's end, or an error with unread input after it: not
			// the window's doing (a cut multi-byte character leaves at most
			// UTFMax-1 bytes unread; every other scan that needs more input
			// has consumed the window), so the verdict stands and a
			// malformed document fails where the decoder failed it, not
			// after being read to its end.
			return kind, err
		}
		// The token may have run into the end of the window: read on and
		// scan it again from its start, with the state it started from.
		w.tz.pos, w.tz.err = start, nil
		w.tz.nl, w.tz.ls = nl, ls
		if err := w.fill(); err != nil {
			return 0, err
		}
	}
}

// fill drops the consumed part of the window and appends the next chunk of
// input. The unconsumed part (the token being scanned) is kept whole; a
// token already longer than a chunk doubles the window instead, so a long
// text run costs a number of scans logarithmic in its length.
func (w *streamTokenizer) fill() error {
	rest := w.tz.s[w.tz.pos:]
	w.tz.lineBase += strings.Count(w.tz.s[:w.tz.pos], "\n")
	w.base += w.tz.pos
	w.tz.moved = w.base > 0
	if i := strings.LastIndexByte(w.tz.s[:w.tz.pos], '\n'); i >= 0 {
		w.col = w.tz.pos - i - 1
	} else {
		w.col += w.tz.pos
	}
	n := w.chunk
	if len(rest) > n {
		n = len(rest)
	}
	buf := make([]byte, len(rest)+n)
	copy(buf, rest)
	got, err := io.ReadFull(w.r, buf[len(rest):])
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		w.eof = true
		err = nil
	}
	if err != nil {
		return err
	}
	w.tz.s, w.tz.pos = string(buf[:len(rest)+got]), 0
	w.tz.nl, w.tz.ls = 0, 0 // the count is per window; lineBase carries the rest
	return nil
}

// errAtTag is the error msg about the tag (open is "<") or processing
// instruction ("<?" and its target) read last, with the place it begins at.
func (w *streamTokenizer) errAtTag(open, msg string) error {
	// (A "<" cannot stand within a tag.)
	before := w.tz.s[:max(strings.LastIndex(w.tz.s[:w.tz.pos], open), 0)]
	line, col := 1+w.tz.lineBase+strings.Count(before, "\n"), w.col+len(before)+1
	if i := strings.LastIndexByte(before, '\n'); i >= 0 {
		col = len(before) - i
	}
	return fmt.Errorf("line %d, column %d: %s", line, col, msg)
}
