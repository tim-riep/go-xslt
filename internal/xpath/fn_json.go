package xpath

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

func init() {
	coreFuncs["parse-json"] = fnJSParseJSON
	coreFuncs["json-doc"] = fnJSJSONDoc
	coreFuncs["serialize"] = fnJSSerialize
	coreFuncs["json-to-xml"] = fnJSJSONToXML
	coreFuncs["xml-to-json"] = fnJSXMLToJSON
}

// jsXFNS is the namespace URI for the elements produced by fn:json-to-xml and
// consumed by fn:xml-to-json, per the XSLT/XQuery 3.1 serialization spec.
const jsXFNS = "http://www.w3.org/2005/xpath-functions"

// jsObj is an order-preserving JSON object. fn:xml-to-json and the json output
// method must emit map entries in document order, which Go's map type loses.
type jsObj struct {
	// entries are the members in order; the first four live in the
	// object's own array (inline), so an object of up to four members is
	// one allocation with its members, where two lists grown from nothing
	// were eight (parse-json over 20,000 records: a fifth of the run's
	// allocations). A jsObj is only ever used through its pointer.
	entries []jsEntry
	inline  [4]jsEntry
}

// jsSeenLinear is the number of members up to which an object's keys are
// checked for a duplicate by scanning its entries, before a set is built.
const jsSeenLinear = 8

// jsEntry is one member of a jsObj: its key and value.
type jsEntry struct {
	k string
	v any
}

func (o *jsObj) put(k string, v any) {
	if o.entries == nil {
		o.entries = o.inline[:0]
	}
	o.entries = append(o.entries, jsEntry{k, v})
}

// jsEmitOpts carries the per-serialization knobs the JSON writer honours: the
// largest code point the output encoding can carry directly (0 = unrestricted)
// and the use-character-maps mapping, which replaces individual characters
// with arbitrary strings INSTEAD OF the escaping this writer would otherwise
// apply (that is exactly what output-0708's "/" -> "/" map is for: suppressing
// the \/ escape).
type jsEmitOpts struct {
	maxRune rune
	charMap map[string]string
	// indent pretty-prints: each object/array member on its own line, two
	// spaces per level. fn:xml-to-json's 'indent' option asks for it; the
	// exact layout is implementation-defined, so this picks the shape the
	// suite's own round-trip assertion normalises away (whitespace only ever
	// adjacent to one of , : { } [ ]).
	indent bool
	depth  int
}

// jsEmitNewline starts a new pretty-printed line at o's depth. It writes
// nothing at all when indentation is off, so the compact writer is untouched.
func jsEmitNewline(b *strings.Builder, o jsEmitOpts) {
	if !o.indent {
		return
	}
	b.WriteByte('\n')
	for i := 0; i < o.depth; i++ {
		b.WriteString("  ")
	}
}

// jsEmitStringOpts writes a JSON string literal, escaping what JSON requires (",
// \, control characters) plus the solidus, which the JSON output method and
// fn:xml-to-json both render as \/ (xml-to-json-017, serialize-json-127/128)
// — never <, > or &. A code point above o.maxRune (0 = unrestricted) is written
// as \uXXXX, a non-BMP one as a surrogate pair. With use-character-maps a character the
// map covers is replaced by its mapped string VERBATIM, bypassing every escape
// rule below (Serialization 3.1 §9: the character map is consulted first, and
// only unmapped characters go through JSON escaping).
func jsEmitStringOpts(b *strings.Builder, s string, o jsEmitOpts) {
	maxRune := o.maxRune
	b.WriteByte('"')
	if len(o.charMap) == 0 {
		// The common case, without a character map: a run of characters
		// that need no escape is written in one piece, instead of a
		// WriteRune per character. A byte below 0x80 is written as it is
		// unless the switch below would escape it; a longer sequence is
		// decoded, and written as it is when it is a valid character the
		// switch would write back unchanged (a control in 0x7F-0x9F, a
		// code point above maxRune and an invalid byte, which range
		// decodes to U+FFFD and WriteRune encodes, take the switch).
		run := 0
		for i := 0; i < len(s); {
			c := s[i]
			if c < utf8.RuneSelf {
				if jsPlainByte[c] {
					i++
					continue
				}
			} else {
				r, size := utf8.DecodeRuneInString(s[i:])
				if size > 1 && (r > 0x9F) && (maxRune <= 0 || r <= maxRune) {
					i += size
					continue
				}
			}
			b.WriteString(s[run:i])
			r, size := utf8.DecodeRuneInString(s[i:])
			jsEmitEscaped(b, r, maxRune)
			i += size
			run = i
		}
		b.WriteString(s[run:])
		b.WriteByte('"')
		return
	}
	for _, r := range s {
		if rep, ok := o.charMap[string(r)]; ok {
			b.WriteString(rep)
			continue
		}
		jsEmitEscaped(b, r, maxRune)
	}
	b.WriteByte('"')
}

// jsPlainByte marks the bytes below 0x80 that a JSON string literal holds as
// they are: everything from 0x20 up to 0x7E but the quote, the backslash and
// the solidus (jsEmitEscaped escapes the rest).
var jsPlainByte = func() (t [utf8.RuneSelf]bool) {
	for c := 0x20; c < 0x7F; c++ {
		t[c] = c != '"' && c != '\\' && c != '/'
	}
	return
}()

// xmlPlainByte marks the bytes below 0x80 that are XML characters: 0x20 and
// up, tab, line feed and carriage return (isValidXMLChar for the rest).
var xmlPlainByte = func() (t [utf8.RuneSelf]bool) {
	for c := 0x20; c < utf8.RuneSelf; c++ {
		t[c] = true
	}
	t[0x9], t[0xA], t[0xD] = true, true, true
	return
}()

// jsEmitEscaped writes one character of a JSON string literal, escaped as
// jsEmitStringOpts says.
func jsEmitEscaped(b *strings.Builder, r rune, maxRune rune) {
	switch r {
	case '"':
		b.WriteString(`\"`)
	case '\\':
		b.WriteString(`\\`)
	case '/':
		b.WriteString(`\/`)
	case '\n':
		b.WriteString(`\n`)
	case '\r':
		b.WriteString(`\r`)
	case '\t':
		b.WriteString(`\t`)
	case '\b':
		b.WriteString(`\b`)
	case '\f':
		b.WriteString(`\f`)
	default:
		switch {
		case r < 0x20 || (r >= 0x7F && r <= 0x9F):
			// F&O 3.1 §17.5.4 / Serialization 3.1 §9: any other
			// codepoint in 1-31 or 127-159 becomes \uHHHH (upper-case
			// hexadecimal, as xml-to-json requires).
			fmt.Fprintf(b, `\u%04X`, r)
		case maxRune > 0 && r > maxRune && r > 0xFFFF:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(b, `\u%04x\u%04x`, hi, lo)
		case maxRune > 0 && r > maxRune:
			fmt.Fprintf(b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
}

// serAdaptive implements the adaptive output method (Serialization 3.1 §10):
// every item gets a form from which its type is recoverable — maps as
// map{k:v,…}, arrays as [m,…], strings double-quoted with quotes doubled,
// booleans as true()/false(), QNames as Q{uri}local, doubles in e-notation,
// functions as name#arity, attribute nodes as name="value" — items joined by
// the item-separator (default a newline; serialize-adaptive-003/004).
func serAdaptive(in Object, p serParams) (Object, error) {
	sep := "\n"
	if p.hasItemSep {
		sep = p.itemSeparator
	}
	var b strings.Builder
	for i, it := range Items(in) {
		if i > 0 {
			b.WriteString(sep)
		}
		if err := serAdaptiveTo(&b, it, &p, 1); err != nil {
			return nil, err
		}
	}
	return NewString(b.String()), nil
}

// serAdaptiveTo writes an item; what it holds goes straight into b.
func serAdaptiveTo(b *strings.Builder, it Item, p *serParams, depth int) (err error) {
	if depth > xmltree.MaxDepth {
		return errJSNesting()
	}
	switch v := it.(type) {
	case *Map:
		b.WriteString("map{")
		first := true
		v.Range(func(k Item, val Object) bool {
			if !first {
				b.WriteByte(',')
			}
			first = false
			if err = serAdaptiveTo(b, k, p, depth+1); err == nil {
				b.WriteByte(':')
				err = serAdaptiveSeq(b, val, p, depth)
			}
			return err == nil
		})
		b.WriteByte('}')
		return err
	case *Array:
		b.WriteByte('[')
		for i, m := range v.Members() {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := serAdaptiveSeq(b, m, p, depth); err != nil {
				return err
			}
		}
		b.WriteByte(']')
		return nil
	}
	s, err := serAdaptiveItem(it, *p)
	b.WriteString(s)
	return err
}

// serAdaptiveSeq writes a map value or array member: a single item stands
// alone, anything else is parenthesised.
func serAdaptiveSeq(b *strings.Builder, o Object, p *serParams, depth int) error {
	items := Items(o)
	if len(items) == 1 {
		return serAdaptiveTo(b, items[0], p, depth+1)
	}
	b.WriteByte('(')
	for i, it := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		if err := serAdaptiveTo(b, it, p, depth+1); err != nil {
			return err
		}
	}
	b.WriteByte(')')
	return nil
}

// serAdaptivePrefixes maps the well-known function namespaces to their
// conventional prefixes for the name#arity form.
var serAdaptivePrefixes = map[string]string{
	"http://www.w3.org/2005/xpath-functions":       "fn",
	"http://www.w3.org/2005/xpath-functions/math":  "math",
	"http://www.w3.org/2005/xpath-functions/map":   "map",
	"http://www.w3.org/2005/xpath-functions/array": "array",
	"http://www.w3.org/2001/XMLSchema":             "xs",
}

func serAdaptiveDouble(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "INF"
	case math.IsInf(f, -1):
		return "-INF"
	}
	// strconv's 'e' form ("1.5e+06") reshaped to the spec's 1.5e6.
	mant, exp, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	if !strings.Contains(mant, ".") {
		mant += ".0"
	}
	n, _ := strconv.Atoi(exp)
	return mant + "e" + strconv.Itoa(n)
}

func serAdaptiveItem(it Item, p serParams) (string, error) {
	esc := func(s string) string {
		s = strings.ReplaceAll(s, "&", "&amp;")
		s = strings.ReplaceAll(s, "<", "&lt;")
		return strings.ReplaceAll(s, `"`, "&quot;")
	}
	// A character map applies to a string item exactly as to text: the
	// mapped character's replacement goes out raw, inside the quotes
	// (character-map-026: "\&apos;E4").
	quote := func(s string) string {
		if len(p.charMaps) > 0 {
			var b strings.Builder
			for _, r := range s {
				if rep, ok := p.charMaps[string(r)]; ok {
					b.WriteString(rep)
				} else {
					b.WriteRune(r)
				}
			}
			s = b.String()
		}
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	switch v := it.(type) {
	case *xmltree.Node:
		switch v.Kind {
		case xmltree.KindAttribute:
			name := v.Local()
			if v.Prefix() != "" {
				name = v.Prefix() + ":" + name
			} else if v.Space() != "" {
				name = "Q{" + v.Space() + "}" + name
			}
			return name + `="` + esc(v.Value) + `"`, nil
		case xmltree.KindNamespace:
			if v.Local() == "" {
				return `xmlns="` + esc(v.Value) + `"`, nil
			}
			return "xmlns:" + v.Local() + `="` + esc(v.Value) + `"`, nil
		}
		// A node is serialized exactly as the xml output method would, XML
		// declaration included unless omit-xml-declaration says otherwise
		// (output-0721 wants it; result-document-0304 sets the parameter
		// precisely to suppress it). fn:serialize's own parameter reader
		// defaults omit-xml-declaration to yes, so the function form is
		// unaffected. The character map is handed to the xml serializer, which
		// applies it INSTEAD of escaping (a pre-mapped tree would have its
		// replacement text escaped again: character-map-026's &apos;).
		// The other parameters are passed on too, but for the byte order mark
		// (§10.1).
		if err := p.conflict(true); err != nil {
			return "", err
		}
		opts := p.options("xml")
		if p.doctypeSystem != "" || p.standalone != "" {
			if err := serCheckDocument([]Item{v}, &p); err != nil {
				return "", err
			}
		}
		return serNode(v, opts)
	case *Map, *Array:
		var b strings.Builder
		err := serAdaptiveTo(&b, it, &p, 1)
		return b.String(), err
	case *Function:
		name := "(anonymous-function)"
		if v.Name != "" {
			if pfx, ok := serAdaptivePrefixes[v.NS]; ok {
				name = pfx + ":" + v.Name
			} else if v.NS != "" {
				name = "Q{" + v.NS + "}" + v.Name
			} else {
				name = v.Name
			}
		}
		return name + "#" + strconv.Itoa(v.Arity), nil
	case *Atomic:
		switch {
		case v.T == XSboolean:
			if v.Bool() {
				return "true()", nil
			}
			return "false()", nil
		case v.T == XSqname || v.T == XSnotation:
			return "Q{" + v.qnv().Space + "}" + v.qnv().Local, nil
		case v.T == XSdouble:
			return serAdaptiveDouble(v.Float()), nil
		case v.T == XSdecimal || isIntegerType(v.T):
			// §10: "An instance of xs:integer or xs:decimal is serialized
			// by converting the value to a string using the fn:string
			// function" (xs:decimal('5') is 5, not 5.0).
			return v.Lexical(), nil
		case v.T == XSuntypedAtomic || v.T == XSanyURI || isStringType(v.T):
			return quote(v.Lexical()), nil
		}
		// §10: "An atomic value of any other type is serialized using the
		// syntax of a constructor function: xs:TYPE("VAL") where TYPE is the
		// name of the primitive type" — xs:float, the date/time, duration,
		// g* and binary types.
		prim := v.T
		switch prim {
		case XSdateTimeStamp:
			prim = XSdateTime
		case XSyearMonthDuration, XSdayTimeDuration:
			prim = XSduration
		}
		return prim.String() + `("` + v.Lexical() + `")`, nil
	case string:
		return quote(v), nil
	case bool:
		if v {
			return "true()", nil
		}
		return "false()", nil
	case float64:
		return serAdaptiveDouble(v), nil
	}
	return itemString(it), nil
}

// jsMarshalNumber renders a JSON number from a float64 using the XPath
// xs:double canonical string form (1E6 -> "1.0E6", -1E-6 -> "-0.000001").
func jsMarshalNumber(f float64) (string, error) {
	// JSON has no representation for NaN or infinity — serializing one is an
	// error (serialize-json-122).
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", fmt.Errorf("err:SERE0020: cannot serialize %v to JSON", f)
	}
	return formatDouble(f, 64), nil
}

// jsDecodeOrdered decodes a JSON value into the order-preserving Go graph
// (jsObj / []any / json.RawMessage / string / bool / nil), used by json-to-xml so
// object members keep document order (Go's map decoding would lose it).
//
// It reads through a jsTokenizer rather than the raw json.Decoder so every
// string goes through jsDecodeString: that is what applies the escape /
// fallback options and what replaces a character JSON allows but XML does not
// with U+FFFD (json-to-xml-error-015's \u0000).
func jsDecodeOrdered(t *jsTokenizer) (any, error) {
	if t.fast {
		return jsDecodeOrderedFast(t)
	}
	tok, err := t.token()
	if err != nil {
		return nil, jsParseErr(err)
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			o := &jsObj{}
			for t.more() {
				kt, err := t.token()
				if err != nil {
					return nil, jsParseErr(err)
				}
				key, _ := kt.(string)
				val, err := jsDecodeOrdered(t)
				if err != nil {
					return nil, err
				}
				// With escape=false (the default) a codepoint that is not a
				// permitted XML character becomes U+FFFD, exactly as
				// fn:parse-json's own decoder does — otherwise it reaches the
				// result tree and makes it unserializable (error-3250a).
				o.put(jsReplaceInvalidXML(key), val)
			}
			t.skipClose() // consume '}'
			return o, nil
		case '[':
			arr := []any{}
			for t.more() {
				m, err := jsDecodeOrdered(t)
				if err != nil {
					return nil, err
				}
				arr = append(arr, m)
			}
			t.skipClose() // consume ']'
			return arr, nil
		}
	case json.Number:
		return json.RawMessage(string(v)), nil
	case string:
		return v, nil
	case bool:
		return v, nil
	case nil:
		return nil, nil
	}
	return nil, nil
}

// jsDecodeOrderedFast is jsDecodeOrdered reading the fast scanner's tokens
// unboxed (jsTokenizer.scan); it builds exactly what jsDecodeOrdered builds
// from the same text (TestJSONFastScannerMatchesDecoder).
func jsDecodeOrderedFast(t *jsTokenizer) (any, error) {
	kind, s, err := t.scan()
	if err != nil {
		return nil, jsParseErr(err)
	}
	switch kind {
	case '{':
		o := &jsObj{}
		for t.more() {
			kk, key, err := t.scan()
			if err != nil {
				return nil, jsParseErr(err)
			}
			val, err := jsDecodeOrderedFast(t)
			if err != nil {
				return nil, err
			}
			if kk != jsTokPlain {
				// A key handed out as written holds nothing to replace.
				key = jsReplaceInvalidXML(key)
			}
			o.put(key, val)
		}
		t.skipClose() // consume '}'
		return o, nil
	case '[':
		arr := []any{}
		for t.more() {
			m, err := jsDecodeOrderedFast(t)
			if err != nil {
				return nil, err
			}
			arr = append(arr, m)
		}
		t.skipClose() // consume ']'
		return arr, nil
	case jsTokNumber:
		return json.RawMessage(s), nil
	case jsTokString, jsTokPlain:
		return s, nil
	case jsTokTrue:
		return true, nil
	case jsTokFalse:
		return false, nil
	}
	return nil, nil
}

// jsDedupFirst drops every object member whose key repeats an earlier one, at
// every level (duplicates="use-first" — json-to-xml-duplicates-001). The
// default for fn:json-to-xml is "retain", the only setting under which the XML
// representation can actually show the duplicates, so this runs only when
// use-first is asked for.
func jsDedupFirst(v any) any {
	switch t := v.(type) {
	case *jsObj:
		out := &jsObj{}
		seen := map[string]bool{}
		for i := range t.entries {
			k := t.entries[i].k
			if seen[k] {
				continue
			}
			seen[k] = true
			out.put(k, jsDedupFirst(t.entries[i].v))
		}
		return out
	case []any:
		for i, m := range t {
			t[i] = jsDedupFirst(m)
		}
		return t
	}
	return v
}

// jsIsEmpty reports whether the argument is an absent/empty sequence.
func jsIsEmpty(o Object) bool {
	if o == nil {
		return true
	}
	return len(Items(o)) == 0
}

// jsCheckTrailing reports FOJS0001 when anything but JSON whitespace follows
// the value the decoder has just consumed. (Decoder.More is not the right
// test: it answers false for a stray '}' — fn-parse-json-914 — and a token
// stream happily continues past "-0" into "0" — json-to-xml-error-029.)
func jsCheckTrailing(s string, dec *json.Decoder) error {
	off := dec.InputOffset()
	if off < 0 || off > int64(len(s)) {
		return nil
	}
	if strings.Trim(s[off:], " \t\r\n") != "" {
		return fmt.Errorf("err:FOJS0001: invalid JSON: trailing content")
	}
	return nil
}

// jsOptions holds the resolved fn:parse-json $options.
type jsOptions struct {
	duplicates string    // reject | use-first | use-last | use-any
	escape     bool      // represent special characters as JSON escapes in the result
	fallback   *Function // escape=false: called with the escape sequence of a non-XML character
}

// jsReadOptions resolves the $options map of fn:parse-json, validating values.
func jsReadOptions(o Object) (jsOptions, error) {
	opts := jsOptions{duplicates: "use-first"}
	m, ok := firstItem(o).(*Map)
	if !ok {
		return opts, nil
	}
	if d, present, err := stringOption(m, "duplicates"); err != nil {
		return opts, err
	} else if present {
		switch d {
		case "reject", "use-first", "use-last":
			opts.duplicates = d
		default:
			return opts, fmt.Errorf("err:FOJS0005: invalid value %q for option 'duplicates'", d)
		}
	}
	// Option-map VALUE TYPING. F&O 3.1 §17.1 splits the two failure modes: a
	// value of the WRONG TYPE is XPTY0004 (the option map is checked against
	// the function's declared record type), while a value of the right type
	// that is not one of the allowed values — "duplicates" above — is
	// FOJS0005. liberal/validate/escape each take exactly one xs:boolean, so
	// (), a two-item sequence and a string are all XPTY0004
	// (json-doc-error-012..015, json-to-xml-error-020/022/023/025/026/027).
	for _, key := range []string{"liberal", "validate", "escape"} {
		b, present, err := jsBoolOption(m, key)
		if err != nil {
			return opts, err
		}
		if present && key == "escape" {
			opts.escape = b
		}
	}
	fn, err := jsFallbackOption(m)
	if err != nil {
		return opts, err
	}
	opts.fallback = fn
	return opts, nil
}

// stringOption reads the option key of an options map whose type is xs:string
// (F&O 3.1 §1.5: converted by the function conversion rules). It reports whether
// the option was given at all.
func stringOption(m *Map, key string) (val string, present bool, err error) {
	k := NewString(key)
	if !m.Contains(k) {
		return "", false, nil
	}
	atom, n, err := optionAtom(m.Get(k))
	if err != nil {
		return "", true, err
	}
	if n != 1 {
		return "", true, fmt.Errorf("err:XPTY0004: option %q must be a single xs:string", key)
	}
	switch a := atom.(type) {
	case string:
		return a, true, nil
	case *Atomic:
		if isStringType(a.T) || a.T == XSuntypedAtomic || a.T == XSanyURI {
			return a.Lexical(), true, nil
		}
		return "", true, fmt.Errorf("err:XPTY0004: option %q must be an xs:string, not %s", key, a.T)
	}
	return "", true, fmt.Errorf("err:XPTY0004: option %q must be an xs:string", key)
}

// optionAtom atomizes the value of an option and returns the first item and the
// number of items.
func optionAtom(v Object) (Item, int, error) {
	switch v := v.(type) {
	case *Atomic:
		return v, 1, nil
	case Sequence:
		if len(v) == 1 {
			if a, ok := v[0].(*Atomic); ok {
				return a, 1, nil
			}
		}
	}
	atoms, err := Atomize(v)
	if err != nil || len(atoms) == 0 {
		return nil, 0, err
	}
	return atoms[0], len(atoms), nil
}

// jsFallbackOption reads the option "fallback" of the JSON functions, one function
// of one argument (json-to-xml-error-041; a map is such a function), which makes
// sense only without escape=true (json-doc-027, json-to-xml-027).
func jsFallbackOption(m *Map) (*Function, error) {
	k := NewString("fallback")
	if !m.Contains(k) {
		return nil, nil
	}
	items := Items(m.Get(k))
	if len(items) != 1 {
		return nil, fmt.Errorf("err:XPTY0004: option \"fallback\" must be a single function")
	}
	fn, ok := asFunc(items[0])
	if !ok {
		return nil, fmt.Errorf("err:XPTY0004: option \"fallback\" must be a function")
	}
	if fn.Arity != 1 {
		return nil, fmt.Errorf("err:XPTY0004: the fallback function must have arity 1")
	}
	if esc, _, err := jsBoolOption(m, "escape"); err != nil {
		return nil, err
	} else if esc {
		return nil, fmt.Errorf("err:FOJS0005: options \"escape\" and \"fallback\" cannot be combined")
	}
	return fn, nil
}

// jsBoolOption reads one xs:boolean-valued entry from a JSON function's option
// map. It reports whether the key was present at all (a key bound to the empty
// sequence IS present — and is a type error, since the empty sequence does not
// match the required single xs:boolean).
func jsBoolOption(m *Map, key string) (val, present bool, err error) {
	k := NewString(key)
	if !m.Contains(k) {
		return false, false, nil
	}
	item, n, err := optionAtom(m.Get(k))
	if err != nil {
		return false, true, err
	}
	if n != 1 {
		return false, true, fmt.Errorf("err:XPTY0004: option %q must be a single xs:boolean", key)
	}
	switch b := item.(type) {
	case bool:
		return b, true, nil
	case *Atomic:
		if b.T == XSboolean {
			return b.Bool(), true, nil
		}
		if b.T == XSuntypedAtomic { // F&O 3.1 §1.5: the function conversion rules
			bv, err := CastTo(b, XSboolean)
			if err != nil {
				return false, true, err
			}
			return bv.Bool(), true, nil
		}
	}
	return false, true, fmt.Errorf("err:XPTY0004: option %q must be an xs:boolean", key)
}

// jsTokenizer wraps a json.Decoder so that string tokens can be re-derived
// from their RAW source text: encoding/json has already validated the string
// (so the raw form is well-formed) but has also unescaped it and replaced an
// unpaired surrogate escape with U+FFFD, which loses exactly what the
// escape/fallback options need to see (json-doc-019/021/024/025/026/039).
type jsTokenizer struct {
	dec  *json.Decoder // nil in fast mode
	src  string
	prev int64 // input offset after the previous token
	opts jsOptions
	// fast is set when src is known to be valid JSON (newJSTokenizer): the
	// tokens then come from fastToken, scanning src at pos, not from dec.
	fast bool
	// plain, in fast mode, says the options neither escape nor call a
	// fallback, so a string without escapes and of bytes below 0x80 is its
	// own decoded value (fastToken).
	plain bool
	pos   int
	// keys are the atoms of the last object keys put into a map (keyAtom):
	// the records of a JSON array repeat the same few keys, and an atom per
	// member was an allocation per member.
	keys    [8]jsKeyAtom
	keyNext int
	// members is jsParseFast's stack of the members of the objects being
	// read, the innermost object's on top: an object's map is made once its
	// member count is known.
	members []jsMember
}

// jsMember is one object member on jsTokenizer.members.
type jsMember struct {
	key string
	val Object
}

// jsKeyAtom is one remembered key: its string and its xs:string atom.
type jsKeyAtom struct {
	s string
	a *Atomic
}

// keyAtom returns the xs:string atom of the object key s, the one made for
// an earlier member of the same key when that is among the last eight
// remembered (an atom is never changed once made, so one key item in
// several maps is as good as one per map).
func (t *jsTokenizer) keyAtom(s string) *Atomic {
	for i := range t.keys {
		if e := &t.keys[i]; e.a != nil && e.s == s {
			return e.a
		}
	}
	a := NewString(s)
	t.keys[t.keyNext] = jsKeyAtom{s, a}
	t.keyNext = (t.keyNext + 1) % len(t.keys)
	return a
}

func (t *jsTokenizer) token() (json.Token, error) {
	if t.fast {
		return t.fastToken()
	}
	tok, err := t.dec.Token()
	if err != nil {
		return nil, err
	}
	end := t.dec.InputOffset()
	if s, ok := tok.(string); ok {
		// Between two tokens only whitespace, ',' and ':' occur, so the first
		// '"' at or after prev opens this string; end-1 is its closing quote.
		start := strings.IndexByte(t.src[t.prev:end], '"')
		if start >= 0 && int64(start)+t.prev+1 <= end-1 {
			raw := t.src[t.prev+int64(start)+1 : end-1]
			s, err = jsDecodeString(raw, s, t.opts)
			if err != nil {
				return nil, err
			}
		}
		tok = s
	}
	t.prev = end
	return tok, nil
}

// jsDecodeString produces the XDM string for a JSON string whose raw (still
// escaped) source text is raw and whose plain decoding is decoded:
//   - default:        decoded, non-XML characters replaced by U+FFFD;
//   - escape=true:    special characters (controls, non-XML characters incl.
//     unpaired surrogates, backslash) re-escaped in JSON form, all else literal;
//   - fallback given: each non-XML character replaced by fallback(escape-seq).
func jsDecodeString(raw, decoded string, opts jsOptions) (string, error) {
	if !opts.escape && opts.fallback == nil {
		return jsReplaceInvalidXML(decoded), nil
	}
	var b strings.Builder
	emit := func(r rune, seq string) error {
		switch {
		case opts.escape:
			switch {
			case r == '\\':
				b.WriteString(`\\`)
			case r == '\b':
				b.WriteString(`\b`)
			case r == '\f':
				b.WriteString(`\f`)
			case r == '\n':
				b.WriteString(`\n`)
			case r == '\r':
				b.WriteString(`\r`)
			case r == '\t':
				b.WriteString(`\t`)
			case r < 0x20 || (r >= 0x7F && r <= 0x9F) || !isValidXMLChar(r):
				if r > 0xFFFF {
					r1, r2 := utf16.EncodeRune(r)
					fmt.Fprintf(&b, `\u%04X\u%04X`, r1, r2)
				} else {
					fmt.Fprintf(&b, `\u%04X`, r)
				}
			default:
				b.WriteRune(r)
			}
		case isValidXMLChar(r):
			b.WriteRune(r)
		default:
			if seq == "" {
				seq = fmt.Sprintf(`\u%04X`, r)
			}
			res, err := opts.fallback.Call([]Object{NewString(seq)})
			if err != nil {
				return err
			}
			// The option is a function(xs:string) as xs:string (F&O 3.1 §17.5.1),
			// which holds for what a coerced function returns, too.
			items, err := Atomize(res)
			if err != nil {
				return err
			}
			if len(items) == 1 {
				if a, ok := items[0].(*Atomic); ok &&
					(isStringType(a.T) || a.T == XSuntypedAtomic || a.T == XSanyURI) {
					b.WriteString(a.Lexical())
					return nil
				}
			}
			return fmt.Errorf("err:XPTY0004: the fallback function must return one xs:string")
		}
		return nil
	}
	hex4 := func(s string) (rune, bool) {
		if len(s) < 4 {
			return 0, false
		}
		v, err := strconv.ParseUint(s[:4], 16, 16) // four hex digits: at most 0xFFFF
		return rune(v), err == nil
	}
	for i := 0; i < len(raw); {
		if raw[i] != '\\' || i+1 >= len(raw) {
			r, size := utf8.DecodeRuneInString(raw[i:])
			if err := emit(r, ""); err != nil {
				return "", err
			}
			i += size
			continue
		}
		var r rune
		seq := raw[i : i+2]
		switch raw[i+1] {
		case 'n':
			r = '\n'
		case 'r':
			r = '\r'
		case 't':
			r = '\t'
		case 'b':
			r = '\b'
		case 'f':
			r = '\f'
		case '"':
			r = '"'
		case '\\':
			r = '\\'
		case '/':
			r = '/'
		case 'u':
			cp, ok := hex4(raw[i+2:])
			if !ok {
				return "", fmt.Errorf("err:FOJS0001: invalid JSON: bad \\u escape")
			}
			seq = raw[i : i+6]
			r = cp
			if utf16.IsSurrogate(cp) && cp < 0xDC00 && i+12 <= len(raw) && raw[i+6] == '\\' && raw[i+7] == 'u' {
				if lo, ok := hex4(raw[i+8:]); ok && lo >= 0xDC00 && lo <= 0xDFFF {
					r = utf16.DecodeRune(cp, lo)
					seq = raw[i : i+12]
				}
			}
			if utf16.IsSurrogate(r) {
				// unpaired surrogate: not an XML character
				if err := emit(r, seq); err != nil {
					return "", err
				}
				i += len(seq)
				continue
			}
		default:
			return "", fmt.Errorf("err:FOJS0001: invalid JSON: invalid escape \\%c", raw[i+1])
		}
		if err := emit(r, seq); err != nil {
			return "", err
		}
		i += len(seq)
	}
	return b.String(), nil
}

// jsParseErr wraps a tokenizer error as FOJS0001 unless it already carries an
// XPath error code (a fallback function's own dynamic error must propagate).
func jsParseErr(err error) error {
	if strings.HasPrefix(err.Error(), "err:") {
		return err
	}
	return fmt.Errorf("err:FOJS0001: invalid JSON: %v", err)
}

// jsReplaceInvalidXML replaces each codepoint that is not a valid XML
// character with U+FFFD (the parse-json default when unescaping).
func jsReplaceInvalidXML(s string) string {
	// Bytes below 0x80 are checked as bytes (every string of a JSON
	// document goes through here, most of them ASCII); the first other
	// byte hands the rest to the rune loop.
	i := 0
	for i < len(s) && s[i] < utf8.RuneSelf && xmlPlainByte[s[i]] {
		i++
	}
	if i == len(s) {
		return s
	}
	needs := false
	for _, r := range s[i:] {
		if !isValidXMLChar(r) {
			needs = true
			break
		}
	}
	if !needs {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if isValidXMLChar(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune('�')
		}
	}
	return b.String()
}

// isValidXMLChar reports whether r is a legal XML 1.0 character.
func isValidXMLChar(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

// jsParseWithOptions parses JSON honouring the parse-json $options: the
// duplicate-key policy (a token stream lets duplicate object keys be detected
// and resolved rather than silently last-wins) and the escape/fallback string
// handling (jsTokenizer / jsDecodeString).
func jsParseWithOptions(s string, opts jsOptions) (Object, error) {
	// A leading byte order mark is ignored (F&O 3.1 §17.5.1).
	s = strings.TrimPrefix(s, "\uFEFF")
	tz := newJSTokenizer(s, opts)
	v, err := jsParseToken(tz, opts)
	if err != nil {
		return nil, err
	}
	if err := tz.trailing(); err != nil {
		return nil, err
	}
	return v, nil
}

func jsParseToken(dec *jsTokenizer, opts jsOptions) (Object, error) {
	if dec.fast {
		return jsParseFast(dec, opts)
	}
	tok, err := dec.token()
	if err != nil {
		return nil, jsParseErr(err)
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := NewMap()
			for dec.more() {
				kt, err := dec.token()
				if err != nil {
					return nil, jsParseErr(err)
				}
				key, _ := kt.(string)
				val, err := jsParseToken(dec, opts)
				if err != nil {
					return nil, err
				}
				if skip, err := jsPutMember(dec, m, new(hentry), key, val, opts); err != nil {
					return nil, err
				} else if skip {
					continue
				}
			}
			if _, err := dec.token(); err != nil { // consume '}'
				return nil, jsParseErr(err)
			}
			return m, nil
		case '[':
			members := []Object{}
			for dec.more() {
				v, err := jsParseToken(dec, opts)
				if err != nil {
					return nil, err
				}
				members = append(members, v)
			}
			if _, err := dec.token(); err != nil { // consume ']'
				return nil, jsParseErr(err)
			}
			return NewArray(members), nil
		}
	case string:
		// Already decoded per the options by the tokenizer (jsDecodeString):
		// by default a non-XML character (U+0000, U+FFFF, backspace, unpaired
		// surrogate) became U+FFFD (fn-parse-json-053/055/056/058).
		return NewString(t), nil
	case json.Number:
		return jsNumberValue(string(t)), nil
	case bool:
		return NewBool(t), nil
	case nil:
		return emptySeq, nil
	}
	return emptySeq, nil
}

// jsPutMember puts the member key:val into m under the duplicates option,
// or reports that the member is to be skipped (use-first, use-any) or the
// FOJS0003 of reject. A key is a duplicate when the map holds it: m is keyed
// by exactly the strings put so far (a set of seen keys beside it cost a map
// per object and a probe per key). use-last, the default branch, needs no
// test: Put replaces. e is the entry's room (Map.fill).
func jsPutMember(dec *jsTokenizer, m *Map, e *hentry, key string, val Object, opts jsOptions) (skip bool, err error) {
	switch opts.duplicates {
	case "reject":
		if m.hasStringKey(key) {
			return false, fmt.Errorf("err:FOJS0003: duplicate key %q in JSON object", key)
		}
	case "use-first", "use-any":
		if m.hasStringKey(key) {
			return true, nil // keep the first occurrence
		}
	}
	m.fill(e, dec.keyAtom(key), val)
	return false, nil
}

// jsNumberValue is the xs:double of a JSON number's text. F&O 3.1 §17.4.2:
// out-of-range values become +INF/-INF (ParseFloat already returns ±Inf
// alongside ErrRange), never an error.
func jsNumberValue(text string) Object {
	f, perr := strconv.ParseFloat(text, 64)
	if perr != nil && !errors.Is(perr, strconv.ErrRange) {
		return NewDouble(0)
	}
	return NewDouble(f)
}

// jsParseFast is jsParseToken reading the fast scanner's tokens unboxed
// (jsTokenizer.scan); it builds exactly what jsParseToken builds from the
// same text (TestJSONFastScannerMatchesDecoder).
func jsParseFast(dec *jsTokenizer, opts jsOptions) (Object, error) {
	kind, s, err := dec.scan()
	if err != nil {
		return nil, jsParseErr(err)
	}
	switch kind {
	case '{':
		if opts.duplicates == "reject" {
			// A duplicate is an error where it is met, before the members
			// after it are read (one in a nested object among them could
			// be another): the members go into the map as they come.
			m := NewMap()
			for dec.more() {
				_, key, err := dec.scan()
				if err != nil {
					return nil, jsParseErr(err)
				}
				val, err := jsParseFast(dec, opts)
				if err != nil {
					return nil, err
				}
				if _, err := jsPutMember(dec, m, new(hentry), key, val, opts); err != nil {
					return nil, err
				}
			}
			dec.skipClose() // consume '}'
			return m, nil
		}
		// The members are read first, onto the tokenizer's stack (a nested
		// object's go above them and are taken off again), so the map is
		// made with room for them all (NewMapSized) and put in the same
		// order as before: no error can come between, the text being valid.
		base := len(dec.members)
		for dec.more() {
			_, key, err := dec.scan()
			if err != nil {
				return nil, jsParseErr(err)
			}
			val, err := jsParseFast(dec, opts)
			if err != nil {
				return nil, err
			}
			dec.members = append(dec.members, jsMember{key, val})
		}
		dec.skipClose() // consume '}'
		members := dec.members[base:]
		m, room := newMapBlock(len(members))
		for i := range members {
			jsPutMember(dec, m, &room[i], members[i].key, members[i].val, opts)
		}
		clear(members)
		dec.members = dec.members[:base]
		return m, nil
	case '[':
		members := []Object{}
		for dec.more() {
			v, err := jsParseFast(dec, opts)
			if err != nil {
				return nil, err
			}
			members = append(members, v)
		}
		dec.skipClose() // consume ']'
		return NewArray(members), nil
	case jsTokString, jsTokPlain:
		return NewString(s), nil
	case jsTokNumber:
		return jsNumberValue(s), nil
	case jsTokTrue:
		return NewBool(true), nil
	case jsTokFalse:
		return NewBool(false), nil
	}
	return emptySeq, nil
}

// fnJSParseJSON implements fn:parse-json($json as xs:string?, $options?).
// An empty/absent input yields an empty sequence.
func fnJSParseJSON(ctx *Context, args []Object) (Object, error) {
	in := arg(args, 0)
	if jsIsEmpty(in) {
		return emptySeq, nil
	}
	opts, err := jsReadOptions(arg(args, 1))
	if err != nil {
		return nil, err
	}
	return jsParseWithOptions(ToString(in), opts)
}

// fnJSJSONDoc implements fn:json-doc($href as xs:string?, $options?): the
// text at $href (via the host Resolver — FOTS supplies its resources that
// way) parsed as JSON.
func fnJSJSONDoc(ctx *Context, args []Object) (Object, error) {
	in := arg(args, 0)
	if jsIsEmpty(in) {
		return emptySeq, nil
	}
	uri := ToString(in)
	if ctx == nil || ctx.Resolver == nil {
		return nil, fmt.Errorf("err:FOUT1170: cannot retrieve %q (no resolver)", uri)
	}
	uri = resolveAgainstBase(ctx.StaticBase(), uri)
	if strings.ContainsRune(uri, '#') {
		return nil, fmt.Errorf("err:FOUT1170: json-doc URI %q contains a fragment identifier", uri)
	}
	s, ok := ctx.Resolver.ResolveText(uri)
	if !ok {
		return nil, fmt.Errorf("err:FOUT1170: cannot retrieve %q%s", uri, WhyMissing(ctx.Resolver))
	}
	opts, err := jsReadOptions(arg(args, 1))
	if err != nil {
		return nil, err
	}
	return jsParseWithOptions(s, opts)
}

// serParams holds the resolved fn:serialize output parameters we honour.
type serParams struct {
	method        string // xml | html | xhtml | text | json | adaptive
	indent        bool
	omitXMLDecl   bool
	itemSeparator string
	hasItemSep    bool
	charMaps      map[string]string // use-character-maps: char -> replacement
	standalone    string            // "yes" | "no"; "" omits the pseudo-attribute
	cdataElems    []xmltree.Name    // cdata-section-elements
	suppressInd   []xmltree.Name    // suppress-indentation
	htmlVersion   string            // html-version (or version under the html method)
	version       string
	noContentType bool   // include-content-type="no"
	allowDup      bool   // allow-duplicate-names (json)
	nodeMethod    string // json-node-output-method
	encoding      string
	undeclarePfx  bool // undeclare-prefixes
	doctypePublic string
	doctypeSystem string
	normForm      string // normalization-form
	mediaType     string // media-type
	noEscapeURI   bool   // escape-uri-attributes="no"
}

// options is what the serializer is told for a method that writes nodes.
func (p *serParams) options(method string) xmltree.SerializeOptions {
	o := xmltree.SerializeOptions{
		Method:              method,
		Indent:              p.indent,
		OmitXMLDeclaration:  p.omitXMLDecl,
		Encoding:            p.encoding,
		Standalone:          p.standalone,
		CDATAElements:       p.cdataElems,
		SuppressIndentation: p.suppressInd,
		XMLVersion:          p.version,
		UndeclarePrefixes:   p.undeclarePfx,
		CharacterMap:        serCharMap(p.charMaps),
		DoctypePublic:       p.doctypePublic,
		DoctypeSystem:       p.doctypeSystem,
		NormalizationForm:   p.normForm,
	}
	if method == "html" || method == "xhtml" {
		o.HTMLVersion = p.htmlVersion
		o.IncludeContentType = !p.noContentType
		o.MediaType = p.mediaType
		o.NoEscapeURIAttributes = p.noEscapeURI
	}
	return o
}

// conflict reports parameters that contradict one another, or that the method
// cannot follow.
func (p *serParams) conflict(xmlLike bool) error {
	if (p.method == "html" || p.method == "text") && p.encoding != "" && !xmltree.OutputEncodingSupported(p.encoding) {
		return fmt.Errorf("err:SESU0007: unsupported encoding %q", p.encoding) // the xml methods take UTF-8 (§5.1.3)
	}
	if !xmlLike {
		return nil
	}
	if p.undeclarePfx && (p.version == "" || p.version == "1.0") { // Serialization 3.1 §5.1.8
		return fmt.Errorf("err:SEPM0010: undeclare-prefixes=yes requires version 1.1")
	}
	if p.omitXMLDecl { // Serialization 3.1 §5.1.7
		if p.standalone != "" {
			return fmt.Errorf("err:SEPM0009: omit-xml-declaration=yes is incompatible with standalone=%q", p.standalone)
		}
		if p.doctypeSystem != "" && p.version != "" && p.version != "1.0" {
			return fmt.Errorf("err:SEPM0009: omit-xml-declaration=yes is incompatible with doctype-system at version %q", p.version)
		}
	}
	return nil
}

// serNode writes one node, or reports what its output method cannot write. The
// encoding is the caller's to check: it does not apply to the adaptive method
// (Serialization 3.1 §10.1.3).
// beginsContent reports whether an element, or text other than white space, is
// among what n writes at the top: no DOCTYPE follows it (Serialization 3.1
// §6.1.7, §7.4.6).
func beginsContent(n *xmltree.Node) bool {
	switch n.Kind {
	case xmltree.KindElement:
		return true
	case xmltree.KindText:
		return xmltree.TrimSpace(n.Value) != ""
	case xmltree.KindDocument:
		return slices.ContainsFunc(n.Children, beginsContent)
	}
	return false
}

func serNode(n *xmltree.Node, opts xmltree.SerializeOptions) (string, error) {
	if opts.Method == "html" && !xmltree.HTMLVersion5(opts) && xmltree.HasC1Control(n) {
		return "", fmt.Errorf("err:SERE0014: the html output method cannot represent a #x7F-#x9F character")
	}
	out, seen := xmltree.SerializeChecking(n, opts)
	if seen {
		if opts.Method == "html" {
			if xmltree.PIContainsGT(n) {
				return "", fmt.Errorf(`err:SERE0015: the html output method cannot represent ">" inside a processing instruction`)
			}
		} else if xmltree.TrimSpace(opts.XMLVersion) != "1.1" {
			if c, bad := xmltree.IllegalXML10Char(n); bad {
				return "", fmt.Errorf("err:SERE0006: character #x%X cannot be serialized as XML 1.0", c)
			}
		}
	}
	return out, nil
}

// serBool interprets a serialization-parameter boolean ("yes"/"no"/"true"/"false").
func serBool(s string) bool { return s == "yes" || s == "true" || s == "1" }

// serApply sets one string-valued parameter; it is the common tail of the map
// and element forms (the QName-list parameters are collected by the callers).
func serApply(p *serParams, name, val string) error {
	switch name {
	case "method":
		p.method = val
	case "indent":
		p.indent = serBool(val)
	case "omit-xml-declaration":
		p.omitXMLDecl = serBool(val)
	case "item-separator":
		p.itemSeparator, p.hasItemSep = val, true
	case "standalone":
		switch val {
		case "yes", "true", "1":
			p.standalone = "yes"
		case "no", "false", "0":
			p.standalone = "no"
		case "omit":
			p.standalone = ""
		default:
			return fmt.Errorf("err:SEPM0016: standalone must be yes, no or omit, got %q", val)
		}
	case "html-version":
		p.htmlVersion = val
	case "version":
		p.version = val
	case "include-content-type":
		p.noContentType = !serBool(val)
	case "allow-duplicate-names":
		p.allowDup = serBool(val)
	case "json-node-output-method":
		p.nodeMethod = val
	case "encoding":
		p.encoding = val
	case "undeclare-prefixes":
		p.undeclarePfx = serBool(val)
	case "doctype-public":
		if !ValidPubidLiteral(val) {
			return fmt.Errorf("err:SEPM0016: doctype-public %q is not a valid public identifier", val)
		}
		p.doctypePublic = val
	case "doctype-system":
		p.doctypeSystem = val
	case "normalization-form":
		if !SupportedNormalizationForm(val) {
			return fmt.Errorf("err:SESU0011: unsupported normalization-form %q", val)
		}
		p.normForm = val
	case "media-type":
		p.mediaType = val
	case "escape-uri-attributes":
		p.noEscapeURI = !serBool(val)
	}
	return nil
}

// serMapKey classifies a parameter-map key: an xs:string names a standard
// parameter; an xs:QName key is an implementation-defined parameter and is
// ignored — including one in no namespace, which is not the standard
// parameter of that name (serialize-xml-120b: QName("","indent") does not
// switch indentation on). So is every other name (F&O 3.1 §1.5: "It is not an
// error if the options map contains options with names other than those
// described").
func serMapKey(k Item) (string, bool) {
	if a, ok := k.(*Atomic); ok && !isComparableAsString(a) {
		return "", false
	}
	name := itemString(k)
	return name, serStdParams[name]
}

// serSetMapValue applies one map-form parameter, enforcing the value types of
// the serialization spec §3.1: booleans must be xs:boolean (serialize-json-
// 133..135 — 23, "true" and a two-item sequence are all XPTY0004), the QName-
// list parameters take xs:QName*, everything else a single item.
func serSetMapValue(p *serParams, name string, v Object) error {
	items := Items(v)
	if len(items) == 0 {
		return nil // an empty sequence is as if the entry were absent
	}
	switch name {
	case "cdata-section-elements", "suppress-indentation":
		// A JSON-style map value can't hold "several values under one key"
		// except via an array, so fn:serialize accepts an array of xs:QName
		// as an alternate encoding of this xs:QName* parameter alongside an
		// ordinary sequence (serialize-xml-106a: [QName(...), QName(...), …]).
		if len(items) == 1 {
			if arr, ok := items[0].(*Array); ok {
				var flat []Item
				for _, m := range arr.Members() {
					flat = append(flat, Items(m)...)
				}
				items = flat
			}
		}
		names := make([]xmltree.Name, 0, len(items))
		for _, it := range items {
			a, ok := it.(*Atomic)
			if !ok || a.T != XSqname {
				return fmt.Errorf("err:XPTY0004: serialize: %s must be a sequence of xs:QName", name)
			}
			names = append(names, xmltree.Name{Space: a.qnv().Space, Local: a.qnv().Local})
		}
		if name == "cdata-section-elements" {
			p.cdataElems = append(p.cdataElems, names...)
		} else {
			p.suppressInd = append(p.suppressInd, names...)
		}
		return nil
	}
	if len(items) > 1 {
		return fmt.Errorf("err:XPTY0004: serialize: %s must be a single item, got %d", name, len(items))
	}
	it, n, err := optionAtom(v)
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("err:XPTY0004: serialize: %s must be a single item, got %d", name, n)
	}
	boolLex := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	if serBoolParams[name] || name == "standalone" {
		switch b := it.(type) {
		case bool:
			return serApply(p, name, boolLex(b))
		case *Atomic:
			if b.T == XSboolean {
				return serApply(p, name, boolLex(b.Bool()))
			}
			if b.T == XSuntypedAtomic { // function conversion: cast to xs:boolean
				bv, err := CastTo(b, XSboolean)
				if err != nil {
					return err
				}
				return serApply(p, name, boolLex(bv.Bool()))
			}
		}
		return fmt.Errorf("err:XPTY0004: serialize: %s must be an xs:boolean", name)
	}
	a, isAtom := it.(*Atomic)
	if name == "html-version" { // xs:decimal?, no promotion from a double or a string
		if isAtom && a.T == XSuntypedAtomic {
			d, err := CastTo(a, XSdecimal)
			if err != nil {
				return err
			}
			return serApply(p, name, itemString(d))
		}
		if !isAtom || a.T != XSdecimal && !isIntegerType(a.T) {
			return fmt.Errorf("err:XPTY0004: serialize: html-version must be an xs:decimal")
		}
		return serApply(p, name, itemString(it))
	}
	isMethod := name == "method" || name == "json-node-output-method"
	if serStdParams[name] && !(isMethod && isAtom && a.T == XSqname) {
		// The other ones are strings; a method may be a QName as well (F&O 3.1
		// §14.1.3; the values are converted by the option parameter conventions,
		// §1.5, that is by the function conversion rules).
		if isAtom && !isStringType(a.T) && a.T != XSuntypedAtomic && a.T != XSanyURI {
			return fmt.Errorf("err:XPTY0004: serialize: %s must be an xs:string", name)
		}
		if _, ok := it.(string); !ok && !isAtom {
			return fmt.Errorf("err:XPTY0004: serialize: %s must be an xs:string", name)
		}
	}
	if isMethod {
		// The methods without a namespace are those of the specification (F&O
		// 3.1 §14.1.3, note 2; Serialization 3.1 §3); json and adaptive write no node.
		switch m := itemString(it); {
		case isAtom && a.T == XSqname && a.qnv().Space != "":
		case isAtom && a.T == XSqname,
			!slices.Contains([]string{"xml", "xhtml", "html", "text", "json", "adaptive"}, m),
			name != "method" && (m == "json" || m == "adaptive"):
			return fmt.Errorf("err:SEPM0016: serialize: invalid %s %q", name, m)
		}
	}
	return serApply(p, name, itemString(it))
}

// serReadParams resolves the $params argument, which may be either a map
// (map{'method':'json',...}) or a sequence of serialization-parameter elements
// (<output:method value="json"/>), per the XSLT/XQuery serialization spec.
func serReadParams(o Object) (serParams, error) {
	// Default to omitting the XML declaration: serialize is overwhelmingly used
	// on element/fragment values where a declaration is unwanted, and an explicit
	// omit-xml-declaration='no' re-enables it.
	p := serParams{method: "xml", omitXMLDecl: true, nodeMethod: "xml"}
	if jsIsEmpty(o) {
		return p, nil
	}
	if m, ok := firstItem(o).(*Map); ok {
		for _, k := range m.Keys() {
			name, std := serMapKey(k)
			if !std {
				continue
			}
			if name == "use-character-maps" {
				if len(Items(m.Get(k))) == 0 {
					continue
				}
				cm, ok := firstItem(m.Get(k)).(*Map)
				if !ok {
					return p, fmt.Errorf("err:XPTY0004: use-character-maps must be a map")
				}
				p.charMaps = map[string]string{}
				for _, ck := range cm.Keys() {
					// Keys must be single-character strings; values strings.
					ks, ok := serStringItem(ck)
					if !ok {
						return p, fmt.Errorf("err:XPTY0004: use-character-maps key must be a string")
					}
					if utf8.RuneCountInString(ks) != 1 {
						return p, fmt.Errorf("err:SEPM0016: use-character-maps key must be one character")
					}
					vitems := Items(cm.Get(ck))
					if len(vitems) != 1 {
						return p, fmt.Errorf("err:XPTY0004: use-character-maps value must be a single string")
					}
					vs, ok := serStringItem(vitems[0])
					if !ok {
						return p, fmt.Errorf("err:XPTY0004: use-character-maps value must be a string")
					}
					p.charMaps[ks] = vs
				}
				continue
			}
			if err := serSetMapValue(&p, name, m.Get(k)); err != nil {
				return p, err
			}
		}
		if p.htmlVersion == "" { // what the map does not say has a default (F&O 3.1 §14.7.3)
			p.htmlVersion = "5"
			if p.method == "html" && p.version != "" {
				p.htmlVersion = p.version
			}
		}
		return p, nil
	}
	// Element form: the argument is the output:serialization-parameters element.
	items := Items(o)
	if len(items) == 1 {
		if n, ok := items[0].(*xmltree.Node); ok && n.Kind == xmltree.KindElement {
			if n.Space() == serNS && n.Local() == "serialization-parameters" {
				return p, serReadParamElement(&p, n)
			}
			return p, fmt.Errorf("err:XPTY0004: serialize: parameter element must be {%s}serialization-parameters", serNS)
		}
	}
	return p, fmt.Errorf("err:XPTY0004: serialize: the parameters must be a map or one serialization-parameters element")
}

// serSetLexical applies one element-form parameter from its @value. Values are
// whitespace-trimmed (params-029: standalone=" no ") except the item-separator,
// whose whitespace is significant; the QName-list parameters resolve prefixes
// against the parameter element's in-scope namespaces.
func serSetLexical(p *serParams, c *xmltree.Node, val string) error {
	name := c.Local()
	if name != "item-separator" {
		val = xmltree.TrimSpace(val)
	}
	switch name {
	case "cdata-section-elements", "suppress-indentation":
		for _, tok := range xmltree.Fields(val) {
			pre, local, _ := strings.Cut(tok, ":")
			if local == "" {
				pre, local = "", pre
			}
			uri := ""
			if pre != "" {
				u, ok := c.LookupPrefix(pre)
				if !ok {
					return fmt.Errorf("err:SEPM0017: unbound prefix %q in %s", pre, name)
				}
				uri = u
			}
			if name == "cdata-section-elements" {
				p.cdataElems = append(p.cdataElems, xmltree.Name{Space: uri, Local: local})
			} else {
				p.suppressInd = append(p.suppressInd, xmltree.Name{Space: uri, Local: local})
			}
		}
		return nil
	}
	return serApply(p, name, val)
}

// serStringItem returns the lexical value of an item that is an xs:string (or of a
// type derived from it) or xs:untypedAtomic (or a bare Go string), and false for any other type — used
// to enforce the use-character-maps key/value string types (139b/140b/141b).
func serStringItem(it Item) (string, bool) {
	switch v := it.(type) {
	case string:
		return v, true
	case *Atomic:
		if isStringType(v.T) || v.T == XSuntypedAtomic {
			return v.Lexical(), true
		}
	}
	return "", false
}

// serNS is the serialization-parameters namespace.
const serNS = "http://www.w3.org/2010/xslt-xquery-serialization"

// serStdParams is the set of standard serialization-parameter local names.
var serStdParams = map[string]bool{
	"allow-duplicate-names": true, "byte-order-mark": true,
	"cdata-section-elements": true, "doctype-public": true,
	"doctype-system": true, "encoding": true, "escape-uri-attributes": true,
	"html-version": true, "include-content-type": true, "indent": true,
	"item-separator": true, "json-node-output-method": true, "media-type": true,
	"method": true, "normalization-form": true, "omit-xml-declaration": true,
	"standalone": true, "suppress-indentation": true, "undeclare-prefixes": true,
	"use-character-maps": true, "version": true,
}

// serBoolParams are the parameters whose value must be a serialization boolean.
var serBoolParams = map[string]bool{
	"indent": true, "omit-xml-declaration": true, "byte-order-mark": true,
	"undeclare-prefixes": true, "escape-uri-attributes": true,
	"include-content-type": true, "allow-duplicate-names": true,
}

func serValidBool(s string) bool {
	switch s {
	case "yes", "no", "true", "false", "0", "1":
		return true
	}
	return false
}

// CheckSerializationParameters reports what is wrong with an
// output:serialization-parameters element (Serialization 3.1 §3.1).
func CheckSerializationParameters(root *xmltree.Node) error {
	return serReadParamElement(&serParams{}, root)
}

// serReadParamElement validates and reads the element form of the
// serialization parameters (the output:serialization-parameters wrapper),
// per the XSLT/XQuery serialization spec §3.1. Any violation is reported as
// an error (the SEPM family); fn:serialize surfaces it to the caller.
func serReadParamElement(p *serParams, root *xmltree.Node) error {
	if len(root.Attrs) > 0 {
		return fmt.Errorf("err:SEPM0017: serialization-parameters element has unexpected attribute %q", root.Attrs[0].Local())
	}
	seen := map[string]bool{}
	for _, c := range root.Children {
		if c.Kind != xmltree.KindElement {
			continue
		}
		key := c.Space() + " " + c.Local()
		if seen[key] {
			return fmt.Errorf("err:SEPM0019: serialization parameter %q specified more than once", c.Local())
		}
		seen[key] = true
		if c.Space() == "" {
			return fmt.Errorf("err:SEPM0017: serialization parameter %q is in no namespace", c.Local())
		}
		if c.Space() != serNS {
			continue // extension parameter in a foreign namespace: ignored
		}
		if !serStdParams[c.Local()] {
			return fmt.Errorf("err:SEPM0017: unknown serialization parameter %q", c.Local())
		}
		if c.Local() == "use-character-maps" {
			if err := serReadCharMapElement(p, c); err != nil {
				return err
			}
			continue
		}
		val := ""
		for _, a := range c.Attrs {
			if a.Space() == "" && a.Local() == "value" {
				val = a.Value
				continue
			}
			return fmt.Errorf("err:SEPM0017: serialization parameter %q has unexpected attribute %q", c.Local(), a.Local())
		}
		if serBoolParams[c.Local()] && !serValidBool(xmltree.TrimSpace(val)) {
			return fmt.Errorf("err:SEPM0017: parameter %q has invalid boolean value %q", c.Local(), val)
		}
		if err := serSetLexical(p, c, val); err != nil {
			return err
		}
	}
	return nil
}

// serReadCharMapElement validates a use-character-maps element (its children
// must be character-map elements with exactly a single-character @character and
// a @map-string, no duplicates and no attribute on the wrapper).
func serReadCharMapElement(p *serParams, uc *xmltree.Node) error {
	if len(uc.Attrs) > 0 {
		return fmt.Errorf("err:SEPM0017: use-character-maps must not carry attributes")
	}
	p.charMaps = map[string]string{}
	for _, cm := range uc.Children {
		if cm.Kind != xmltree.KindElement {
			continue
		}
		if cm.Space() != serNS || cm.Local() != "character-map" {
			return fmt.Errorf("err:SEPM0017: use-character-maps child must be character-map, got %q", cm.Local())
		}
		ch, hasCh := "", false
		str, hasStr := "", false
		for _, a := range cm.Attrs {
			switch {
			case a.Space() == "" && a.Local() == "character":
				ch, hasCh = a.Value, true
			case a.Space() == "" && a.Local() == "map-string":
				str, hasStr = a.Value, true
			default:
				return fmt.Errorf("err:SEPM0017: character-map has unexpected attribute %q", a.Local())
			}
		}
		if !hasCh || !hasStr {
			return fmt.Errorf("err:SEPM0017: character-map needs character and map-string")
		}
		if utf8.RuneCountInString(ch) != 1 {
			return fmt.Errorf("err:SEPM0017: character-map @character must be one character, got %q", ch)
		}
		if _, dup := p.charMaps[ch]; dup {
			return fmt.Errorf("err:SEPM0018: duplicate character map for %q", ch)
		}
		p.charMaps[ch] = str
	}
	return nil
}

// fnJSSerialize implements fn:serialize($seq, $params?). Nodes serialize as XML
// (or HTML/text) text; the json method renders maps/arrays/atomics as JSON; an
// item-separator joins the sequence; atomic values become text nodes.
func fnJSSerialize(ctx *Context, args []Object) (Object, error) {
	in := arg(args, 0)
	p, err := serReadParams(arg(args, 1))
	if err != nil {
		return nil, err
	}
	xmlLike := p.method == "" || p.method == "xml" || p.method == "xhtml"
	if err := p.conflict(xmlLike); err != nil {
		return nil, err
	}
	if jsIsEmpty(in) {
		if p.method == "json" {
			return NewString("null"), nil
		}
		if !xmlLike || p.omitXMLDecl {
			return NewString(""), nil
		}
	}
	if p.method == "json" {
		var b strings.Builder
		if err := jsWriteValue(&b, in, &p, jsEmitOpts{maxRune: serMaxRune(p.encoding), charMap: p.charMaps, indent: p.indent}); err != nil {
			return nil, err
		}
		return NewString(b.String()), nil
	}
	if p.method == "adaptive" {
		return serAdaptive(in, p)
	}
	// Sequence normalization (SER 3.1 §2): an item-separator goes between
	// every pair of adjacent items; without one, only adjacent atomic values
	// are separated (by a single space) — nodes are written back to back.
	sep := " "
	if p.hasItemSep {
		sep = p.itemSeparator
	}
	opts := p.options(p.method)
	// SER 3.1 §2 step 1: "Each item in the sequence that is an array is
	// flattened by calling the function array:flatten() before being
	// copied."
	items := Flatten(Items(in))
	if xmlLike && (p.doctypeSystem != "" || p.standalone != "") {
		if err := serCheckDocument(items, &p); err != nil {
			return nil, err
		}
	}
	var b strings.Builder
	var bad error
	write := func(n *xmltree.Node) {
		out, err := serNode(n, opts)
		if err == nil {
			err = xmltree.CheckOutputEncoding(out, opts.Encoding)
		}
		if err != nil && bad == nil {
			bad = err
		}
		b.WriteString(out)
		opts.OmitXMLDeclaration = true // it stands once, in front
		if n.Kind == xmltree.KindElement || n.Kind == xmltree.KindDocument {
			opts.DoctypePublic, opts.DoctypeSystem = "", "" // before the first element
		}
		if beginsContent(n) {
			opts.NoHTML5Doctype = true
		}
	}
	// The atomic values and the separators are strings, which steps 3 and 4
	// make text nodes: a "&" in them is written as a node's is.
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			write(xmltree.NewText(text.String()))
			text.Reset()
		}
	}
	prevAtomic := false
	for i, it := range items {
		_, isNode := it.(*xmltree.Node)
		if i > 0 && (p.hasItemSep || (prevAtomic && !isNode)) {
			text.WriteString(sep)
		}
		prevAtomic = !isNode
		switch n := it.(type) {
		case *xmltree.Node:
			// SER 3.1's own sequence-normalization step 4 rejects an
			// attribute or namespace node in the sequence being serialized
			// outright — there is no XML/text/html serialized form for one
			// on its own (serialize-xml-002/011/012: a lone (//@*)[1] or
			// (//namespace::*)[1]).
			if n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace {
				return nil, fmt.Errorf("err:SENR0001: cannot serialize a lone attribute or namespace node")
			}
			flush()
			write(n)
		case *Map, *Function:
			return nil, fmt.Errorf("err:SENR0001: cannot serialize a %T with method %q", it, p.method)
		default:
			text.WriteString(itemString(it))
		}
	}
	flush()
	if b.Len() == 0 && xmlLike && !opts.OmitXMLDeclaration {
		write(xmltree.NewText("")) // the declaration alone
	}
	if bad != nil {
		return nil, bad
	}
	return NewString(b.String()), nil
}

// serMaxRune returns the largest code point the output encoding can carry
// directly; anything above it is written as a \uXXXX escape by the JSON
// method (serialize-json-114: ISO-8859-1 renders U+1D11E as 𝄞).
// Zero means an unrestricted (Unicode) encoding.
func serMaxRune(encoding string) rune {
	switch strings.ToUpper(xmltree.TrimSpace(encoding)) {
	case "US-ASCII", "ASCII":
		return 0x7F
	case "ISO-8859-1", "ISO8859-1", "LATIN1", "LATIN-1":
		return 0xFF
	}
	if xmltree.OutputEncodingLimited(encoding) {
		return 0x7F // the escapes say the same for what the encoding does have
	}
	return 0
}

// serNodeString renders a node for the JSON output method: nodes become the
// string of their serialization under json-node-output-method (default xml,
// serialize-json-008b/009b/127); attribute and namespace nodes have no such
// form (SENR0001). No other parameter applies to the node (Serialization 3.1
// §9.1): the character map and the encoding are applied to the string, as to any
// other one.
func serNodeString(n *xmltree.Node, p *serParams) (string, error) {
	switch n.Kind {
	case xmltree.KindAttribute, xmltree.KindNamespace:
		return "", fmt.Errorf("err:SENR0001: cannot serialize an attribute or namespace node as JSON")
	}
	method := "xml"
	if p != nil && p.nodeMethod != "" {
		method = p.nodeMethod
	}
	if method == "text" {
		return n.StringValue(), nil
	}
	// An html/xhtml json-node-output-method writes the content-type <meta>
	// the same way the standalone html serializer does (output-0702,
	// result-document-1402: the nested document's <head> must gain
	// http-equiv="Content-Type"); include-content-type defaults to yes and
	// there is no way to spell it separately for the nested serialization.
	opts := xmltree.SerializeOptions{Method: method, OmitXMLDeclaration: true}
	if method == "html" || method == "xhtml" {
		opts.IncludeContentType = true
	}
	return xmltree.Serialize(n, opts), nil
}

// jsWriteValue writes o as JSON (Serialization 3.1 §9). p carries the
// fn:serialize parameters (allow-duplicate-names, json-node-output-method).
func jsWriteValue(b *strings.Builder, o Object, p *serParams, e jsEmitOpts) error {
	switch v := o.(type) {
	case *Map:
		inner := e
		if inner.depth++; inner.depth > xmltree.MaxDepth {
			return errJSNesting()
		}
		b.WriteByte('{')
		// Distinct map keys whose string values coincide (an xs:QName and a
		// string, say) would give two members of one name, which is an error
		// unless allow-duplicate-names is set (serialize-json-010/011).
		var seen map[string]bool
		if !p.allowDup && !v.stringKeys() {
			seen = make(map[string]bool, v.Size())
		}
		var err error
		i := 0
		v.Range(func(k Item, val Object) bool {
			name := itemString(k)
			if seen != nil {
				if seen[name] {
					err = fmt.Errorf("err:SERE0022: duplicate name %q in JSON output", name)
					return false
				}
				seen[name] = true
			}
			if i > 0 {
				b.WriteByte(',')
			}
			i++
			jsEmitNewline(b, inner)
			jsEmitStringOpts(b, name, e)
			b.WriteByte(':')
			if e.indent {
				b.WriteByte(' ')
			}
			err = jsWriteValue(b, val, p, inner)
			return err == nil
		})
		if err != nil {
			return err
		}
		if i > 0 {
			jsEmitNewline(b, e)
		}
		b.WriteByte('}')
		return nil
	case *Array:
		inner := e
		if inner.depth++; inner.depth > xmltree.MaxDepth {
			return errJSNesting()
		}
		b.WriteByte('[')
		for i, m := range v.Members() {
			if i > 0 {
				b.WriteByte(',')
			}
			jsEmitNewline(b, inner)
			if err := jsWriteValue(b, m, p, inner); err != nil {
				return err
			}
		}
		if v.Size() > 0 {
			jsEmitNewline(b, e)
		}
		b.WriteByte(']')
		return nil
	case *xmltree.Node:
		s, err := serNodeString(v, p)
		if err != nil {
			return err
		}
		jsEmitStringOpts(b, s, e)
		return nil
	case *Atomic:
		switch {
		case v.T == XSboolean:
			b.WriteString(strconv.FormatBool(v.Bool()))
		case v.T == XSdouble || v.T == XSfloat:
			return jsWriteNumber(b, v.Float())
		case v.IsNumeric():
			// The value itself: as a double it would lose digits.
			b.WriteString(v.Lexical())
		default:
			jsEmitStringOpts(b, v.Lexical(), e)
		}
		return nil
	case bool:
		b.WriteString(strconv.FormatBool(v))
		return nil
	case float64:
		return jsWriteNumber(b, v)
	case string:
		jsEmitStringOpts(b, v, e)
		return nil
	case Sequence:
		if len(v) == 1 {
			return jsWriteValue(b, v[0], p, e)
		}
		if len(v) > 1 {
			return fmt.Errorf("err:SERE0023: sequence of more than one item cannot be serialized to JSON")
		}
	case NodeSet:
		if len(v) == 1 {
			return jsWriteValue(b, v[0], p, e)
		}
		if len(v) > 1 {
			return fmt.Errorf("err:SERE0023: sequence of more than one item cannot be serialized to JSON")
		}
	case nil:
	default:
		return fmt.Errorf("err:SERE0021: value cannot be serialized to JSON")
	}
	b.WriteString("null")
	return nil
}

// jsWriteNumber writes a double as fn:string does, but "-0.000001" as JSON has
// it; JSON has nothing for NaN and the infinities (serialize-json-122).
func jsWriteNumber(b *strings.Builder, f float64) error {
	s, err := jsMarshalNumber(f)
	if err == nil {
		b.WriteString(s)
	}
	return err
}

// jsUnescape validates and decodes a JSON-escaped string (content of an
// element carrying escaped="true" / a key with escaped-key="true"). Unlike a
// JSON string literal, raw quotes and control characters stand for themselves;
// only backslash sequences are validated and decoded.
func jsUnescape(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			return "", fmt.Errorf("err:FOJS0007: trailing backslash in escaped string")
		}
		switch s[i+1] {
		case '"', '\\', '/':
			b.WriteByte(s[i+1])
			i += 2
		case 'b':
			b.WriteByte('\b')
			i += 2
		case 'f':
			b.WriteByte('\f')
			i += 2
		case 'n':
			b.WriteByte('\n')
			i += 2
		case 'r':
			b.WriteByte('\r')
			i += 2
		case 't':
			b.WriteByte('\t')
			i += 2
		case 'u':
			if i+6 > len(s) {
				return "", fmt.Errorf("err:FOJS0007: truncated \\u escape")
			}
			v, err := strconv.ParseUint(s[i+2:i+6], 16, 16) // four hex digits: at most 0xFFFF
			if err != nil {
				return "", fmt.Errorf("err:FOJS0007: invalid \\u escape %q", s[i:i+6])
			}
			r := rune(v)
			// Combine a valid surrogate pair into one code point.
			if r >= 0xD800 && r <= 0xDBFF && i+12 <= len(s) && s[i+6] == '\\' && s[i+7] == 'u' {
				if lo, err2 := strconv.ParseUint(s[i+8:i+12], 16, 16); err2 == nil && lo >= 0xDC00 && lo <= 0xDFFF {
					b.WriteRune(0x10000 + (r-0xD800)<<10 + (rune(lo) - 0xDC00))
					i += 12
					continue
				}
			}
			b.WriteRune(r)
			i += 6
		default:
			return "", fmt.Errorf("err:FOJS0007: invalid escape \\%c", s[i+1])
		}
	}
	return b.String(), nil
}

// jsValidateEscaped validates an already-JSON-escaped string and returns the
// form to emit verbatim between quotes: existing escape sequences are kept,
// while raw quotes and control characters get escaped.
func jsValidateEscaped(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\\' {
			if i+1 >= len(s) {
				return "", fmt.Errorf("err:FOJS0007: trailing backslash in escaped string")
			}
			switch s[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				b.WriteString(s[i : i+2])
				i += 2
			case 'u':
				if i+6 > len(s) {
					return "", fmt.Errorf("err:FOJS0007: truncated \\u escape")
				}
				if _, err := strconv.ParseUint(s[i+2:i+6], 16, 16); err != nil {
					return "", fmt.Errorf("err:FOJS0007: invalid \\u escape %q", s[i:i+6])
				}
				b.WriteString(s[i : i+6])
				i += 6
			default:
				return "", fmt.Errorf("err:FOJS0007: invalid escape \\%c", s[i+1])
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '/':
			b.WriteString(`\/`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || (r >= 0x7F && r <= 0x9F):
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String(), nil
}

// jsBoolAttrOf reads a no-namespace attribute holding an xs:boolean.
func jsBoolAttrOf(n *xmltree.Node, name string) (val, present bool, err error) {
	v, ok := n.AttrLocal(name)
	if !ok {
		return false, false, nil
	}
	switch xmltree.TrimSpace(v) {
	case "true", "1":
		return true, true, nil
	case "false", "0":
		return false, true, nil
	}
	return false, true, fmt.Errorf("err:FOJS0006: attribute %s=%q is not an xs:boolean", name, v)
}

// jsCheckAttrs enforces the xml-to-json attribute rules: no-namespace
// attributes must be in the allowed set for the element, and attributes in the
// xpath-functions namespace are forbidden (other namespaces are ignored).
func jsCheckAttrs(n *xmltree.Node, keyed bool) error {
	for _, a := range n.Attrs {
		switch a.Space() {
		case "":
			// key and escaped-key are for the members of a map and for the
			// element the function is called with, where they say nothing
			// (F&O 3.1 §17.5.4); escaped only for a string.
			ok := keyed && (a.Local() == "key" || a.Local() == "escaped-key") ||
				(n.Local() == "string" && a.Local() == "escaped")
			if !ok {
				return fmt.Errorf("err:FOJS0006: unexpected attribute %q on <%s>", a.Local(), n.Local())
			}
		case jsXFNS:
			return fmt.Errorf("err:FOJS0006: attribute %s in the xpath-functions namespace", a.Local())
		}
	}
	return nil
}

// jsTextOnly errors when an element that may only hold character data has
// element children; jsElementsOnly errors on non-whitespace text in a
// container element.
func jsTextOnly(n *xmltree.Node) error {
	for _, c := range n.Children {
		if c.Kind == xmltree.KindElement {
			return fmt.Errorf("err:FOJS0006: element content not allowed in <%s>", n.Local())
		}
	}
	return nil
}

func jsElementsOnly(n *xmltree.Node) error {
	for _, c := range n.Children {
		if c.Kind == xmltree.KindText && xmltree.TrimSpace(c.Value) != "" {
			return fmt.Errorf("err:FOJS0006: text content not allowed in <%s>", n.Local())
		}
	}
	return nil
}

// jsWriteXML writes the JSON a json-to-xml style element stands for (F&O 3.1
// §17.5.5: map, array, string, number, boolean, null in the namespace of the
// functions; the attribute "key" names the members of a map). keyed says that n
// may have that attribute: a member of a map, or the outermost element.
func jsWriteXML(b *strings.Builder, n *xmltree.Node, keyed bool, e jsEmitOpts) error {
	// Every element in the input must be in the xpath-functions namespace.
	if n.Space() != jsXFNS {
		return fmt.Errorf("err:FOJS0006: element <%s> is not in the xpath-functions namespace", n.Local())
	}
	if err := jsCheckAttrs(n, keyed); err != nil {
		return err
	}
	switch n.Local() {
	case "map":
		return jsWriteXMLMap(b, n, e)
	case "array":
		if err := jsElementsOnly(n); err != nil {
			return err
		}
		inner := e
		inner.depth++
		b.WriteByte('[')
		first := true
		for _, c := range n.Children {
			if c.Kind != xmltree.KindElement {
				continue
			}
			if !first {
				b.WriteByte(',')
			}
			first = false
			jsEmitNewline(b, inner)
			if err := jsWriteXML(b, c, false, inner); err != nil {
				return err
			}
		}
		if !first {
			jsEmitNewline(b, e)
		}
		b.WriteByte(']')
		return nil
	}
	if err := jsTextOnly(n); err != nil {
		return err
	}
	s := n.StringValue()
	switch n.Local() {
	case "string":
		if esc, present, err := jsBoolAttrOf(n, "escaped"); err != nil {
			return err
		} else if present && esc {
			return jsWriteEscaped(b, s)
		}
		jsEmitStringOpts(b, s, e)
	case "number":
		s = xmltree.TrimSpace(s)
		f := parseNumber(s)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("err:FOJS0006: number %q is not a valid JSON number", s)
		}
		// The number is the xs:double VALUE, serialized canonically (the
		// lexical form is not preserved: " -0e0 " serializes as "-0").
		return jsWriteNumber(b, f)
	case "boolean":
		switch xmltree.TrimSpace(s) {
		case "true", "1":
			b.WriteString("true")
		case "false", "0":
			b.WriteString("false")
		default:
			return fmt.Errorf("err:FOJS0006: invalid boolean %q", s)
		}
	case "null":
		if xmltree.TrimSpace(s) != "" {
			return fmt.Errorf("err:FOJS0006: <null> must be empty")
		}
		b.WriteString("null")
	default:
		return fmt.Errorf("err:FOJS0006: unexpected element <%s> in json-to-xml input", n.Local())
	}
	return nil
}

// jsWriteEscaped writes a string that has its JSON escapes already.
func jsWriteEscaped(b *strings.Builder, s string) error {
	raw, err := jsValidateEscaped(s)
	if err != nil {
		return err
	}
	b.WriteByte('"')
	b.WriteString(raw)
	b.WriteByte('"')
	return nil
}

// jsWriteXMLMap is jsWriteXML of a map.
func jsWriteXMLMap(b *strings.Builder, n *xmltree.Node, e jsEmitOpts) error {
	if err := jsElementsOnly(n); err != nil {
		return err
	}
	inner := e
	inner.depth++
	b.WriteByte('{')
	// The keys so far, decoded: a set of them from jsSeenLinear on.
	var few [jsSeenLinear]string
	var seen map[string]bool
	members := 0
	for _, c := range n.Children {
		if c.Kind != xmltree.KindElement {
			continue
		}
		key, ok := c.AttrLocal("key")
		if !ok {
			return fmt.Errorf("err:FOJS0006: map child <%s> has no key attribute", c.Local())
		}
		escaped, _, err := jsBoolAttrOf(c, "escaped-key")
		if err != nil {
			return err
		}
		decoded := key
		if escaped {
			if decoded, err = jsUnescape(key); err != nil {
				return err
			}
		}
		again := seen[decoded]
		if members < len(few) {
			again = slices.Contains(few[:members], decoded)
			few[members] = decoded
		} else {
			if seen == nil {
				seen = make(map[string]bool, 2*jsSeenLinear)
				for _, k := range few {
					seen[k] = true
				}
				again = seen[decoded]
			}
			seen[decoded] = true
		}
		if again {
			return fmt.Errorf("err:FOJS0006: duplicate key %q in map", decoded)
		}
		if members > 0 {
			b.WriteByte(',')
		}
		members++
		jsEmitNewline(b, inner)
		if escaped {
			if err := jsWriteEscaped(b, key); err != nil {
				return err
			}
		} else {
			jsEmitStringOpts(b, key, e)
		}
		b.WriteByte(':')
		if e.indent {
			b.WriteByte(' ')
		}
		if err := jsWriteXML(b, c, true, inner); err != nil {
			return err
		}
	}
	if members > 0 {
		jsEmitNewline(b, e)
	}
	b.WriteByte('}')
	return nil
}

// fnJSXMLToJSON implements fn:xml-to-json($input as node()?, $options?). It
// converts an element tree in the xpath-functions namespace into a JSON string.
func fnJSXMLToJSON(ctx *Context, args []Object) (Object, error) {
	in := arg(args, 0)
	if jsIsEmpty(in) {
		return emptySeq, nil
	}
	ns, ok := ToNodeSet(in)
	if !ok || len(ns) == 0 {
		return nil, fmt.Errorf("err:FOJS0006: xml-to-json expects a node")
	}
	// The input must be a single document or element node; anything else (a
	// sequence of several nodes, an attribute, an atomic) is a type error.
	if len(ns) != 1 {
		return nil, fmt.Errorf("err:XPTY0004: xml-to-json expects a single document or element node")
	}
	// Validate the options map (second argument): 'indent' must be a single
	// xs:boolean.
	indent := false
	if len(args) > 1 {
		if m, ok := firstItem(arg(args, 1)).(*Map); ok {
			b, _, err := jsBoolOption(m, "indent")
			if err != nil {
				return nil, err
			}
			indent = b
		}
	}
	root := ns[0]
	// If given a document node, it must have exactly one element child (and
	// only whitespace text besides it).
	if root.Kind == xmltree.KindDocument {
		var el *xmltree.Node
		for _, c := range root.Children {
			switch c.Kind {
			case xmltree.KindElement:
				if el != nil {
					return nil, fmt.Errorf("err:FOJS0006: document has more than one element child")
				}
				el = c
			case xmltree.KindText:
				if xmltree.TrimSpace(c.Value) != "" {
					return nil, fmt.Errorf("err:FOJS0006: document has top-level text content")
				}
			}
		}
		if el == nil {
			return nil, fmt.Errorf("err:FOJS0006: document has no element child")
		}
		root = el
	}
	if root.Kind != xmltree.KindElement || root.Space() != jsXFNS {
		return nil, fmt.Errorf("err:FOJS0006: xml-to-json root must be an element in the xpath-functions namespace")
	}
	var b strings.Builder
	if err := jsWriteXML(&b, root, true, jsEmitOpts{indent: indent}); err != nil {
		return nil, err
	}
	return NewString(b.String()), nil
}

// jsNodeCount is the number of nodes jsTreeBuilder.build makes for v: an
// element per value, a text node per scalar, an attribute per key and per
// escaped value or key (the latter only under escape).
func jsNodeCount(v any, key *string, escape bool) int {
	n := 1
	if key != nil {
		n++
		if escape && strings.Contains(*key, `\`) {
			n++
		}
	}
	switch t := v.(type) {
	case nil:
	case string:
		if t != "" {
			n++
		}
		if escape && strings.Contains(t, `\`) {
			n++
		}
	case *jsObj:
		for i := range t.entries {
			n += jsNodeCount(t.entries[i].v, &t.entries[i].k, escape)
		}
	case []any:
		for _, mv := range t {
			n += jsNodeCount(mv, nil, escape)
		}
	default:
		n++ // bool, number: a text node
	}
	return n
}

// jsTreeBuilder builds json-to-xml's tree: the nodes come from a NodeAlloc
// in slabs, and the attribute and child lists are carved from ONE array of
// node pointers (slots), since every node but the root is one entry of its
// parent's attribute or child list — a text node's or a key attribute's
// one-pointer list was an allocation each, two per scalar member. The tree
// is built and kept as a whole, so one array for all its lists is what a
// parsed document's own node slab is.
type jsTreeBuilder struct {
	a      xmltree.NodeAlloc
	slots  []*xmltree.Node
	open   []*xmltree.Node // the children of the open elements (read)
	escape bool
}

// The names in json-to-xml's trees, shared by all of them.
var (
	jsNameNull       = &xmltree.Name{Local: "null", Space: jsXFNS}
	jsNameBoolean    = &xmltree.Name{Local: "boolean", Space: jsXFNS}
	jsNameString     = &xmltree.Name{Local: "string", Space: jsXFNS}
	jsNameNumber     = &xmltree.Name{Local: "number", Space: jsXFNS}
	jsNameMap        = &xmltree.Name{Local: "map", Space: jsXFNS}
	jsNameArray      = &xmltree.Name{Local: "array", Space: jsXFNS}
	jsNameKey        = &xmltree.Name{Local: "key"}
	jsNameEscaped    = &xmltree.Name{Local: "escaped"}
	jsNameEscapedKey = &xmltree.Name{Local: "escaped-key"}
)

// newJSTreeBuilder sizes a builder for the value v (with key, under escape)
// by jsNodeCount.
func newJSTreeBuilder(v any, key *string, escape bool) *jsTreeBuilder {
	b := &jsTreeBuilder{escape: escape}
	n := jsNodeCount(v, key, escape)
	b.a.Reserve(n)
	b.slots = make([]*xmltree.Node, n-1)
	return b
}

// list returns an empty list with room for k pointers, carved from the
// builder's array (or its allocator's, where nothing was counted).
func (b *jsTreeBuilder) list(k int) []*xmltree.Node {
	if k > len(b.slots) {
		return b.a.List(k)
	}
	l := b.slots[:0:k]
	b.slots = b.slots[k:]
	return l
}

// build makes the json-to-xml element of v. A map entry's element carries its
// key, possibly the empty string (json-to-xml-034), in a "key" attribute; key
// is nil for every other value. Under the escape=true option the string values
// already carry JSON escape sequences instead of the characters they
// stand for. Such a value is marked escaped="true" (a key, escaped-key=
// "true") so fn:xml-to-json can read it back — but only when it actually
// CONTAINS a backslash escape; a string that needed none is indistinguishable
// from an unescaped one and carries no attribute (json-to-xml-escape-003 vs
// -005/-006).
func (b *jsTreeBuilder) build(v any, key *string) *xmltree.Node {
	var el *xmltree.Node
	switch t := v.(type) {
	case nil:
		el = b.element(jsNameNull)
	case bool:
		el = b.element(jsNameBoolean)
		b.text(el, strconv.FormatBool(t))
	case string:
		el = b.element(jsNameString)
		b.text(el, t)
		if b.escapes(t) {
			b.attr(el, jsNameEscaped, "true")
		}
	case json.RawMessage:
		el = b.element(jsNameNumber)
		b.text(el, string(t))
	case json.Number:
		el = b.element(jsNameNumber)
		b.text(el, string(t))
	case float64:
		el = b.element(jsNameNumber)
		b.text(el, strconv.FormatFloat(t, 'g', -1, 64))
	case *jsObj:
		el = b.element(jsNameMap)
		if len(t.entries) > 0 {
			el.Children = b.list(len(t.entries))
		}
		for i := range t.entries {
			k := t.entries[i].k
			el.Append(b.build(t.entries[i].v, &k))
		}
	case []any:
		el = b.element(jsNameArray)
		if len(t) > 0 {
			el.Children = b.list(len(t))
		}
		for _, mv := range t {
			el.Append(b.build(mv, nil))
		}
	default:
		el = b.element(jsNameNull)
	}
	if key != nil {
		b.key(el, *key)
	}
	return el
}

// key gives el, a member of a map, its key.
func (b *jsTreeBuilder) key(el *xmltree.Node, key string) {
	b.attr(el, jsNameKey, key)
	if b.escapes(key) {
		b.attr(el, jsNameEscapedKey, "true")
	}
}

// escapes reports whether s is a string that has its JSON escapes.
func (b *jsTreeBuilder) escapes(s string) bool { return b.escape && strings.Contains(s, `\`) }

func (b *jsTreeBuilder) element(name *xmltree.Name) *xmltree.Node {
	el := b.a.New()
	el.Kind, el.NameRef = xmltree.KindElement, name
	return el
}

func (b *jsTreeBuilder) text(el *xmltree.Node, value string) {
	if value == "" {
		return // no text node has no characters (XDM 3.1 §6.7.1)
	}
	tn := b.a.New()
	tn.Kind, tn.Value, tn.Parent = xmltree.KindText, value, el
	el.Children = append(b.list(1), tn)
}

// attr adds an attribute (the element's first, or its second or third): the
// names are distinct, so no scan for one of the name is needed.
func (b *jsTreeBuilder) attr(el *xmltree.Node, name *xmltree.Name, value string) {
	at := b.a.New()
	at.Kind, at.NameRef, at.Value, at.Parent = xmltree.KindAttribute, name, value, el
	if el.Attrs == nil {
		el.Attrs = b.list(1)
	}
	el.Attrs = append(el.Attrs, at)
}

// read builds the element of the next value of t, a checked text, as build makes
// it of what jsDecodeOrderedFast reads (duplicate keys retained).
func (b *jsTreeBuilder) read(t *jsTokenizer) (*xmltree.Node, error) {
	kind, s, err := t.scan()
	if err != nil {
		return nil, jsParseErr(err)
	}
	var el *xmltree.Node
	switch kind {
	case '{', '[':
		name := jsNameArray
		if kind == '{' {
			name = jsNameMap
		}
		el = b.element(name)
		base := len(b.open) // the children, until their number is known
		for t.more() {
			var kk byte
			var key string
			if kind == '{' {
				if kk, key, err = t.scan(); err != nil {
					return nil, jsParseErr(err)
				}
			}
			c, err := b.read(t)
			if err != nil {
				return nil, err
			}
			if kind == '{' {
				if kk != jsTokPlain {
					// A key handed out as written holds nothing to replace.
					key = jsReplaceInvalidXML(key)
				}
				b.key(c, key)
			}
			c.Parent = el
			b.open = append(b.open, c)
		}
		t.skipClose()
		if kids := b.open[base:]; len(kids) > 0 {
			el.Children = append(b.list(len(kids)), kids...)
			clear(kids)
			b.open = b.open[:base]
		}
	case jsTokNumber:
		el = b.element(jsNameNumber)
		b.text(el, s)
	case jsTokString, jsTokPlain:
		el = b.element(jsNameString)
		b.text(el, s)
		if b.escapes(s) {
			b.attr(el, jsNameEscaped, "true")
		}
	case jsTokTrue, jsTokFalse:
		el = b.element(jsNameBoolean)
		b.text(el, strconv.FormatBool(kind == jsTokTrue))
	default:
		el = b.element(jsNameNull)
	}
	return el, nil
}

// jsReadTree reads the text of t into the tree of json-to-xml.
func jsReadTree(t *jsTokenizer, reject, useFirst bool) (*xmltree.Node, error) {
	if t.fast && !reject && !useFirst {
		b := jsTreeBuilder{escape: t.opts.escape}
		if len(t.src) < 4<<10 {
			b.a.Reserve(4 * (1 + strings.Count(t.src, ","))) // about a string member's nodes each
		}
		root, err := b.read(t)
		if err != nil {
			return nil, err
		}
		return root, t.trailing()
	}
	v, err := jsDecodeOrdered(t)
	if err != nil {
		return nil, err
	}
	if err := t.trailing(); err != nil {
		return nil, err
	}
	if reject {
		if err := jsCheckNoDupKeys(v); err != nil {
			return nil, err
		}
	}
	if useFirst {
		v = jsDedupFirst(v)
	}
	return newJSTreeBuilder(v, nil, t.opts.escape).build(v, nil), nil
}

// fnJSJSONToXML implements fn:json-to-xml($json as xs:string?, $options?). It
// parses the JSON string and returns an element tree in the xpath-functions
// namespace, wrapped in a document node.
func fnJSJSONToXML(ctx *Context, args []Object) (Object, error) {
	in := arg(args, 0)
	if jsIsEmpty(in) {
		return emptySeq, nil
	}
	// Validate the options map: 'liberal'/'validate' must be xs:boolean.
	reject, useFirst, validate, dupGiven := false, false, false, false
	var opts jsOptions
	if len(args) > 1 {
		if m, ok := arg(args, 1).(*Map); ok {
			// Each of these takes exactly one xs:boolean; the empty sequence,
			// a longer sequence and a non-boolean are all XPTY0004 — a TYPE
			// mismatch against the option map's record type, not the
			// FOJS0005 that a wrong VALUE of the right type gets
			// (json-to-xml-error-020/022/023/025/026/027).
			for _, opt := range []string{"liberal", "validate", "escape"} {
				b, present, err := jsBoolOption(m, opt)
				if err != nil {
					return nil, err
				}
				if present && opt == "escape" {
					opts.escape = b
				}
				// validate:true() asks for the result to be validated against
				// the schema for the XPath functions namespace, which only a
				// schema-aware processor can do (error-3245a). Whether this
				// run is one is settled below, once the tree exists: the
				// option's other effects (option-type checking above,
				// FOJS0001 on malformed input) are unconditional, and F&O
				// orders neither against the other.
				if opt == "validate" && present && b {
					validate = true
				}
			}
			// json-to-xml accepts only reject|use-first|retain for duplicates
			// (use-last/use-any are parse-json-only → FOJS0005, json-to-xml-error-040).
			if d, present, err := stringOption(m, "duplicates"); err != nil {
				return nil, err
			} else if present {
				dupGiven = true
				switch d {
				case "reject":
					reject = true
				case "use-first":
					useFirst = true
				case "retain":
					if validate {
						return nil, fmt.Errorf("err:FOJS0005: duplicates=\"retain\" cannot be combined with validate")
					}
				default:
					return nil, fmt.Errorf("err:FOJS0005: invalid 'duplicates' value for json-to-xml")
				}
			}
			fn, err := jsFallbackOption(m)
			if err != nil {
				return nil, err
			}
			opts.fallback = fn
		}
	}
	// A leading byte order mark is ignored (F&O 3.1 §17.5.4).
	src := strings.TrimPrefix(ToString(in), "\uFEFF")
	tok := newJSTokenizer(src, opts)
	if validate && !dupGiven {
		reject = true // the default, as the schema admits no duplicates
	}
	root, err := jsReadTree(tok, reject, useFirst)
	if err != nil {
		return nil, err
	}
	doc := &xmltree.Node{Kind: xmltree.KindDocument}
	doc.SetEphemeral(true)
	// The elements are built with their expanded name only; the serializer
	// synthesizes xmlns="…" from Name.Space at write time, so the output looks
	// right, but the NAMESPACE AXIS is derived from Node.NS and would be empty
	// (static-030 counts //namespace::*). Declaring the default namespace on
	// the root gives every descendant the binding by inheritance, exactly as a
	// parsed document would have it.
	if root != nil && root.Kind == xmltree.KindElement {
		root.AddNS(&xmltree.Node{
			Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: ""}, Value: jsXFNS, Parent: root,
		})
	}
	doc.Append(root)
	// The tree is finished from here on and independently reachable (a
	// caller can union/sort/compare it), so it needs real document-order
	// numbering now — see xmltree.AssignOrder's doc comment. Without this,
	// every node ties at order 0 and any subsequent path/sort over the
	// result falls back to siblingIndex's O(k) linear scan per comparison,
	// turning an ordinary O(n log n) sort into an O(n^2) one for a wide,
	// flat JSON array/object.
	xmltree.AssignOrder(doc)
	// validate:true() (F&O 3.1 §17.5.1): "the resulting XDM instance is
	// validated against the schema for the namespace
	// http://www.w3.org/2005/xpath-functions", which annotates every element
	// with its declared type — the whole point of the option, since the tree
	// json-to-xml builds is otherwise untyped and element(j:map, j:mapType)
	// can never match it.
	//
	// FOJS0004 is raised exactly when there is no validator to ask: a
	// non-schema-aware run installs none at all (error-3245a), and neither
	// does a schema-aware run whose stylesheet brought no components into
	// scope — in both cases this processor genuinely cannot perform the
	// requested validation, which is what the error says.
	if validate {
		v := schemaDocumentValidator(ctx)
		if v == nil {
			return nil, fmt.Errorf("err:FOJS0004: the json-to-xml 'validate' option requires a schema-aware processor")
		}
		if err := v.ValidateSchemaDocument(doc); err != nil {
			// Reaching here means the tree this function itself constructed
			// does not satisfy the schema it is defined to satisfy, so there
			// is no catalogued code for it — failing closed with the
			// validator's own reason beats silently returning an untyped tree
			// the caller was told would be typed.
			return nil, fmt.Errorf("err:FOJS0004: the json-to-xml result could not be validated against the schema for %s: %v", jsXFNS, err)
		}
	}
	return NodeSet{doc}, nil
}

// jsCheckNoDupKeys reports FOJS0003 if any object in the decoded graph has a
// duplicate key (used by json-to-xml with duplicates="reject").
func jsCheckNoDupKeys(v any) error {
	switch t := v.(type) {
	case *jsObj:
		seen := map[string]bool{}
		for i := range t.entries {
			k := t.entries[i].k
			if seen[k] {
				return fmt.Errorf("err:FOJS0003: duplicate key %q in JSON object", k)
			}
			seen[k] = true
			if err := jsCheckNoDupKeys(t.entries[i].v); err != nil {
				return err
			}
		}
	case []any:
		for _, m := range t {
			if err := jsCheckNoDupKeys(m); err != nil {
				return err
			}
		}
	}
	return nil
}

// serCharMap is a character map as the serializer takes it. The replacement is
// written as it is, without escaping (Serialization 3.1 §11).
func serCharMap(maps map[string]string) map[rune]string {
	if len(maps) == 0 {
		return nil
	}
	m := make(map[rune]string, len(maps))
	for k, v := range maps {
		for _, r := range k {
			m[r] = v
		}
	}
	return m
}

// ValidPubidLiteral reports whether s consists solely of XML PubidChars
// (the grammar for a DOCTYPE PUBLIC identifier literal): #x20 | #xD | #xA |
// [a-zA-Z0-9] | [-'()+,./:=?;!*#@$_%].
func ValidPubidLiteral(s string) bool {
	for _, r := range s {
		switch {
		case r == ' ' || r == '\r' || r == '\n':
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("-'()+,./:=?;!*#@$_%", r):
		default:
			return false
		}
	}
	return true
}

// SupportedNormalizationForm reports whether v is a value of the
// normalization-form parameter that this serializer carries out.
func SupportedNormalizationForm(v string) bool {
	switch v {
	case "none", "NFC", "NFD", "NFKC", "NFKD":
		return true
	}
	return false
}

// serCheckDocument makes the tests of Serialization 3.1 §5.1 for a document
// that has a document type declaration or says standalone="…": such a one is a
// single element with nothing but comments and processing instructions beside it.
func serCheckDocument(items []Item, p *serParams) error {
	elements, text := 0, p.hasItemSep && p.itemSeparator != "" && len(items) > 1
	count := func(n *xmltree.Node) {
		switch n.Kind {
		case xmltree.KindElement:
			elements++
		case xmltree.KindText:
			text = text || xmltree.TrimSpace(n.Value) != ""
		}
	}
	for _, it := range items {
		n, ok := it.(*xmltree.Node)
		switch {
		case !ok:
			text = text || itemString(it) != ""
		case n.Kind == xmltree.KindDocument:
			for _, c := range n.Children {
				count(c)
			}
		default:
			count(n)
		}
	}
	if text || elements > 1 {
		return fmt.Errorf("err:SEPM0004: a document with doctype-system or standalone is a single element without text beside it")
	}
	return nil
}

func errJSNesting() error {
	return fmt.Errorf("err:XPDY0130: maps and arrays nested more than %d levels deep cannot be serialized", xmltree.MaxDepth)
}
