package xslt

import (
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// This file implements the XSLT 3.0 accumulator feature:
//
//   - xsl:accumulator (top-level declaration) with @name, @initial-value and a
//     set of child xsl:accumulator-rule elements.
//   - xsl:accumulator-rule with @match (pattern), @phase (start|end, default
//     start) and either @select or a sequence-constructor body computing the
//     new accumulator value from $value (the pre-rule value).
//   - the context functions accumulator-before($name) and
//     accumulator-after($name).
//
// STORAGE NOTE
// ------------
// The compiled definitions are Stylesheet.accumulators, complete before any
// transform reads them. The per-run accumulator VALUES (the computed value at
// every node) are kept in eng.accs (accvalues.go), which is private engine state.

// acc2Rule is one compiled xsl:accumulator-rule.
type acc2Rule struct {
	match *xpath.Pattern // @match pattern
	end   bool           // true => phase="end" (post-order), false => "start" (pre-order)
	sel   *xpath.Parsed  // @select expression (nil if a body is used)
	body  []instruction  // sequence constructor (used when @select is absent)
	el    *xmltree.Node  // the xsl:accumulator-rule element (namespace context)

	// What prepare finds out about match: every node it matches has one of the
	// names in last (named), it reads of a context only the default element
	// namespace (ctxFree), which is dns.
	last    []accLast
	named   bool
	ctxFree bool
	dns     string
}

// acc2Def is one compiled xsl:accumulator declaration.
type acc2Def struct {
	name       xmltree.Name  // expanded accumulator name
	clarkN     string        // clark form of name (cache key prefix)
	initial    *xpath.Parsed // @initial-value expression
	rules      []*acc2Rule
	start, end []*acc2Rule   // those of a phase, the last one first (it wins)
	el         *xmltree.Node // the xsl:accumulator element (namespace context)
	importPrec int
	as         string // @as sequence type ("" = item()*), applied to the initial value and to every rule result
	// streamable is @streamable. This processor never actually streams, but a
	// NON-streamable accumulator may not be read for a node in a document the
	// stylesheet asked to have streamed — XTDE3362 (error-3362a/b).
	streamable bool
}

// acc2valueVar is the QName of the implicit $value variable bound while a rule
// computes the post-update accumulator value.
var acc2valueVar = xmltree.Name{Local: "value"}

func init() {
	declRegistry["accumulator"] = func(c *compiler, ss *Stylesheet, el *xmltree.Node) error {
		def, err := acc2compile(c, el)
		if err != nil {
			return err
		}
		// The XTSE3350 duplicate check is DEFERRED to
		// checkAccumulatorConflicts: two declarations of one name at the same
		// import precedence are only an error when nothing at a HIGHER
		// precedence overrides them (accumulator-027 imports a module that
		// declares "a" twice, and overrides it in the importing module).
		ss.accumulators = append(ss.accumulators, def)
		return nil
	}

	// accumulator-before($name) — value of the accumulator as it stands when
	// the (argument or context) node is entered, i.e. after applying all
	// start-phase rules in pre-order up to and including that node and all
	// end-phase rules for nodes that close before it.
	xsltFuncs["accumulator-before"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		return eng.acc2lookup(args, env, false)
	}
	// accumulator-after($name) — value of the accumulator as it stands when the
	// node is left (after its end-phase rule, and after the start-phase rules of
	// the node and its descendants).
	xsltFuncs["accumulator-after"] = func(eng *engine, args []xpath.Object, env *evalEnv) (xpath.Object, bool, error) {
		return eng.acc2lookup(args, env, true)
	}
}

// acc2compile parses an xsl:accumulator declaration into an acc2Def.
func acc2compile(c *compiler, el *xmltree.Node) (*acc2Def, error) {
	nameStr, ok := el.AttrLocal("name")
	if !ok {
		return nil, errAt(el, "err:XTSE0010: xsl:accumulator requires a name attribute")
	}
	name := resolveQName(el, nameStr)
	initial, err := c.requireExpr(el, "initial-value")
	if err != nil {
		return nil, err
	}
	def := &acc2Def{
		name:       name,
		clarkN:     scopedName(c.pkgKey(el), clark(name.Space, name.Local)), // accumulators are local to a package (scope.go)
		initial:    initial,
		el:         el,
		importPrec: c.importPrec,
	}
	if as, ok := el.AttrLocal("as"); ok {
		if err := c.checkAs(el, as); err != nil {
			return nil, err
		}
		def.as = as
	}
	// @streamable is an XSLT boolean; anything else is XTSE0020 even though
	// this processor never streams (accumulator-037's streamable="No").
	if v, ok := el.AttrLocal("streamable"); ok {
		if !isXSLTBooleanLexical(v) {
			return nil, errAt(el, "err:XTSE0020: streamable=%q is not an XSLT boolean", v)
		}
		def.streamable = isXSLTTrue(xmltree.TrimSpace(v))
	}
	for _, child := range elementChildren(el) {
		if child.Space() != NS || child.Local() != "accumulator-rule" {
			continue
		}
		rule, err := acc2compileRule(c, child)
		if err != nil {
			return nil, err
		}
		def.rules = append(def.rules, rule)
		if rule.end {
			def.end = append([]*acc2Rule{rule}, def.end...)
		} else {
			def.start = append([]*acc2Rule{rule}, def.start...)
		}
	}
	// The content model of xsl:accumulator is (xsl:accumulator-rule+) —
	// at least one rule is required (accumulator-024).
	if len(def.rules) == 0 {
		return nil, errAt(el, "err:XTSE0010: xsl:accumulator requires at least one xsl:accumulator-rule")
	}
	return def, nil
}

// acc2compileRule parses one xsl:accumulator-rule.
func acc2compileRule(c *compiler, el *xmltree.Node) (*acc2Rule, error) {
	matchStr, ok := el.AttrLocal("match")
	if !ok {
		return nil, errAt(el, "err:XTSE0010: xsl:accumulator-rule requires a match attribute")
	}
	pat, err := c.parsePatternFor(el, matchStr)
	if err != nil {
		return nil, errAt(el, "bad match pattern %q: %v", matchStr, err)
	}
	if err := checkPatternGroupingFuncs(el, pat); err != nil {
		return nil, err
	}
	// $value is bound only while the rule computes the NEW value (@select or
	// the body); it is not in scope in @match, so referring to it there is an
	// unbound-variable static error (accumulator-091).
	if refsValueVariable(matchStr) {
		return nil, errAt(el, "err:XPST0008: $value is not in scope in xsl:accumulator-rule/@match")
	}
	rule := &acc2Rule{match: pat, el: el}
	rule.prepare()
	if phase, ok := el.AttrLocal("phase"); ok {
		switch phase {
		case "start":
			rule.end = false
		case "end":
			rule.end = true
		default:
			return nil, errAt(el, "err:XTSE0020: xsl:accumulator-rule phase must be 'start' or 'end', got %q", phase)
		}
	}
	if sel, ok := el.AttrLocal("select"); ok {
		p, err := c.parseXPathFor(el, sel)
		if err != nil {
			return nil, errAt(el, "bad select %q: %v", sel, err)
		}
		rule.sel = p
	} else {
		body, err := c.compileSequence(childNodesForBody(el))
		if err != nil {
			return nil, err
		}
		rule.body = body
	}
	return rule, nil
}

// refsValueVariable reports whether an XPath expression source references the
// variable $value outside string literals and comments. A lexical scan is
// enough here: the only question is whether the name appears as a variable
// reference at all.
func refsValueVariable(src string) bool {
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '\'', '"':
			q := src[i]
			i++
			for i < len(src) && src[i] != q {
				i++
			}
		case '(':
			if i+1 < len(src) && src[i+1] == ':' {
				depth, j := 0, i
				for j < len(src) {
					if strings.HasPrefix(src[j:], "(:") {
						depth++
						j += 2
						continue
					}
					if strings.HasPrefix(src[j:], ":)") {
						depth--
						j += 2
						if depth == 0 {
							break
						}
						continue
					}
					j++
				}
				i = j - 1
			}
		case '$':
			j := i + 1
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n' || src[j] == '\r') {
				j++
			}
			if strings.HasPrefix(src[j:], "value") {
				k := j + len("value")
				if k >= len(src) || !isNCNameChar(src[k]) {
					return true
				}
			}
		}
	}
	return false
}

// isNCNameChar reports whether an ASCII byte may continue an NCName.
func isNCNameChar(c byte) bool {
	return c == '-' || c == '.' || c == '_' || (c >= '0' && c <= '9') ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// acc2focus is the test of the context item of a call of accumulator-before or
// accumulator-after: there must be one (XTDE3350), and it must be a node
// (XTTE3360; the kinds of node are acc2lookup's).
func acc2focus(ctx *xpath.Context) error {
	if ctx.NoFocus || ctx.Node == nil && ctx.CtxItem == nil {
		return errAt(nil, "err:XTDE3350: accumulator-before/after has no context item")
	}
	if ctx.CtxItem != nil {
		if _, isNode := ctx.CtxItem.(*xmltree.Node); !isNode {
			return errAt(nil, "err:XTTE3360: the context item of accumulator-before/after is not a node")
		}
	}
	return nil
}

// acc2lookup resolves $name, ensures the accumulator has been evaluated over
// the document, and returns the memoized value for the relevant node.
func (eng *engine) acc2lookup(args []xpath.Object, env *evalEnv, after bool) (xpath.Object, bool, error) {
	nameStr := xpath.ToString(args[0])
	if strings.IndexByte(nameStr, ':') >= 0 {
		if err := checkQNameArg(env, nameStr, "XTDE3340"); err != nil {
			return nil, true, err
		}
	}
	def := eng.accNamed(env.el, nameStr)
	if def == nil {
		return nil, true, errAt(nil, "err:XTDE3340: no xsl:accumulator named %q", nameStr)
	}

	// accumulator-before/after read the accumulator at the XPath CONTEXT item,
	// which inside a path step or predicate is not the XSLT current node
	// (accumulator-038/039: "$v/w[1]/accumulator-after('big')" asks about that
	// w, and accumulator-087/088 about each node a path selects, not about the
	// template's current node).
	node := env.focusNode
	if node == nil {
		node = env.current
	}
	if node == nil {
		node = eng.doc
	}
	node = eng.accOriginOf(node)
	if node == nil {
		return nil, true, errAt(nil, "err:XTDE3350: accumulator-before/after has no context item")
	}
	if node.Kind == xmltree.KindAttribute || node.Kind == xmltree.KindNamespace || node.SynthCtx() {
		// SynthCtx marks the parentless text node that stands in for a
		// NON-NODE context item (xsl:for-each over "1 to 10") — for which
		// accumulator-before/after is a type error just as for an attribute
		// or namespace node (error-3360a/b).
		return nil, true, errAt(nil, "err:XTTE3360: accumulator-before/after requires a context item that is a node other than an attribute or namespace node")
	}
	// An accumulator applies to whichever tree the queried node actually
	// belongs to — not necessarily the principal source document (a node from
	// a temporary tree built inside a template is legitimate too:
	// result-document-1144's "n" queries accumulator-before() against a
	// $var-constructed <a><b/></a>, not eng.doc, which may not even exist —
	// an initial-template entry point with no <source> at all).
	root := rootOfNode(node)
	// XTDE3362: reading a non-streamable accumulator for a node in a document
	// the stylesheet asked to have STREAMED. This processor always builds the
	// whole tree, but it must still honour the stylesheet's own declaration
	// that the document is streamed (error-3362a/b).
	if !def.streamable && eng.streamedRoots[root] {
		return nil, true, errAt(nil, "err:XTDE3362: accumulator %q is not streamable but the context node is in a streamed document", nameStr)
	}
	if set, restricted := eng.accApplicable[root]; restricted && !set[def.clarkN] {
		return nil, true, errAt(nil, "err:XTDE3362: accumulator %q is not applicable to this document: it is not in the use-accumulators list of the instruction that read it, or of the initial mode", nameStr)
	}
	var t *accTree
	if ca, ok := root.Carried().(carriedAccs); ok {
		if t = ca[def]; t == nil {
			return nil, true, errAt(nil, "err:XTDE3362: accumulator %q is not applicable to the document this node was copied from", nameStr)
		}
	} else if t = eng.accTreeOf(accKey{def, root}); !t.done {
		if err := eng.acc2ensure(def, root, t); err != nil {
			return nil, false, err
		}
	}
	// A lookup made from INSIDE this accumulator's own document-order walk
	// (acc2ensure returned early on its busy marker) is answerable only from
	// what the single pass has already determined. A hit is the value XSLT 3.0
	// §18.2 defines — an end-phase rule legitimately reading the pre-descent
	// value its own node already has. A MISS is the genuine circularity
	// XTDE3400 forbids: the value being asked for is the one still being
	// computed, which is what a start-phase rule written as
	// select="$value + accumulator-before('a')" asks for (error-3400a,
	// error-3410a). Answering () there would silently invent a value the
	// stylesheet has no definition for.
	val, known := t.at(node, after)
	if !known {
		if t.walking {
			return nil, true, errAt(def.el, "err:XTDE3400: accumulator %q depends on its own value at the node being processed", nameStr)
		}
		val = xpath.EmptySequence
	}
	if f, failed := val.(accFailure); failed {
		return nil, true, f.err
	}
	return val, true, nil
}

// accNamed is the accumulator that name means on the stylesheet element el, or nil.
func (eng *engine) accNamed(el *xmltree.Node, name string) *acc2Def {
	if eng.accs != nil {
		for i := range eng.accs.asked {
			if a := &eng.accs.asked[i]; a.el == el && a.name == name && a.def != nil {
				return a.def
			}
		}
	}
	q := resolveQName(el, name)
	def := eng.acc2find(scopedName(eng.sheet.pkgKey(el), clark(q.Space, q.Local)))
	if def != nil {
		if eng.accs == nil {
			eng.accs = &accState{trees: map[accKey]*accTree{}}
		}
		eng.accs.asked[1] = eng.accs.asked[0]
		eng.accs.asked[0] = accName{el, name, def}
	}
	return def
}

// restrictInitialAccumulators limits the accumulators of the documents holding
// the initial match selection to those the initial mode's xsl:mode declaration
// names in use-accumulators; without a declaration, or without the attribute,
// none is applicable (XSLT 3.0 §18.2.2). A call for another is XTDE3362.
func (eng *engine) restrictInitialAccumulators(sel xpath.NodeSet, mode string) {
	if len(eng.sheet.accumulators) == 0 {
		return
	}
	set := map[string]bool{}
	if md := eng.sheet.modes[mode]; md != nil {
		for _, tok := range xmltree.Fields(md.attrs["use-accumulators"]) {
			if tok == "#all" {
				return
			}
			set[tok] = true
		}
	}
	if eng.accApplicable == nil {
		eng.accApplicable = map[*xmltree.Node]map[string]bool{}
	}
	for _, n := range sel {
		if n != nil && !n.SynthCtx() {
			eng.accApplicable[rootOfNode(n)] = set
		}
	}
}

// acc2find returns the compiled accumulator with the given clark name for the
// current stylesheet, or nil. When several modules declare the same
// accumulator name, the one at the HIGHEST import precedence wins
// (accumulator-023/026/027: an importing module's declaration overrides the
// imported one, which is not a duplicate-definition error).
func (eng *engine) acc2find(clarkN string) *acc2Def {
	var best *acc2Def
	for _, d := range eng.sheet.accumulators {
		if d.clarkN == clarkN && (best == nil || d.importPrec >= best.importPrec) {
			best = d
		}
	}
	return best
}

// checkAccumulatorConflicts reports XTSE3350: two xsl:accumulator declarations
// with the same expanded name at the same import precedence — unless a
// declaration of that name exists at a HIGHER precedence, which overrides them
// both and makes the clash harmless (XSLT 3.0 §18.2, accumulator-027).
func checkAccumulatorConflicts(ss *Stylesheet) error {
	defs := ss.accumulators
	maxPrec := map[string]int{}
	for _, d := range defs {
		if p, seen := maxPrec[d.clarkN]; !seen || d.importPrec > p {
			maxPrec[d.clarkN] = d.importPrec
		}
	}
	seen := map[string]*acc2Def{}
	for _, d := range defs {
		if d.importPrec != maxPrec[d.clarkN] {
			continue
		}
		if prev, dup := seen[d.clarkN]; dup && prev.importPrec == d.importPrec {
			name, _ := d.el.AttrLocal("name")
			return errAt(d.el, "err:XTSE3350: duplicate xsl:accumulator %q at the same import precedence", name)
		}
		seen[d.clarkN] = d
	}
	return nil
}

// recordAccOrigin remembers, for every node of a copy that PRESERVES
// accumulator values (fn:copy-of, fn:snapshot, xsl:copy-of with
// copy-accumulators="yes" — XSLT 3.0 §18.2.4), the ORIGINAL node it was copied
// from, so accumulator-before/after asked about a node of the copy answers
// with the original's accumulated value (accumulator-046/047/048/063..072).
//
// INVARIANT: this map is purely additive engine state. A node absent from it
// behaves exactly as before — the accumulator is evaluated over the node's own
// tree — so nothing that does not consult it can be affected.
func (eng *engine) recordAccOrigin(copyNode, orig *xmltree.Node) {
	if copyNode == nil || orig == nil || eng.sheet == nil || len(eng.sheet.accumulators) == 0 {
		return
	}
	switch root := rootOfNode(orig); {
	case strbStreaming(eng, root):
		// The original is gone soon: the copy gets the values themselves.
		if run := strbActiveRun(eng); run != nil && run.rd.Doc() == root && run.acc != nil {
			for i, def := range run.acc.defs {
				if set, limited := eng.accApplicable[root]; !limited || set[def.clarkN] {
					carryAccs(copyNode, orig, def, run.acc.trees[i])
				}
			}
		}
		if rc := rootOfNode(copyNode); rc.Carried() == nil {
			rc.SetCarried(carriedAccs{})
		}
		return
	default:
		if ca, ok := root.Carried().(carriedAccs); ok {
			for def, t := range ca {
				carryAccs(copyNode, orig, def, t)
			}
			if rc := rootOfNode(copyNode); rc.Carried() == nil {
				rc.SetCarried(carriedAccs{})
			}
			return
		}
	}
	if eng.accOrigin == nil {
		eng.accOrigin = map[*xmltree.Node]*xmltree.Node{}
	}
	eng.accOrigin[copyNode] = orig
	for i, c := range copyNode.Children {
		if i < len(orig.Children) {
			eng.recordAccOrigin(c, orig.Children[i])
		}
	}
	for i, a := range copyNode.Attrs {
		if i < len(orig.Attrs) {
			eng.accOrigin[a] = orig.Attrs[i]
		}
	}
}

// carriedAccs are the accumulators applicable to a tree of copies whose originals
// are gone, on the root of the copy: they live as long as it does.
type carriedAccs map[*acc2Def]*accTree

// carryAccs gives the copy the values its original has.
func carryAccs(copyNode, orig *xmltree.Node, def *acc2Def, from *accTree) {
	root := rootOfNode(copyNode)
	ca, _ := root.Carried().(carriedAccs)
	if ca == nil {
		ca = carriedAccs{}
		root.SetCarried(ca)
	}
	t := ca[def]
	if t == nil {
		t = &accTree{byNode: map[*xmltree.Node]accPair{}, done: true}
		ca[def] = t
	}
	handOnValues(t.byNode, from, copyNode, orig)
}

func handOnValues(to map[*xmltree.Node]accPair, from *accTree, copyNode, orig *xmltree.Node) {
	if v, ok := from.at(orig, false); ok {
		p := accPair{before: v}
		p.after, p.left = from.at(orig, true)
		to[copyNode] = p
	}
	for i, c := range copyNode.Children {
		if i < len(orig.Children) {
			handOnValues(to, from, c, orig.Children[i])
		}
	}
}

// accOriginOf follows a node back to the original it was copied from, if the
// copy preserved accumulator values.
func (eng *engine) accOriginOf(n *xmltree.Node) *xmltree.Node {
	for i := 0; i < 16; i++ { // bounded: a copy of a copy of a copy …
		o, ok := eng.accOrigin[n]
		if !ok || o == n {
			return n
		}
		n = o
	}
	return n
}

// acc2ensure evaluates the accumulator over the given tree's root (once per
// root) and memoizes the before/after value at every node in it into
// t. root is whichever tree the queried node actually belongs to —
// the principal source document in the common case, but a node from a
// constructed temporary tree is equally legitimate (result-document-1144's
// "n": an initial-template entry point with no <source> at all, querying
// accumulator-before() against a $var-constructed tree) and gets its own,
// independently-tracked traversal.
//
// The algorithm performs a single recursive document-order traversal. The
// running value starts at the initial-value. For each node N:
//   - start-phase rules apply on entry (pre-order), updating the running value;
//     the result becomes the value seen by descendants and by accumulator-after
//     of preceding siblings' subtrees;
//   - the "before" value of N (XSLT 3.0 §18.2's PRE-DESCENT value, what
//     fn:accumulator-before reports) is the running value AFTER N's own
//     start-phase rule has been applied — not the value on entry;
//   - children are processed recursively;
//   - end-phase rules apply on exit (post-order);
//   - the "after" value of N is the running value on exit.
func (eng *engine) acc2ensure(def *acc2Def, root *xmltree.Node, t *accTree) error {
	// An accumulator RULE may legitimately call accumulator-before/after for
	// the accumulator it belongs to: XSLT 3.0 §18.2's traversal has already
	// determined the pre-descent value of the node a rule is firing on (it is
	// cached by acc2walk before the children are visited and before the
	// end-phase rule runs), so reading it back is not the cyclic dependency
	// XTDE3400 forbids — that rule is about a value depending on ITSELF.
	//
	// Without this mark the re-entrant lookup finds the walk not done — it is
	// only once the whole walk returns — and starts the entire
	// document-order walk again from the root, which re-enters at the same
	// node, and so on until the XTDE0040 depth guard fires. evaluate-046's
	// preprocessor accumulator (an xsl:evaluate whose with-params is
	// accumulator-before of the accumulator being built) is exactly that
	// shape. Marking the walk as in progress makes the re-entrant lookup a
	// plain cache read of whatever the single pass has established so far,
	// which is the value §18.2 defines for it.
	if t.walking {
		return nil
	}
	// accWalk is an eager document-order walk of the WHOLE tree. That is the
	// right shape for a streamed document — the traversal order is already the
	// streaming one — but not the right time: run against a tree that is being
	// read incrementally it would see only the record currently attached, and
	// forcing the rest into memory to fix that is precisely what streaming
	// exists to avoid.
	//
	// A STREAMABLE accumulator therefore never gets here: stream_acc.go applies
	// its rules as the reader advances and marks it done for this root before
	// the body runs, so the lookup is a cache read. What
	// is left to refuse is a NON-streamable one, which XSLT 3.0 §18.2 forbids
	// reading over a streamed document anyway — and which is also why the
	// executor declines to stream a body that reads one at all, rather than
	// letting the refusal surface halfway through a run.
	//
	// The non-streaming path is untouched: strbStreaming is false for every
	// tree that was built in full, including one merely FLAGGED streamable
	// (eng.streamedRoots), which XTDE3362 above still governs.
	if strbStreaming(eng, root) {
		name, _ := def.el.AttrLocal("name")
		return errAt(def.el, "err:XTDE3362: accumulator %q cannot be evaluated over a document being streamed", name)
	}

	t.walking = true
	last, count := 0, 0
	if accNumbered(root, &last, &count) {
		t.spans = make([]accSpan, 0, count)
	} else {
		t.byNode = map[*xmltree.Node]accPair{}
	}
	t.values = append(t.values, eng.acc2initial(def, root))
	_, err := eng.accWalk(def, t, root, 0)
	t.walking = false
	if err != nil {
		*t = accTree{} // (nothing of a walk that failed is kept)
		return err
	}
	t.done = true
	return nil
}

// accFailure stands for the value of an accumulator where an error keeps it from
// having one: the error of the rule or of the initial value, which every call for
// a value that depends on it signals, and nothing else does (XSLT 3.0 §18.2.5).
type accFailure struct{ err error }

// unnamedMode is the key of the unnamed mode of the package def is declared in.
func (def *acc2Def) unnamedMode() string {
	if pk, _ := splitScoped(def.clarkN); pk != "" {
		return scopedName(pk, "")
	}
	return ""
}

// acc2initial is the initial value of def over the tree of root.
func (eng *engine) acc2initial(def *acc2Def, root *xmltree.Node) xpath.Object {
	st := eng.enterInitial(def.unnamedMode())
	v, err := eng.eval(def.initial, def.el, rt{node: root, pos: 1, size: 1})
	eng.leaveInitial(st)
	if err == nil {
		v, err = eng.accCoerce(def, v)
	}
	if err != nil {
		return accFailure{err}
	}
	return v
}

// acc2step is the value of def after the rules of one phase at node, value being
// the one before. A limit of the engine is an error at once, and so is an
// accumulator that depends on itself (XTDE3400), whoever asks for its value.
//
// Without a rule that matches, changed is false and the value is the one before.
func (eng *engine) acc2step(def *acc2Def, node *xmltree.Node, value xpath.Object, end bool) (v xpath.Object, changed bool, err error) {
	rules := def.start
	if end {
		rules = def.end
	}
	if len(rules) == 0 {
		return value, false, nil
	}
	if _, failed := value.(accFailure); failed {
		return value, false, nil
	}
	v, changed, err = eng.acc2applyFirst(def, rules, node, value)
	if err != nil {
		if msg := err.Error(); strings.Contains(msg, "XPDY0130") || strings.Contains(msg, "XTDE3400") {
			return nil, false, err
		}
		return accFailure{err}, true, nil
	}
	return v, changed, nil
}

// acc2applyFirst applies the accumulator-rule (of the requested phase) that
// governs node, binding $value to the current value, and returns the new
// value. If no rule matches, value is returned unchanged.
//
// XSLT 3.0 §18.2 selects "the xsl:accumulator-rule that is LAST in document
// order" among those whose pattern matches — NOT the first, and not the
// highest-priority one (accumulator-081 declares two rules both matching
// `element` and expects the second to win).
// rules are those of the phase, the last one first.
func (eng *engine) acc2applyFirst(def *acc2Def, rules []*acc2Rule, node *xmltree.Node, value xpath.Object) (v xpath.Object, changed bool, err error) {
	for _, rule := range rules {
		if !rule.mayMatch(node) {
			continue
		}
		ok, err := eng.acc2match(rule, node)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			continue
		}
		if v, err = eng.acc2eval(def, rule, node, value); err == nil {
			v, err = eng.accCoerce(def, v)
		}
		return v, true, err
	}
	return value, false, nil
}

// accCoerce applies the accumulator's declared @as type to a computed value.
// XSLT 3.0 §18.2 requires the initial value and every rule result to conform
// (accumulator-038: as="xs:integer*" with a rule yielding a string is
// XPTY0004).
func (eng *engine) accCoerce(def *acc2Def, v xpath.Object) (xpath.Object, error) {
	if def.as == "" {
		return v, nil
	}
	cv, ok := eng.coerceAs(def.as, v, def.el)
	if !ok {
		name, _ := def.el.AttrLocal("name")
		return nil, errAt(def.el, "err:XPTY0004: accumulator %q value does not match declared type %q", name, def.as)
	}
	return cv, nil
}

// acc2pureValue evaluates a sequence constructor that is a pure VALUE — one
// xsl:sequence with @select, or an xsl:choose / xsl:if built from such bodies —
// returning (value, true). Anything else returns ok=false so the caller falls
// back to result-tree-fragment construction. It exists because an accumulator
// value is an arbitrary XDM sequence (commonly a map), and routing one through
// a tree would turn it into a node.
func (eng *engine) acc2pureValue(body []instruction, r rt) (xpath.Object, bool, error) {
	if len(body) != 1 {
		return nil, false, nil
	}
	switch b := body[0].(type) {
	case *sequenceInstr:
		if b.sel == nil {
			return nil, false, nil
		}
		v, err := eng.eval(b.sel, b.el, r)
		return v, true, err
	case *ifInstr:
		yes, err := eng.evalTest(b.test, b.el, r)
		if err != nil {
			return nil, true, err
		}
		if !yes {
			return xpath.EmptySequence, true, nil
		}
		v, pure, err := eng.acc2pureValue(b.body, r)
		if !pure && err == nil {
			return nil, false, nil
		}
		return v, true, err
	case *chooseInstr:
		for _, w := range b.whens {
			yes, err := eng.evalTest(w.test, w.el, r)
			if err != nil {
				return nil, true, err
			}
			if yes {
				v, pure, err := eng.acc2pureValue(w.body, r)
				if !pure && err == nil {
					return nil, false, nil
				}
				return v, true, err
			}
		}
		if b.otherwise == nil {
			return xpath.EmptySequence, true, nil
		}
		v, pure, err := eng.acc2pureValue(b.otherwise, r)
		if !pure && err == nil {
			return nil, false, nil
		}
		return v, true, err
	}
	return nil, false, nil
}

// acc2match reports whether the rule's pattern matches node.
func (eng *engine) acc2match(rule *acc2Rule, node *xmltree.Node) (bool, error) {
	if rule.ctxFree {
		if mask, kindOnly := rule.match.KindMask(); kindOnly {
			return mask&(1<<xpath.MatchKind(node)) != 0, nil
		}
		return patternAnswer(rule.match.Match(node, eng.staticMatchCtx(rule.dns)))
	}
	sc := eng.takePattern()
	ok, err := eng.matchPattern(&sc, rule.match, node, realItemOf(node), rule.el)
	eng.givePattern(sc)
	return patternAnswer(ok, err)
}

// acc2eval computes a rule's new value with $value bound to the current value.
// def is the owning declaration, whose @as decides how a body-valued rule's
// result is collected (see the non-node branch below).
func (eng *engine) acc2eval(def *acc2Def, rule *acc2Rule, node *xmltree.Node, value xpath.Object) (xpath.Object, error) {
	st := eng.enterInitial(def.unnamedMode())
	// One stack with one frame, for $value, serves every rule: a rule that asks for
	// another accumulator takes another meanwhile, and a frame a function item may
	// hold is not used again (recycleFrame).
	eng.scopes, eng.accs.scopes = eng.accs.scopes, nil
	gen := eng.captureGen
	v, err := eng.acc2evalIn(def, rule, node, value)
	if err == nil {
		eng.recycleFrame(eng.scopes[0], gen)
		clear(eng.scopes)
		eng.accs.scopes = eng.scopes[:0]
	}
	eng.leaveInitial(st)
	return v, err
}

func (eng *engine) acc2evalIn(def *acc2Def, rule *acc2Rule, node *xmltree.Node, value xpath.Object) (xpath.Object, error) {
	eng.pushScope()
	eng.bindVar(acc2valueVar, value)

	r := rt{node: node, pos: 1, size: 1}
	if rule.sel != nil {
		if def.as != "" && eng.growInto(rule.sel, def.as, def.el) {
			defer eng.argStack.GrowAs(nil, nil, nil, nil)
		}
		return eng.eval(rule.sel, rule.el, r)
	}
	// A body that is a pure VALUE (an xsl:sequence/@select, possibly wrapped in
	// xsl:choose/xsl:if) yields its value directly: an accumulator value is
	// very often a map or an atomic, which a result-tree fragment cannot carry
	// (accumulator-043/053 thread a map(...) through map:put).
	if v, ok, err := eng.acc2pureValue(rule.body, r); ok || err != nil {
		return v, err
	}
	// Any other body is evaluated the same way: the new value is the SEQUENCE
	// its instructions construct (§18.2.2), nodes, maps and atomic values each
	// an item of its own, not a tree holding them. XSLT 3.0 "temporary output
	// state" (5.7.1) forbids xsl:result-document here too (err:XTDE1480 —
	// result-document-1144).
	frag := newValueFrag()
	eng.tempOutputDepth++
	err := eng.execSequence(rule.body, r, frag)
	eng.tempOutputDepth--
	if err != nil {
		return nil, err
	}
	return constructedValue(frag), nil
}

// constructedValue is the sequence a finished newValueFrag holds: every atomic
// value, map, array and function as itself, and every node numbered, so that
// it can be told from the others and compared in document order.
func constructedValue(frag *xmltree.Node) xpath.Object {
	numberValue(frag)
	return xpath.FromItems(xpath.RawResultItems(xpath.Items(fragAsSequence(frag))))
}

// checkUseAccumulators checks the use-accumulators attributes (XSLT 3.0 §18.2.2): the
// names of accumulators the package has, each once, or #all alone (XTSE3300). That each
// must be declared streamable is not asked: dozens of cases of the W3C suite, for a
// streaming processor too, name others for documents that are not streamed
// (accumulator-001, mode-1106a), and other processors take them.
func (c *compiler) checkUseAccumulators(ss *Stylesheet) error {
	for _, el := range c.accUsers {
		if err := checkAccumulatorList(ss, el); err != nil && !c.found.add(el, err) {
			return err
		}
	}
	return nil
}

func checkAccumulatorList(ss *Stylesheet, el *xmltree.Node) error {
	v, _ := el.AttrLocal("use-accumulators")
	toks := xmltree.Fields(v)
	seen := make([]string, 0, len(toks))
	for _, tok := range toks {
		if tok == "#all" {
			if len(toks) > 1 {
				return errAt(el, "err:XTSE3300: use-accumulators=%q: #all must stand alone", v)
			}
			return nil
		}
		if !strings.HasPrefix(tok, "Q{") && !isLexicalQName(tok) {
			return errAt(el, "err:XTSE3300: use-accumulators=%q: %q is not a name", v, tok)
		}
		qn := resolveQName(el, tok)
		key := scopedName(ss.pkgKey(el), clark(qn.Space, qn.Local))
		if slices.Contains(seen, key) {
			return errAt(el, "err:XTSE3300: use-accumulators=%q names %s twice", v, tok)
		}
		seen = append(seen, key)
		if !slices.ContainsFunc(ss.accumulators, func(d *acc2Def) bool { return d.clarkN == key }) {
			return errAt(el, "err:XTSE3300: use-accumulators=%q: there is no accumulator %s", v, tok)
		}
	}
	return nil
}
