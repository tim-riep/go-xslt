package xpath

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Parsed is a compiled XPath expression, ready to evaluate.
type Parsed struct {
	root Expr
	text string
	// prefVars caches whether the tree holds a $prefix:name variable
	// reference at all (0 = not yet known, 1 = none, 2 = some), the only
	// thing Eval's static prefix check (checkStaticVarRefPrefixes) can fail
	// on: with none it cannot fail, whatever the context, so the per-call
	// walk of the whole tree is skipped. Computed on first use, after every
	// rewrite a host applies; atomic because a Parsed is shared by
	// concurrent runs.
	prefVars atomic.Int32
	// unionL/unionR are the two steps of a static step union (staticStepUnion)
	// and unionState whether that was decided (0 = not yet, 1 = not one, 2 =
	// the two steps): the identity template's select is evaluated per node,
	// and the shape test cost more than the evaluation's own setup. Decided on
	// first use, after every rewrite a host applies, like prefVars; the steps
	// are written before the state, which is read first.
	unionL, unionR *Step
	unionState     atomic.Int32
	// nesting is how deep the tree is at most (parser.nesting): what an evaluation
	// adds to CallDepth.Nesting.
	nesting int32
}

// Text returns the original expression source.
func (p *Parsed) Text() string { return p.text }

// Parse compiles an XPath expression.
func Parse(src string) (*Parsed, error) {
	return parseCommon(src, false)
}

// ParseStaticTyping is Parse, but additionally enforces the narrow slice of
// XPath 3.1's OPTIONAL "Static Typing Feature" this engine can check without
// a general static type system: axis steps that are structurally provable,
// from axis+node-test shape alone, to always select nothing (err:XPST0005 —
// see static_axes.go). This is off by DEFAULT (plain Parse, used everywhere
// else in the engine — XSLT compilation included) because the feature is
// genuinely optional and its absence is not a conformance gap: per the spec,
// "if the Static Typing Feature is in effect and the static type... is
// empty-sequence(), a static error is raised" — outside that feature, the
// SAME construct (e.g. "@*/child::*", XSLT's axes-077/078) is expected to
// evaluate normally to an empty sequence, not fail to compile. It exists so a
// caller that wants to OPT IN for a specific expression (the QT3 harness,
// for a test-case/test-set declaring `dependency type="feature"
// value="staticTyping"`) can do so explicitly, without changing what every
// other caller of Parse sees.
func ParseStaticTyping(src string) (*Parsed, error) {
	return parseCommon(src, true)
}

// syntaxError is err for the expression src. An error without a code of its own
// is one of the grammar, XPST0003.
func syntaxError(src string, err error) error {
	if strings.Contains(err.Error(), "err:") {
		return fmt.Errorf("xpath %q: %w", src, err)
	}
	return fmt.Errorf("xpath %q: err:XPST0003: %w", src, err)
}

func parseCommon(src string, staticTyping bool) (*Parsed, error) {
	tp, err := lex(src)
	if err != nil {
		return nil, syntaxError(src, err)
	}
	defer releaseTokens(tp)
	toks := *tp
	p := &parser{toks: toks, src: src}
	e, err := p.parseExpr()
	if err != nil {
		return nil, syntaxError(src, err)
	}
	if p.cur().kind != tEOF {
		return nil, fmt.Errorf("xpath %q: err:XPST0003: unexpected %s behind the expression", src, p.found())
	}
	if staticTyping {
		if err := checkStaticEmptyPaths(e); err != nil {
			return nil, syntaxError(src, err)
		}
	}
	return &Parsed{root: e, text: src, nesting: p.nesting()}, nil
}

// parseWithSchema is Parse with schema component names resolved through sn —
// see schema_names.go for why resolution happens here, at parse time, rather
// than when a node test is matched.
func parseWithSchema(src string, sn SchemaNameLookup) (*Parsed, error) {
	return parseWithNames(src, sn, nil)
}

func parseWithNames(src string, sn SchemaNameLookup, names *NameUses) (*Parsed, error) {
	tp, err := lex(src)
	if err != nil {
		return nil, syntaxError(src, err)
	}
	defer releaseTokens(tp)
	toks := *tp
	p := &parser{toks: toks, src: src, schema: sn, names: names}
	e, err := p.parseExpr()
	if err != nil {
		return nil, syntaxError(src, err)
	}
	if p.cur().kind != tEOF {
		return nil, fmt.Errorf("xpath %q: err:XPST0003: unexpected %s behind the expression", src, p.found())
	}
	var out *Parsed
	if m := names.memory(); m != nil {
		out = m.parsed.New()
	} else {
		out = new(Parsed)
	}
	out.root, out.text, out.nesting = e, src, p.nesting()
	return out, nil
}

type parser struct {
	toks []token
	pos  int
	src  string // for the places in messages; may be empty
	// depth is the nesting of ExprSingle being parsed (parentheses,
	// arguments, predicates, …), bounded by maxParseDepth.
	depth int
	// schema is the host's schema component lookup, nil for every ordinary
	// (schema-unaware) parse. When set, a type name in a kind test and the
	// declaration named by schema-element()/schema-attribute() are resolved
	// as the test is built.
	schema SchemaNameLookup
	// schemaWithheld marks a parse whose host DELIBERATELY withheld the
	// in-scope schema components that do exist — xsl:evaluate without
	// schema-aware="yes" (XSLT 3.0 §10.4). An unresolvable user type name is
	// then a real error rather than the usual lenient degradation, because
	// the name may well denote a component the stylesheet has imported and
	// this expression is simply not entitled to see (XTDE3160).
	schemaWithheld bool
	// names collects the names the host resolves, for one that asks (names.go).
	names *NameUses
	// chain counts the operators applied one after the other to what is on their left
	// ("1+1+…", "$m?a?b", "$f(1)(2)"): each makes the tree one level deeper, without a
	// recursion of the parser. deepest and longest are the largest depth and chain met.
	chain, deepest, longest int
}

// maxChain bounds chain: every walk over the tree recurses once per level.
const maxChain = 50000

// link counts one more operator of a chain.
func (p *parser) link() error {
	if p.chain++; p.chain > maxChain {
		return fmt.Errorf("err:XPDY0130: an expression with more than %d operators in a row", maxChain)
	}
	p.longest = max(p.longest, p.chain)
	return nil
}

// nesting is how deep the tree of what was parsed is at most.
func (p *parser) nesting() int32 { return int32(p.deepest + p.longest) }

func (p *parser) cur() token  { return p.toks[p.pos] }
func (p *parser) next() token { t := p.toks[p.pos]; p.pos++; return t }

// tokenText is a kind of token as a message names it.
func tokenText(k tokKind) string {
	switch k {
	case tLParen:
		return `"("`
	case tRParen:
		return `")"`
	case tLBracket:
		return `"["`
	case tRBracket:
		return `"]"`
	case tLBrace:
		return `"{"`
	case tRBrace:
		return `"}"`
	case tComma:
		return `","`
	case tDollar:
		return "a variable"
	case tAssign:
		return `":="`
	case tNumber:
		return "a number"
	}
	return "a name"
}

func (p *parser) expect(k tokKind) (token, error) {
	if p.cur().kind != k {
		return token{}, fmt.Errorf("expected %s, got %s", tokenText(k), p.found())
	}
	return p.next(), nil
}

// Expr := ExprSingle (',' ExprSingle)*  — a comma builds a sequence.
func (p *parser) parseExpr() (Expr, error) {
	first, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	if p.cur().kind != tComma {
		return first, nil
	}
	items := []Expr{first}
	for p.cur().kind == tComma {
		p.next()
		e, err := p.parseExprSingle()
		if err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	return &SequenceExpr{Items: items, literals: allLiterals(items)}, nil
}

// maxParseDepth bounds how deeply expressions may nest. The parser and the
// evaluator recurse once per level, through some twenty precedence levels
// each; far deeper input (a few megabytes of "((((…") would overflow the Go
// stack, a fatal error no recover() catches. No real expression comes near.
const maxParseDepth = 5000

func errParseDepth() error {
	return fmt.Errorf("err:XPDY0130: expression nested more than %d levels deep", maxParseDepth)
}

// ExprSingle := ForExpr | LetExpr | QuantifiedExpr | IfExpr | OrExpr
func (p *parser) parseExprSingle() (Expr, error) {
	p.depth++
	if p.depth > maxParseDepth {
		p.depth--
		return nil, errParseDepth()
	}
	p.deepest = max(p.deepest, p.depth)
	e, err := p.parseExprSingleKind()
	p.depth--
	return e, err
}

// parseExprSingleKind is parseExprSingle's dispatch: a name token is tested
// for the four keywords that start a for, let, quantified or if expression
// (by its text, after one look at its kind), anything else is an OrExpr.
func (p *parser) parseExprSingleKind() (Expr, error) {
	if t := p.cur(); t.kind == tName {
		switch t.text {
		case "for":
			if p.peekKind(1) == tDollar {
				return p.parseFor()
			}
		case "let":
			if p.peekKind(1) == tDollar {
				return p.parseLet()
			}
		case "some", "every":
			if p.peekKind(1) == tDollar {
				return p.parseQuantified()
			}
		case "if":
			if p.peekKind(1) == tLParen {
				return p.parseIf()
			}
		}
	}
	return p.parseOr()
}

func (p *parser) isKeyword(kw string) bool {
	return p.cur().kind == tName && p.cur().text == kw
}

func (p *parser) parseBindings(useAssign bool) ([]VarBind, error) {
	var binds []VarBind
	for {
		if _, err := p.expect(tDollar); err != nil {
			return nil, err
		}
		name, err := p.expect(tName)
		if err != nil {
			return nil, err
		}
		prefix, local := splitVarName(name.text)
		if useAssign {
			if _, err := p.expect(tAssign); err != nil {
				return nil, err
			}
		} else {
			if !p.isKeyword("in") {
				return nil, fmt.Errorf("expected 'in', got %s", p.found())
			}
			p.next()
		}
		seq, err := p.parseExprSingle()
		if err != nil {
			return nil, err
		}
		binds = append(binds, VarBind{Prefix: prefix, Local: local, Seq: seq})
		p.bind(prefix, local)
		if p.cur().kind != tComma {
			break
		}
		p.next()
	}
	return binds, nil
}

func (p *parser) parseFor() (Expr, error) {
	p.next() // 'for'
	outer := p.boundVars()
	binds, err := p.parseBindings(false)
	if err != nil {
		return nil, err
	}
	if !p.isKeyword("return") {
		return nil, fmt.Errorf("expected 'return' in for expression, got %s", p.found())
	}
	p.next()
	body, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	p.unbind(outer)
	return &ForExpr{Binds: binds, Body: body}, nil
}

func (p *parser) parseLet() (Expr, error) {
	p.next() // 'let'
	outer := p.boundVars()
	binds, err := p.parseBindings(true)
	if err != nil {
		return nil, err
	}
	if !p.isKeyword("return") {
		return nil, fmt.Errorf("expected 'return' in let expression, got %s", p.found())
	}
	p.next()
	body, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	p.unbind(outer)
	return &LetExpr{Binds: binds, Body: body}, nil
}

func (p *parser) parseQuantified() (Expr, error) {
	every := p.cur().text == "every"
	p.next() // some|every
	outer := p.boundVars()
	binds, err := p.parseBindings(false)
	if err != nil {
		return nil, err
	}
	if !p.isKeyword("satisfies") {
		return nil, fmt.Errorf("expected 'satisfies', got %s", p.found())
	}
	p.next()
	test, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	p.unbind(outer)
	return &QuantExpr{Every: every, Binds: binds, Satisfies: test}, nil
}

func (p *parser) parseIf() (Expr, error) {
	p.next() // 'if'
	if _, err := p.expect(tLParen); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(tRParen); err != nil {
		return nil, err
	}
	if !p.isKeyword("then") {
		return nil, fmt.Errorf("expected 'then', got %s", p.found())
	}
	p.next()
	thenE, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	if !p.isKeyword("else") {
		return nil, fmt.Errorf("expected 'else', got %s", p.found())
	}
	p.next()
	elseE, err := p.parseExprSingle()
	if err != nil {
		return nil, err
	}
	return &IfExpr{Cond: cond, Then: thenE, Else: elseE}, nil
}

func (p *parser) parseOr() (Expr, error) {
	chain := p.chain
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.kwOp("or") {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = p.newBinary("or", left, right)
		if err := p.link(); err != nil {
			return nil, err
		}
	}
	p.chain = chain
	return left, nil
}

func (p *parser) parseAnd() (Expr, error) {
	chain := p.chain
	left, err := p.parseComparison()
	if err != nil {
		return nil, err
	}
	for p.kwOp("and") {
		p.next()
		right, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		left = p.newBinary("and", left, right)
		if err := p.link(); err != nil {
			return nil, err
		}
	}
	p.chain = chain
	return left, nil
}

// parseComparison[18] is non-chaining: at most one comparison operator.
func (p *parser) parseComparison() (Expr, error) {
	left, err := p.parseStringConcat()
	if err != nil {
		return nil, err
	}
	var kind compKind
	var op string
	t := p.cur()
	switch t.kind {
	case tEq:
		kind, op = compGeneral, "="
	case tNeq:
		kind, op = compGeneral, "!="
	case tLt:
		kind, op = compGeneral, "<"
	case tLe:
		kind, op = compGeneral, "<="
	case tGt:
		kind, op = compGeneral, ">"
	case tGe:
		kind, op = compGeneral, ">="
	case tNodelt:
		kind, op = compNode, "<<"
	case tNodegt:
		kind, op = compNode, ">>"
	case tOp, tName:
		if isValueComp(t.text) {
			kind, op = compValue, t.text
		} else if t.text == "is" {
			kind, op = compNode, "is"
		} else {
			return left, nil
		}
	default:
		return left, nil
	}
	p.next()
	right, err := p.parseStringConcat()
	if err != nil {
		return nil, err
	}
	c := p.newCompare()
	c.Kind, c.Op, c.L, c.R = kind, op, left, right
	c.genID = isGenerateIDCall(left) && isGenerateIDCall(right) && (op == "=" || op == "!=" || op == "eq" || op == "ne")
	c.numbers = c.ofNumbers()
	return c, nil
}

// isGenerateIDCall reports whether e is an unprefixed fn:generate-id call
// of zero or one argument.
func isGenerateIDCall(e Expr) bool {
	fc, ok := e.(*FuncCall)
	return ok && fc.Prefix == "" && fc.Local == "generate-id" && (len(fc.Args) == 0 || len(fc.Args) == 1 && !callsOut(fc.Args[0]))
}

func isValueComp(s string) bool {
	switch s {
	case "eq", "ne", "lt", "le", "gt", "ge":
		return true
	}
	return false
}

func (p *parser) parseStringConcat() (Expr, error) {
	left, err := p.parseRange()
	if err != nil {
		return nil, err
	}
	if p.cur().kind != tConcat {
		return left, nil
	}
	parts := []Expr{left}
	for p.cur().kind == tConcat {
		p.next()
		r, err := p.parseRange()
		if err != nil {
			return nil, err
		}
		parts = append(parts, r)
	}
	return &StringConcatExpr{Parts: parts}, nil
}

func (p *parser) parseRange() (Expr, error) {
	left, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	if p.kwOp("to") {
		p.next()
		right, err := p.parseAdditive()
		if err != nil {
			return nil, err
		}
		r := &RangeExpr{From: left, To: right}
		r.fixed = fixedRange(r)
		return r, nil
	}
	return left, nil
}

func (p *parser) parseAdditive() (Expr, error) {
	chain := p.chain
	left, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tPlus || p.cur().kind == tMinus {
		op := p.next().text
		right, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		left = p.newBinary(op, left, right)
		if err := p.link(); err != nil {
			return nil, err
		}
	}
	p.chain = chain
	return left, nil
}

// kwOp reports whether the current token is the operator keyword text. The
// lexer reads a word as an operator only when an operand precedes it, and it
// does not see that the '*', '+' or '?' closing the SequenceType of an
// `instance of` / `treat as` is an occurrence indicator and not an operator:
// it expects an operand next and hands the keyword over as a name. Where the
// grammar asks for an operator a name can only be that operator, so both are
// accepted here (XPath 3.1 A.1.2, occurrence-indicators).
func (p *parser) kwOp(text string) bool {
	t := p.cur()
	return (t.kind == tOp || t.kind == tName) && t.text == text
}

func (p *parser) parseMultiplicative() (Expr, error) {
	chain := p.chain
	left, err := p.parseUnion()
	if err != nil {
		return nil, err
	}
	// A '*' right after a complete operand is multiplication even when the
	// lexer classed it as a wildcard star — after the '?' occurrence
	// indicator of a SequenceType no wildcard can follow
	// (K-SeqExprTreat-14: 3 treat as xs:integer ? * 3).
	for (p.cur().kind == tOp && p.cur().text == "*") || p.kwOp("div") || p.kwOp("mod") || p.kwOp("idiv") || p.cur().kind == tStar {
		op := p.next().text
		right, err := p.parseUnion()
		if err != nil {
			return nil, err
		}
		left = p.newBinary(op, left, right)
		if err := p.link(); err != nil {
			return nil, err
		}
	}
	p.chain = chain
	return left, nil
}

func (p *parser) parseUnion() (Expr, error) {
	chain := p.chain
	left, err := p.parseIntersectExcept()
	if err != nil {
		return nil, err
	}
	for p.cur().kind == tPipe || (p.kwOp("union")) {
		p.next()
		right, err := p.parseIntersectExcept()
		if err != nil {
			return nil, err
		}
		left = p.newUnion(left, right)
		if err := p.link(); err != nil {
			return nil, err
		}
	}
	p.chain = chain
	return left, nil
}

func (p *parser) parseIntersectExcept() (Expr, error) {
	chain := p.chain
	left, err := p.parseInstanceof()
	if err != nil {
		return nil, err
	}
	for p.kwOp("intersect") || p.kwOp("except") {
		op := p.next().text
		right, err := p.parseInstanceof()
		if err != nil {
			return nil, err
		}
		left = &IntersectExceptExpr{Op: op, L: left, R: right}
		if err := p.link(); err != nil {
			return nil, err
		}
	}
	p.chain = chain
	return left, nil
}

// parseInstanceof parses the four non-chaining levels between
// IntersectExceptExpr and ArrowExpr in one function: XPath 3.1 §3.13–§3.14
// give CastExpr ::= ArrowExpr ("cast" "as" SingleType)?, then CastableExpr,
// TreatExpr and InstanceofExpr each as the level below with ONE optional
// operator, so an operand is followed by at most one of each, in the order
// cast, castable, treat, instance — which is what the four tests below
// take, one level's result being the next one's operand, exactly as the
// four functions they replace did (TestNonChainingLevelsParseLikeStacked).
func (p *parser) parseInstanceof() (Expr, error) {
	left, err := p.parseArrow()
	if err != nil {
		return nil, err
	}
	if t := p.cur(); t.kind != tOp && t.kind != tName {
		return left, nil
	}
	if p.kwOp("cast") {
		p.next()
		if !p.isKeyword("as") {
			return nil, fmt.Errorf("expected 'as' after 'cast', got %s", p.found())
		}
		p.next()
		st, err := p.parseSingleType()
		if err != nil {
			return nil, err
		}
		left = &CastExpr{X: left, Type: st}
	}
	if p.kwOp("castable") {
		p.next()
		if !p.isKeyword("as") {
			return nil, fmt.Errorf("expected 'as' after 'castable', got %s", p.found())
		}
		p.next()
		st, err := p.parseSingleType()
		if err != nil {
			return nil, err
		}
		left = &CastExpr{X: left, Type: st, Castable: true}
	}
	if p.kwOp("treat") {
		p.next()
		if !p.isKeyword("as") {
			return nil, fmt.Errorf("expected 'as' after 'treat', got %s", p.found())
		}
		p.next()
		st, err := p.parseSequenceType()
		if err != nil {
			return nil, err
		}
		left = &TreatExpr{X: left, Type: st}
	}
	if p.kwOp("instance") {
		p.next()
		if !p.isKeyword("of") {
			return nil, fmt.Errorf("expected 'of' after 'instance', got %s", p.found())
		}
		p.next()
		st, err := p.parseSequenceType()
		if err != nil {
			return nil, err
		}
		return &InstanceOfExpr{X: left, Type: st}, nil
	}
	return left, nil
}

// maxArrowCalls is how many arrows become calls within calls: a longer chain is an
// ArrowExpr, evaluated step by step, for calls may not nest without bound.
const maxArrowCalls = 100

func (p *parser) parseArrow() (Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	if p.cur().kind != tArrow {
		return left, nil
	}
	ar := &ArrowExpr{Base: left}
	var named []string // the prefixes of the functions named, as written; "$" for others
	for p.cur().kind == tArrow {
		p.next()
		var step ArrowStep
		prefix := "$"
		switch p.cur().kind {
		case tName:
			name := p.next().text
			if uri, local, ok := parseBracedName(name); ok {
				step.Pre, step.Name = bracedPrefixForURI(uri), local
				prefix = bracedName(name)
			} else {
				step.Pre, step.Name = splitQName(name)
				prefix = step.Pre
			}
		case tDollar:
			p.next()
			vn, err := p.expect(tName)
			if err != nil {
				return nil, err
			}
			pre, loc := splitVarName(vn.text)
			step.Spec = p.useVar(pre, loc)
		case tLParen:
			p.next()
			e, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(tRParen); err != nil {
				return nil, err
			}
			step.Spec = e
		default:
			return nil, fmt.Errorf("expected function specifier after '=>', got %s", p.found())
		}
		args, err := p.parseArgList()
		if err != nil {
			return nil, err
		}
		step.Args = args
		ar.Steps = append(ar.Steps, step)
		named = append(named, prefix)
	}
	if len(ar.Steps) <= maxArrowCalls {
		// "$a => f($b)" is f($a, $b), "$a => $f($b)" is $f($a, $b) (XPath 3.1 §3.16).
		cur := left
		for i := range ar.Steps {
			st := &ar.Steps[i]
			args := p.exprList(append([]Expr{cur}, st.Args...))
			if named[i] == "$" {
				cur = &DynCall{Base: st.Spec, Args: args}
				continue
			}
			call := p.newCall(st.Pre, st.Name, args)
			p.useFunc(named[i], st.Name, len(args), &call.Prefix, nil)
			cur = call
		}
		return cur, nil
	}
	for i := range ar.Steps { // (they stay where they are from here on)
		if st := &ar.Steps[i]; named[i] != "$" {
			p.useFunc(named[i], st.Name, len(st.Args)+1, &st.Pre, nil)
		}
	}
	return ar, nil
}

func (p *parser) parseUnary() (Expr, error) {
	neg, signed := false, false
	for p.cur().kind == tMinus || p.cur().kind == tPlus {
		if p.cur().kind == tMinus {
			neg = !neg
		}
		signed = true
		p.next()
	}
	x, err := p.parseSimpleMap()
	if err != nil {
		return nil, err
	}
	if signed {
		return &UnaryExpr{X: x, Plus: !neg}, nil
	}
	return x, nil
}

func (p *parser) parseSimpleMap() (Expr, error) {
	left, err := p.parsePath()
	if err != nil {
		return nil, err
	}
	if p.cur().kind != tBang {
		return left, nil
	}
	steps := []Expr{left}
	for p.cur().kind == tBang {
		p.next()
		r, err := p.parsePath()
		if err != nil {
			return nil, err
		}
		steps = append(steps, r)
	}
	return &SimpleMapExpr{Steps: steps}, nil
}

// parsePath handles both location paths and filter-expression-rooted paths.
func (p *parser) parsePath() (Expr, error) {
	if t := p.cur(); t.kind == tOp && t.text != "*" && isKeywordOp(t.text) {
		// An operand begins here, so it is a name: the lexer took the "in",
		// "return", "satisfies", "then" or "else" before it for an operand
		// ("some $x in div satisfies …").
		p.toks[p.pos].kind = tName
	}
	if p.startsWithPrimary() {
		filter, err := p.parseFilter()
		if err != nil {
			return nil, err
		}
		// Optional trailing relative path.
		if p.cur().kind == tSlash || p.cur().kind == tSlashSlash {
			path := &PathExpr{Start: filter}
			if err := p.parseRelativeInto(path); err != nil {
				return nil, err
			}
			return path, nil
		}
		return filter, nil
	}
	return p.parseLocationPath()
}

func (p *parser) parseLocationPath() (Expr, error) {
	// Most paths have one step: the room for it comes with the path.
	var one *onePath
	if m := p.names.memory(); m != nil {
		one = m.paths.New()
	} else {
		one = new(onePath)
	}
	path := &one.PathExpr
	path.Steps = one.first[:0]
	switch p.cur().kind {
	case tSlash:
		p.next()
		path.Absolute = true
		// A leading "/" is followed by a RelativePathExpr whenever the next
		// token can start one — an axis step, or a primary such as a literal
		// or array constructor (PathExpr-24: /42, PathExpr-17: /[bid, bid]).
		if p.startsStep() || p.startsWithPrimary() {
			if err := p.parseSteps(path); err != nil {
				return nil, err
			}
		}
	case tSlashSlash:
		p.next()
		path.Absolute = true
		dos := p.newNodeStep("descendant-or-self")
		path.Steps = append(path.Steps, dos)
		if err := p.parseSteps(path); err != nil {
			return nil, err
		}
		p.fuseSlashSlash(dos, path.Steps[1])
	default:
		if err := p.parseSteps(path); err != nil {
			return nil, err
		}
	}
	return path, nil
}

// parseRelativeInto consumes '/'/'//' separators and following steps into path.
func (p *parser) parseRelativeInto(path *PathExpr) error {
	var few [6]*Step
	steps := few[:0]
	for {
		switch p.cur().kind {
		case tSlash:
			p.next()
			step, err := p.parseStep()
			if err != nil {
				return err
			}
			steps = append(steps, step)
		case tSlashSlash:
			p.next()
			dos := p.newNodeStep("descendant-or-self")
			steps = append(steps, dos)
			step, err := p.parseStep()
			if err != nil {
				return err
			}
			p.fuseSlashSlash(dos, step)
			steps = append(steps, step)
		default:
			if len(steps) == 0 {
				return nil
			}
			n := len(path.Steps)
			var all []*Step
			if m := p.names.memory(); m != nil {
				all = m.lists.List(n + len(steps))
			} else {
				all = make([]*Step, n+len(steps))
			}
			copy(all, path.Steps)
			copy(all[n:], steps)
			path.Steps = all
			return nil
		}
	}
}

func (p *parser) parseSteps(path *PathExpr) error {
	step, err := p.parseStep()
	if err != nil {
		return err
	}
	path.Steps = append(path.Steps, step)
	return p.parseRelativeInto(path)
}

// fuseSlashSlash records on the "//" expansion's descendant-or-self::node()
// step the single descendant:: step equivalent to it followed by next, when
// that equivalence holds.
//
// A//B[p] is A/descendant-or-self::node()/child::B[p]: p's context position
// and size count B among the CHILDREN OF EACH intermediate node, while
// descendant::B[p] would count it among ALL descendants of A — so a
// predicate that looks at position()/last(), or is numeric (which XPath
// reads as [position() = n]), changes meaning (//x[1] is not
// descendant::x[1]). Every predicate must therefore be provably focus-free
// AND provably non-numeric: a comparison, and/or, a path of axis steps (a
// node sequence, read by effective boolean value) or a call to one of a few
// well-known boolean functions — with no position()/last() call anywhere
// inside it, nested predicates included. Anything else is left unfused and
// evaluated as the two literal steps, exactly as before.
func (p *parser) fuseSlashSlash(dos, next *Step) {
	if next == nil || next.Postfix != nil || next.Axis != "child" {
		return
	}
	for _, pr := range next.Preds {
		if !focusFreeBoolean(pr) {
			return
		}
	}
	dos.Fuse = p.newStep("descendant")
	dos.Fuse.Test, dos.Fuse.Preds = next.Test, next.Preds
	if p.names != nil && next.Test.Prefix != "" {
		p.names.List = append(p.names.List, NameUse{Kind: UsePrefix, Prefix: next.Test.Prefix, test: &dos.Fuse.Test})
	}
}

func focusFreeBoolean(e Expr) bool {
	return booleanOrNodes(e) && !walkFuncCalls(e, func(f *FuncCall) bool {
		return f.Local == "position" || f.Local == "last"
	})
}

var booleanFuncs = map[string]bool{
	"not": true, "exists": true, "empty": true, "boolean": true, "true": true, "false": true,
	"contains": true, "starts-with": true, "ends-with": true, "matches": true,
	"deep-equal": true, "lang": true,
}

// booleanOrNodes reports whether e can only ever evaluate to a boolean or a
// node sequence, never a number.
func booleanOrNodes(e Expr) bool {
	switch v := e.(type) {
	case *CompareExpr:
		return true
	case *BinaryExpr:
		return v.Op == "and" || v.Op == "or"
	case *PathExpr:
		if v.Start != nil {
			return false
		}
		for _, s := range v.Steps {
			if s.Postfix != nil {
				return false
			}
		}
		return true
	case *UnionExpr:
		return booleanOrNodes(v.L) && booleanOrNodes(v.R)
	case *FuncCall:
		return (v.Prefix == "" || v.Prefix == "fn") && booleanFuncs[v.Local]
	}
	return false
}

// newNodeStep returns the step axis::node() of an abbreviation.
func (p *parser) newNodeStep(axis string) *Step {
	st := p.newStep(axis)
	st.Test.Kind = testNode
	return st
}

func (p *parser) parseStep() (*Step, error) {
	// XPath 3.1 §3.3.5: ".." is an AbbrevReverseStep, and an AxisStep is a
	// step FOLLOWED BY A PREDICATE LIST — so "..[@x]" is ordinary syntax, not
	// a trailing token (sf-current-100's match="AUTHOR[..[@CAT = current()/../@CAT]]").
	// "." reaches here only inside a path ("a/.[b]"); on its own it is a
	// primary expression and parseFilter already applies its predicates.
	var abbrev *Step
	switch p.cur().kind {
	case tDot:
		p.next()
		abbrev = p.newNodeStep("self")
	case tDotDot:
		p.next()
		abbrev = p.newNodeStep("parent")
	}
	if abbrev != nil {
		for p.cur().kind == tLBracket {
			pred, err := p.parsePredicate()
			if err != nil {
				return nil, err
			}
			abbrev.Preds = append(abbrev.Preds, pred)
		}
		return abbrev, nil
	}

	// A PostfixExpr step (e.g. a function call xs:decimal(.) or $f(.) used as a
	// relative-path step — XPath 3.0 StepExpr = PostfixExpr | AxisStep).
	if p.startsWithPrimary() {
		e, err := p.parseFilter()
		if err != nil {
			return nil, err
		}
		return &Step{Postfix: e}, nil
	}

	step := p.newStep("child")
	explicitAxis := true
	if p.cur().kind == tAt {
		p.next()
		step.Axis = "attribute"
	} else if p.cur().kind == tName && p.peekKind(1) == tColonCol {
		step.Axis = p.next().text
		p.next() // '::'
		if !knownAxis(step.Axis) {
			return nil, fmt.Errorf("err:XPST0003: unknown axis %q", step.Axis)
		}
	} else {
		explicitAxis = false
	}
	step.AxisExplicit = explicitAxis

	at := p.pos
	test, err := p.parseNodeTest()
	if err != nil {
		if !explicitAxis && p.pos == at {
			err = fmt.Errorf("expected an expression, got %s", p.found()) // nothing begins here
		}
		return nil, err
	}
	step.Test = test
	p.inStep(step)
	// XPath 3.0 §3.3.5 abbreviated syntax: with no axis, an attribute()/
	// schema-attribute() test selects on the attribute axis and a
	// namespace-node() test on the namespace axis (Axes113: /*/namespace-node()).
	if !explicitAxis {
		switch test.Kind {
		case testAttribute, testSchemaAttr:
			step.Axis = "attribute"
		case testNamespace:
			step.Axis = "namespace"
		}
	}

	for p.cur().kind == tLBracket {
		pred, err := p.parsePredicate()
		if err != nil {
			return nil, err
		}
		step.Preds = append(step.Preds, pred)
	}
	return step, nil
}

func (p *parser) isStarTok() bool {
	return p.cur().kind == tStar || (p.cur().kind == tOp && p.cur().text == "*")
}

func (p *parser) parseNodeTest() (NodeTest, error) {
	switch {
	case p.isStarTok():
		p.next()
		// "*:local" (the lexer marks the ':' of a wildcard; a plain tColon
		// after a '*' separates a map key from its value)
		if p.cur().kind == tStarCol {
			p.next()
			ln, err := p.expect(tName)
			if err != nil {
				return NodeTest{}, err
			}
			return NodeTest{Kind: testName, WildNS: true, Local: ln.text}, nil
		}
		return NodeTest{Kind: testName, AnyName: true}, nil

	case p.cur().kind == tName:
		name := p.cur().text
		// KindTest?
		if isKindTestName(name) && p.peekKind(1) == tLParen {
			return p.parseKindTest()
		}
		p.next()
		// Q{uri}local / Q{uri}*
		if uri, local, ok := parseBracedName(name); ok {
			if local == "*" || p.isStarTok() {
				if local == "" {
					p.next()
				}
				return NodeTest{Kind: testName, URI: uri, Braced: true, AnyName: true}, nil
			}
			return NodeTest{Kind: testName, URI: uri, Braced: true, Local: local}, nil
		}
		// "prefix:*"  (lexed as a name ending in ':' followed by '*')
		if strings.HasSuffix(name, ":") && p.isStarTok() {
			p.next()
			p.usePrefix(name[:len(name)-1])
			return NodeTest{Kind: testName, Prefix: name[:len(name)-1], AnyName: true}, nil
		}
		prefix, local := splitQName(name)
		p.usePrefix(prefix)
		if local == "*" {
			return NodeTest{Kind: testName, Prefix: prefix, AnyName: true}, nil
		}
		return NodeTest{Kind: testName, Prefix: prefix, Local: local}, nil
	}
	return NodeTest{}, fmt.Errorf("expected a node test, got %s", p.found())
}

func isKindTestName(name string) bool {
	switch name {
	case "node", "text", "comment", "processing-instruction", "element",
		"attribute", "document-node", "namespace-node", "schema-element",
		"schema-attribute":
		return true
	}
	return false
}

// parseKindTest parses a KindTest (current token is the kind keyword, next is "(").
func (p *parser) parseKindTest() (NodeTest, error) {
	name := p.next().text
	if _, err := p.expect(tLParen); err != nil {
		return NodeTest{}, err
	}
	nt := NodeTest{}
	switch name {
	case "node":
		nt.Kind = testNode
	case "text":
		nt.Kind = testText
	case "comment":
		nt.Kind = testComment
	case "namespace-node":
		nt.Kind = testNamespace
	case "processing-instruction":
		nt.Kind = testPI
		if p.cur().kind == tLiteral || p.cur().kind == tName {
			isName := p.cur().kind == tName
			nt.PITarget = p.next().text
			// The unquoted form of the target is an NCName — a PI target can
			// never contain a colon (XML Namespaces §6), so a prefixed name
			// here is a syntax error, not a test that simply never matches
			// (error-0340c).
			if isName && strings.Contains(nt.PITarget, ":") {
				return NodeTest{}, fmt.Errorf("err:XPST0003: %q is not a valid processing-instruction target", nt.PITarget)
			}
			// The literal form is normalized first (XPath 3.1 §3.3.2.2).
			if !isName {
				nt.PITarget = strings.Join(xmltree.Fields(nt.PITarget), " ")
				if !xmltree.IsNCName(nt.PITarget) {
					return NodeTest{}, fmt.Errorf("err:XPTY0004: %q is not the name of a processing instruction", nt.PITarget)
				}
			}
		}
	case "element":
		nt.Kind = testElement
		if !p.isRParen() {
			if err := p.parseElemAttrTestBody(&nt); err != nil {
				return NodeTest{}, err
			}
		}
	case "attribute":
		nt.Kind = testAttribute
		if !p.isRParen() {
			if err := p.parseElemAttrTestBody(&nt); err != nil {
				return NodeTest{}, err
			}
		}
	case "schema-element", "schema-attribute":
		// With no schema in scope no element/attribute declaration exists, so
		// a schema-element()/schema-attribute() test names an undeclared
		// component (XPST0008) — K2-NodeTest-8/9, K2-NameTest-37/38. A
		// schema-aware parse instead resolves the declaration and, only when
		// it is genuinely absent from the imported components, raises the
		// same static error.
		if err := p.parseSchemaCompTest(&nt, name); err != nil {
			return NodeTest{}, err
		}
	case "document-node":
		nt.Kind = testDocument
		if !p.isRParen() {
			// A document-node() test's argument may ONLY be element() or
			// schema-element() (XPST0003) — K2-NodeTest-16/17.
			if p.cur().kind != tName || (p.cur().text != "element" && p.cur().text != "schema-element") {
				return NodeTest{}, fmt.Errorf("err:XPST0003: document-node() takes an element test only")
			}
			inner, err := p.parseKindTest()
			if err != nil {
				return NodeTest{}, err
			}
			nt.Inner = &inner
		}
	}
	if _, err := p.expect(tRParen); err != nil {
		return NodeTest{}, err
	}
	return nt, nil
}

func (p *parser) isRParen() bool { return p.cur().kind == tRParen }

// parseElemAttrTestBody parses (NameOrWildcard ("," TypeName "?"?)?). The
// nillable "?" belongs to ElementTest only (XPath 3.1 A.1: AttributeTest ::=
// "attribute" "(" (AttribNameOrWildcard ("," TypeName)?)? ")"): after an
// attribute test's type name it is a syntax error (XPST0003).
func (p *parser) parseElemAttrTestBody(nt *NodeTest) error {
	if p.isStarTok() {
		p.next()
		nt.AnyName = true
	} else if p.cur().kind == tName {
		name := p.next().text
		if uri, local, ok := parseBracedName(name); ok {
			// element(Q{uri}local): the URI is explicit.
			nt.URI, nt.Braced, nt.Local = uri, true, local
		} else {
			prefix, local := splitQName(name)
			nt.Prefix, nt.Local = prefix, local
			p.usePrefix(prefix)
		}
	} else {
		return fmt.Errorf("err:XPST0003: expected a name or \"*\", got %s", p.found())
	}
	if p.cur().kind == tComma {
		p.next()
		if p.cur().kind != tName {
			return fmt.Errorf("err:XPST0003: expected a type name, got %s", p.found())
		} else {
			nt.TypeName = p.next().text
			if isXSDName(nt.TypeName) && !kindTestTypeKnown(localOfEQName(nt.TypeName)) {
				// The type must be one of the in-scope schema types (XPath
				// 3.1 §2.5.5.3, §2.5.5.5).
				return fmt.Errorf("err:XPST0008: there is no type %s", nt.TypeName)
			}
			if err := p.checkSchemaPrefix(nt.TypeName); err != nil {
				return err
			}
			// A user-defined type is resolved to its identity HERE, once —
			// see schema_names.go. A name the lookup does not know (every
			// name at all when no schema is imported) leaves SchemaType nil
			// and is judged by the built-in-only reading in kindTestTypeOK,
			// which answers false for anything it cannot account for.
			if p.schema != nil {
				if st, ok := p.schema.LookupSchemaType(nt.TypeName); ok {
					nt.SchemaType = &st
				}
			}
			if nt.SchemaType == nil && !isXSDName(nt.TypeName) {
				p.useType(nt.TypeName, UseNodeType)
			}
		}
		if p.cur().kind == tQuestion {
			if nt.Kind != testElement {
				return fmt.Errorf("err:XPST0003: an attribute() test takes no nillable \"?\" after its type name")
			}
			p.next()
			nt.Nillable = true
		}
	}
	return nil
}

// kindTestTypeKnown reports whether local names a type of the XML Schema
// namespace: the abstract ones, xs:untyped, the list types and the atomic ones.
func kindTestTypeKnown(local string) bool {
	switch local {
	case "anyType", "anySimpleType", "untyped":
		return true
	}
	if _, ok := xsListItemType(local); ok {
		return true
	}
	_, ok := AtomTypeByName(local)
	return ok
}

// parseSchemaCompTest parses the argument of schema-element(N) /
// schema-attribute(N) and resolves N against the imported schema components.
// The test carries the declaration's EXPANDED name (so prefix resolution is
// settled here, not repeated per node) and its declared type.
func (p *parser) parseSchemaCompTest(nt *NodeTest, name string) error {
	if p.cur().kind != tName {
		return fmt.Errorf("err:XPST0003: %s requires an element/attribute declaration name", name)
	}
	if p.schema == nil {
		return fmt.Errorf("err:XPST0008: %s is not schema-declared", name)
	}
	lexical := p.next().text
	if err := p.checkSchemaPrefix(lexical); err != nil {
		return err
	}
	var (
		decl xmltree.Name
		typ  xmltree.SchemaTypeName
		ok   bool
	)
	if name == "schema-element" {
		nt.Kind = testSchemaElement
		decl, typ, ok = p.schema.LookupSchemaElement(lexical)
	} else {
		nt.Kind = testSchemaAttr
		decl, typ, ok = p.schema.LookupSchemaAttribute(lexical)
	}
	if !ok {
		return fmt.Errorf("err:XPST0008: %s(%s) names no declaration in the imported schema components", name, lexical)
	}
	// Braced records that URI is authoritative even when empty — a no-namespace
	// declaration must not silently pick up the default element namespace.
	nt.URI, nt.Braced, nt.Local = decl.Space, true, decl.Local
	nt.SchemaType = &typ
	return nil
}

// checkSchemaPrefix is XPST0081 for the name of a schema component whose prefix
// has no binding: here where the host's lookup can say so (PrefixLookup), else
// with the other names of the expression. A conventional prefix stands for
// itself.
func (p *parser) checkSchemaPrefix(name string) error {
	if strings.HasPrefix(name, "Q{") {
		return nil
	}
	prefix, _ := splitQName(name)
	if _, known := nsForKnownPrefix(prefix); known {
		return nil
	}
	if l, ok := p.schema.(PrefixLookup); ok && !l.BindsPrefix(prefix) {
		return fmt.Errorf("err:XPST0081: the prefix %q has no namespace binding", prefix)
	}
	p.usePrefix(prefix)
	return nil
}

// parseBracedName splits a Q{uri}local token into (uri, local).
func parseBracedName(s string) (uri, local string, ok bool) {
	if len(s) < 2 || s[0] != 'Q' || s[1] != '{' {
		return "", "", false
	}
	end := indexByteFrom(s, '}', 2)
	if end < 0 {
		return "", "", false
	}
	// The URI in Q{...} has leading/trailing whitespace stripped and
	// internal whitespace collapsed per the BracedURILiteral rules
	// (eqname-020/021: Q{ ...math } pi() resolves to math:pi()).
	return strings.Join(xmltree.Fields(s[2:end]), " "), s[end+1:], true
}

func (p *parser) parsePredicate() (Expr, error) {
	if _, err := p.expect(tLBracket); err != nil {
		return nil, err
	}
	e, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(tRBracket); err != nil {
		return nil, err
	}
	return e, nil
}

// parseFilter := PrimaryExpr (Predicate | Lookup | ArgumentList)*
func (p *parser) parseFilter() (Expr, error) {
	chain := p.chain
	var prim Expr
	if p.cur().kind == tQuestion {
		// UnaryLookup "?key" — operates on the context item (".?key").
		prim = &ContextItemExpr{}
	} else {
		var err error
		prim, err = p.parsePrimary()
		if err != nil {
			return nil, err
		}
	}
	for {
		switch p.cur().kind {
		case tLBracket:
			pred, err := p.parsePredicate()
			if err != nil {
				return nil, err
			}
			if f, ok := prim.(*FilterExpr); ok {
				// $x[a][b]: one filter with both, applied one after the other.
				f.Preds = append(f.Preds, pred)
				continue
			}
			prim = &FilterExpr{Primary: prim, Preds: []Expr{pred}}
		case tQuestion:
			p.next()
			lk := &LookupExpr{Base: prim}
			switch p.cur().kind {
			case tStar:
				p.next()
				lk.Wild = true
			case tName:
				// The key specifier must be an NCName — a Q{uri}local literal is
				// a grammar error, and so is a prefixed QName (Lookup-156/157):
				// the lexer ends the name at its ':', which then stands where
				// no ':' can, or separates a map entry (map{$m?a:1}).
				name := p.cur().text
				if strings.ContainsAny(name, "{}") {
					return nil, fmt.Errorf("err:XPST0003: lookup key must be an NCName, got %q", name)
				}
				lk.Key = &LiteralExpr{Val: p.next().text}
			case tNumber:
				// KeySpecifier admits only an IntegerLiteral — ?1.0 / ?2.2 is
				// a grammar error (Lookup-018, UnaryLookup-018/047).
				if strings.ContainsAny(p.cur().text, ".eE") {
					return nil, fmt.Errorf("err:XPST0003: lookup key must be an integer literal, got %s", p.found())
				}
				f, _ := strconv.ParseFloat(p.next().text, 64)
				lk.Key = &LiteralExpr{Val: f}
			case tLParen:
				p.next()
				// A ParenthesizedExpr key specifier may be empty — "?()" looks
				// up an empty key sequence, yielding () (Lookup-025/046/123/146).
				if p.cur().kind == tRParen {
					p.next()
					lk.Key = &SequenceExpr{}
					if err := p.link(); err != nil {
						return nil, err
					}
					prim = lk
					continue
				}
				e, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				if _, err := p.expect(tRParen); err != nil {
					return nil, err
				}
				lk.Key = e
			default:
				return nil, fmt.Errorf("expected lookup key after '?', got %s", p.found())
			}
			if err := p.link(); err != nil {
				return nil, err
			}
			prim = lk
		case tLParen:
			args, err := p.parseArgList()
			if err != nil {
				return nil, err
			}
			if err := p.link(); err != nil {
				return nil, err
			}
			prim = &DynCall{Base: prim, Args: args}
		default:
			p.chain = chain
			return prim, nil
		}
	}
}

// parseArgList parses a parenthesized, comma-separated ExprSingle list.
func (p *parser) parseArgList() ([]Expr, error) {
	if _, err := p.expect(tLParen); err != nil {
		return nil, err
	}
	var few [4]Expr
	args := few[:0]
	if p.cur().kind != tRParen {
		for {
			// ArgumentPlaceholder "?" (partial application)
			if p.cur().kind == tQuestion && (p.peekKind(1) == tComma || p.peekKind(1) == tRParen) {
				p.next()
				args = append(args, &Placeholder{})
			} else {
				a, err := p.parseExprSingle()
				if err != nil {
					return nil, err
				}
				args = append(args, a)
			}
			if p.cur().kind != tComma {
				break
			}
			p.next()
		}
	}
	if _, err := p.expect(tRParen); err != nil {
		return nil, err
	}
	return p.exprList(args), nil
}

// parseMapConstructor parses: map { key : value (, ...)? }
func (p *parser) parseMapConstructor() (Expr, error) {
	p.next() // 'map'
	if _, err := p.expect(tLBrace); err != nil {
		return nil, err
	}
	m := &MapExpr{}
	if p.cur().kind != tRBrace {
		for {
			k, err := p.parseExprSingle()
			if err != nil {
				return nil, err
			}
			if p.cur().kind != tColon {
				return nil, fmt.Errorf("expected ':' in map entry, got %s", p.found())
			}
			p.next()
			v, err := p.parseExprSingle()
			if err != nil {
				return nil, err
			}
			m.Keys = append(m.Keys, k)
			m.Vals = append(m.Vals, v)
			if p.cur().kind != tComma {
				break
			}
			p.next()
		}
	}
	if _, err := p.expect(tRBrace); err != nil {
		return nil, err
	}
	return m, nil
}

// parseSquareArray parses: [ expr (, expr)? ]
func (p *parser) parseSquareArray() (Expr, error) {
	p.next() // '['
	a := &ArrayExpr{}
	if p.cur().kind != tRBracket {
		for {
			e, err := p.parseExprSingle()
			if err != nil {
				return nil, err
			}
			a.Items = append(a.Items, e)
			if p.cur().kind != tComma {
				break
			}
			p.next()
		}
	}
	if _, err := p.expect(tRBracket); err != nil {
		return nil, err
	}
	return a, nil
}

// parseCurlyArray parses: array { expr } (members are the flattened sequence)
func (p *parser) parseCurlyArray() (Expr, error) {
	p.next() // 'array'
	if _, err := p.expect(tLBrace); err != nil {
		return nil, err
	}
	a := &ArrayExpr{Curly: true}
	if p.cur().kind != tRBrace {
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		a.Items = append(a.Items, e)
	}
	if _, err := p.expect(tRBrace); err != nil {
		return nil, err
	}
	return a, nil
}

// parseInlineFunction parses: function ( $p (, $p)? ) { body }
func (p *parser) parseInlineFunction() (Expr, error) {
	p.next() // 'function'
	if _, err := p.expect(tLParen); err != nil {
		return nil, err
	}
	fn := &InlineFunc{}
	outer := p.boundVars()
	if p.cur().kind != tRParen {
		for {
			if _, err := p.expect(tDollar); err != nil {
				return nil, err
			}
			name, err := p.expect(tName)
			if err != nil {
				return nil, err
			}
			// optional "as type" — capture it for call-time arg checking.
			var pt *SeqType
			if p.isKeyword("as") {
				p.next()
				st, err := p.parseSequenceType()
				if err != nil {
					return nil, err
				}
				pt = st
			}
			prefix, local := splitVarName(name.text)
			// Two parameters may not share an (expanded) name — $a twice, or
			// $Q{}a beside $a (inline-function-12a/15, eqname-913: XQST0039).
			for _, prev := range fn.Params {
				if prev.Local == local && varPrefixKey(prev.Prefix) == varPrefixKey(prefix) {
					return nil, fmt.Errorf("err:XQST0039: duplicate parameter name $%s", local)
				}
			}
			fn.Params = append(fn.Params, VarBind{Prefix: prefix, Local: local})
			p.bind(prefix, local)
			fn.ParamTypes = append(fn.ParamTypes, pt)
			if p.cur().kind != tComma {
				break
			}
			p.next()
		}
	}
	if _, err := p.expect(tRParen); err != nil {
		return nil, err
	}
	// optional "as returnType" — captured for result checking at call time.
	if p.isKeyword("as") {
		p.next()
		rt, err := p.parseSequenceType()
		if err != nil {
			return nil, err
		}
		fn.RetType = rt
	}
	if _, err := p.expect(tLBrace); err != nil {
		return nil, err
	}
	// The body is an EnclosedExpr, whose Expr is optional: an empty body
	// {} (or one holding only a comment) yields the empty sequence
	// (FunctionCall-045/046/047, inline-fn-007).
	if p.cur().kind == tRBrace {
		p.next()
		p.unbind(outer)
		fn.Body = &SequenceExpr{}
		return fn, nil
	}
	deepest, longest := p.deepest, p.longest
	p.deepest, p.longest = p.depth, p.chain
	body, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(tRBrace); err != nil {
		return nil, err
	}
	p.unbind(outer)
	fn.Body, fn.nesting = body, p.nesting()-int32(p.depth+p.chain)
	p.deepest, p.longest = max(p.deepest, deepest), max(p.longest, longest)
	return fn, nil
}

func (p *parser) parsePrimary() (Expr, error) {
	// Map / array / inline-function constructors.
	if p.cur().kind == tName {
		switch p.cur().text {
		case "map":
			if p.peekKind(1) == tLBrace {
				return p.parseMapConstructor()
			}
		case "array":
			if p.peekKind(1) == tLBrace {
				return p.parseCurlyArray()
			}
		case "function":
			if p.peekKind(1) == tLParen {
				return p.parseInlineFunction()
			}
		}
	}
	if p.cur().kind == tLBracket {
		return p.parseSquareArray()
	}

	switch p.cur().kind {
	case tDot:
		p.next()
		return &ContextItemExpr{}, nil
	case tLParen:
		p.next()
		if p.cur().kind == tRParen {
			p.next()
			return &SequenceExpr{}, nil
		}
		e, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(tRParen); err != nil {
			return nil, err
		}
		return e, nil
	case tLiteral:
		return p.newLiteral(p.next().text), nil
	case tNumber:
		return p.newLiteral(numericLiteral(p.next().text)), nil
	case tDollar:
		p.next()
		name, err := p.expect(tName)
		if err != nil {
			return nil, err
		}
		prefix, local := splitVarName(name.text)
		return p.useVar(prefix, local), nil
	case tName:
		name := p.next().text
		// NamedFunctionRef: EQName "#" IntegerLiteral
		if p.cur().kind == tHash {
			p.next()
			arity, err := p.expect(tNumber)
			if err != nil {
				return nil, err
			}
			if strings.ContainsAny(arity.text, ".eE") {
				return nil, fmt.Errorf("err:XPST0003: the arity %s of a function reference is no integer literal", arity.text)
			}
			n, err := strconv.Atoi(arity.text)
			if err != nil {
				// An arity beyond the integer range names no function
				// (fn-function-arity-017: concat#2^128 is FOAR0002).
				return nil, fmt.Errorf("err:FOAR0002: function arity %s is out of range", arity.text)
			}
			if uri, local, ok := parseBracedName(name); ok {
				p.useFunc(bracedName(name), local, n, nil, nil)
				return &NamedFuncRef{URI: uri, Local: local, Arity: n}, nil
			}
			prefix, local := splitQName(name)
			if prefix == "" && reservedFunctionNames[local] {
				return nil, fmt.Errorf("err:XPST0003: %q is a reserved function name", local)
			}
			ref := &NamedFuncRef{Prefix: prefix, Local: local, Arity: n}
			p.useFunc(prefix, local, n, nil, &ref.URI)
			return ref, nil
		}
		args, err := p.parseArgList()
		if err != nil {
			return nil, err
		}
		if uri, local, ok := parseBracedName(name); ok {
			p.useFunc(bracedName(name), local, len(args), nil, nil)
			return p.newCall(bracedPrefixForURI(uri), local, args), nil
		}
		prefix, local := splitQName(name)
		if prefix == "" && reservedFunctionNames[local] {
			return nil, fmt.Errorf("err:XPST0003: %q is a reserved function name", local)
		}
		call := p.newCall(prefix, local, args)
		p.useFunc(prefix, local, len(args), &call.Prefix, nil)
		return call, nil
	}
	return nil, fmt.Errorf("expected an expression, got %s", p.found())
}

// numericLiteral classifies a numeric literal token into a typed atomic.
func numericLiteral(txt string) *Atomic {
	if n, ok := shortDigits(txt); ok {
		return NewInteger(n)
	}
	if strings.ContainsAny(txt, "eE") {
		f, _ := strconv.ParseFloat(txt, 64)
		return NewDouble(f)
	}
	if strings.Contains(txt, ".") {
		if a, ok := NewDecimalFromString(txt); ok {
			return a
		}
		f, _ := strconv.ParseFloat(txt, 64)
		return NewDouble(f)
	}
	z, ok := new(big.Int).SetString(txt, 10)
	if !ok {
		f, _ := strconv.ParseFloat(txt, 64)
		return NewDouble(f)
	}
	return NewIntegerBig(z)
}

// shortDigits is the value of a text of one to eighteen digits.
func shortDigits(txt string) (n int64, ok bool) {
	if len(txt) == 0 || len(txt) > 18 {
		return 0, false
	}
	for i := 0; i < len(txt); i++ {
		d := txt[i] - '0'
		if d > 9 {
			return 0, false
		}
		n = n*10 + int64(d)
	}
	return n, true
}

// startsWithPrimary reports whether the upcoming tokens begin a primary
// expression (filter), as opposed to a location-path step.
func (p *parser) startsWithPrimary() bool {
	switch p.cur().kind {
	case tDollar, tLiteral, tNumber, tLParen, tLBracket, tDot:
		return true
	case tQuestion: // UnaryLookup "?key" == ".?key"
		return true
	case tName:
		// NamedFunctionRef EQName#int.
		if p.peekKind(1) == tHash {
			return true
		}
		// map{…} / array{…|[…]} / function(…){…} constructors.
		switch p.cur().text {
		case "map":
			return p.peekKind(1) == tLBrace
		case "array":
			return p.peekKind(1) == tLBrace
		case "function":
			return p.peekKind(1) == tLParen
		}
		// A function call: Name immediately followed by '(', and the name is
		// not a KindTest.
		if p.peekKind(1) == tLParen {
			if isKindTestName(p.cur().text) {
				return false // KindTest in a step
			}
			return true
		}
		return false
	}
	return false
}

func (p *parser) startsStep() bool {
	switch p.cur().kind {
	case tName, tStar, tAt, tDot, tDotDot:
		return true
	}
	return false
}

func (p *parser) peekKind(n int) tokKind {
	if p.pos+n < len(p.toks) {
		return p.toks[p.pos+n].kind
	}
	return tEOF
}

func splitQName(s string) (prefix, local string) {
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return "", s
}

// splitVarName splits a variable name token. A braced EQName $Q{uri}local is
// carried as the pseudo-prefix "Q{uri}" (URI whitespace already collapsed by
// parseBracedName) so that varKey binds it by expanded name — $Q{ urn:x }v and
// $Q{urn:x}v are the same variable. $Q{}v is $v (eqname-024/025/032/033): the names
// of variables have no default namespace.
func splitVarName(s string) (prefix, local string) {
	if uri, l, ok := parseBracedName(s); ok {
		if uri == "" {
			return "", l
		}
		return "Q{" + uri + "}", l
	}
	return splitQName(s)
}

// reservedFunctionNames cannot be used as an unprefixed function
// name (XPath 3.1 A.1, reserved-function-names: a rule of the grammar, XPST0003).
var reservedFunctionNames = map[string]bool{
	"array": true, "attribute": true, "comment": true, "document-node": true,
	"element": true, "empty-sequence": true, "function": true, "if": true,
	"item": true, "map": true, "namespace-node": true, "node": true,
	"processing-instruction": true, "schema-attribute": true,
	"schema-element": true, "switch": true, "text": true, "typeswitch": true,
}

// bracedPrefixForURI maps a Q{uri}local function namespace to the prefix token
// dispatchFunc keys on (fn/math/map/array/xs); unknown URIs pass through. Q{}name is in
// no namespace, where the only functions are the constructors of imported types.
func bracedPrefixForURI(uri string) string {
	if uri == "" {
		return "Q{}"
	}
	if tok, ok := dispatchTokenForNS(uri); ok {
		return tok
	}
	return uri
}

// knownAxis reports whether name is one of the 13 XPath axes (an unknown or
// misspelled axis is a static error — K2-Axes-29 preceding-or-ancestor,
// K2-Axes-77 preceeding).
func knownAxis(name string) bool {
	switch name {
	case "child", "descendant", "attribute", "self", "descendant-or-self",
		"following-sibling", "following", "namespace", "parent", "ancestor",
		"preceding-sibling", "preceding", "ancestor-or-self":
		return true
	}
	return false
}
