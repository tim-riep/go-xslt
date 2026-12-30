package xslt

import (
	"errors"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// tcErrNS is the namespace for the XSLT/XQuery error variables (err:code etc.).
const tcErrNS = "http://www.w3.org/2005/xqt-errors"

// tryCatch implements xsl:try with one or more xsl:catch children. The try body
// (either @select or the element body, excluding xsl:catch children) is run into
// a temporary fragment; if it fails, a matching xsl:catch is selected and its
// body is run with the err: error variables bound in scope.
type tryCatch struct {
	sel     *xpath.Parsed // @select (optional; else use body)
	body    []instruction // try body (children minus xsl:catch)
	catches []*tcCatch
	el      *xmltree.Node
	// rollback reflects @rollback-output (default yes). With "no" the
	// processor is allowed to refuse recovery once output has been written —
	// XTDE3530 (try-034), while a failure before any output is still
	// recoverable (try-033).
	rollback bool
}

// tcCatch is a compiled xsl:catch child.
type tcCatch struct {
	codes []xmltree.Name // resolved error codes from @errors; empty means '*'/all
	all   bool           // true if @errors absent or contains '*'
	sel   *xpath.Parsed  // @select — the catch value, used INSTEAD of the body
	body  []instruction
	el    *xmltree.Node
	uses  [len(tcVars)]bool // which of tcVars it may refer to
}

// tcVars are the variables xsl:catch supplies (§8.3), by Clark name.
var tcVars = [...]string{
	"{" + tcErrNS + "}code", "{" + tcErrNS + "}description", "{" + tcErrNS + "}value",
	"{" + tcErrNS + "}module", "{" + tcErrNS + "}line-number", "{" + tcErrNS + "}column-number",
}

// tcUses notes in uses the variables of tcVars whose names stand anywhere in
// the text of n: whatever does not is not referred to, and is not made.
func tcUses(n *xmltree.Node, uses *[len(tcVars)]bool) {
	note := func(text string) {
		for i, v := range tcVars {
			uses[i] = uses[i] || strings.Contains(text, v[len("{"+tcErrNS+"}"):])
		}
	}
	for _, a := range n.Attrs {
		note(a.Value)
	}
	for _, c := range n.Children {
		if c.Kind == xmltree.KindText {
			note(c.Value)
		} else {
			tcUses(c, uses)
		}
	}
}

func (*tryCatch) instr() {}

// tcNoop is the compiled form of a standalone xsl:catch (handled by xsl:try).
type tcNoop struct{}

func (*tcNoop) instr() {}

func (*tcNoop) exec(eng *engine, r rt, out *xmltree.Node) error { return nil }

func init() {
	instrRegistry["try"] = func(c *compiler, el *xmltree.Node) (instruction, error) {
		t := &tryCatch{el: el, rollback: true}
		if v, ok := el.AttrLocal("rollback-output"); ok {
			t.rollback = isXSLTTrue(xmltree.TrimSpace(v))
		}
		if sel, ok := el.AttrLocal("select"); ok {
			p, err := c.parseXPathFor(el, sel)
			if err != nil {
				return nil, errAt(el, "bad select %q: %v", sel, err)
			}
			t.sel = p
		}
		// Body = children that are not xsl:catch. With @select present the body
		// must be empty, but we tolerate ignoring it either way.
		var bodyNodes []*xmltree.Node
		for _, ch := range el.Children {
			if ch.Kind == xmltree.KindElement && ch.Space() == NS && ch.Local() == "catch" {
				cat, err := tcCompileCatch(c, ch)
				if err != nil {
					return nil, err
				}
				t.catches = append(t.catches, cat)
				continue
			}
			bodyNodes = append(bodyNodes, ch)
		}
		if t.sel == nil {
			body, err := c.compileSequence(bodyNodes)
			if err != nil {
				return nil, err
			}
			t.body = body
		}
		if len(t.catches) == 0 {
			return nil, errAt(el, "err:XTSE0010: xsl:try requires at least one xsl:catch child")
		}
		return t, nil
	}
	// xsl:catch on its own is a no-op; xsl:try handles its children.
	instrRegistry["catch"] = func(c *compiler, el *xmltree.Node) (instruction, error) {
		return &tcNoop{}, nil
	}
}

func tcCompileCatch(c *compiler, el *xmltree.Node) (*tcCatch, error) {
	cat := &tcCatch{el: el}
	if errs, ok := el.AttrLocal("errors"); ok {
		for _, tok := range xmltree.Fields(errs) {
			if tok == "*" {
				cat.all = true
				continue
			}
			if !isNameTest(tok) {
				return nil, errAt(el, "err:XTSE0020: %q in xsl:catch/@errors is not a name test", tok)
			}
			cat.codes = append(cat.codes, tcParseNameTest(el, tok))
		}
		if len(cat.codes) == 0 && !cat.all {
			cat.all = true
		}
	} else {
		cat.all = true
	}
	tcUses(el, &cat.uses)
	if sel, ok := el.AttrLocal("select"); ok {
		p, err := c.parseXPathFor(el, sel)
		if err != nil {
			return nil, errAt(el, "bad xsl:catch select %q: %v", sel, err)
		}
		cat.sel = p
		return cat, nil
	}
	body, err := c.compileSequence(childNodesForBody(el))
	if err != nil {
		return nil, err
	}
	cat.body = body
	return cat, nil
}

// tcParseNameTest resolves one token of xsl:catch/@errors, which is a
// NameTest: "err:FOAR0001", "Q{uri}local", "prefix:*", "*:local" or "*".
// An UNPREFIXED name is in NO namespace — xpath-default-namespace does not
// apply to it (try-036) — so it never matches a standard error code.
// Space/Local "*" stand for "any".
func tcParseNameTest(el *xmltree.Node, tok string) xmltree.Name {
	if strings.HasPrefix(tok, "*:") {
		return xmltree.Name{Space: "*", Local: tok[2:]}
	}
	if strings.HasSuffix(tok, ":*") {
		uri, _ := el.LookupPrefix(tok[:len(tok)-2])
		return xmltree.Name{Space: uri, Local: "*"}
	}
	if uri, local, ok := bracedEQName(tok); ok {
		if local == "*" {
			return xmltree.Name{Space: uri, Local: "*"}
		}
		return xmltree.Name{Space: uri, Local: local}
	}
	return resolveQName(el, tok)
}

func (t *tryCatch) exec(eng *engine, r rt, out *xmltree.Node) error {
	// Run the try part into a temporary fragment so partial output is discarded
	// on failure. Variables declared in the try body are NOT in scope in
	// xsl:catch (try-011/039/040), so the body gets its own scope.
	// The scratch fragment is a collector of items, whatever the destination
	// is: the items keep their types, their places and their identity, and
	// flushItems makes of them what the destination makes of such a sequence
	// (catalog-006/007, higher-order-functions-067).
	frag := eng.takeFrag()
	var tryErr error
	savedErrEl := eng.errEl
	eng.errEl = nil
	before := eng.resultsBefore()
	ps := eng.patState()
	ps.trys++
	if t.sel != nil {
		obj, err := eng.eval(t.sel, t.el, r)
		if err != nil {
			tryErr = err
		} else {
			tryErr = eng.emitSequenceValueRef(obj, frag)
		}
	} else {
		eng.pushScope()
		tryErr = eng.execSequence(t.body, r, frag)
		eng.popScope()
	}

	ps.trys--
	if tryErr == nil || isControlSignal(tryErr) {
		// A control-flow SENTINEL (xsl:break / xsl:next-iteration, which
		// propagate as error values) is not a failure: the try body completed
		// normally up to that point, so its output must be flushed and the
		// signal passed on untouched — never offered to xsl:catch, and never
		// subject to the rollback-output check (iterate-035 builds <pos> and
		// then breaks, and expects the <pos> to survive).
		eng.errEl = savedErrEl
		if err := eng.flushItems(frag, out); err != nil {
			return err
		}
		eng.giveFrag(frag)
		return tryErr
	}
	if b := eng.budget; b != nil && b.ctx != nil && b.ctx.Err() != nil {
		return b.stop() // whatever the error was: a long one may not have asked
	}
	if err := eng.ended(); err != nil {
		return err // a cancelled run is not to be recovered
	}
	if eng.ofGlobal(tryErr) || eng.ofOuter(tryErr, ps.trys) {
		// It did not arise in the try part, which only reads the variable (§8.3;
		// try-028).
		return tryErr
	}
	errEl := eng.errEl
	eng.errEl = savedErrEl

	// rollback-output="no" with output already written: recovery is refused.
	if !t.rollback && len(frag.Children) > 0 {
		return errAt(t.el, "err:XTDE3530: xsl:try rollback-output=\"no\" cannot recover after output has been written: %v", tryErr)
	}

	code, value := tcErrorParts(tryErr)
	cat := t.matchCatch(code)
	if cat == nil {
		// No matching catch: propagate the original error.
		return tryErr
	}
	eng.undoResults(before)

	eng.pushScope()
	defer eng.popScope()
	bind := func(i int, v xpath.Object) { eng.topFrame().bind(tcVars[i], v) }
	if cat.uses[0] {
		bind(0, xpath.NewQName(code))
	}
	if cat.uses[1] {
		bind(1, tcErrorDescription(tryErr, code))
	}
	if cat.uses[2] {
		bind(2, value)
	}
	if cat.uses[3] || cat.uses[4] || cat.uses[5] {
		module, line, col := tcErrorLocation(tryErr, errEl, t.el)
		bind(3, module)
		bind(4, line)
		bind(5, col)
	}
	if cat.sel != nil {
		v, err := eng.eval(cat.sel, cat.el, r)
		if err != nil {
			return err
		}
		return eng.emitSequenceValueRef(v, out)
	}
	return eng.execSequence(cat.body, r, out)
}

// tcErrorParts splits a dynamic error into the expanded error QName and the
// error object ($err:value). A structured *xpath.Error carries both directly;
// any other error's code is recovered from its "err:CODE:" message prefix and
// is by definition in the standard error namespace.
func tcErrorParts(err error) (xmltree.Name, xpath.Object) {
	var xe *xpath.Error
	if errors.As(err, &xe) {
		v := xe.Value
		if v == nil {
			v = xpath.Sequence{}
		}
		return xe.Code, v
	}
	code := tcExtractCode(err.Error())
	if code == "" {
		code = "FOER0000"
	}
	return xmltree.Name{Space: tcErrNS, Local: code, Prefix: "err"}, xpath.Sequence{}
}

// tcErrorDescription is $err:description (XSLT 3.0 §8.3): the message of the
// error without its code, which $err:code has. For an error raised by fn:error
// it is what the call gave, or the empty sequence.
func tcErrorDescription(err error, code xmltree.Name) xpath.Object {
	var xe *xpath.Error
	if errors.As(err, &xe) {
		if xe.Desc == "" {
			return xpath.Sequence{}
		}
		return xpath.NewString(xe.Desc)
	}
	return xpath.NewString(strings.TrimPrefix(err.Error(), "err:"+code.Local+": "))
}

// tcErrorLocation reports $err:module / $err:line-number / $err:column-number.
// errEl is the stylesheet element whose expression evaluation failed (recorded
// by eng.eval); a *CompileError's own Line/Col wins when it has them. The
// module is the static base URI of whichever element is used. All three are
// the empty sequence when nothing is known, which is what the spec allows and
// what the tests accept.
func tcErrorLocation(err error, errEl, tryEl *xmltree.Node) (xpath.Object, xpath.Object, xpath.Object) {
	line, col := 0, 0
	el, file := errEl, ""
	if ce, ok := err.(*CompileError); ok {
		line, col, file = ce.Line, ce.Col, ce.module
		if line > 0 && ce.el != nil {
			el = ce.el
		}
	}
	if el == nil {
		el = tryEl
	}
	if line == 0 && el != nil {
		line, col = int(el.Line), int(el.Col)
	}
	var module xpath.Object = xpath.Sequence{}
	if file != "" {
		module = xpath.NewString(fileURI(file))
	} else if el != nil {
		if base := xpath.NodeBaseURI(el, ""); base != "" {
			module = xpath.NewString(base)
		}
	}
	var lineO, colO xpath.Object = xpath.Sequence{}, xpath.Sequence{}
	if line > 0 {
		lineO = xpath.NewInteger(int64(line))
	}
	if col > 0 {
		colO = xpath.NewInteger(int64(col))
	}
	return module, lineO, colO
}

// matchCatch returns the first xsl:catch whose @errors match the given error
// code; a catch with '*' or no @errors matches any error.
func (t *tryCatch) matchCatch(code xmltree.Name) *tcCatch {
	for _, cat := range t.catches {
		if cat.all {
			return cat
		}
		for _, c := range cat.codes {
			if (c.Space == "*" || c.Space == code.Space) && (c.Local == "*" || c.Local == code.Local) {
				return cat
			}
		}
	}
	return nil
}

// tcExtractCode extracts an error code from a message of the form
// "...err:CODE:...". It returns the CODE token, or "" if none is present.
func tcExtractCode(msg string) string {
	const marker = "err:"
	i := strings.Index(msg, marker)
	if i < 0 {
		return ""
	}
	rest := msg[i+len(marker):]
	j := strings.IndexByte(rest, ':')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// isControlSignal reports whether err is one of the XSLT control-flow
// sentinels that travel as error values (xsl:break, xsl:next-iteration) rather
// than a real dynamic error.
func isControlSignal(err error) bool {
	switch err.(type) {
	case itrBreak, *itrBreak, *itrNext:
		return true
	}
	return false
}
