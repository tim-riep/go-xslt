package xpath

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// newJSTokenizer makes the tokenizer for src. A document json.Valid accepts
// is scanned in place (the fast mode below): json.Decoder.Token decodes
// every scalar through Decode, which costs several allocations per token —
// among them a SyntaxError it builds for the byte after a top-level value and
// discards — and was a third of the time of a JSON round trip. A document
// json.Valid rejects goes through the Decoder exactly as before, so the error
// it reports is unchanged.
func newJSTokenizer(src string, opts jsOptions) *jsTokenizer {
	if jsValid(src) {
		return &jsTokenizer{src: src, opts: opts, fast: true, plain: !opts.escape && opts.fallback == nil}
	}
	dec := json.NewDecoder(strings.NewReader(src))
	dec.UseNumber()
	return &jsTokenizer{dec: dec, src: src, opts: opts}
}

// skipSpace moves past JSON whitespace (and, when seps is set, past the ','
// and ':' separators, as Decoder.Token does before a token).
func (t *jsTokenizer) skipSpace(seps bool) {
	for t.pos < len(t.src) {
		switch t.src[t.pos] {
		case ' ', '\t', '\r', '\n':
		case ',', ':':
			if !seps {
				return
			}
		default:
			return
		}
		t.pos++
	}
}

// more is Decoder.More: whether another element follows in the current
// array or object.
func (t *jsTokenizer) more() bool {
	if !t.fast {
		return t.dec.More()
	}
	t.skipSpace(false)
	return t.pos < len(t.src) && t.src[t.pos] != ']' && t.src[t.pos] != '}'
}

// skipClose consumes the ']' or '}' that ends the current array or object.
func (t *jsTokenizer) skipClose() {
	if !t.fast {
		t.dec.Token()
		return
	}
	t.skipSpace(false)
	t.pos++
}

// trailing reports FOJS0001 when the text is not one JSON value: something but
// whitespace follows it (jsCheckTrailing), or it ends within an array or an
// object, which the Decoder's tokens do not tell. jsValid has already ruled both
// out in fast mode.
func (t *jsTokenizer) trailing() error {
	if t.fast {
		return nil
	}
	if err := jsCheckTrailing(t.src, t.dec); err != nil {
		return err
	}
	if !jsValid(t.src) {
		return fmt.Errorf("err:FOJS0001: invalid JSON: unexpected end of the text")
	}
	return nil
}

// fastToken is token for a document jsValid accepted: the same tokens
// Decoder.Token (with UseNumber) yields, boxed from scan's.
func (t *jsTokenizer) fastToken() (json.Token, error) {
	kind, s, err := t.scan()
	switch kind {
	case jsTokString, jsTokPlain:
		return s, err
	case jsTokNumber:
		return json.Number(s), err
	case jsTokTrue:
		return true, err
	case jsTokFalse:
		return false, err
	case jsTokNull, 0:
		return nil, err
	}
	return json.Delim(kind), err
}

// The kinds scan reports, beside the four delimiters '{' '[' '}' ']'.
const (
	jsTokString = '"' // s is the decoded string
	jsTokPlain  = 'p' // a string too, one of bytes below 0x80 without an escape, as written
	jsTokNumber = '0' // s is the number's text
	jsTokTrue   = 't'
	jsTokFalse  = 'f'
	jsTokNull   = 'n'
)

// scan is fastToken's token unboxed: its kind (a delimiter byte or one of
// the jsTok constants, 0 at the end of the input) and, for a string or a
// number, its text — a string decoded by jsUnquote and then jsDecodeString
// from its raw text, or jsTokPlain for a string handed out as written (every
// byte below 0x80, no escape, under options that neither escape nor call a
// fallback), which holds no character to replace. The fast decoders
// (jsParseFast, jsDecodeOrderedFast) read tokens this way, since boxing
// every string and number into a json.Token was an allocation per token.
func (t *jsTokenizer) scan() (kind byte, s string, err error) {
	t.skipSpace(true)
	if t.pos >= len(t.src) {
		return 0, "", errJSEOF
	}
	c := t.src[t.pos]
	switch c {
	case '{', '[', '}', ']':
		t.pos++
		return c, "", nil
	case '"':
		// The scan to the closing quote also learns whether the string is
		// plain: no escape and every byte below 0x80. Such a string is its
		// own decoding (jsUnquote returns it as it is) and, when the options
		// neither escape nor call a fallback, jsDecodeString returns it too
		// (every byte of a valid JSON string below 0x80 is 0x20 or above,
		// an XML character), so it is handed out without the three calls.
		i := t.pos + 1
		plain := true
		for {
			c := t.src[i]
			if c == '"' {
				break
			}
			if c == '\\' {
				i++
				plain = false
			} else if c >= utf8.RuneSelf {
				plain = false
			}
			i++
		}
		raw := t.src[t.pos+1 : i]
		t.pos = i + 1
		if plain && t.plain {
			return jsTokPlain, raw, nil
		}
		s, err := jsDecodeString(raw, jsUnquote(raw), t.opts)
		if err != nil {
			return 0, "", err
		}
		return jsTokString, s, nil
	case 't':
		t.pos += 4
		return jsTokTrue, "", nil
	case 'f':
		t.pos += 5
		return jsTokFalse, "", nil
	case 'n':
		t.pos += 4
		return jsTokNull, "", nil
	}
	i := t.pos + 1
	for i < len(t.src) {
		switch t.src[i] {
		case ' ', '\t', '\r', '\n', ',', ']', '}':
			goto done
		}
		i++
	}
done:
	s = t.src[t.pos:i]
	t.pos = i
	return jsTokNumber, s, nil
}

// errJSEOF is the error token() reports at the end of the input in fast
// mode; the callers only ever ask for a token the grammar promises, so it is
// not reached for a document json.Valid accepted.
var errJSEOF = jsError("unexpected end of JSON input")

type jsError string

func (e jsError) Error() string { return string(e) }

// jsUnquote decodes the raw text of a JSON string that json.Valid accepted,
// exactly as encoding/json does: escapes replaced, a \u escape of an unpaired
// surrogate and a byte sequence that is not UTF-8 both become U+FFFD. A
// string with no escape and only UTF-8 is returned as it is.
func jsUnquote(raw string) string {
	i := 0
	for i < len(raw) && raw[i] != '\\' && raw[i] < utf8.RuneSelf {
		i++
	}
	if i == len(raw) {
		return raw
	}
	if strings.IndexByte(raw[i:], '\\') < 0 && utf8.ValidString(raw[i:]) {
		return raw
	}
	b := make([]byte, 0, len(raw)+2*utf8.UTFMax)
	b = append(b, raw[:i]...)
	for i < len(raw) {
		c := raw[i]
		switch {
		case c == '\\':
			i++
			switch raw[i] {
			case '"', '\\', '/':
				b = append(b, raw[i])
				i++
			case 'b':
				b = append(b, '\b')
				i++
			case 'f':
				b = append(b, '\f')
				i++
			case 'n':
				b = append(b, '\n')
				i++
			case 'r':
				b = append(b, '\r')
				i++
			case 't':
				b = append(b, '\t')
				i++
			case 'u':
				rr := jsHex4(raw[i+1:])
				i += 5
				if utf16.IsSurrogate(rr) {
					rr1 := rune(-1)
					if i+5 < len(raw) && raw[i] == '\\' && raw[i+1] == 'u' {
						rr1 = jsHex4(raw[i+2:])
					}
					if dec := utf16.DecodeRune(rr, rr1); dec != utf8.RuneError {
						i += 6
						b = utf8.AppendRune(b, dec)
						break
					}
					rr = utf8.RuneError
				}
				b = utf8.AppendRune(b, rr)
			}
		case c < utf8.RuneSelf:
			b = append(b, c)
			i++
		default:
			r, size := utf8.DecodeRuneInString(raw[i:])
			if r == utf8.RuneError && size == 1 {
				b = utf8.AppendRune(b, utf8.RuneError)
				i++
				continue
			}
			b = append(b, raw[i:i+size]...)
			i += size
		}
	}
	return string(b)
}

// jsHex4 reads the four hex digits of a \u escape; -1 when s does not start
// with four hex digits.
func jsHex4(s string) rune {
	if len(s) < 4 {
		return -1
	}
	var r rune
	for i := 0; i < 4; i++ {
		c := s[i]
		switch {
		case '0' <= c && c <= '9':
			c -= '0'
		case 'a' <= c && c <= 'f':
			c = c - 'a' + 10
		case 'A' <= c && c <= 'F':
			c = c - 'A' + 10
		default:
			return -1
		}
		r = r*16 + rune(c)
	}
	return r
}

// jsMaxDepth is encoding/json's maxNestingDepth: a value nested deeper is
// invalid to it, so to jsValid.
const jsMaxDepth = 10000

// jsValid reports whether src is valid JSON, and accepts exactly the texts
// json.Valid accepts (TestJSValidMatchesEncodingJSON): a text it accepts is
// scanned in place by fastToken, which relies on every rule below, and a text
// it rejects goes through the Decoder for its error. The rules are
// encoding/json's scanner's, written as one byte loop over the text instead
// of a state function per byte, which was a third of the time of parsing a
// valid text: whitespace is space, tab, CR and LF; a string's bytes are
// anything but a control character, with the escapes \" \\ \/ \b \f \n \r \t
// and \u plus four hex digits (any other byte sequence, UTF-8 or not, is
// accepted); a number is -?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?; the
// literals are true, false and null; an object is {} or "key":value pairs
// separated by commas, an array [] or values separated by commas (no trailing
// comma); the top-level value is followed by whitespace alone; and a value
// nested more than jsMaxDepth containers deep is invalid.
func jsValid(src string) bool {
	const (
		stValue = iota // a value is expected at i
		stKey          // an object key is expected at i
		stEnd          // a value ended at i: what follows depends on the container
	)
	var arr [64]byte
	stack := arr[:0] // the open containers, '{' or '['
	n := len(src)
	i := 0
	for i < n && jsSpaceByte(src[i]) {
		i++
	}
	state := stValue
	for {
		switch state {
		case stValue:
			if i >= n {
				return false
			}
			switch c := src[i]; {
			case c == '{' || c == '[':
				if len(stack) >= jsMaxDepth {
					return false
				}
				stack = append(stack, c)
				i++
				for i < n && jsSpaceByte(src[i]) {
					i++
				}
				if i < n && src[i] == c+2 { // '}' is '{'+2, ']' is '['+2
					i++
					stack = stack[:len(stack)-1]
					state = stEnd
				} else if c == '{' {
					state = stKey
				}
				continue
			case c == '"':
				if i = jsScanString(src, i); i < 0 {
					return false
				}
			case c == '-' || ('0' <= c && c <= '9'):
				if i = jsScanNumber(src, i); i < 0 {
					return false
				}
			case c == 't':
				if !strings.HasPrefix(src[i:], "true") {
					return false
				}
				i += 4
			case c == 'f':
				if !strings.HasPrefix(src[i:], "false") {
					return false
				}
				i += 5
			case c == 'n':
				if !strings.HasPrefix(src[i:], "null") {
					return false
				}
				i += 4
			default:
				return false
			}
			state = stEnd
		case stKey:
			if i >= n || src[i] != '"' {
				return false
			}
			if i = jsScanString(src, i); i < 0 {
				return false
			}
			for i < n && jsSpaceByte(src[i]) {
				i++
			}
			if i >= n || src[i] != ':' {
				return false
			}
			i++
			for i < n && jsSpaceByte(src[i]) {
				i++
			}
			state = stValue
		case stEnd:
			for i < n && jsSpaceByte(src[i]) {
				i++
			}
			if len(stack) == 0 {
				return i == n // only whitespace after the top-level value
			}
			if i >= n {
				return false
			}
			open := stack[len(stack)-1]
			switch src[i] {
			case ',':
				i++
				for i < n && jsSpaceByte(src[i]) {
					i++
				}
				if open == '{' {
					state = stKey
				} else {
					state = stValue
				}
			case open + 2: // the container's own closing bracket
				i++
				stack = stack[:len(stack)-1]
			default:
				return false
			}
		}
	}
}

// jsSpaceByte is encoding/json's isSpace.
func jsSpaceByte(c byte) bool {
	return c <= ' ' && (c == ' ' || c == '\t' || c == '\r' || c == '\n')
}

// jsScanString scans the string literal opening at src[i] and returns the
// offset after its closing quote, or -1 when it is not one encoding/json
// accepts (an unterminated string, a control character, a bad escape).
func jsScanString(src string, i int) int {
	n := len(src)
	for i++; i < n; i++ {
		switch c := src[i]; {
		case c == '"':
			return i + 1
		case c == '\\':
			i++
			if i >= n {
				return -1
			}
			switch src[i] {
			case 'b', 'f', 'n', 'r', 't', '\\', '/', '"':
			case 'u':
				if i+4 >= n || jsHex4(src[i+1:i+5]) < 0 {
					return -1
				}
				i += 4
			default:
				return -1
			}
		case c < 0x20:
			return -1
		}
	}
	return -1
}

// jsScanNumber scans the number literal starting at src[i] (a '-' or a
// digit) and returns the offset after it, or -1 when its form is not
// encoding/json's. What may follow a number is the caller's question: a
// digit after a leading 0 ("01") ends the number there and is then out of
// place.
func jsScanNumber(src string, i int) int {
	n := len(src)
	if src[i] == '-' {
		i++
	}
	switch {
	case i >= n:
		return -1
	case src[i] == '0':
		i++
	case '1' <= src[i] && src[i] <= '9':
		for i++; i < n && '0' <= src[i] && src[i] <= '9'; i++ {
		}
	default:
		return -1
	}
	if i < n && src[i] == '.' {
		i++
		if i >= n || src[i] < '0' || src[i] > '9' {
			return -1
		}
		for i++; i < n && '0' <= src[i] && src[i] <= '9'; i++ {
		}
	}
	if i < n && (src[i] == 'e' || src[i] == 'E') {
		i++
		if i < n && (src[i] == '+' || src[i] == '-') {
			i++
		}
		if i >= n || src[i] < '0' || src[i] > '9' {
			return -1
		}
		for i++; i < n && '0' <= src[i] && src[i] <= '9'; i++ {
		}
	}
	return i
}
