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
	// raw marks the keys that are already JSON-escaped, to emit verbatim.
	// It is nil until putRaw marks one (nearly always: a parsed JSON text
	// has none), so an ordinary object grows one list, not two.
	raw    []bool
	inline [4]jsEntry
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
	if o.raw != nil {
		o.raw = append(o.raw, false)
	}
}

// putRaw records a key that is already JSON-escaped (escaped-key="true") and
// must be emitted verbatim.
func (o *jsObj) putRaw(k string, v any) {
	if o.raw == nil {
		o.raw = make([]bool, len(o.entries), cap(o.entries)+1)
	}
	if o.entries == nil {
		o.entries = o.inline[:0]
	}
	o.entries = append(o.entries, jsEntry{k, v})
	o.raw = append(o.raw, true)
}

// jsPreEscaped is a string value that is already JSON-escaped (an element with
// escaped="true"); it is emitted inside quotes verbatim.
type jsPreEscaped string

// jsNodeText is the result of serializing a NODE under json-node-output-method.
// It is emitted as an ordinary JSON string except that the use-character-maps
// mapping is not applied to it again — that nested serialization already
// applied it (serNodeString), and mapping twice would corrupt the text.
type jsNodeText string

// jsMarshal renders a Go value graph (jsObj, []any, json.RawMessage, a decimal
// or integer *Atomic, string,
// bool, float64, nil) as JSON. It is a self-contained serializer so we control
// key order and string escaping exactly (no HTML escaping of <, >, &; no key
// sorting), matching the XPath 3.1 JSON output rules.
func jsMarshal(v any) (string, error) { return jsMarshalEnc(v, 0) }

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

// jsMarshalEnc is jsMarshal for an output encoding that can carry code points
// only up to maxRune (0 = unrestricted): higher ones are \u-escaped.
func jsMarshalEnc(v any, maxRune rune) (string, error) {
	return jsMarshalOpts(v, jsEmitOpts{maxRune: maxRune})
}

// jsMarshalOpts is jsMarshalEnc with the full option set.
func jsMarshalOpts(v any, o jsEmitOpts) (string, error) {
	var b strings.Builder
	if err := jsEmit(&b, v, o); err != nil {
		return "", err
	}
	return b.String(), nil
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

func jsEmit(b *strings.Builder, v any, o jsEmitOpts) error {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case *jsObj:
		inner := o
		inner.depth = o.depth + 1
		b.WriteByte('{')
		for i := range t.entries {
			k := t.entries[i].k
			if i > 0 {
				b.WriteByte(',')
			}
			jsEmitNewline(b, inner)
			if i < len(t.raw) && t.raw[i] {
				b.WriteByte('"')
				b.WriteString(k)
				b.WriteByte('"')
			} else {
				jsEmitStringOpts(b, k, o)
			}
			b.WriteByte(':')
			if o.indent {
				b.WriteByte(' ')
			}
			if err := jsEmit(b, t.entries[i].v, inner); err != nil {
				return err
			}
		}
		if len(t.entries) > 0 {
			jsEmitNewline(b, o)
		}
		b.WriteByte('}')
	case []any:
		inner := o
		inner.depth = o.depth + 1
		b.WriteByte('[')
		for i, m := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			jsEmitNewline(b, inner)
			if err := jsEmit(b, m, inner); err != nil {
				return err
			}
		}
		if len(t) > 0 {
			jsEmitNewline(b, o)
		}
		b.WriteByte(']')
	case *Atomic: // a decimal or an integer
		b.WriteString(t.Lexical())
	case json.RawMessage:
		b.Write(t)
	case jsPreEscaped:
		b.WriteByte('"')
		b.WriteString(string(t))
		b.WriteByte('"')
	case jsNodeText:
		// A node already serialized by json-node-output-method: escaped like
		// any other JSON string, but NOT character-mapped a second time (the
		// nested serialization applied the character map itself).
		jsEmitStringOpts(b, string(t), jsEmitOpts{maxRune: o.maxRune})
	case string:
		jsEmitStringOpts(b, t, o)
	case bool:
		if t {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case float64:
		s, err := jsMarshalNumber(t)
		if err != nil {
			return err
		}
		b.WriteString(s)
	default:
		return fmt.Errorf("err:SERE0021: cannot serialize %T to JSON", v)
	}
	return nil
}

// jsEmitString writes a JSON string literal, escaping what JSON requires (",
// \, control characters) plus the solidus, which the JSON output method and
// fn:xml-to-json both render as \/ (xml-to-json-017, serialize-json-127/128)
// — never <, > or &.
func jsEmitString(b *strings.Builder, s string) { jsEmitStringEnc(b, s, 0) }

// jsEmitStringEnc is jsEmitString for an encoding limited to maxRune (0 =
// unrestricted): higher code points are written as \uXXXX, non-BMP ones as a
// surrogate pair.
func jsEmitStringEnc(b *strings.Builder, s string, maxRune rune) {
	jsEmitStringOpts(b, s, jsEmitOpts{maxRune: maxRune})
}

// jsEmitStringOpts is jsEmitStringEnc plus use-character-maps: a character the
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
		s, err := serAdaptiveItem(it, p)
		if err != nil {
			return nil, err
		}
		b.WriteString(s)
	}
	return NewString(b.String()), nil
}

// serAdaptiveSeq renders a map value or array member: a single item stands
// alone, anything else is parenthesised.
func serAdaptiveSeq(o Object, p serParams) (string, error) {
	items := Items(o)
	if len(items) == 1 {
		return serAdaptiveItem(items[0], p)
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		s, err := serAdaptiveItem(it, p)
		if err != nil {
			return "", err
		}
		parts = append(parts, s)
	}
	return "(" + strings.Join(parts, ",") + ")", nil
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
		var cmap map[rune]string
		if len(p.charMaps) > 0 {
			cmap = make(map[rune]string, len(p.charMaps))
			for k, rep := range p.charMaps {
				for _, r := range k {
					cmap[r] = rep
				}
			}
		}
		return xmltree.Serialize(v, xmltree.SerializeOptions{
			Method: "xml", Indent: p.indent, OmitXMLDeclaration: p.omitXMLDecl,
			Encoding: p.encoding, XMLVersion: p.version, CharacterMap: cmap,
		}), nil
	case *Map:
		var b strings.Builder
		b.WriteString("map{")
		for i, k := range v.Keys() {
			if i > 0 {
				b.WriteByte(',')
			}
			ks, err := serAdaptiveItem(k, p)
			if err != nil {
				return "", err
			}
			vs, err := serAdaptiveSeq(v.Get(k), p)
			if err != nil {
				return "", err
			}
			b.WriteString(ks + ":" + vs)
		}
		b.WriteByte('}')
		return b.String(), nil
	case *Array:
		parts := make([]string, 0, v.Size())
		for _, m := range v.Members() {
			s, err := serAdaptiveSeq(m, p)
			if err != nil {
				return "", err
			}
			parts = append(parts, s)
		}
		return "[" + strings.Join(parts, ",") + "]", nil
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
		return nil, fmt.Errorf("err:FOJS0001: invalid JSON: %v", err)
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			o := &jsObj{}
			for t.more() {
				kt, err := t.token()
				if err != nil {
					return nil, fmt.Errorf("err:FOJS0001: invalid JSON: %v", err)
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
		return nil, fmt.Errorf("err:FOJS0001: invalid JSON: %v", err)
	}
	switch kind {
	case '{':
		o := &jsObj{}
		for t.more() {
			kk, key, err := t.scan()
			if err != nil {
				return nil, fmt.Errorf("err:FOJS0001: invalid JSON: %v", err)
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

// jsConvert converts a value decoded from JSON (via encoding/json with
// UseNumber) into the corresponding XDM Object representation.
//
//	JSON object  -> *Map (keys are xs:string atomics)
//	JSON array   -> *Array (one member per element)
//	number       -> xs:double
//	string       -> xs:string
//	true/false   -> xs:boolean
//	null         -> empty sequence
func jsConvert(v any) Object {
	switch t := v.(type) {
	case nil:
		return emptySeq
	case bool:
		return NewBool(t)
	case string:
		return NewString(t)
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil {
			return NewDouble(0)
		}
		return NewDouble(f)
	case float64:
		return NewDouble(t)
	case map[string]any:
		m := NewMap()
		for k, mv := range t {
			m.Put(NewString(k), jsConvert(mv))
		}
		return m
	case []any:
		members := make([]Object, len(t))
		for i, mv := range t {
			members[i] = jsConvert(mv)
		}
		return NewArray(members)
	default:
		return emptySeq
	}
}

// jsParse decodes a JSON string into an XDM Object. It returns an err:FOJS0001
// error when the input is not well-formed JSON.
func jsParse(s string) (Object, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("err:FOJS0001: invalid JSON: %v", err)
	}
	// Reject trailing content after the first JSON value.
	if err := jsCheckTrailing(s, dec); err != nil {
		return nil, err
	}
	return jsConvert(v), nil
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
	if dv := m.Get(NewString("duplicates")); !jsIsEmpty(dv) {
		if a, ok := firstItem(dv).(*Atomic); ok && !isStringType(a.T) && a.T != XSuntypedAtomic && a.T != XSanyURI {
			return opts, fmt.Errorf("err:XPTY0004: the option 'duplicates' is a string, not %s", a.T)
		}
		d := itemString(firstItem(dv))
		switch d {
		case "reject", "use-first", "use-last", "use-any":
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
	if fv := m.Get(NewString("fallback")); !jsIsEmpty(fv) {
		fn, isFn := firstItem(fv).(*Function)
		if !isFn {
			return opts, fmt.Errorf("err:XPTY0004: option \"fallback\" must be a function")
		}
		if fn.Arity != 1 {
			return opts, fmt.Errorf("err:XPTY0004: the fallback function must have arity 1")
		}
		// fallback is only meaningful with escape=false; combining it with
		// escape=true is an error (json-doc-027).
		if ev := m.Get(NewString("escape")); !jsIsEmpty(ev) && ToBool(ev) {
			return opts, fmt.Errorf("err:FOJS0005: options \"escape\" and \"fallback\" cannot be combined")
		}
		opts.fallback = fn
	}
	return opts, nil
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
	items := Items(m.Get(k))
	if len(items) != 1 {
		return false, true, fmt.Errorf("err:XPTY0004: option %q must be a single xs:boolean", key)
	}
	switch b := items[0].(type) {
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
	s, ok := ctx.Resolver.ResolveText(uri)
	if !ok {
		return nil, fmt.Errorf("err:FOUT1170: cannot retrieve %q", uri)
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
	}
	return nil
}

// serMapKey classifies a parameter-map key: an xs:string names a standard
// parameter; an xs:QName key is an implementation-defined parameter and is
// ignored — including one in no namespace, which is not the standard
// parameter of that name (serialize-xml-120b: QName("","indent") does not
// switch indentation on).
func serMapKey(k Item) (string, bool) {
	if a, ok := k.(*Atomic); ok && a.T == XSqname {
		return "", false
	}
	return itemString(k), true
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
	it := items[0]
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
			if name == "standalone" && b.T == XSstring && b.Lexical() == "omit" {
				return serApply(p, name, "omit")
			}
		}
		return fmt.Errorf("err:XPTY0004: serialize: %s must be an xs:boolean", name)
	}
	if name == "html-version" {
		if a, ok := it.(*Atomic); !ok || !a.IsNumeric() {
			return fmt.Errorf("err:XPTY0004: serialize: html-version must be numeric")
		}
	}
	if name == "method" || name == "json-node-output-method" {
		// The methods without a namespace are those of the specification (F&O
		// 3.1 §14.1.3, note 2; Serialization 3.1 §3); json and adaptive write no node.
		a, _ := it.(*Atomic)
		switch m := itemString(it); {
		case a != nil && a.T == XSqname && a.qnv().Space != "":
		case a != nil && a.T == XSqname,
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

// serStringItem returns the lexical value of an item that is an xs:string or
// xs:untypedAtomic (or a bare Go string), and false for any other type — used
// to enforce the use-character-maps key/value string types (139b/140b/141b).
func serStringItem(it Item) (string, bool) {
	switch v := it.(type) {
	case string:
		return v, true
	case *Atomic:
		if v.T == XSstring || v.T == XSuntypedAtomic {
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
	if xmlLike && p.undeclarePfx && (p.version == "" || p.version == "1.0") { // Serialization 3.1 §5.1.8
		return nil, fmt.Errorf("err:SEPM0010: undeclare-prefixes=yes requires version 1.1")
	}
	if xmlLike && p.omitXMLDecl { // Serialization 3.1 §5.1.7
		if p.standalone != "" {
			return nil, fmt.Errorf("err:SEPM0009: omit-xml-declaration=yes is incompatible with standalone=%q", p.standalone)
		}
		if p.doctypeSystem != "" && p.version != "" && p.version != "1.0" {
			return nil, fmt.Errorf("err:SEPM0009: omit-xml-declaration=yes is incompatible with doctype-system at version %q", p.version)
		}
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
		v, err := jsToJSONValue(in, &p)
		if err != nil {
			return nil, err
		}
		b, err := jsMarshalOpts(v, jsEmitOpts{maxRune: serMaxRune(p.encoding), charMap: p.charMaps})
		if err != nil {
			return nil, err
		}
		return NewString(b), nil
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
	opts := xmltree.SerializeOptions{
		Method:              p.method,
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
	if p.method == "html" {
		opts.HTMLVersion = p.htmlVersion
		if opts.HTMLVersion == "" {
			opts.HTMLVersion = p.version
		}
		opts.IncludeContentType = !p.noContentType
	}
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
	write := func(n *xmltree.Node) {
		b.WriteString(xmltree.Serialize(n, opts))
		opts.OmitXMLDeclaration = true // it stands once, in front
		if n.Kind == xmltree.KindElement || n.Kind == xmltree.KindDocument {
			opts.DoctypePublic, opts.DoctypeSystem = "", "" // before the first element
		}
	}
	// The atomic values and the separators are strings, which steps 3 and 4
	// make text nodes: a "&" in them is written as a node's is.
	text := ""
	flush := func() {
		if text != "" {
			write(xmltree.NewText(text))
			text = ""
		}
	}
	prevAtomic := false
	for i, it := range items {
		_, isNode := it.(*xmltree.Node)
		if i > 0 && (p.hasItemSep || (prevAtomic && !isNode)) {
			text += sep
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
			text += itemString(it)
		}
	}
	flush()
	if b.Len() == 0 && xmlLike && !opts.OmitXMLDeclaration {
		write(xmltree.NewText("")) // the declaration alone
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
// form (SENR0001).
func serNodeString(n *xmltree.Node, p *serParams) (jsNodeText, error) {
	switch n.Kind {
	case xmltree.KindAttribute, xmltree.KindNamespace:
		return "", fmt.Errorf("err:SENR0001: cannot serialize an attribute or namespace node as JSON")
	}
	method := "xml"
	if p != nil && p.nodeMethod != "" {
		method = p.nodeMethod
	}
	if method == "text" {
		return jsNodeText(n.StringValue()), nil
	}
	// An html/xhtml json-node-output-method writes the content-type <meta>
	// the same way the standalone html serializer does (output-0702,
	// result-document-1402: the nested document's <head> must gain
	// http-equiv="Content-Type"); include-content-type defaults to yes and
	// there is no way to spell it separately for the nested serialization.
	opts := xmltree.SerializeOptions{Method: method, OmitXMLDeclaration: true}
	if p != nil {
		opts.CharacterMap = serCharMap(p.charMaps)
	}
	if method == "html" || method == "xhtml" {
		opts.IncludeContentType = true
		opts.HTMLVersion = p.htmlVersion
	}
	return jsNodeText(xmltree.Serialize(n, opts)), nil
}

// jsXMLValue converts an XDM Object decoded representation into the Go value
// graph used by encoding/json (used by xml-to-json). p carries the fn:serialize
// parameters (allow-duplicate-names, json-node-output-method); nil for callers
// without any.
func jsToJSONValue(o Object, p *serParams) (any, error) {
	switch v := o.(type) {
	case *Map:
		out := &jsObj{}
		// The names put so far are the entries' keys; a set of them is
		// built only past jsSeenLinear members (see jsXMLNodeToValueIn).
		var seen map[string]bool
		var err error
		v.Range(func(k Item, val Object) bool {
			var mv any
			if mv, err = jsToJSONValue(val, p); err != nil {
				return false
			}
			name := itemString(k)
			// Distinct map keys whose string values coincide (e.g. an xs:QName
			// and a string) would emit duplicate JSON object names, which is an
			// error unless allow-duplicate-names is set (serialize-json-010/011).
			dup := false
			if seen == nil && len(out.entries) >= jsSeenLinear {
				seen = make(map[string]bool, 2*jsSeenLinear)
				for i := range out.entries {
					seen[out.entries[i].k] = true
				}
			}
			if seen != nil {
				dup = seen[name]
				seen[name] = true
			} else {
				for i := range out.entries {
					if out.entries[i].k == name {
						dup = true
						break
					}
				}
			}
			if dup && (p == nil || !p.allowDup) {
				err = fmt.Errorf("err:SERE0022: duplicate name %q in JSON output", name)
				return false
			}
			out.put(name, mv)
			return true
		})
		if err != nil {
			return nil, err
		}
		return out, nil
	case *Array:
		out := make([]any, 0, v.Size())
		for _, m := range v.Members() {
			mv, err := jsToJSONValue(m, p)
			if err != nil {
				return nil, err
			}
			out = append(out, mv)
		}
		return out, nil
	case *xmltree.Node:
		return serNodeString(v, p)
	case *Atomic:
		switch {
		case v.T == XSboolean:
			return v.Bool(), nil
		case v.T == XSdouble || v.T == XSfloat:
			return v.Float(), nil
		case v.IsNumeric():
			// The value itself: as a double it would lose digits.
			return v, nil
		default:
			return v.Lexical(), nil
		}
	case bool:
		return v, nil
	case float64:
		return v, nil
	case string:
		return v, nil
	case Sequence:
		if len(v) == 0 {
			return nil, nil
		}
		if len(v) == 1 {
			return jsToJSONValue(v[0], p)
		}
		return nil, fmt.Errorf("err:SERE0023: sequence of more than one item cannot be serialized to JSON")
	case NodeSet:
		if len(v) == 0 {
			return nil, nil
		}
		if len(v) == 1 {
			return serNodeString(v[0], p)
		}
		return nil, fmt.Errorf("err:SERE0023: sequence of more than one item cannot be serialized to JSON")
	case nil:
		return nil, nil
	default:
		return nil, fmt.Errorf("err:SERE0021: value cannot be serialized to JSON")
	}
}

// jsXMLNodeToValue interprets a json-to-xml style element (in the
// http://www.w3.org/2005/xpath-functions namespace) and produces the Go value
// graph for re-serialization as JSON. Element local names are: map, array,
// string, number, boolean, null. The "key" attribute names map entries.
func jsXMLNodeToValue(n *xmltree.Node) (any, error) {
	return jsXMLNodeToValueIn(n, false)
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
func jsCheckAttrs(n *xmltree.Node, inMap bool) error {
	for _, a := range n.Attrs {
		switch a.Space() {
		case "":
			// key/escaped-key are allowed anywhere (only significant inside a
			// map); escaped only on string elements.
			ok := a.Local() == "key" || a.Local() == "escaped-key" ||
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

func jsXMLNodeToValueIn(n *xmltree.Node, inMap bool) (any, error) {
	// Every element in the input must be in the xpath-functions namespace.
	if n.Space() != jsXFNS {
		return nil, fmt.Errorf("err:FOJS0006: element <%s> is not in the xpath-functions namespace", n.Local())
	}
	if err := jsCheckAttrs(n, inMap); err != nil {
		return nil, err
	}
	switch n.Local() {
	case "map":
		if err := jsElementsOnly(n); err != nil {
			return nil, err
		}
		out := &jsObj{}
		// The decoded keys seen so far are the entries' own keys while no
		// escaped key has been put (putRaw stores the escaped form) and the
		// object is small: a set of them is built only past jsSeenLinear
		// members or at the first escaped key, when every key stored so far
		// is its decoded form. A Go map per object was two allocations and
		// a hash per member for the four-member records of a JSON array.
		var seen map[string]bool
		for _, c := range n.Children {
			if c.Kind != xmltree.KindElement {
				continue
			}
			key, ok := c.AttrLocal("key")
			if !ok {
				return nil, fmt.Errorf("err:FOJS0006: map child <%s> has no key attribute", c.Local())
			}
			escKey := false
			if esc, present, err := jsBoolAttrOf(c, "escaped-key"); err != nil {
				return nil, err
			} else if present && esc {
				escKey = true
			}
			// Duplicate detection compares the DECODED key; output keeps the
			// escaped form verbatim.
			decoded := key
			if escKey {
				var err error
				decoded, err = jsUnescape(key)
				if err != nil {
					return nil, err
				}
			}
			if seen == nil && (escKey || len(out.entries) >= jsSeenLinear) {
				seen = make(map[string]bool, 2*jsSeenLinear)
				for i := range out.entries {
					seen[out.entries[i].k] = true
				}
			}
			if seen != nil {
				if seen[decoded] {
					return nil, fmt.Errorf("err:FOJS0006: duplicate key %q in map", decoded)
				}
				seen[decoded] = true
			} else {
				for i := range out.entries {
					if out.entries[i].k == decoded {
						return nil, fmt.Errorf("err:FOJS0006: duplicate key %q in map", decoded)
					}
				}
			}
			cv, err := jsXMLNodeToValueIn(c, true)
			if err != nil {
				return nil, err
			}
			if escKey {
				raw, err := jsValidateEscaped(key)
				if err != nil {
					return nil, err
				}
				out.putRaw(raw, cv)
			} else {
				out.put(key, cv)
			}
		}
		return out, nil
	case "array":
		if err := jsElementsOnly(n); err != nil {
			return nil, err
		}
		out := []any{}
		for _, c := range n.Children {
			if c.Kind != xmltree.KindElement {
				continue
			}
			cv, err := jsXMLNodeToValueIn(c, false)
			if err != nil {
				return nil, err
			}
			out = append(out, cv)
		}
		return out, nil
	case "string":
		if err := jsTextOnly(n); err != nil {
			return nil, err
		}
		s := n.StringValue()
		if esc, present, err := jsBoolAttrOf(n, "escaped"); err != nil {
			return nil, err
		} else if present && esc {
			raw, err := jsValidateEscaped(s)
			if err != nil {
				return nil, err
			}
			return jsPreEscaped(raw), nil
		}
		return s, nil
	case "number":
		if err := jsTextOnly(n); err != nil {
			return nil, err
		}
		s := xmltree.TrimSpace(n.StringValue())
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("err:FOJS0006: invalid number: %v", err)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("err:FOJS0006: number %q is not a valid JSON number", s)
		}
		// The number is the xs:double VALUE, serialized canonically (the
		// lexical form is not preserved: " -0e0 " serializes as "-0").
		rendered, _ := jsMarshalNumber(f)
		return json.RawMessage(rendered), nil
	case "boolean":
		if err := jsTextOnly(n); err != nil {
			return nil, err
		}
		switch xmltree.TrimSpace(n.StringValue()) {
		case "true", "1":
			return true, nil
		case "false", "0":
			return false, nil
		default:
			return nil, fmt.Errorf("err:FOJS0006: invalid boolean %q", n.StringValue())
		}
	case "null":
		if err := jsTextOnly(n); err != nil {
			return nil, err
		}
		if xmltree.TrimSpace(n.StringValue()) != "" {
			return nil, fmt.Errorf("err:FOJS0006: <null> must be empty")
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("err:FOJS0006: unexpected element <%s> in json-to-xml input", n.Local())
	}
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
		if m, ok := arg(args, 1).(*Map); ok && m.Contains(NewString("indent")) {
			iv := m.Get(NewString("indent"))
			items := Items(iv)
			if len(items) != 1 {
				return nil, fmt.Errorf("err:XPTY0004: xml-to-json 'indent' option must be a single xs:boolean")
			}
			switch it := items[0].(type) {
			case bool:
				indent = it
			case *Atomic:
				if it.T != XSboolean {
					return nil, fmt.Errorf("err:XPTY0004: xml-to-json 'indent' option must be an xs:boolean")
				}
				indent = it.Bool()
			default:
				return nil, fmt.Errorf("err:XPTY0004: xml-to-json 'indent' option must be an xs:boolean")
			}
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
	v, err := jsXMLNodeToValue(root)
	if err != nil {
		return nil, err
	}
	b, err := jsMarshalOpts(v, jsEmitOpts{indent: indent})
	if err != nil {
		return nil, fmt.Errorf("err:FOJS0006: %v", err)
	}
	return NewString(b), nil
}

// jsBuildXMLNode builds a json-to-xml style element node for the given Go value
// graph (as produced by encoding/json with UseNumber). A map entry's element
// carries its key — possibly the empty string (json-to-xml-034) — in a "key"
// attribute; key is nil for every other value.
func jsBuildXMLNode(v any, key *string) *xmltree.Node {
	return newJSTreeBuilder(v, key, false).build(v, key)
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
		n++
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
// builder's array (made on its own should the array run short).
func (b *jsTreeBuilder) list(k int) []*xmltree.Node {
	if k > len(b.slots) {
		return make([]*xmltree.Node, 0, k)
	}
	l := b.slots[:0:k]
	b.slots = b.slots[k:]
	return l
}

// build is jsBuildXMLNode for the escape=true option, where the string
// values already carry JSON escape sequences instead of the characters they
// stand for. Such a value is marked escaped="true" (a key, escaped-key=
// "true") so fn:xml-to-json can read it back — but only when it actually
// CONTAINS a backslash escape; a string that needed none is indistinguishable
// from an unescaped one and carries no attribute (json-to-xml-escape-003 vs
// -005/-006).
func (b *jsTreeBuilder) build(v any, key *string) *xmltree.Node {
	esc := func(s string) bool { return b.escape && strings.Contains(s, `\`) }
	element := func(name *xmltree.Name) *xmltree.Node {
		el := b.a.New()
		el.Kind, el.NameRef = xmltree.KindElement, name
		return el
	}
	text := func(el *xmltree.Node, value string) {
		tn := b.a.New()
		tn.Kind, tn.Value, tn.Parent = xmltree.KindText, value, el
		el.Children = append(b.list(1), tn)
	}
	// attr adds an attribute (the element's first, or its second): the
	// names are distinct, so no scan for one of the name is needed.
	attr := func(el *xmltree.Node, name *xmltree.Name, value string) {
		at := b.a.New()
		at.Kind, at.NameRef, at.Value, at.Parent = xmltree.KindAttribute, name, value, el
		if el.Attrs == nil {
			el.Attrs = b.list(1)
		}
		el.Attrs = append(el.Attrs, at)
	}
	var el *xmltree.Node
	switch t := v.(type) {
	case nil:
		el = element(jsNameNull)
	case bool:
		el = element(jsNameBoolean)
		text(el, strconv.FormatBool(t))
	case string:
		el = element(jsNameString)
		text(el, t)
		if esc(t) {
			attr(el, jsNameEscaped, "true")
		}
	case json.RawMessage:
		el = element(jsNameNumber)
		text(el, string(t))
	case json.Number:
		el = element(jsNameNumber)
		text(el, string(t))
	case float64:
		el = element(jsNameNumber)
		text(el, strconv.FormatFloat(t, 'g', -1, 64))
	case *jsObj:
		el = element(jsNameMap)
		if len(t.entries) > 0 {
			el.Children = b.list(len(t.entries))
		}
		for i := range t.entries {
			k := t.entries[i].k
			el.Append(b.build(t.entries[i].v, &k))
		}
	case []any:
		el = element(jsNameArray)
		if len(t) > 0 {
			el.Children = b.list(len(t))
		}
		for _, mv := range t {
			el.Append(b.build(mv, nil))
		}
	default:
		el = element(jsNameNull)
	}
	if key != nil {
		attr(el, jsNameKey, *key)
		if esc(*key) {
			attr(el, jsNameEscapedKey, "true")
		}
	}
	return el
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
			if dv := m.Get(NewString("duplicates")); !jsIsEmpty(dv) {
				dupGiven = true
				switch it := firstItem(dv).(type) {
				case *Atomic:
					if !isStringType(it.T) && it.T != XSuntypedAtomic && it.T != XSanyURI {
						return nil, fmt.Errorf("err:XPTY0004: the option 'duplicates' is a string, not %s", it.T)
					}
				case bool, float64:
					return nil, fmt.Errorf("err:XPTY0004: the option 'duplicates' is a string")
				}
				switch itemString(firstItem(dv)) {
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
			// A fallback must be a single-argument function (json-to-xml-error-041).
			if fv := m.Get(NewString("fallback")); !jsIsEmpty(fv) {
				fn, ok := firstItem(fv).(*Function)
				if !ok {
					return nil, fmt.Errorf("err:XPTY0004: 'fallback' must be a function")
				}
				if fn.Arity != 1 {
					return nil, fmt.Errorf("err:XPTY0004: 'fallback' function must have arity 1")
				}
				// fallback is only meaningful with escape=false; combining the
				// two is an error (json-to-xml-027).
				if ev := m.Get(NewString("escape")); !jsIsEmpty(ev) && ToBool(ev) {
					return nil, fmt.Errorf("err:FOJS0005: options \"escape\" and \"fallback\" cannot be combined")
				}
				opts.fallback = fn
			}
		}
	}
	// A leading byte order mark is ignored (F&O 3.1 §17.5.4).
	src := strings.TrimPrefix(ToString(in), "\uFEFF")
	tok := newJSTokenizer(src, opts)
	v, err := jsDecodeOrdered(tok)
	if err != nil {
		return nil, err
	}
	if err := tok.trailing(); err != nil {
		return nil, err
	}
	if validate && !dupGiven {
		reject = true // the default, as the schema admits no duplicates
	}
	if reject {
		if err := jsCheckNoDupKeys(v); err != nil {
			return nil, err
		}
	}
	if useFirst {
		v = jsDedupFirst(v)
	}
	doc := &xmltree.Node{Kind: xmltree.KindDocument}
	doc.SetEphemeral(true)
	root := newJSTreeBuilder(v, nil, opts.escape).build(v, nil)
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
