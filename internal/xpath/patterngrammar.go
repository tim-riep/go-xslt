package xpath

import (
	"fmt"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The text and the grammar of a pattern (XSLT 3.0 §5.5.2). A pattern is parsed
// as an XPath expression, which allows more: what is none of the forms of the
// production Pattern30 is found here (XTSE0340).

// skipOpaque returns the place behind a string literal, a comment or the
// braces of a Q{uri} that begins at s[i], i if none does. What is in it says
// nothing about the pattern's structure.
func skipOpaque(s string, i int) int {
	switch s[i] {
	case '"', '\'':
		if j := strings.IndexByte(s[i+1:], s[i]); j >= 0 {
			return i + j + 2 // (a doubled quote begins the next literal)
		}
		return len(s)
	case '(':
		if !strings.HasPrefix(s[i:], "(:") {
			return i
		}
		depth := 0
		for ; i < len(s); i++ {
			if strings.HasPrefix(s[i:], "(:") {
				depth, i = depth+1, i+1
			} else if strings.HasPrefix(s[i:], ":)") {
				if depth, i = depth-1, i+1; depth == 0 {
					return i + 1
				}
			}
		}
		return len(s)
	case 'Q':
		if strings.HasPrefix(s[i:], "Q{") {
			if j := strings.IndexByte(s[i:], '}'); j >= 0 {
				return i + j + 1
			}
		}
	}
	return i
}

// holdsUnion says whether the letters "union" stand in s.
func holdsUnion(s string) bool {
	for {
		i := strings.IndexByte(s, 'u')
		if i < 0 || len(s) < i+5 {
			return false
		}
		if s[i:i+5] == "union" {
			return true
		}
		s = s[i+1:]
	}
}

// appendTopLevelUnion splits s at each "|" and each operator "union" outside
// brackets and parentheses.
func appendTopLevelUnion(parts []string, s string) []string {
	words := holdsUnion(s) // else only "|" is looked for
	if !words && strings.IndexByte(s, '|') < 0 {
		return append(parts, xmltree.TrimSpace(s))
	}
	depth, start := 0, 0
	operand := false // an operand ends here: a name that comes next is an operator
	for i := 0; i < len(s); {
		b := s[i]
		if b == '"' || b == '\'' || b == '(' || b == 'Q' {
			if j := skipOpaque(s, i); j > i {
				if b != '(' {
					operand = true
				}
				i = j
				continue
			}
		}
		if b >= 0x80 || nameByteASCII[b] {
			j := i + 1
			if !words {
				for j < len(s) && (s[j] >= 0x80 || nameByteASCII[s[j]]) {
					j++
				}
				i = j
				continue
			}
			for j < len(s) && (s[j] >= 0x80 || nameByteASCII[s[j]] || s[j] == ':' && j+1 < len(s) && s[j+1] != ':' && s[j-1] != ':') {
				j++
			}
			if word := s[i:j]; operand && depth == 0 && word == "union" {
				parts = append(parts, xmltree.TrimSpace(s[start:i]))
				start, operand = j, false
			} else {
				operand = !operand || word != "union" && word != "intersect" && word != "except"
			}
			i = j
			continue
		}
		switch b {
		case '[', '(':
			depth++
			operand = false
		case ']', ')':
			depth--
			operand = true
		case '*':
			operand = true
		case '|':
			if depth == 0 {
				parts = append(parts, xmltree.TrimSpace(s[start:i]))
				start = i + 1
			}
			operand = false
		case ' ', '\t', '\n', '\r':
		default: // "/", "::", "@", "$"
			operand = false
		}
		i++
	}
	return append(parts, xmltree.TrimSpace(s[start:]))
}

// stripOuterParens removes one layer of parentheses wrapping the WHOLE
// expression. "(:" starts an XPath comment, never a parenthesized expression,
// so it is left alone.
func stripOuterParens(s string) (string, bool) {
	t := xmltree.TrimSpace(s)
	if len(t) < 3 || t[0] != '(' || t[len(t)-1] != ')' || t[1] == ':' {
		return s, false
	}
	depth := 0
	for i := 0; i < len(t); {
		if j := skipOpaque(t, i); j > i {
			i = j
			continue
		}
		switch t[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i != len(t)-1 {
				return s, false // the opening paren closes early
			}
		}
		i++
	}
	if depth != 0 {
		return s, false
	}
	return xmltree.TrimSpace(t[1 : len(t)-1]), true
}

// patternGrammar reads the tokens of a pattern that is an expression of XPath
// already (what is within predicates and kind tests is not looked at).
type patternGrammar struct {
	toks []token
	pos  int
}

// checkPatternGrammar refuses an alternative that is no UnionExprP and no
// PredicatePattern.
func checkPatternGrammar(toks []token) error {
	g := &patternGrammar{toks: toks}
	if g.take(tDot) {
		g.predicates()
	} else if err := g.union(); err != nil {
		return err
	}
	if g.kind(0) != tEOF {
		return g.unexpected()
	}
	return nil
}

func (g *patternGrammar) kind(n int) tokKind {
	if g.pos+n < len(g.toks) {
		return g.toks[g.pos+n].kind
	}
	return tEOF
}

func (g *patternGrammar) take(k tokKind) bool {
	if g.kind(0) != k {
		return false
	}
	g.pos++
	return true
}

func (g *patternGrammar) operator(a, b string) bool {
	if g.kind(0) != tOp || g.toks[g.pos].text != a && g.toks[g.pos].text != b {
		return false
	}
	g.pos++
	return true
}

func (g *patternGrammar) unexpected() error {
	if g.kind(0) == tEOF {
		return fmt.Errorf("err:XTSE0340: the pattern ends too early")
	}
	return fmt.Errorf("err:XTSE0340: %q must not stand here in a pattern", g.toks[g.pos].text)
}

func (g *patternGrammar) union() error {
	for {
		for {
			if err := g.path(); err != nil {
				return err
			}
			if !g.operator("intersect", "except") {
				break
			}
		}
		if !g.take(tPipe) && !g.operator("union", "union") {
			return nil
		}
	}
}

// path reads a PathExprP.
func (g *patternGrammar) path() error {
	switch {
	case g.take(tDollar):
		if g.kind(0) != tName {
			return g.unexpected()
		}
		g.pos++
	case g.kind(0) == tName && g.kind(1) == tLParen && !isKindTestName(g.toks[g.pos].text):
		if err := g.call(); err != nil {
			return err
		}
	case g.take(tSlash):
		switch g.kind(0) {
		case tName, tStar, tAt, tLParen, tOp:
			return g.steps()
		}
		return nil // "/"
	default:
		g.take(tSlashSlash)
		return g.steps()
	}
	g.predicates()
	if g.take(tSlash) || g.take(tSlashSlash) {
		return g.steps()
	}
	return nil
}

// call reads a FunctionCallP, whose arguments are literals and variables.
func (g *patternGrammar) call() error {
	name := g.toks[g.pos].text
	local := localOfEQName(name)
	switch strings.TrimSuffix(name, local) {
	case "", "fn:", "Q{" + nsFn + "}":
	default:
		local = ""
	}
	switch local {
	case "doc", "id", "element-with-id", "key", "root":
	default:
		return fmt.Errorf("err:XTSE0340: the function %s must not be called at the start of a pattern", name)
	}
	g.pos += 2
	if g.take(tRParen) {
		return nil
	}
	if local == "root" {
		return fmt.Errorf("err:XTSE0340: root() takes no argument in a pattern")
	}
	for {
		if g.take(tDollar) {
			if g.kind(0) != tName {
				return g.unexpected()
			}
			g.pos++
		} else if !g.take(tLiteral) && !g.take(tNumber) {
			return fmt.Errorf("err:XTSE0340: an argument of %s() in a pattern must be a literal or a variable", name)
		}
		if g.take(tRParen) {
			return nil
		}
		if !g.take(tComma) {
			return g.unexpected()
		}
	}
}

// steps reads a RelativePathExprP.
func (g *patternGrammar) steps() error {
	for {
		if g.take(tLParen) {
			if err := g.union(); err != nil {
				return err
			}
			if !g.take(tRParen) {
				return g.unexpected()
			}
		} else if err := g.axisStep(); err != nil {
			return err
		}
		g.predicates()
		if !g.take(tSlash) && !g.take(tSlashSlash) {
			return nil
		}
	}
}

func (g *patternGrammar) axisStep() error {
	if !g.take(tAt) && g.kind(1) == tColonCol {
		if axis := g.toks[g.pos].text; !patternStepAxes[axis] {
			return fmt.Errorf("err:XTSE0340: axis %q is not a valid pattern step axis", axis)
		}
		g.pos += 2
	}
	if g.take(tStar) {
		if g.take(tStarCol) {
			g.pos++
		}
		return nil
	}
	if g.kind(0) != tName && g.kind(0) != tOp { // (an operator's name where an operand begins)
		return g.unexpected()
	}
	name := g.toks[g.pos].text
	g.pos++
	if (strings.HasSuffix(name, ":") || strings.HasSuffix(name, "}")) && g.take(tStar) {
		return nil
	}
	if g.kind(0) == tLParen {
		if !isKindTestName(name) {
			return fmt.Errorf("err:XTSE0340: a function call (%s) can only be the first step of a pattern", name)
		}
		g.group()
	}
	return nil
}

func (g *patternGrammar) predicates() {
	for g.kind(0) == tLBracket {
		g.group()
	}
}

// group skips what is in the brackets that open here.
func (g *patternGrammar) group() {
	for depth := 0; g.kind(0) != tEOF; {
		switch g.kind(0) {
		case tLParen, tLBracket, tLBrace:
			depth++
		case tRParen, tRBracket, tRBrace:
			depth--
		}
		if g.pos++; depth == 0 {
			return
		}
	}
}
