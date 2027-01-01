package xmltree

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/ianaindex"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"
)

// decodeBOM transcodes a byte-order-marked UTF-16 source to UTF-8 and strips a
// UTF-8 BOM. It must run BEFORE xml.NewDecoder ever sees the bytes: the
// decoder tokenizes the prolog as UTF-8 to find the encoding declaration, and
// a 0xFF/0xFE first byte kills it there — CharsetReader can never fire.
// DecodeBOM is the exported form for callers that inspect the raw source
// themselves (the XSD validator's DTD entity harvest).
func DecodeBOM(src string) string { return decodeBOM(src) }

func decodeBOM(src string) string {
	var enc encoding.Encoding
	switch {
	case strings.HasPrefix(src, "\xFF\xFE"):
		enc = unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM)
	case strings.HasPrefix(src, "\xFE\xFF"):
		enc = unicode.UTF16(unicode.BigEndian, unicode.ExpectBOM)
	}
	if enc != nil {
		if out, err := enc.NewDecoder().String(src); err == nil {
			src = out
		}
	}
	return strings.TrimPrefix(src, "\uFEFF")
}

// charsetReader resolves the encoding named in an XML declaration so the decoder
// can read non-UTF-8 documents. Go's encoding/xml errors out on any non-UTF-8
// encoding unless a CharsetReader is supplied. ASCII and UTF-8 pass through
// unchanged; ISO-8859-1/Latin-1 is handled directly; anything else is resolved
// via the IANA charset registry (golang.org/x/text), falling back to a
// pass-through so a misdeclared document still has a chance of parsing.
func charsetReader(label string, input io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "", "utf-8", "utf8", "us-ascii", "ascii",
		// A UTF-16 source reaches the decoder already transcoded to UTF-8 by
		// decodeBOM (the raw prolog is invalid UTF-8, so this hook could never
		// have fired for it) — the declared label must not double-decode.
		"utf-16", "utf-16le", "utf-16be", "utf16":
		return input
	case "iso-8859-1", "iso8859-1", "latin1", "latin-1", "l1":
		return &latin1Reader{r: input}
	}
	if enc := namedEncoding(strings.ToLower(strings.TrimSpace(label))); enc != nil {
		return transform.NewReader(input, enc.NewDecoder())
	}
	return input // best effort
}

// latin1Reader transcodes ISO-8859-1 bytes to UTF-8 on the fly.
type latin1Reader struct {
	r   io.Reader
	buf []byte
}

func (l *latin1Reader) Read(p []byte) (int, error) {
	if len(l.buf) > 0 {
		n := copy(p, l.buf)
		l.buf = l.buf[n:]
		return n, nil
	}
	tmp := make([]byte, len(p))
	n, err := l.r.Read(tmp)
	var out []byte
	for _, b := range tmp[:n] {
		if b < 0x80 {
			out = append(out, b)
		} else {
			out = append(out, 0xc0|b>>6, 0x80|b&0x3f)
		}
	}
	n2 := copy(p, out)
	l.buf = out[n2:]
	return n2, err
}

// DecodeRetrievedTextAs is DecodeRetrievedText for a resource whose transport
// named its encoding (the charset of an HTTP Content-Type). F&O 3.1's
// fn:unparsed-text puts that "external encoding information" first, ahead of
// the $encoding argument and of any heuristic (unparsed-text-2002: an ISO-8859-1 page read
// without an $encoding). A charset this function cannot decode falls back to
// DecodeRetrievedText.
func DecodeRetrievedTextAs(b []byte, charset string) string {
	label := strings.ToLower(strings.TrimSpace(charset))
	if label == "" || strings.HasPrefix(label, "utf-16") || label == "utf16" {
		return DecodeRetrievedText(b)
	}
	out, err := io.ReadAll(charsetReader(label, strings.NewReader(string(b))))
	if err != nil {
		return DecodeRetrievedText(b)
	}
	return strings.TrimPrefix(string(out), "\uFEFF")
}

// DecodeRetrievedText decodes the bytes of a retrieved text resource
// (fn:unparsed-text and friends) to a string: a byte-order mark identifies and
// strips itself, and a resource that is not valid UTF-8 but declares an
// encoding in an XML declaration is transcoded from THAT encoding
// (unparsed-text-2001's xiso-8859-1.xml). Bytes that are neither is left
// as-is, for the caller to reject as undecodable.
func DecodeRetrievedText(b []byte) string {
	s := decodeBOM(string(b))
	if utf8.ValidString(s) {
		return s
	}
	label := xmlDeclEncoding(s)
	if label == "" {
		return s
	}
	out, err := io.ReadAll(charsetReader(label, strings.NewReader(s)))
	if err != nil {
		return s
	}
	return string(out)
}

// decodeDeclared is src in UTF-8, read as the encoding its XML declaration
// names, as the tokenizer reads it: the DTD is read before that, and must not
// be read in another encoding.
func decodeDeclared(src string) string {
	enc := xmlDeclOf(src).encoding
	if enc == "" || strings.EqualFold(enc, "utf-8") {
		return src
	}
	end := strings.Index(src, "?>") + 2
	in := strings.NewReader(src[end:])
	out := charsetReader(enc, in)
	if out == io.Reader(in) {
		return src
	}
	all, err := decodeBehind(src, end, out)
	if err != nil {
		return src
	}
	return all
}

// decodeBehind is s with what stands behind pos in UTF-8, as r, a reader of that
// part, gives it.
func decodeBehind(s string, pos int, r io.Reader) (string, error) {
	rest := s[pos:]
	n := len(rest) // no byte of a one-byte encoding gives more than three
	_, latin1 := r.(*latin1Reader)
	if latin1 {
		for i := 0; i < len(rest); i++ {
			n += int(rest[i] >> 7)
		}
	} else {
		n += n / 8
	}
	var b strings.Builder
	b.Grow(pos + n)
	b.WriteString(s[:pos])
	if !latin1 {
		_, err := io.Copy(&b, r)
		return b.String(), err
	}
	from := 0
	for i := 0; i < len(rest); i++ {
		if c := rest[i]; c >= 0x80 {
			b.WriteString(rest[from:i])
			b.WriteByte(0xc0 | c>>6)
			b.WriteByte(0x80 | c&0x3f)
			from = i + 1
		}
	}
	b.WriteString(rest[from:])
	return b.String(), nil
}

// xmlDeclEncoding returns the encoding named by a leading XML declaration, or
// "" when there is none.
func xmlDeclEncoding(s string) string {
	if !strings.HasPrefix(s, "<?xml") {
		return ""
	}
	end := strings.Index(s, "?>")
	if end < 0 {
		return ""
	}
	decl := s[:end]
	i := strings.Index(decl, "encoding")
	if i < 0 {
		return ""
	}
	rest := decl[i+len("encoding"):]
	eq := strings.IndexByte(rest, '=')
	if eq < 0 {
		return ""
	}
	rest = strings.TrimLeft(rest[eq+1:], " \t\r\n")
	if rest == "" || (rest[0] != '"' && rest[0] != '\'') {
		return ""
	}
	q := rest[0]
	rest = rest[1:]
	j := strings.IndexByte(rest, q)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// namedEncoding is the encoding l (in lower case) names: a name registered with IANA, or
// one of those in common use beside them (cp1252, iso8859-15). nil for one nothing here
// can read.
func namedEncoding(l string) encoding.Encoding {
	if enc, err := ianaindex.IANA.Encoding(l); err == nil && enc != nil {
		return enc
	}
	if enc, err := htmlindex.Get(l); err == nil {
		return enc
	}
	return nil
}

// ErrEncoding is the reason for a text that is there, in an encoding nothing here can
// read; ErrOctets for one that is not written in the encoding named.
var (
	ErrEncoding = errors.New("the encoding is not supported")
	ErrOctets   = errors.New("the resource contains octets that are not of the encoding")
)

// DecodeTextIn is DecodeRetrievedText for a caller that names the encoding
// (fn:unparsed-text's $encoding), which counts where the resource itself does
// not say: a byte order mark or an XML declaration comes first (F&O 3.1
// fn:unparsed-text). The error is ErrEncoding or ErrOctets.
func DecodeTextIn(b []byte, label string) (string, error) {
	var enc encoding.Encoding
	l := strings.ToLower(strings.TrimSpace(label))
	switch l {
	case "utf-8", "utf8", "us-ascii", "ascii", "utf-16", "utf-16le", "utf-16be", "utf16",
		"iso-8859-1", "iso8859-1", "latin1", "latin-1", "l1":
	default:
		if enc = namedEncoding(l); enc == nil {
			return "", ErrEncoding
		}
	}
	s := string(b)
	if strings.HasPrefix(s, "\xFF\xFE") || strings.HasPrefix(s, "\xFE\xFF") {
		return decodeUTF16(s)
	}
	if d := decodeBOM(s); d != s {
		return d, nil // (that it is UTF-8 is tested where it is read, as below)
	}
	if xmlDeclEncoding(s) != "" {
		return DecodeRetrievedText(b), nil
	}
	switch l {
	case "utf-8", "utf8":
		return s, nil
	case "us-ascii", "ascii":
		for i := range len(s) {
			if s[i] >= 0x80 {
				return "", ErrOctets
			}
		}
		return s, nil
	case "utf-16", "utf16", "utf-16be":
		return decodeUTF16("\xFE\xFF" + s)
	case "utf-16le":
		return decodeUTF16("\xFF\xFE" + s)
	}
	out, err := io.ReadAll(charsetReader(l, strings.NewReader(s)))
	if err != nil || l != "gb18030" && enc != nil && bytes.ContainsRune(out, utf8.RuneError) {
		return "", ErrOctets // (no other of these encodings has U+FFFD itself)
	}
	return string(out), nil
}

// decodeUTF16 is s, which begins with a byte order mark, in UTF-8.
func decodeUTF16(s string) (string, error) {
	hi := 0
	if s[0] == 0xFF {
		hi = 1
	}
	pending := false // a high surrogate waits for its second half
	for i := 0; i+1 < len(s); i += 2 {
		c := s[i+hi]
		if low := c&0xFC == 0xDC; low != pending {
			return "", ErrOctets
		}
		pending = c&0xFC == 0xD8
	}
	if pending || len(s)%2 != 0 {
		return "", ErrOctets
	}
	return decodeBOM(s), nil
}
