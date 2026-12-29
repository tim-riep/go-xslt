package xpath

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Pattern is a compiled XSLT match pattern: one or more alternatives separated
// by '|'. Match tests whether a node is selected by the pattern.
type Pattern struct {
	alts     []*PathExpr
	exprAlts []Expr // XSLT 3.0 expression-based patterns ((a|b)[p], doc(), id(), $var, except/intersect)
	src      string
	// kinds is the set of node kinds (bit 1<<Kind) the pattern matches
	// when kindOnly is set: every alternative is one step that reads
	// nothing of a node but its kind — node(), text(), @*, *, comment(),
	// document-node(), "." — so Match answers from the kind alone, where
	// the step matcher took five calls per node to decide the same (the
	// usual identity rule, match="@*|node()", on every node of a tree).
	// Decided by classify when the pattern is parsed and again after a
	// typed-mode rewrite; KindMask hands them to a host that matches many
	// nodes against the pattern (template matching). Match itself does
	// not test them: the test cost every pattern that is not kind-only a
	// few instructions per node, and xsl:number's sibling walk matches
	// such patterns millions of times (2 % more on that workload).
	kinds    uint8
	kindOnly bool
	// funcCalls records, once UsesFunction has looked, whether any
	// alternative holds an unprefixed function call at all (patNoFuncs:
	// none, so UsesFunction is false for every name without a walk;
	// patSomeFuncs: the walk decides per name). Only the constructor writes
	// alts/exprAlts, so the answer never goes stale. In the struct's
	// padding: a field that grows it moves every pattern up a size class.
	funcCalls uint8
}

const (
	patNoFuncs   = 1
	patSomeFuncs = 2
)

// KindMask reports whether the pattern matches a node by its kind alone
// and, when it does, the set of kinds it matches as bits 1<<Kind: a host
// then answers mask&(1<<n.Kind) != 0 in place of Match(n, ctx), which it
// equals for every node and context (TestKindOnlyPatternsMatchLikeTheSteps).
func (p *Pattern) KindMask() (mask uint8, ok bool) { return p.kinds, p.kindOnly }

// KindItem is the bit of KindMask for an item that is not a node, which the
// pattern "." matches and node() and text() do not.
const KindItem = xmltree.KindNamespace + 1

// MatchKind is the kind of n for KindMask: KindItem when n stands for an atomic
// value, a map, an array or a function.
func MatchKind(n *xmltree.Node) xmltree.Kind {
	if n.Kind == xmltree.KindText && n.SynthCtx() {
		return KindItem
	}
	return n.Kind
}

// classify decides kindOnly and kinds for the pattern as it is now (see
// Pattern): it must give Match's own answer for every node, which
// TestKindOnlyPatternsMatchLikeTheSteps checks over every kind of node,
// with and without a parent.
func (p *Pattern) classify() {
	p.kinds, p.kindOnly = 0, false
	if len(p.exprAlts) > 0 || len(p.alts) == 0 {
		return
	}
	const (
		childKinds = 1<<xmltree.KindElement | 1<<xmltree.KindText | 1<<xmltree.KindComment | 1<<xmltree.KindPI
		allKinds   = childKinds | 1<<xmltree.KindDocument | 1<<xmltree.KindAttribute | 1<<xmltree.KindNamespace | 1<<KindItem
	)
	var kinds uint8
	for _, pe := range p.alts {
		if pe.Start != nil || pe.Absolute || len(pe.Steps) != 1 {
			return
		}
		st := pe.Steps[0]
		if st.Postfix != nil || len(st.Preds) > 0 {
			return
		}
		t := &st.Test
		if t.SchemaType != nil || t.TypedElem || t.TypeName != "" || t.Inner != nil {
			return
		}
		// stepMatches: the axis bounds the kinds (document-node() with no
		// written axis is on the self axis), then the test decides.
		axis := st.Axis
		if axis == "child" && !st.AxisExplicit && t.Kind == testDocument {
			axis = "self"
		}
		var onAxis, principal uint8
		switch axis {
		case "child":
			onAxis, principal = childKinds, 1<<xmltree.KindElement
		case "attribute":
			onAxis, principal = 1<<xmltree.KindAttribute, 1<<xmltree.KindAttribute
		case "namespace":
			onAxis, principal = 1<<xmltree.KindNamespace, 1<<xmltree.KindNamespace
		case "self":
			onAxis, principal = allKinds, 1<<xmltree.KindElement
			if t.Kind == testNode && !pe.dotPattern {
				return // whether the attribute has a parent matters
			}
		default:
			return
		}
		var byTest uint8
		switch t.Kind {
		case testNode:
			byTest = allKinds
		case testText:
			byTest = 1 << xmltree.KindText
		case testComment:
			byTest = 1 << xmltree.KindComment
		case testPI:
			if t.PITarget != "" {
				return
			}
			byTest = 1 << xmltree.KindPI
		case testName:
			// matchNameTestC: "*" with no prefix and no braces is the
			// principal kind of the axis.
			if !t.AnyName || t.Prefix != "" || t.Braced || t.WildNS {
				return
			}
			byTest = principal
		case testElement:
			if !t.AnyName && t.Local != "" {
				return
			}
			byTest = 1 << xmltree.KindElement
		case testAttribute:
			if !t.AnyName && t.Local != "" {
				return
			}
			byTest = 1 << xmltree.KindAttribute
		case testDocument:
			byTest = 1 << xmltree.KindDocument
		case testNamespace:
			byTest = 1 << xmltree.KindNamespace
		default:
			return
		}
		kinds |= onAxis & byTest
	}
	p.kinds, p.kindOnly = kinds, true
}

// Src returns the original pattern text.
func (p *Pattern) Src() string { return p.src }

// MayMatchNamespaceNode reports whether the pattern could match a namespace
// node at all. A path pattern whose last step is on the child, attribute or
// descendant axis with no namespace-node() test never selects one (a
// namespace node is nobody's child, attribute or descendant), and "/" matches
// the document node only. Anything else — the namespace or self family of
// axes, a postfix step, a rooted expression, an expression pattern (.[p],
// $var, id(), …) — is judged conservatively as "may".
func (p *Pattern) MayMatchNamespaceNode() bool {
	if len(p.exprAlts) > 0 {
		return true
	}
	for _, alt := range p.alts {
		if alt.Start != nil {
			return true
		}
		if len(alt.Steps) == 0 {
			continue
		}
		last := alt.Steps[len(alt.Steps)-1]
		if last.Postfix != nil || last.Test.Kind == testNamespace {
			return true
		}
		switch last.Axis {
		case "child", "attribute", "descendant":
		default:
			return true
		}
	}
	return false
}

// ElementsOnly reports whether the pattern can match element nodes only: a
// path pattern whose last step is on the child or descendant axis with a
// name test or an element()/schema-element() test selects nothing else
// (matchNameTestC and the kind tests reject every other node kind before a
// predicate is looked at). Anything else — an attribute, self or namespace
// axis, a text()/node() test, "/", a rooted or expression pattern — is
// judged conservatively as "may match other kinds".
func (p *Pattern) ElementsOnly() bool {
	if len(p.exprAlts) > 0 || len(p.alts) == 0 {
		return false
	}
	for _, alt := range p.alts {
		if alt.Start != nil || len(alt.Steps) == 0 {
			return false
		}
		last := alt.Steps[len(alt.Steps)-1]
		if last.Postfix != nil {
			return false
		}
		switch last.Axis {
		case "child", "descendant":
		default:
			return false
		}
		switch last.Test.Kind {
		case testName, testElement, testSchemaElement:
		default:
			return false
		}
	}
	return true
}

// ElementName reports a pattern that is one plain element name — one
// alternative of one child step with no predicate, written as an unprefixed
// name (then it matches an element of that local name in the default
// element namespace, defaultNS true) or as Q{uri}name (uri explicit) — so
// that a caller walking a tree can compare the name itself instead of
// matching. The answer must stay Match's for every node: an element whose
// expanded name is the one named, nothing else.
func (p *Pattern) ElementName() (uri, local string, defaultNS, ok bool) {
	if len(p.exprAlts) > 0 || len(p.alts) != 1 {
		return "", "", false, false
	}
	return plainElementAlt(p.alts[0])
}

// ElementNames is ElementName for a pattern of one or more alternatives
// (count="order|item"): when every alternative is a one-child-step plain
// element name, the expanded names are appended to dst — an unbraced one in
// the default element namespace dns — and ok is true: the pattern then
// matches exactly the element nodes of one of those names, which is Match's
// answer (TestElementNamesMatchLikeMatch). ok is false, and dst as given,
// for any other shape.
func (p *Pattern) ElementNames(dst []xmltree.Name, dns string) ([]xmltree.Name, bool) {
	if len(p.exprAlts) > 0 || len(p.alts) == 0 {
		return dst, false
	}
	n := len(dst)
	for _, alt := range p.alts {
		uri, local, defaultNS, ok := plainElementAlt(alt)
		if !ok {
			return dst[:n], false
		}
		if defaultNS {
			uri = dns
		}
		dst = append(dst, xmltree.Name{Space: uri, Local: local})
	}
	return dst, true
}

// plainElementAlt is ElementName's test of one alternative.
func plainElementAlt(alt *PathExpr) (uri, local string, defaultNS, ok bool) {
	if alt.Start != nil || alt.Absolute || len(alt.Steps) != 1 {
		return "", "", false, false
	}
	st := alt.Steps[0]
	t := &st.Test
	if st.Axis != "child" || len(st.Preds) > 0 || st.Postfix != nil || t.Kind != testName ||
		t.AnyName || t.WildNS || t.TypedElem || t.SchemaType != nil || t.Prefix != "" || t.Local == "" {
		return "", "", false, false
	}
	if t.Braced {
		return t.URI, t.Local, false, true
	}
	return "", t.Local, true, true
}

// ParsePattern compiles an XSLT match pattern.
func ParsePattern(src string) (*Pattern, error) { return parsePatternWithSchema(src, nil) }

// parsePatternWithSchema is ParsePattern with schema component names resolved
// through sn (nil for an ordinary parse) — see schema_names.go.
func parsePatternWithSchema(src string, sn SchemaNameLookup) (*Pattern, error) {
	return parsePatternNames(src, sn, nil)
}

func parsePatternNames(src string, sn SchemaNameLookup, names *NameUses) (*Pattern, error) {
	// The room for the one alternative most patterns have comes with the pattern.
	var one *onePattern
	if m := names.memory(); m != nil {
		one = m.patterns.New()
	} else {
		one = new(onePattern)
	}
	pat := &one.Pattern
	pat.src, pat.alts = src, one.first[:0]
	var buf [4]string
	alts := appendAlternatives(buf[:0], src)
	// Pattern ::= PredicatePattern | UnionExprP, so the PredicatePattern form
	// (". PredicateList") may only be the WHOLE pattern: it is not a
	// UnionExprP operand and cannot be parenthesized. Both are ordinary XPath
	// expressions, hence legal further down, and both are XTSE0340 here
	// (match-060/129 union one with a node test or with each other; match-239
	// wraps one in parentheses).
	for _, alt := range alts {
		// The parenthesis test looks at the ORIGINAL source: patternAlternatives
		// strips a wrapping pair of parentheses, so by the time an alternative
		// is in hand "(.[p])" is indistinguishable from ".[p]".
		if len(alts) == 1 && !patternStartsWithParen(src) {
			continue
		}
		if altIsPredicatePattern(alt) {
			return nil, fmt.Errorf("err:XTSE0340: a predicate pattern (%q) must be the entire pattern, not a union operand or parenthesized, in %q", xmltree.TrimSpace(alt), src)
		}
	}
	for _, alt := range alts {
		if err := parsePatternAlt(pat, alt, sn, names); err != nil {
			return nil, err
		}
	}
	if len(pat.alts) == 0 && len(pat.exprAlts) == 0 {
		return nil, fmt.Errorf("empty pattern")
	}
	pat.classify()
	return pat, nil
}

// parsePatternAlt parses one alternative of a union pattern into pat: a path
// pattern the step matcher walks, else an expression pattern.
func parsePatternAlt(pat *Pattern, alt string, sn SchemaNameLookup, names *NameUses) error {
	tp, err := lex(alt)
	if err != nil {
		return err
	}
	defer releaseTokens(tp)
	pr := &parser{toks: *tp, schema: sn, names: names}
	e, err := pr.parsePath()
	if err == nil && pr.cur().kind == tEOF {
		pe, ok := e.(*PathExpr)
		if !ok {
			// "." (optionally with predicates) is a valid pattern matching the
			// context node, i.e. any node satisfying the predicates. Represent it
			// as a self::node() step.
			pe, ok = contextItemPattern(e)
		}
		if ok {
			if err := checkPatternSteps(pe, alt); err != nil {
				return err
			}
			if !plainSteps(pe) {
				if err := checkPatternGrammar(*tp); err != nil {
					return err
				}
			}
			if !hasInnerPostfixStep(pe) && !spansLevels(pe) && !relativeStart(pe) {
				pat.alts = append(pat.alts, pe)
				return nil
			}
			// A parenthesized sub-pattern after "/" (e.g. "x/(a|b)" or
			// "x[@id='1']/(descendant::a except child::a)") is not something
			// the step-by-step path matcher can walk backwards; evaluate the
			// whole alternative as an expression pattern instead.
		}
	}
	// An XSLT 3.0 expression pattern ((a|b)[p], doc(...)/..., id(...), key(...),
	// $var, union/except/intersect).
	ex, err := parseExprPattern(alt, sn, names)
	if err != nil {
		return err
	}
	pat.exprAlts = append(pat.exprAlts, ex)
	return nil
}

// plainSteps says that every step of pe was written as an axis step, which is
// all the grammar asks of a path.
func plainSteps(pe *PathExpr) bool {
	if pe.Start != nil || pe.predPattern || pe.dotPattern {
		return false
	}
	for _, st := range pe.Steps {
		if st.Postfix != nil || st.Axis == "self" && !st.AxisExplicit {
			return false
		}
	}
	return true
}

// patternStartsWithParen reports whether the alternative's first SIGNIFICANT
// character is an opening parenthesis. Leading whitespace and XPath comments
// are skipped, so a pattern that merely opens with a "(:...:)" comment — which
// the suite writes a lot of (match-132/246a) — is not mistaken for a
// parenthesized one.
func patternStartsWithParen(s string) bool {
	for i := 0; i < len(s); {
		switch {
		case s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r':
			i++
		case strings.HasPrefix(s[i:], "(:"):
			depth := 1
			for i += 2; i < len(s) && depth > 0; {
				switch {
				case strings.HasPrefix(s[i:], "(:"):
					depth, i = depth+1, i+2
				case strings.HasPrefix(s[i:], ":)"):
					depth, i = depth-1, i+2
				default:
					i++
				}
			}
		default:
			return s[i] == '('
		}
	}
	return false
}

// altIsPredicatePattern reports whether one pattern alternative is the
// PredicatePattern form: the context item "." followed by zero or more
// predicates. Parentheses are transparent in this AST, so "(.[p])" answers
// true here too — which is exactly what the caller's parenthesis check needs.
func altIsPredicatePattern(alt string) bool {
	tp, err := lex(alt)
	if err != nil {
		return false
	}
	defer releaseTokens(tp)
	toks := *tp
	pr := &parser{toks: toks}
	e, err := pr.parseExpr()
	if err != nil || pr.cur().kind != tEOF {
		return false
	}
	// "(E)" parses to a one-item SequenceExpr; unwrap so the parenthesized
	// form is recognized as the same pattern shape as the bare one.
	for {
		se, ok := e.(*SequenceExpr)
		if !ok || len(se.Items) != 1 {
			break
		}
		e = se.Items[0]
	}
	_, ok := contextItemPattern(e)
	return ok
}

// parseExprPattern parses a pattern alternative as a full XPath expression
// (the XSLT 3.0 expression-based pattern forms).
func parseExprPattern(alt string, sn SchemaNameLookup, names *NameUses) (Expr, error) {
	tp, err := lex(alt)
	if err != nil {
		return nil, err
	}
	defer releaseTokens(tp)
	toks := *tp
	pr := &parser{toks: toks, schema: sn, names: names}
	e, err := pr.parseExpr()
	if err != nil {
		return nil, err
	}
	if pr.cur().kind != tEOF {
		return nil, fmt.Errorf("unexpected token %q in pattern", pr.cur().text)
	}
	if err := checkPatternGrammar(toks); err != nil {
		return nil, err
	}
	return e, nil
}

// patternStepAxes are the only axes the Pattern grammar's PatternAxis
// production admits for a step itself (§6.3): child, attribute (incl. the
// "@" shorthand), self, descendant, descendant-or-self, and namespace.
// Reverse axes (parent, ancestor, ancestor-or-self, following, following-
// sibling, preceding, preceding-sibling) are not pattern syntax AT ALL — not
// even as a pattern's last step — though they remain ordinary XPath inside a
// step's PREDICATE, which this check never inspects (st.Preds is untouched:
// current-001/match-041/match246/mode-1425/number-1301/predicate-054/
// streamable-122/key-097 all use a reverse axis only inside a "[...]" and
// stay valid). version-023a: forwards-compatibility mode (a future version=
// value) relaxes checks tied to unsupported FEATURES, not this base grammar
// restriction — XTSE0340 still fires.
var patternStepAxes = map[string]bool{
	"child": true, "attribute": true, "self": true,
	"descendant": true, "descendant-or-self": true, "namespace": true,
}

// checkPatternSteps rejects path patterns whose name tests are not valid names
// (e.g. "name/1223" — legal as an XPath 3.1 expression, illegal as a pattern),
// or whose step uses an axis outside the Pattern grammar's allowed set.
func checkPatternSteps(pe *PathExpr, src string) error {
	for _, st := range pe.Steps {
		if st.Postfix == nil && st.Axis != "" && !patternStepAxes[st.Axis] {
			return fmt.Errorf("err:XTSE0340: axis %q is not a valid pattern step axis in %q", st.Axis, src)
		}
		if st.Test.Kind != testName || st.Test.AnyName || st.Test.WildNS || st.Test.Local == "" {
			continue
		}
		r := rune(st.Test.Local[0])
		if r >= '0' && r <= '9' {
			return fmt.Errorf("err:XTSE0340: %q is not a valid name test in pattern %q", st.Test.Local, src)
		}
	}
	return nil
}

// spansLevels reports whether a path pattern has a step that does not go
// down exactly one level: a self axis after the first step, or a
// descendant / descendant-or-self axis spelled out (as opposed to the "//"
// connector the step-by-step matcher already understands). Such a pattern —
// "doc/descendant::foo", "chapter/descendant::foo[1]" — cannot be walked
// backwards one parent at a time, because the step spans an unbounded number
// of levels and its predicates are positional over the whole axis; evaluating
// the alternative as an expression pattern from each anchor gets it right
// (match-075/235/237/238). A single step needs that only for its predicates:
// "descendant::foo[2]" is the second one below any of the node's ancestors.
func spansLevels(pe *PathExpr) bool {
	for i, st := range pe.Steps {
		if isConnectorStep(st) || st.Postfix != nil {
			continue
		}
		switch st.Axis {
		case "self":
			if i > 0 || pe.Absolute || pe.Start != nil {
				return true
			}
		case "descendant", "descendant-or-self":
			if len(pe.Steps) > 1 || len(st.Preds) > 0 || pe.Absolute || pe.Start != nil {
				return true
			}
		}
	}
	return false
}

// relativeStart reports whether what a path pattern starts from depends on the
// node it is evaluated from: "(a|b)/c" does, "$v/c" and "key('k', 1)[2]/c" do
// not.
func relativeStart(pe *PathExpr) bool {
	e := pe.Start
	for {
		f, ok := e.(*FilterExpr)
		if !ok {
			break
		}
		e = f.Primary
	}
	switch e.(type) {
	case nil, *VarRef, *FuncCall:
		return false
	}
	return true
}

// hasInnerPostfixStep reports whether a path pattern has a non-leading step
// that is a postfix (parenthesized) expression rather than an axis step.
func hasInnerPostfixStep(pe *PathExpr) bool {
	for i, st := range pe.Steps {
		if (i > 0 || pe.Absolute || pe.Start != nil) && st.Postfix != nil {
			return true
		}
	}
	return false
}

// contextItemPattern recognises "." and ".[pred]…" — a context-item expression,
// optionally wrapped in a FilterExpr of predicates — and returns an equivalent
// self::node() path step (which matches any node) carrying those predicates.
func contextItemPattern(e Expr) (*PathExpr, bool) {
	var preds []Expr
	// ".[a][b]" may parse as nested FilterExprs; unwrap until the primary is
	// the context item, collecting the predicates outermost-last so they stay
	// in source order (match-131/132/240: a multi-predicate predicate pattern
	// is a pattern, not an "expression pattern" whose result would be the
	// ATOMIC context item and so could never be identical to the node being
	// matched).
	for {
		fe, ok := e.(*FilterExpr)
		if !ok {
			break
		}
		preds = append(append([]Expr{}, fe.Preds...), preds...)
		e = fe.Primary
	}
	if _, ok := e.(*ContextItemExpr); !ok {
		return nil, false
	}
	return &PathExpr{predPattern: len(preds) > 0, dotPattern: len(preds) == 0, Steps: []*Step{{
		Axis:  "self",
		Test:  NodeTest{Kind: testNode},
		Preds: preds,
	}}}, true
}

// patternAlternatives splits a pattern into its top-level union alternatives,
// also unwrapping an alternative that is WHOLLY parenthesized: XSLT 3.0 allows
// "(doc|cod)" as a pattern, and it is exactly equivalent to the union
// "doc|cod" — same alternatives, each with its OWN default priority, not the
// 0.5 an expression pattern would get (match-082a/b/c).
func patternAlternatives(src string) []string { return appendAlternatives(nil, src) }

func appendAlternatives(out []string, src string) []string {
	var buf [4]string
	alts := appendTopLevelUnion(buf[:0], src)
	out = slices.Grow(out, len(alts))
	for _, alt := range alts {
		if inner, ok := stripOuterParens(alt); ok {
			out = appendAlternatives(out, inner)
			continue
		}
		out = append(out, alt)
	}
	return out
}

// splitTopLevelUnion splits a pattern on '|' that are not inside brackets.
func splitTopLevelUnion(s string) []string { return appendTopLevelUnion(nil, s) }

func reverseNodes(ns NodeSet) {
	for i, j := 0, len(ns)-1; i < j; i, j = i+1, j-1 {
		ns[i], ns[j] = ns[j], ns[i]
	}
}

// PatternAlternatives splits a match pattern's source text into its top-level
// union alternatives. XSLT §6.4 treats a union pattern as a SET of template
// rules — "a template rule with match='A|B' is equivalent to two template
// rules, one with match='A' and one with match='B'" — so each alternative
// carries its own default priority and is reached separately by
// xsl:next-match. A pattern with no top-level '|' yields a single entry.
func PatternAlternatives(src string) []string { return patternAlternatives(src) }

// NeedsOnlyDefaultNS reports whether matching the pattern reads nothing of
// its Context but DefaultElemNS: every alternative is a plain location path
// (no leading primary expression, no expression alternative) whose steps
// carry no predicate and whose node tests resolve nothing beyond that —
// node(), text(), comment(), processing-instruction(), and name tests with no
// namespace prefix to resolve and no schema to consult (*, name, *:local,
// Q{uri}local, Q{uri}*; an unprefixed element name takes DefaultElemNS). For
// such a pattern Match(n, ctx) is exactly Match(n, &Context{DefaultElemNS:
// ctx.DefaultElemNS}) — Match neither writes to that Context nor keeps it —
// which lets a host skip building a full one per match. The answer reflects
// the pattern as it is now; a later TypedModeRewrite can change it.
func (p *Pattern) NeedsOnlyDefaultNS() bool {
	if len(p.exprAlts) > 0 || len(p.alts) == 0 {
		return false
	}
	for _, pe := range p.alts {
		if pe.Start != nil {
			return false
		}
		for _, s := range pe.Steps {
			if len(s.Preds) > 0 || s.Postfix != nil || !testNeedsOnlyDefaultNS(&s.Test) {
				return false
			}
		}
	}
	return true
}

// testNeedsOnlyDefaultNS reports whether matching node test t (matchTestC)
// reads nothing of its Context but DefaultElemNS.
func testNeedsOnlyDefaultNS(t *NodeTest) bool {
	switch t.Kind {
	case testNode, testText, testComment, testPI:
		return true
	case testName:
		if t.TypedElem || t.SchemaType != nil {
			return false
		}
		// A prefix is resolved through ctx.NS (matchNameTestC) unless the
		// test returns before needing it: *:local and Q{uri}….
		return t.Prefix == "" || t.WildNS || t.Braced
	}
	return false
}

// Match reports whether node n is selected by the pattern, using ctx for
// variable/namespace/function resolution within predicates.
func (p *Pattern) Match(n *xmltree.Node, ctx *Context) (bool, error) {
	for _, alt := range p.alts {
		ok, err := matchPath(alt, n, ctx)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	for _, ex := range p.exprAlts {
		ok, err := matchExprPattern(ex, n, ctx)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

// matchExprPattern implements the XSLT 3.0 rule for expression-based patterns:
// the node matches if evaluating the expression with SOME ancestor-or-self as
// the context item selects it. Most evaluation errors count as non-matches
// (deliberately lenient — e.g. a malformed id()/key() argument on some
// ancestor should not abort the whole match attempt), EXCEPT a circular
// xsl:key definition (XTDE0640), which must always propagate as a genuine
// non-recoverable dynamic error (error-0640a).
func matchExprPattern(ex Expr, n *xmltree.Node, ctx *Context) (bool, error) {
	if !maySelect(ex, n, ctx) {
		return false, nil
	}
	// The anchor node ranges over n's ancestor-or-self chain UP TO the top of
	// the tree n really belongs to. effectiveRoot stops at a NoAtomicMerge
	// sequence collector: in the XSLT data model an element produced by an
	// @as-typed sequence constructor is PARENTLESS, so that scratch document
	// node is not an anchor (match-275: "descendant::a except child::a" must
	// not match the outer <a> — it only does if the collector root, where
	// child::a selects nothing, is allowed to be the anchor).
	top := effectiveRoot(n)
	if f, ok := ex.(*FuncCall); ok && len(f.Args) == 0 && f.Prefix == "" && f.Local == "root" && !disableLazy {
		// The pattern root() is every node that has no parent, and no item that is
		// no node.
		return n == top && !n.SynthCtx() && n.RealItem() == nil, nil
	}
	memo := !disableLazy && ctx.ArgStack != nil && !top.Streamed() && focusOnly(ex)
	first := n
	switch anchorsOf(ex) {
	case anchorsAnywhere:
		return matchFarPattern(ex, n, top, ctx, memo)
	case anchorsAll:
		first = top // one is enough
	}
	if first == n && n != top && (n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace) {
		first = n.Parent // root(.)// gives no attributes and namespaces
	}
	for a := first; a != nil; a = a.Parent {
		if memo && a != n {
			// The nodes an ancestor's evaluation selects are the same for
			// every node below it.
			if set, known := ctx.ArgStack.anchorSet(ex, a, false); known {
				if set.holds(n) {
					return true, nil
				}
				if a == top {
					break
				}
				continue
			}
		}
		sub := anchorContext(a, top, ctx)
		v, err := evalExpr(ex, sub)
		ctx.ArgStack.giveCtx(sub)
		if err != nil {
			if strings.Contains(err.Error(), "XTDE0640") {
				return false, err
			}
			if a == top {
				break
			}
			continue
		}
		if memo && a != n {
			if ns, ok := v.(NodeSet); ok {
				ctx.ArgStack.keepAnchorSet(ex, a, ns, false)
			}
		}
		if ctx.startHolds(ex, v, n) {
			return true, nil
		}
		if a == top {
			break
		}
	}
	return false, nil
}

// maySelect says, from the node tests of its last steps alone, whether the
// expression pattern ex may select n.
func maySelect(ex Expr, n *xmltree.Node, ctx *Context) bool {
	switch e := ex.(type) {
	case *SequenceExpr:
		if len(e.Items) == 1 {
			return maySelect(e.Items[0], n, ctx)
		}
	case *FilterExpr:
		return maySelect(e.Primary, n, ctx)
	case *UnionExpr:
		return maySelect(e.L, n, ctx) || maySelect(e.R, n, ctx)
	case *IntersectExceptExpr:
		return maySelect(e.L, n, ctx)
	case *PathExpr:
		if len(e.Steps) == 0 {
			if e.Start != nil {
				return maySelect(e.Start, n, ctx)
			}
			return n.Kind == xmltree.KindDocument
		}
		st := e.Steps[len(e.Steps)-1]
		if st.Postfix != nil {
			return maySelect(st.Postfix, n, ctx)
		}
		ok, err := matchTest(&st.Test, st.Axis, n, ctx)
		return ok || err != nil
	}
	return true
}

// anchorContext is the context an expression pattern is evaluated in from a, a
// node of the tree below top.
func anchorContext(a, top *xmltree.Node, ctx *Context) *Context {
	sub := scratchCtx(ctx)
	sub.derive(ctx)
	sub.RootlessTree, sub.Node, sub.CtxItem, sub.Pos, sub.Size, sub.PatternTop = true, a, a.RealItem(), 1, 1, top
	return sub
}

// anchors says from which nodes an expression pattern can select a node n.
type anchors uint8

const (
	anchorsAbove    anchors = iota // from n and its ancestors only
	anchorsAll                     // from every node, or from none
	anchorsMixed                   // some from its ancestors, others from every node
	anchorsAnywhere                // from nodes that are no ancestors of n
)

// anchorsOf tells which nodes of the tree the definition of matching (XSLT 3.0
// §5.5.3: root(.)//(EE), so every node is a context node) needs looking at:
// "a//(b|c)" selects what is below the context node, "//b" the same from
// everywhere, but "a//($v)" selects a node of $v from the parent of any <a>,
// and "//b except b" from every node that is not the parent.
func anchorsOf(e Expr) anchors {
	switch e := e.(type) {
	case *VarRef, *FuncCall:
		return anchorsAll
	case *SequenceExpr:
		if len(e.Items) == 1 {
			return anchorsOf(e.Items[0])
		}
	case *FilterExpr:
		if a := anchorsOf(e.Primary); a != anchorsMixed {
			return a
		}
		return anchorsAnywhere
	case *UnionExpr:
		l, r := anchorsOf(e.L), anchorsOf(e.R)
		switch {
		case l == r:
			return l
		case l == anchorsAnywhere || r == anchorsAnywhere:
			return anchorsAnywhere
		}
		return anchorsMixed
	case *IntersectExceptExpr:
		l, r := anchorsOf(e.L), anchorsOf(e.R)
		switch {
		case l == anchorsAbove || r == anchorsAbove && e.Op == "intersect":
			return anchorsAbove
		case l == anchorsAll && r == anchorsAll:
			return anchorsAll
		case e.Op == "intersect" && l != anchorsAnywhere && r != anchorsAnywhere:
			return anchorsMixed
		}
		return anchorsAnywhere
	case *PathExpr:
		a := anchorsAbove
		if e.Start != nil {
			a = anchorsOf(e.Start)
		} else if e.Absolute {
			a = anchorsAll
		}
		for i, st := range e.Steps {
			if st.Postfix == nil {
				continue
			}
			p := anchorsOf(st.Postfix)
			if i == 0 && e.Start == nil && !e.Absolute {
				a = p
			} else if p != anchorsAbove && a != anchorsAll {
				return anchorsAnywhere
			}
		}
		return a
	}
	return anchorsAnywhere
}

// matchFarPattern is matchExprPattern for an expression that may select n from
// any node of the tree.
func matchFarPattern(ex Expr, n, top *xmltree.Node, ctx *Context, memo bool) (bool, error) {
	if memo {
		if set, known := ctx.ArgStack.anchorSet(ex, top, true); known {
			return set.holds(n), nil
		}
	}
	var all NodeSet
	found := false
	var walk func(a *xmltree.Node) error
	walk = func(a *xmltree.Node) error {
		sub := anchorContext(a, top, ctx)
		v, err := evalExpr(ex, sub)
		ctx.ArgStack.giveCtx(sub)
		if err != nil {
			if strings.Contains(err.Error(), "XTDE0640") {
				return err
			}
		} else if ns, ok := v.(NodeSet); ok && memo {
			all = append(all, ns...)
		} else if holdsNode(v, n) {
			found = true
		}
		for _, c := range a.Children {
			if found {
				break
			}
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(top); err != nil {
		return false, err
	}
	if !memo {
		return found, nil
	}
	all = all.normalize()
	ctx.ArgStack.keepAnchorSet(ex, top, all, true)
	return holdsNode(all, n), nil
}

func matchPath(pe *PathExpr, n *xmltree.Node, ctx *Context) (bool, error) {
	if len(pe.Steps) == 0 {
		if pe.Start != nil {
			// A pattern that is wholly a leading primary expression, with no
			// trailing path (e.g. match="key('k1', $x)" or match="$var"): n
			// matches iff it is itself one of the items Start evaluates to.
			return nodeInPatternStart(pe, n, ctx)
		}
		// "/" matches the document/root node.
		return pe.Absolute && n.Kind == xmltree.KindDocument, nil
	}
	return matchStepRec(pe, len(pe.Steps)-1, n, ctx)
}

// nodeInPatternStart reports whether target is one of the nodes produced by
// evaluating pe.Start (the pattern's leading primary expression — typically
// id(...)/key(...)/doc(...), a variable reference, or a parenthesized union)
// in ctx. Non-node items in the result never match (a pattern only ever
// selects nodes).
func nodeInPatternStart(pe *PathExpr, target *xmltree.Node, ctx *Context) (bool, error) {
	v, err := evalExpr(pe.Start, ctx)
	if err != nil {
		return false, err
	}
	return ctx.startHolds(pe.Start, v, target), nil
}

// startHolds reports whether n is one of the items of v, a pattern's leading
// expression's value (startMemo).
func (ctx *Context) startHolds(ex Expr, v Object, n *xmltree.Node) bool {
	if ns, ok := v.(NodeSet); ok && len(ns) >= 16 && ctx.ArgStack != nil && !disableLazy {
		return ctx.ArgStack.startSet(ex, ns).holds(n)
	}
	return holdsNode(v, n)
}

// holdsNode reports whether n is one of v's items.
func holdsNode(v Object, n *xmltree.Node) bool {
	if ns, ok := v.(NodeSet); ok {
		for _, m := range ns {
			if sameNode(m, n) {
				return true
			}
		}
		return false
	}
	for _, it := range Items(v) {
		if m, ok := it.(*xmltree.Node); ok && sameNode(m, n) {
			return true
		}
	}
	return false
}

func matchStepRec(pe *PathExpr, i int, n *xmltree.Node, ctx *Context) (bool, error) {
	step := pe.Steps[i]
	ok, err := stepMatches(step, n, ctx)
	if err != nil || !ok {
		return false, err
	}
	if i == 0 {
		if pe.Absolute {
			// "/bbb" needs a REAL document parent: an element sitting in a
			// discrete-sequence collector (a document node with NoAtomicMerge,
			// the same tree boundary effectiveRoot draws) is parentless as
			// far as the data model is concerned (sequence-0124).
			return n.Parent != nil && n.Parent.Kind == xmltree.KindDocument && !n.Parent.NoAtomicMerge(), nil
		}
		if pe.Start != nil {
			// A single '/' separates the leading primary expression from the
			// path steps (e.g. match="key('k1', $x)/Age"): n's parent must be
			// one of the nodes Start evaluates to (key-035/key-033).
			if n.Parent == nil {
				return false, nil
			}
			return nodeInPatternStart(pe, n.Parent, ctx)
		}
		return true, nil
	}
	prev := pe.Steps[i-1]
	if isConnectorStep(prev) {
		if i-2 < 0 {
			if pe.Start != nil {
				// '//' separates Start from the path steps (e.g.
				// match="key('k1', $x)//*"): some ancestor-or-self of n's
				// parent must be one of the nodes Start evaluates to.
				for anc := n.Parent; anc != nil; anc = anc.Parent {
					ok, err := nodeInPatternStart(pe, anc, ctx)
					if err != nil {
						return false, err
					}
					if ok {
						return true, nil
					}
				}
				return false, nil
			}
			// leading '//' — matches at any depth, but ONLY inside a tree
			// rooted at a document node: "//a" cannot match a node whose
			// tree is a parentless element (match-215).
			return effectiveRoot(n).Kind == xmltree.KindDocument, nil
		}
		for anc := n.Parent; anc != nil; anc = anc.Parent {
			ok, err := matchStepRec(pe, i-2, anc, ctx)
			if err != nil {
				return false, err
			}
			if ok {
				return true, nil
			}
		}
		return false, nil
	}
	if n.Parent == nil {
		return false, nil
	}
	return matchStepRec(pe, i-1, n.Parent, ctx)
}

func isConnectorStep(s *Step) bool {
	return s.Axis == "descendant-or-self" && !s.AxisExplicit && s.Test.Kind == testNode && len(s.Preds) == 0
}

// axisReaches says whether axis, any but child, can lead to n at all.
func axisReaches(step *Step, axis string, n *xmltree.Node) bool {
	switch axis {
	case "attribute":
		if n.Kind != xmltree.KindAttribute {
			return false
		}
	case "namespace":
		if n.Kind != xmltree.KindNamespace {
			return false
		}
	case "self":
		// "self::node()" is evaluated from the nodes root(.)// gives, among
		// which an attribute or a namespace node is only without a parent.
		if step.AxisExplicit && n.Parent != nil && (n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace) && effectiveRoot(n) != n {
			return false
		}
	case "descendant", "descendant-or-self":
		if n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace ||
			n.Kind == xmltree.KindDocument && axis != "descendant-or-self" || n.SynthCtx() {
			return false
		}
		if axis == "descendant" && effectiveRoot(n) == n {
			return false // the top of a tree is below nothing
		}
	}
	return true
}

func stepMatches(step *Step, n *xmltree.Node, ctx *Context) (bool, error) {
	// XSLT §5.5.3 "The Meaning of a Pattern": a document-node() node test with
	// NO explicit axis is evaluated on the SELF axis, not child — that is what
	// makes the pattern "document-node()" match a document node at all, while
	// "child::document-node()" keeps the child axis and so matches nothing
	// (match-048 vs match-088/root-0101).
	axis := step.Axis
	if axis == "child" && !step.AxisExplicit && step.Test.Kind == testDocument {
		axis = "self"
	}
	// A pattern step's axis constrains the KIND of node it can ever select,
	// independently of its node test: attribute:: (i.e. attribute-or-top)
	// reaches only attribute nodes, namespace:: only namespace nodes, and
	// child:: (i.e. child-or-top — the children, or the context node itself
	// when that is a parentless element/text/comment/PI) reaches neither of
	// those nor a document node. matchNameTestC already enforces the principal
	// node kind for NAME tests; kind tests need it too, so that e.g.
	// "attribute::element()" or "attribute::text()" match nothing at all
	// rather than matching every element/text node in the tree
	// (match-103/110/111/112/113), and so that "node()"/"child::node()" never
	// catches the document node or an attribute (key-078: xsl:key's eager
	// index build tests every node in the tree directly, attributes
	// included). self:: is deliberately left unconstrained — "." (compiled to
	// self::node() by contextItemPattern) still has to match a document-node
	// ancestor when xsl:number's level="multiple"/"any" walks up through one
	// via count="." (number-0110) — and matchTest itself stays fully
	// unrestricted for general expression evaluation / sequence-type checking
	// (conflict-resolution-0101/0106/0107/0112/0201).
	if axis == "child" {
		if n.Kind == xmltree.KindAttribute || n.Kind == xmltree.KindNamespace || n.Kind == xmltree.KindDocument || n.SynthCtx() {
			// (SynthCtx: the text node that stands for an item that is no
			// node, which "." alone can match, §5.5.3.)
			return false, nil
		}
	} else if !axisReaches(step, axis, n) {
		return false, nil
	}
	ok, err := matchTest(&step.Test, axis, n, ctx)
	if err != nil || !ok {
		return false, err
	}
	if len(step.Preds) == 0 {
		return true, nil
	}
	if len(step.Preds) == 1 {
		if match, done, err := matchSinglePred(step, n, ctx); done || err != nil {
			return match, err
		}
	}
	if step.predPosUse(ctx)&(posReads|posLast|posNumber) == 0 {
		// No predicate asks where the node stands: n is all there is to look at.
		for _, pred := range step.Preds {
			sub := scratchCtx(ctx)
			sub.derive(ctx)
			sub.RootlessTree, sub.Node, sub.CtxItem, sub.Pos, sub.Size = true, n, n.RealItem(), 1, 1
			v, err := evalExpr(pred, sub)
			ctx.ArgStack.giveCtx(sub)
			if err != nil {
				return false, err
			}
			if ok, err := EffectiveBoolErr(v); !ok {
				return false, err
			}
		}
		return true, nil
	}
	// Several predicates: which siblings they keep is remembered per parent
	// when it depends on the siblings alone (keptMemo).
	var memo *keptMemo
	if !disableLazy && ctx.ArgStack != nil && n.Parent != nil && step.Axis == "child" && len(n.Parent.Children) > 16 && step.predPosUse(ctx)&posOnly != 0 {
		var ok bool
		if memo, ok = ctx.ArgStack.keptMemo(step, n.Parent); ok {
			return memo.holds(n), nil
		}
	}
	// Candidate list: the axis siblings passing the node test (n's proximity
	// position is its index here).
	var cands NodeSet
	if ctx.ArgStack != nil {
		cands = ctx.ArgStack.takeNodes()
	}
	if n.Parent == nil || step.Axis == "self" {
		cands = append(cands, n)
	} else {
		on := axisNodes(step.Axis, n.Parent)
		if step.Axis == "namespace" {
			on = namespaceNodes(n.Parent) // n is among them
		}
		for _, s := range on {
			ok, err := matchTest(&step.Test, step.Axis, s, ctx)
			if err != nil {
				return false, err
			}
			if ok {
				cands = append(cands, s)
			}
		}
	}
	ok, err = predsKeep(step, n, cands, memo, ctx)
	if err == nil && ctx.ArgStack != nil {
		ctx.ArgStack.giveNodes(cands, nil)
	}
	return ok, err
}

// predsKeep reports whether step's predicates keep n, one of the candidates, which
// are in a lent array. The answer for all of them goes into memo, if that is wanted.
func predsKeep(step *Step, n *xmltree.Node, cands NodeSet, memo *keptMemo, ctx *Context) (bool, error) {
	pos := 1
	for i, s := range cands {
		if sameNode(s, n) {
			pos = i + 1
			break
		}
	}
	// Fast path: evaluate the predicates on n only. Correct as long as every
	// result is a boolean AND there is only one predicate; a numeric
	// (positional) result needs the sequential filtering semantics below
	// (foo[@a='c'][2] = second foo whose @a is 'c'), and so does a SECOND (or
	// later) predicate in general — position()/last() inside it are relative
	// to the survivors of the earlier predicate(s), not to the original
	// candidate list, even when the predicate's own value is boolean rather
	// than a bare integer (match-022/023: "[(position() mod 2)=1][position()
	// > 3]" — the second predicate's position() ranges over the six nodes
	// the first one kept, not all of cands).
	fastOK := len(step.Preds) <= 1 && memo == nil
	for i := 0; fastOK && i < len(step.Preds); i++ {
		pred := step.Preds[i]
		sub := scratchCtx(ctx)
		sub.derive(ctx)
		sub.RootlessTree, sub.Node, sub.CtxItem, sub.Pos, sub.Size = true, n, n.RealItem(), pos, len(cands)
		v, err := evalExpr(pred, sub)
		ctx.ArgStack.giveCtx(sub)
		if err != nil {
			return false, err
		}
		if _, isNum := asPositionalInt(v); isNum {
			fastOK = false
			break
		}
		if ok, err := EffectiveBoolErr(v); !ok {
			return false, err
		}
	}
	if fastOK {
		return true, nil
	}
	// Slow path: filter the candidates predicate by predicate.
	for _, pred := range step.Preds {
		kept := cands[:0:0]
		size := len(cands)
		for i, s := range cands {
			sub := scratchCtx(ctx)
			sub.derive(ctx)
			sub.RootlessTree, sub.Node, sub.CtxItem, sub.Pos, sub.Size = true, s, s.RealItem(), i+1, size
			v, err := evalExpr(pred, sub)
			ctx.ArgStack.giveCtx(sub)
			if err != nil {
				return false, err
			}
			if num, ok := asPositionalInt(v); ok {
				if num == i+1 {
					kept = append(kept, s)
				}
				continue
			}
			if ok, err := EffectiveBoolErr(v); err != nil {
				return false, err
			} else if ok {
				kept = append(kept, s)
			}
		}
		cands = kept
	}
	if memo != nil {
		ch := n.Parent.Children
		*memo = keptMemo{used: memo.used, step: step, parent: n.Parent, last: ch[len(ch)-1], nch: len(ch), kept: newNodeLookup(cands)}
	}
	for _, s := range cands {
		if sameNode(s, n) {
			return true, nil
		}
	}
	return false, nil
}

// DefaultPriority returns the XSLT default priority of the pattern (the maximum
// over its alternatives).
func (p *Pattern) DefaultPriority() float64 {
	best := -1.0
	first := true
	for _, alt := range p.alts {
		pr := pathDefaultPriority(alt)
		if first || pr > best {
			best, first = pr, false
		}
	}
	for _, ex := range p.exprAlts {
		pr := exprPatternDefaultPriority(ex)
		if first || pr > best {
			best, first = pr, false
		}
	}
	if first {
		return 0
	}
	return best
}

// exprPatternDefaultPriority is the default priority of an expression-based
// pattern alternative: 0.5, except that an IntersectExceptExprP takes "that
// of the first PathExprP" (XSLT 3.0 §6.5), so "a except b" ranks like "a".
func exprPatternDefaultPriority(ex Expr) float64 {
	ie, ok := ex.(*IntersectExceptExpr)
	if !ok {
		return 0.5
	}
	first := ie.L
	for {
		l, ok := first.(*IntersectExceptExpr)
		if !ok {
			break
		}
		first = l.L
	}
	pe, ok := first.(*PathExpr)
	if !ok || pe.Start != nil {
		return 0.5
	}
	for _, st := range pe.Steps {
		if st.Postfix != nil {
			return 0.5 // a parenthesized operand: no specific form applies
		}
	}
	return pathDefaultPriority(pe)
}

func pathDefaultPriority(pe *PathExpr) float64 {
	if pe.predPattern {
		// XSLT 3.0: a PredicatePattern (".[...]", one or more predicates) has
		// default priority 1 — higher than the generic 0.5 every other
		// "complex" pattern gets, and independent of how many predicates it
		// carries (match-131: it must rank between explicit priorities
		// 0.999999 and 1.0000001; match-132: one and two predicates tie).
		return 1
	}
	if pe.dotPattern {
		// XSLT 3.0 §6.5: a PredicatePattern's priority is 1 "unless the
		// PredicateListXP30 is empty, in which case the priority is -1".
		return -1
	}
	if pe.Start != nil {
		// A pattern with a leading primary expression (IdKeyPattern, $var,
		// parenthesized union, ...), with or without trailing path steps,
		// takes the same default priority as any other expression-based
		// pattern (0.5).
		return 0.5
	}
	if len(pe.Steps) == 0 {
		// XSLT §6.4: 'If the pattern has the form /, then the priority is
		// -0.5' (XSLT 1.0 gave it 0.5; 2.0 onwards does not — and this suite
		// tests the 2.0 value directly, conflict-resolution-1601).
		return -0.5
	}
	realSteps := 0
	for _, s := range pe.Steps {
		if isConnectorStep(s) {
			continue
		}
		realSteps++
	}
	last := pe.Steps[len(pe.Steps)-1]
	if realSteps > 1 || pe.Absolute || len(last.Preds) > 0 {
		return 0.5
	}
	return nodeTestDefaultPriority(last.Test)
}

// nodeTestDefaultPriority implements the XSLT §6.4 default-priority table for
// a single node test (a pattern that is one step with no predicates).
func nodeTestDefaultPriority(t NodeTest) float64 {
	switch t.Kind {
	case testName:
		// A wildcard that NAMES a namespace — prefix:*, *:local, or the braced
		// form Q{uri}* — has priority -0.25; only the bare "*" (any name in any
		// namespace) has -0.5. The braced case needs Braced, not Prefix: a
		// Q{uri}* test carries no prefix at all yet is just as specific as
		// prefix:* (match-261, W3C bug 30375).
		if t.AnyName && t.Prefix == "" && !t.WildNS && !t.Braced {
			return -0.5
		}
		if t.AnyName || t.WildNS {
			return -0.25 // prefix:* / Q{uri}* / *:local
		}
		return 0
	case testPI:
		if t.PITarget != "" {
			return 0
		}
		return -0.5
	case testElement, testAttribute:
		// element()/element(*)/attribute()/attribute(*) = -0.5 (equivalent to
		// * / @*); element(E)/attribute(A)/element(*,T)/attribute(*,T) = 0;
		// element(E,T)/attribute(A,T) = 0.25 (name AND type).
		named := !t.AnyName && t.Local != ""
		typed := t.TypeName != ""
		switch {
		case named && typed:
			return 0.25
		case named || typed:
			return 0
		}
		return -0.5
	case testSchemaElement, testSchemaAttr:
		return 0.25
	case testDocument:
		// document-node() = -0.5; document-node(element(...)) takes the
		// priority of the contained element test.
		if t.Inner != nil {
			return nodeTestDefaultPriority(*t.Inner)
		}
		return -0.5
	default: // node(), text(), comment(), namespace-node()
		return -0.5
	}
}
