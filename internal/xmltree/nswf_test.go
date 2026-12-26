package xmltree

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

// streamErr reads src with the streaming reader, chunk bytes at a time, and
// returns its error.
func streamErr(src string, chunk int) error {
	rd, err := newStreamReaderChunk(strings.NewReader(src), chunk)
	for err == nil {
		var ev StreamEvent
		if ev, err = rd.Advance(); err == nil && ev.Kind == StreamEOF {
			return nil
		}
	}
	return err
}

// Both readers refuse a document that is not namespace-well-formed, at the tag
// that is not, and nothing else.
func TestNamespaceWellFormed(t *testing.T) {
	const xmlURI = `http://www.w3.org/XML/1998/namespace`
	many := func(last string) string { // more names than the scan compares
		var b strings.Builder
		b.WriteString("<r xmlns:p='u' xmlns:q='u'\n")
		for i := range 40 {
			fmt.Fprintf(&b, " p:a%d='' a%d=''", i, i)
		}
		return b.String() + last + "/>"
	}
	var wide strings.Builder // more names than the reader keeps
	wide.WriteString("<r x=''")
	for i := range 3 * maxKnownNames {
		fmt.Fprintf(&wide, " a%d=''", i)
	}
	for _, c := range []struct {
		src, msg  string // msg "": well-formed
		line, col int
	}{
		// Prefix Declared
		{"<x:a/>", "prefix x is not declared", 1, 1},
		{"<a>\n <b/><c x:b='1'/></a>", "prefix x is not declared", 2, 6},
		{"<a><b xmlns:x='u'><x:c x:d=''/></b><x:c/></a>", "prefix x is not declared", 1, 36},
		{"<a><b xmlns:x='u' x:d=''/><b x:d=''/></a>", "prefix x is not declared", 1, 27},
		{"<xmlns:a/>", "prefix xmlns is not declared", 1, 1},
		{"<x:a xmlns:x='u' x:b=''><x:a/></x:a>", "", 0, 0},
		{"<a xml:lang='de' xml:space='preserve'/>", "", 0, 0},
		{"<?xml version='1.0'?><!DOCTYPE a [<!ATTLIST a xmlns:x CDATA 'u'>]><a x:b=''><x:c xmlns:x='v'/></a>", "", 0, 0},
		// names
		{"<a: />", "a: is no qualified name", 1, 1},
		{"<a><b :c=''/></a>", ":c is no qualified name", 1, 4},
		{"<a>\n<?p:q r?></a>", "target p:q contains a colon", 2, 1},
		{"<a>\n<?p r?><?q a:b?></a>", "", 0, 0},
		// Unique Att Spec, Attributes Unique
		{"<a><b c='1' d='' c='1'/></a>", "attribute c appears twice", 1, 4},
		{"<a xmlns:x='u' x:c='1' x:c='2'/>", "attribute x:c appears twice", 1, 1},
		{"<a xmlns:x='u' xmlns:x='u'/>", "attribute xmlns:x appears twice", 1, 1},
		{"<a xmlns='u' xmlns='v'/>", "attribute xmlns appears twice", 1, 1},
		{"<a xmlns:x='u'><b xmlns:y='u' x:c='1' y:c='2'/></a>", "two attributes of one tag have the name {u}c", 1, 16},
		{"<a xmlns:x='u' xmlns:y='u'><b x:c='1' y:d='2' c=''/><b x:d='1' y:c=''/></a>", "", 0, 0},
		{"<a xmlns:x='u' xmlns='u' x:c='1' c='2'/>", "", 0, 0}, // the example of §6.3
		{"<a xmlns:x='u'><b xmlns:y='u' xmlns:x='v' x:c='1' y:c='2'/></a>", "", 0, 0},
		{"<a c='1'><a c='1'/><a c='1'/></a>", "", 0, 0},
		{many(""), "", 0, 0},
		{many(" q:a7=''"), "two attributes of one tag have the name {u}a7", 1, 1},
		{many(" a7=''"), "attribute a7 appears twice", 1, 1},
		{wide.String() + "/>", "", 0, 0},
		{wide.String() + " x=''/>", "attribute x appears twice", 1, 1},
		// Reserved Prefixes and Namespace Names
		{"<a xmlns:xml='" + xmlURI + "' xml:lang=''/>", "", 0, 0},
		{"<a xmlns:xml='u'/>", "the prefix xml must not be bound", 1, 1},
		{"<a xmlns:x='" + xmlURI + "'/>", "xmlns:x must not be bound", 1, 1},
		{"<a xmlns='" + xmlURI + "'/>", "xmlns must not be bound", 1, 1},
		{"<a xmlns:x='" + xmlnsNS + "'/>", "xmlns:x must not be bound", 1, 1},
		{"<a xmlns:xmlns='u'/>", "the prefix xmlns must not be declared", 1, 1},
		// No Prefix Undeclaring
		{"<a xmlns:x='u'>\n<b xmlns:x=''/></a>", "No Prefix Undeclaring", 2, 1},
		{"<a xmlns='u'><b xmlns=''/></a>", "", 0, 0},
	} {
		show := c.src[:min(len(c.src), 120)]
		_, err := Parse(c.src)
		var pe *ParseError
		if c.msg == "" {
			if err != nil {
				t.Errorf("%s: refused: %v", show, err)
			}
		} else if !errors.As(err, &pe) || !strings.Contains(pe.Msg, c.msg) || pe.Line != c.line || pe.Col != c.col {
			t.Errorf("%s: want %q at %d:%d, got %+v", show, c.msg, c.line, c.col, err)
		}
		for _, chunk := range []int{0, 1, 2, 3, 7, 16} {
			if len(c.src) > 1<<12 && chunk != 0 {
				continue
			}
			err := streamErr(c.src, chunk)
			want := fmt.Sprintf("line %d, column %d: ", c.line, c.col)
			if c.msg == "" && err != nil || c.msg != "" && (err == nil || !strings.HasPrefix(err.Error(), want) || !strings.Contains(err.Error(), c.msg)) {
				t.Errorf("streaming by %d: %s: want %s%q, got %v", chunk, show, want, c.msg, err)
			}
		}
	}
	// XML 1.1 undeclares a prefix, which then is not declared.
	const v11 = `<?xml version="1.1"?>`
	if _, err := ParseLenient11(v11 + "<a xmlns:x='u'><b xmlns:x=''/><x:c/></a>"); err != nil {
		t.Error(err)
	}
	if _, err := ParseLenient11(v11 + "<a xmlns:x='u'><b xmlns:x=''><x:c/></b></a>"); err == nil {
		t.Error("an undeclared prefix is accepted")
	}
	// A name of the 5th edition's characters is repaired and parsed again: the
	// message and the column are those of the document.
	_, err := Parse("<a>\n<\U0001F600 b=''/><\U0001F600:\U0001F600/></a>")
	var pe *ParseError
	if !errors.As(err, &pe) || !strings.Contains(pe.Msg, "prefix \U0001F600 is not declared") || pe.Line != 2 || pe.Col != 13 {
		t.Errorf("got %+v", err)
	}
}

// The end of a streamed document is reached (streamErr's own control).
func TestStreamErrReadsToTheEnd(t *testing.T) {
	if err := streamErr("<a><b></a>", 0); err == nil || err == io.EOF {
		t.Errorf("got %v", err)
	}
}
