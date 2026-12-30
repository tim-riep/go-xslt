package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
	"strings"
)

// This file implements two related XSLT 3.0 instructions:
//
//   - xsl:message  — emit a (possibly terminating) message.
//   - xsl:assert   — fail with a message when a boolean test is false.
//
// Both produce their message content from a @select expression AND/OR a
// sequence-constructor body — unlike most select-or-content instructions,
// XSLT §12.2/§17.2 let the two combine: when @select is present its value is
// the initial content, and a non-empty sequence-constructor body supplies
// ADDITIONAL content appended after it (version-017: "message 1: " selected
// plus "A message" body content concatenate to one message). The combined
// content is recorded in eng.messages. All private helpers/types are
// prefixed with "msg".

func init() {
	instrRegistry["message"] = msgCompileMessage
	instrRegistry["assert"] = msgCompileAssert
}

// msgMessage is the compiled form of xsl:message.
type msgMessage struct {
	el        *xmltree.Node
	sel       *xpath.Parsed // @select (optional, combines with body — see above)
	body      []instruction // sequence constructor (additional content after @select, or the whole content when @select is absent)
	terminate *avt          // @terminate AVT, evaluates to "yes"/"no" (optional)
	errorCode *avt          // @error-code AVT, an EQName (optional; default err:XTMM9000)
}

func (*msgMessage) instr() {}

// msgAssert is the compiled form of xsl:assert.
type msgAssert struct {
	el   *xmltree.Node
	test *xpath.Parsed // @test boolean (required)
	sel  *xpath.Parsed // @select (optional, combines with body — see above)
	body []instruction // sequence constructor (additional content after @select, or the whole content when @select is absent)
	// errorCode is @error-code, the EQName of the error a failed assertion
	// raises (an AVT; default err:XTMM9001).
	errorCode *avt
}

func (*msgAssert) instr() {}

func msgCompileMessage(c *compiler, el *xmltree.Node) (instruction, error) {
	m := &msgMessage{el: el}
	if s, ok := el.AttrLocal("select"); ok {
		p, err := c.parseXPathFor(el, s)
		if err != nil {
			return nil, errAt(el, "xsl:message bad select %q: %v", s, err)
		}
		m.sel = p
	}
	body, err := c.compileSequence(childNodesForBody(el))
	if err != nil {
		return nil, err
	}
	m.body = body
	if t, ok := el.AttrLocal("terminate"); ok {
		a, err := c.parseAVTFor(el, t)
		if err != nil {
			return nil, errAt(el, "xsl:message bad terminate %q: %v", t, err)
		}
		m.terminate = a
	}
	if ec, ok := el.AttrLocal("error-code"); ok {
		a, err := c.parseAVTFor(el, ec)
		if err != nil {
			return nil, errAt(el, "xsl:message bad error-code %q: %v", ec, err)
		}
		m.errorCode = a
	}
	return m, nil
}

// msgErrorCode is the error QName of a terminating xsl:message or a failed
// xsl:assert (XSLT 3.0 §23.1, §23.2): the effective value of @error-code when it
// is a valid EQName, otherwise the instruction's own code.
func (eng *engine) msgErrorCode(code *avt, el *xmltree.Node, own string, r rt) (xmltree.Name, error) {
	def := xmltree.Name{Space: tcErrNS, Local: own, Prefix: "err"}
	if code == nil {
		return def, nil
	}
	v, err := eng.evalAVT(code, el, r)
	if err != nil {
		return def, err
	}
	v = xmltree.TrimSpace(v)
	if uri, local, ok := bracedEQName(v); ok {
		if !isNCName(local) {
			return def, nil
		}
		return xmltree.Name{Space: uri, Local: local}, nil
	}
	if !isLexicalQName(v) {
		return def, nil
	}
	prefix, local := "", v
	if i := strings.IndexByte(v, ':'); i >= 0 {
		prefix, local = v[:i], v[i+1:]
	}
	uri := ""
	if prefix != "" {
		u, ok := el.LookupPrefix(prefix)
		if !ok {
			return def, nil
		}
		uri = u
	}
	return xmltree.Name{Space: uri, Local: local, Prefix: prefix}, nil
}

func msgCompileAssert(c *compiler, el *xmltree.Node) (instruction, error) {
	test, err := c.requireExpr(el, "test")
	if err != nil {
		return nil, err
	}
	a := &msgAssert{el: el, test: test}
	if ec, ok := el.AttrLocal("error-code"); ok {
		code, err := c.parseAVTFor(el, ec)
		if err != nil {
			return nil, errAt(el, "xsl:assert bad error-code %q: %v", ec, err)
		}
		a.errorCode = code
	}
	if s, ok := el.AttrLocal("select"); ok {
		p, err := c.parseXPathFor(el, s)
		if err != nil {
			return nil, errAt(el, "xsl:assert bad select %q: %v", s, err)
		}
		a.sel = p
	}
	body, err := c.compileSequence(childNodesForBody(el))
	if err != nil {
		return nil, err
	}
	a.body = body
	return a, nil
}

// fragIsTextOnly reports whether frag's direct children are all text nodes —
// the common case for a plain-text message, where the OLD plain string-value
// behavior (no XML escaping/reparsing round-trip) must be preserved exactly.
func fragIsTextOnly(frag *xmltree.Node) bool {
	for _, c := range frag.Children {
		if c.Kind != xmltree.KindText {
			return false
		}
	}
	return true
}

// msgContent builds the message's content from a @select expression (if
// present) followed by a body sequence constructor (if present); see the file
// comment for how the two combine. A plain-text result (the overwhelming
// common case) is returned as-is via StringValue, matching prior behavior
// exactly; content that includes actual nodes (message-0202, version-017
// messages 2/3) is serialized to XML markup so assert-message's structural
// assertions can parse and query it like any other constructed content.
func msgContent(eng *engine, el *xmltree.Node, sel *xpath.Parsed, body []instruction, r rt) (string, error) {
	frag := &xmltree.Node{Kind: xmltree.KindDocument}
	if sel != nil {
		v, err := eng.eval(sel, el, r)
		if err != nil {
			return "", err
		}
		if err := eng.emitSequenceValue(v, frag); err != nil {
			return "", err
		}
	}
	if len(body) > 0 {
		if err := eng.execSequence(body, r, frag); err != nil {
			return "", err
		}
	}
	return msgText(frag), nil
}

// msgText is the message for its content, built in frag.
func msgText(frag *xmltree.Node) string {
	if len(frag.Attrs) > 0 {
		// Constructing simple content (XSLT 3.0 §5.7.2): an attribute node in
		// the result sequence is atomized like any other item — Serialize
		// never looks at a document node's own Attrs, so fold them in as
		// trailing atomic text before either return path below
		// (namespace-2602-style edge case).
		for _, a := range frag.Attrs {
			appendAtomicText(frag, a.Value)
		}
		frag.Attrs = nil
	}
	if fragIsTextOnly(frag) {
		return frag.StringValue()
	}
	return xmltree.Serialize(frag, xmltree.SerializeOptions{Method: "xml", OmitXMLDeclaration: true})
}

// msgFailed is the content of a message that ends the run: as a sequence, the $err:value
// xsl:catch sees (message-0501), and as the text of the message made of that. An error
// in it is the text.
func msgFailed(eng *engine, el *xmltree.Node, sel *xpath.Parsed, body []instruction, r rt) (xpath.Object, string) {
	frag := &xmltree.Node{Kind: xmltree.KindDocument}
	frag.SetNoAtomicMerge(true)
	frag.SetKeepDocItems(true)
	if sel != nil {
		v, err := eng.eval(sel, el, r)
		if err == nil {
			err = eng.emitSequenceValue(v, frag)
		}
		if err != nil {
			return xpath.EmptySequence, err.Error()
		}
	}
	if len(body) > 0 {
		if err := eng.execOwn(body, r, frag); err != nil {
			return xpath.EmptySequence, err.Error()
		}
	}
	numberValue(frag)
	value := fragAsSequence(frag)
	text := &xmltree.Node{Kind: xmltree.KindDocument}
	if err := eng.emitSequenceValue(value, text); err != nil {
		return value, err.Error()
	}
	return value, msgText(text)
}

func (n *msgMessage) exec(eng *engine, r rt, out *xmltree.Node) error {
	if n.terminate != nil {
		t, err := eng.evalAVT(n.terminate, n.el, r)
		if err != nil {
			return err
		}
		switch xmltree.TrimSpace(t) {
		case "yes", "true", "1":
			// XSLT 3.0 §12.2: terminate="yes" raises the dynamic error XTMM9000, which
			// xsl:try can catch like any other. (The content is evaluated once: it may
			// have messages in it.)
			value, msg := msgFailed(eng, n.el, n.sel, n.body, r)
			eng.messages = append(eng.messages, msg)
			code, err := eng.msgErrorCode(n.errorCode, n.el, "XTMM9000", r)
			if err != nil {
				return err
			}
			return xpath.NewError(code, "xsl:message terminated: "+msg, value)
		case "no", "false", "0":
		default:
			// An AVT in a position where only a fixed set of values is
			// permitted must produce one of them (error-0030a: terminate
			// ="{$x}" with $x = 'bananas').
			return errAt(n.el, "err:XTDE0030: %q is not a permitted value for xsl:message/@terminate", t)
		}
	}
	msg, err := msgContent(eng, n.el, n.sel, n.body, r)
	if err != nil {
		// A dynamic error while building the message CONTENT does not fail
		// the transformation: xsl:message is a diagnostic aside, and XSLT 3.0
		// §12.2 leaves the effect of such an error implementation-defined
		// (message-0404 divides by zero inside the message and still expects
		// the result tree). The message says what went wrong.
		msg = err.Error()
	}
	eng.messages = append(eng.messages, msg)
	return nil
}

// exec evaluates @test; a value that is false, or an error, makes the assertion
// fail, which is what xsl:message terminate="yes" does (XSLT 3.0 §23.2).
func (n *msgAssert) exec(eng *engine, r rt, out *xmltree.Node) error {
	if eng.noAssertions {
		return nil
	}
	v, err := eng.eval(n.test, n.el, r)
	holds := false
	if err == nil {
		holds, err = xpath.EffectiveBoolErr(v)
	}
	if holds {
		return nil
	}
	if err != nil && strings.Contains(err.Error(), "XPDY0130") {
		return err // a limit of the run, not of the assertion
	}
	desc := "xsl:assert failed: "
	if err != nil {
		desc = "xsl:assert failed, its test is an error (" + err.Error() + "): "
	}
	value, msg := msgFailed(eng, n.el, n.sel, n.body, r)
	eng.messages = append(eng.messages, msg)
	code, err := eng.msgErrorCode(n.errorCode, n.el, "XTMM9001", r)
	if err != nil {
		return err
	}
	return xpath.NewError(code, desc+msg, value)
}
