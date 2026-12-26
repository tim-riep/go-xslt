package xmltree

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// outEncoding is what the serializer knows about an output encoding: which
// characters it can carry, and how to write it. The serializer itself always
// produces UTF-8 text in which every character the encoding lacks is a
// character reference where the output method has those; OutputWriter turns
// that into the octets of the encoding.
type outEncoding struct {
	// limited: the encoding does not carry every character. Those up to
	// limit are known to fit; the others are asked of has (nil: none fits).
	limited bool
	limit   rune
	has     func(rune) bool
	// enc writes the encoding; nil when the UTF-8 text is it already (UTF-8
	// itself, and ASCII, whose text holds nothing else).
	enc encoding.Encoding
}

func (e *outEncoding) fits(r rune) bool {
	return !e.limited || r <= e.limit || e.has != nil && e.has(r)
}

// lookupOutEncoding returns the named encoding, or false for one this
// serializer cannot write. No name is UTF-8.
func lookupOutEncoding(name string) (outEncoding, bool) {
	if name == "" || name == "UTF-8" { // nearly always, for every serializer made
		return outEncoding{}, true
	}
	name = strings.ToUpper(TrimSpace(name))
	switch name {
	case "", "UTF-8", "UTF8":
		return outEncoding{}, true
	case "UTF-16", "UTF16":
		// An XML entity in UTF-16 must begin with a byte order mark (XML
		// 1.0 §4.3.3).
		return outEncoding{enc: unicode.UTF16(unicode.BigEndian, unicode.UseBOM)}, true
	case "UTF-16BE":
		return outEncoding{enc: unicode.UTF16(unicode.BigEndian, unicode.IgnoreBOM)}, true
	case "UTF-16LE":
		return outEncoding{enc: unicode.UTF16(unicode.LittleEndian, unicode.IgnoreBOM)}, true
	case "US-ASCII", "ASCII":
		return outEncoding{limited: true, limit: 0x7F}, true
	case "ISO-8859-1", "ISO8859-1", "LATIN1", "LATIN-1", "L1":
		return outEncoding{limited: true, limit: 0xFF, enc: charmap.ISO8859_1}, true
	}
	enc, err := ianaindex.IANA.Encoding(name)
	if err != nil || enc == nil {
		return outEncoding{}, false
	}
	if cm, ok := enc.(*charmap.Charmap); ok {
		if b, ok := cm.EncodeRune('<'); !ok || b != '<' {
			return outEncoding{}, false // an EBCDIC code page
		}
		return outEncoding{limited: true, limit: 0x7F, enc: enc, has: func(r rune) bool {
			_, ok := cm.EncodeRune(r)
			return ok
		}}, true
	}
	if canon, err := ianaindex.IANA.Name(enc); err != nil || strings.HasPrefix(canon, "UTF-") {
		return outEncoding{}, false
	}
	one := enc.NewEncoder()
	return outEncoding{limited: true, limit: 0x7F, enc: enc, has: func(r rune) bool {
		_, err := one.String(string(r))
		return err == nil
	}}, true
}

// OutputEncodingSupported reports whether the serializer can write the named
// encoding.
func OutputEncodingSupported(name string) bool {
	_, ok := lookupOutEncoding(name)
	return ok
}

// OutputEncodingLimited reports whether the named encoding lacks characters
// Unicode has.
func OutputEncodingLimited(name string) bool {
	e, _ := lookupOutEncoding(name)
	return e.limited
}

// encodingHasBOM: the byte-order-mark parameter is ignored for an encoding
// that defines none (Serialization 3.1 §3).
func encodingHasBOM(name string) bool { return !OutputEncodingLimited(name) }

// OutputEncodingName is the encoding a result with this encoding parameter is
// in: the parameter, or UTF-8 when there is none or the serializer cannot
// write it (Serialization 3.1 §5.1.3 lets the xml method recover that way).
func OutputEncodingName(name string) string {
	if t := TrimSpace(name); t != "" && OutputEncodingSupported(t) {
		return t
	}
	return "UTF-8"
}

// NewOutputWriter returns a writer for serialized text (UTF-8) that fails with
// SERE0008 at a character the named encoding cannot carry — by then one that
// stands where the output method has no character references: a name, a
// comment, a processing instruction, the text method, a script element, the
// replacement string of a character map — and, if convert is set, writes the
// octets of that encoding to w; otherwise the text goes to w as it is. Close
// ends the output, without closing w.
func NewOutputWriter(w io.Writer, name string, convert bool) io.WriteCloser {
	e, _ := lookupOutEncoding(name)
	ow := &outputWriter{w: w, e: e, name: TrimSpace(name)}
	if convert && e.enc != nil {
		ow.tw = transform.NewWriter(w, e.enc.NewEncoder())
		ow.w = ow.tw
		ow.dropBOM = strings.EqualFold(ow.name, "UTF-16") || strings.EqualFold(ow.name, "UTF16")
	}
	return ow
}

// CheckOutputEncoding is NewOutputWriter's check for text held in a string.
func CheckOutputEncoding(text, name string) error {
	e, _ := lookupOutEncoding(name)
	return e.check(text, TrimSpace(name))
}

func (e *outEncoding) check(text, name string) error {
	if !e.limited {
		return nil
	}
	for _, r := range text {
		if r >= utf8.RuneSelf && !e.fits(r) {
			return fmt.Errorf("err:SERE0008: character #x%X cannot be represented in the output encoding %s, and stands where no character reference can be written", r, name)
		}
	}
	return nil
}

// ReplaceUnencodable writes "?" for every character CheckOutputEncoding would
// refuse: the adaptive method is there to show any value, without an error
// (Serialization 3.1 §10).
func ReplaceUnencodable(text, name string) string {
	e, _ := lookupOutEncoding(name)
	if !e.limited {
		return text
	}
	return strings.Map(func(r rune) rune {
		if r >= utf8.RuneSelf && !e.fits(r) {
			return '?'
		}
		return r
	}, text)
}

type outputWriter struct {
	w    io.Writer
	tw   *transform.Writer // the encoder, when converting
	e    outEncoding
	name string
	// dropBOM: the encoder writes the byte order mark itself.
	dropBOM bool
	// rest holds the beginning of a character split between two writes.
	rest []byte
}

func (o *outputWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(o.rest) > 0 {
		p = append(o.rest, p...)
		o.rest = nil
	}
	// A character is at most four bytes: look for one begun near the end.
	for i := len(p) - 1; i >= 0 && i >= len(p)-3; i-- {
		if utf8.RuneStart(p[i]) {
			if !utf8.FullRune(p[i:]) {
				o.rest = append([]byte(nil), p[i:]...)
				p = p[:i]
			}
			break
		}
	}
	if len(p) == 0 {
		return n, nil
	}
	if o.dropBOM {
		p = bytes.TrimPrefix(p, []byte("\ufeff"))
		o.dropBOM = false
	}
	if o.e.limited {
		if err := o.e.check(string(p), o.name); err != nil {
			return 0, err
		}
	}
	if _, err := o.w.Write(p); err != nil {
		return 0, err
	}
	return n, nil
}

func (o *outputWriter) Close() error {
	if len(o.rest) > 0 {
		if _, err := o.w.Write(o.rest); err != nil {
			return err
		}
		o.rest = nil
	}
	if o.tw != nil {
		return o.tw.Close()
	}
	return nil
}
