package xpath

import (
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

type tokKind int

const (
	tEOF tokKind = iota
	tLParen
	tRParen
	tLBracket
	tRBracket
	tDot        // .
	tDotDot     // ..
	tAt         // @
	tComma      // ,
	tColonCol   // ::
	tSlash      // /
	tSlashSlash // //
	tPipe       // |
	tPlus
	tMinus
	tEq
	tNeq
	tLt
	tLe
	tGt
	tGe
	tStar // * (multiply or wildcard)
	tDollar
	tNumber
	tLiteral  // quoted string
	tName     // NCName or QName
	tOp       // and/or/div/mod/to/idiv (operator keyword)
	tQuestion // ?
	tLBrace   // {
	tRBrace   // }
	tAssign   // :=
	tColon    // : (map entry separator)
	tConcat   // ||
	tBang     // !
	tArrow    // =>
	tNodegt   // >> (node after)
	tNodelt   // << (node before)
	tHash     // #
	tStarCol  // the ':' of a "*:local" wildcard, directly after its '*'
)

type token struct {
	kind tokKind
	text string
}

type lexer struct {
	src    string
	pos    int
	tokens []token
}

// tokPool holds the token slices of finished parses. A parse keeps none of
// its tokens — the tree it builds holds substrings of the source — so the
// slice (grown once to the longest expression seen, up to maxPooledTokens)
// serves the next parse instead of being grown from one token again: that
// growth was a sixth of the allocations of compiling a large stylesheet.
var tokPool = sync.Pool{New: func() any {
	s := make([]token, 0, tokBufLen)
	return &s
}}

const (
	tokBufLen       = 32   // a new pooled slice's capacity (the DocBook stylesheets average five tokens)
	maxPooledTokens = 4096 // a slice grown past this is not kept
)

// releaseTokens gives a lexed token slice back to the pool. Nothing may read
// the tokens afterwards.
func releaseTokens(tp *[]token) {
	if cap(*tp) <= maxPooledTokens {
		tokPool.Put(tp)
	}
}

// lex tokenizes an XPath expression applying the special disambiguation rules
// for '*' and the operator names (and, or, div, mod) and function names.
// The tokens are in a slice from tokPool, which the caller returns with
// releaseTokens once the parse is done (on an error it is returned here).
func lex(src string) (*[]token, error) {
	tp := tokPool.Get().(*[]token)
	l := &lexer{src: src, tokens: (*tp)[:0]}
	err := l.run()
	*tp = l.tokens
	if err != nil {
		releaseTokens(tp)
		return nil, err
	}
	return tp, nil
}

// run lexes l.src into l.tokens, ending with tEOF. The dispatch is a
// switch on the byte (a jump table), not a chain of comparisons: a name,
// the most common token, used to be the last case tried.
func (l *lexer) run() error {
	for {
		l.skipSpace()
		if l.pos >= len(l.src) {
			l.tokens = append(l.tokens, token{kind: tEOF})
			return nil
		}
		c := l.src[l.pos]
		switch c {
		case '(':
			if l.peek(1) == ':' {
				if err := l.skipComment(); err != nil {
					return err
				}
			} else {
				l.emit(tLParen, "(")
			}
		case ')':
			l.emit(tRParen, ")")
		case '[':
			l.emit(tLBracket, "[")
		case ']':
			l.emit(tRBracket, "]")
		case '@':
			l.emit(tAt, "@")
		case ',':
			l.emit(tComma, ",")
		case '|':
			if l.peek(1) == '|' {
				l.pos += 2
				l.push(tConcat, "||")
			} else {
				l.emit(tPipe, "|")
			}
		case '+':
			l.emit(tPlus, "+")
		case '-':
			l.emit(tMinus, "-")
		case '=':
			if l.peek(1) == '>' {
				l.pos += 2
				l.push(tArrow, "=>")
			} else {
				l.emit(tEq, "=")
			}
		case '$':
			l.emit(tDollar, "$")
		case '?':
			l.emit(tQuestion, "?")
		case '#':
			l.emit(tHash, "#")
		case '{':
			l.emit(tLBrace, "{")
		case '}':
			l.emit(tRBrace, "}")
		case '!':
			if l.peek(1) == '=' {
				l.pos += 2
				l.push(tNeq, "!=")
			} else {
				l.emit(tBang, "!")
			}
		case '<':
			if l.peek(1) == '=' {
				l.pos += 2
				l.push(tLe, "<=")
			} else if l.peek(1) == '<' {
				l.pos += 2
				l.push(tNodelt, "<<")
			} else {
				l.emit(tLt, "<")
			}
		case '>':
			if l.peek(1) == '=' {
				l.pos += 2
				l.push(tGe, ">=")
			} else if l.peek(1) == '>' {
				l.pos += 2
				l.push(tNodegt, ">>")
			} else {
				l.emit(tGt, ">")
			}
		case '/':
			if l.peek(1) == '/' {
				l.pos += 2
				l.push(tSlashSlash, "//")
			} else {
				l.emit(tSlash, "/")
			}
		case ':':
			if l.peek(1) == ':' {
				l.pos += 2
				l.push(tColonCol, "::")
			} else if l.peek(1) == '=' {
				l.pos += 2
				l.push(tAssign, ":=")
			} else {
				l.emit(tColon, ":")
			}
		case '.':
			if l.peek(1) == '.' {
				l.pos += 2
				l.push(tDotDot, "..")
			} else if isDigit(l.peek(1)) {
				if err := l.number(); err != nil {
					return err
				}
			} else {
				l.emit(tDot, ".")
			}
		case '*':
			l.emitStarOrName()
		case '\'', '"':
			if err := l.literal(c); err != nil {
				return err
			}
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			if err := l.number(); err != nil {
				return err
			}
		default:
			if c == 'Q' && l.peek(1) == '{' {
				if err := l.bracedName(); err != nil {
					return err
				}
				continue
			}
			// A name token must begin with an XML NameStartChar. Anything
			// else — including a non-ASCII character the Name production
			// excludes, such as U+00B5 MICRO SIGN — is a syntax error rather
			// than the start of a QName (error-XPST0003o). An ASCII byte is
			// its own rune: no decoding.
			if c < utf8.RuneSelf {
				if !isNameStart(rune(c)) {
					return fmt.Errorf("err:XPST0003: unexpected character %q", string(rune(c)))
				}
			} else if r, _ := utf8.DecodeRuneInString(l.src[l.pos:]); !isNameStart(r) {
				return fmt.Errorf("err:XPST0003: unexpected character %q", string(r))
			}
			l.name()
		}
	}
}

func (l *lexer) emit(k tokKind, s string) {
	l.pos += len(s)
	l.push(k, s)
}

func (l *lexer) push(k tokKind, s string) {
	l.tokens = append(l.tokens, token{kind: k, text: s})
}

func (l *lexer) peek(n int) byte {
	if l.pos+n < len(l.src) {
		return l.src[l.pos+n]
	}
	return 0
}

func (l *lexer) skipSpace() {
	for l.pos < len(l.src) {
		switch l.src[l.pos] {
		case ' ', '\t', '\n', '\r':
			l.pos++
		default:
			return
		}
	}
}

// skipComment consumes a nestable XPath comment (: … :) starting at l.pos.
func (l *lexer) skipComment() error {
	depth := 0
	for l.pos < len(l.src) {
		if l.pos+1 < len(l.src) && l.src[l.pos] == '(' && l.src[l.pos+1] == ':' {
			depth++
			l.pos += 2
			continue
		}
		if l.pos+1 < len(l.src) && l.src[l.pos] == ':' && l.src[l.pos+1] == ')' {
			depth--
			l.pos += 2
			if depth == 0 {
				return nil
			}
			continue
		}
		l.pos++
	}
	return fmt.Errorf("unterminated comment")
}

// bracedName reads a URIQualifiedName Q{uri}local as a single tName token.
func (l *lexer) bracedName() error {
	start := l.pos
	l.pos += 2 // consume "Q{"
	for l.pos < len(l.src) && l.src[l.pos] != '}' {
		if l.src[l.pos] == '{' {
			return fmt.Errorf("a namespace URI in braces cannot contain \"{\"")
		}
		l.pos++
	}
	if l.pos == len(l.src) {
		return fmt.Errorf("a namespace URI in braces lacks its \"}\"")
	}
	l.pos++ // consume '}'
	// An NCName or a "*" follows directly (ws: explicit).
	if r, _ := utf8.DecodeRuneInString(l.src[l.pos:]); l.pos == len(l.src) || r != '*' && (r == ':' || !isNameStart(r)) {
		return fmt.Errorf("err:XPST0003: no local name after %q", l.src[start:l.pos])
	}
	for l.pos < len(l.src) {
		r, sz := utf8.DecodeRuneInString(l.src[l.pos:])
		// The local part is an NCName: a ':' after it is not part of it
		// (map{Q{u}a:1}).
		if r != ':' && isNameChar(r) {
			l.pos += sz
		} else {
			break
		}
	}
	name := l.src[start:l.pos]
	// The URI is white space normalized (XPath 3.1 §2.1).
	if end := strings.IndexByte(name, '}'); strings.ContainsAny(name[:end], " \t\r\n") {
		name = "Q{" + strings.Join(xmltree.Fields(name[2:end]), " ") + name[end:]
	}
	l.push(tName, name)
	return nil
}

func (l *lexer) literal(quote byte) error {
	// A doubled delimiter inside the literal stands for one literal quote
	// character ("abc""def" is abc"def — XPath A.1 EscapeQuot/EscapeApos;
	// serialize-json-120).
	pos := l.pos + 1
	var text strings.Builder
	for {
		end := strings.IndexByte(l.src[pos:], quote)
		if end < 0 {
			return fmt.Errorf("unterminated string literal")
		}
		text.WriteString(l.src[pos : pos+end])
		pos += end + 1
		if pos < len(l.src) && l.src[pos] == quote {
			text.WriteByte(quote)
			pos++
			continue
		}
		break
	}
	l.pos = pos
	l.push(tLiteral, text.String())
	return nil
}

// number reads a numeric literal. The literal must be delimited: a NameStartChar
// or '.' glued to it ("10div 3", "1.2.3") is XPST0003, not "10 div 3" (XPath
// A.2.2 terminal delimitation — K-NumericDivide-37, K-NumericMod-22).
func (l *lexer) number() error {
	start := l.pos
	for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
		l.pos++
	}
	if l.pos < len(l.src) && l.src[l.pos] == '.' {
		l.pos++
		for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
			l.pos++
		}
	}
	if l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		l.pos++
		if l.pos < len(l.src) && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.pos++
		}
		if l.pos == len(l.src) || !isDigit(l.src[l.pos]) {
			return fmt.Errorf("err:XPST0003: the exponent of %q has no digits", l.src[start:l.pos])
		}
		for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
			l.pos++
		}
	}
	if l.pos < len(l.src) {
		r, _ := utf8.DecodeRuneInString(l.src[l.pos:])
		// ':' IS a delimiter after a numeric literal — it is the map
		// constructor's key separator (map{1: 'x'} — maps-014). Every other
		// NameStartChar (and '.') would continue the token and is therefore
		// the missing-delimiter error.
		if r != ':' && (r == '.' || isNameStart(r)) {
			return fmt.Errorf("err:XPST0003: numeric literal %q must be followed by a delimiter", l.src[start:l.pos])
		}
	}
	l.push(tNumber, l.src[start:l.pos])
	return nil
}

// emitStarOrName decides whether '*' is the multiply operator or a wildcard
// name test, per the XPath disambiguation rule.
//
// The ':' of a "*:local" wildcard is told apart here from the one that
// separates a map key from its value: Wildcard is "ws: explicit" and the
// longest match, so a ':' and an NCName that follow directly belong to the '*'
// (map{*:b:c} is key *:b, map{* :b} is key *) wherever a wildcard can stand.
func (l *lexer) emitStarOrName() {
	wild := l.wildcardMayStart()
	if l.precededByOperand() {
		l.emit(tOp, "*") // multiply
	} else {
		l.emit(tStar, "*") // wildcard
	}
	if wild && l.peek(0) == ':' && l.ncNameStartsAt(l.pos+1) {
		l.emit(tStarCol, ":")
	}
}

// wildcardMayStart reports whether a '*' at the current position can begin a
// "*:local" wildcard. It cannot after an operand (a multiplication, or the
// occurrence indicator of map{$x instance of xs:integer*:1}), as the end of
// "prefix:*", or as a lookup's key specifier, which is a bare "*". The
// keywords an expression follows are plain name tokens to the lexer.
func (l *lexer) wildcardMayStart() bool {
	if len(l.tokens) == 0 {
		return true
	}
	last := l.tokens[len(l.tokens)-1]
	switch last.kind {
	case tQuestion:
		return false
	case tName:
		switch last.text {
		case "return", "then", "else", "in", "satisfies":
			return true
		}
		return false
	}
	return !l.precededByOperand()
}

// ncNameStartsAt reports whether an NCName starts at offset i of the source.
func (l *lexer) ncNameStartsAt(i int) bool {
	if i >= len(l.src) || l.src[i] == ':' {
		return false
	}
	r, _ := utf8.DecodeRuneInString(l.src[i:])
	return isNameStart(r)
}

// name reads an NCName, a QName, or the "prefix:" of a "prefix:*" wildcard
// (its '*' is the next token), then settles whether it is an operator keyword.
func (l *lexer) name() {
	start := l.pos
	colon := false // the name has its one ':'
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c < utf8.RuneSelf {
			// An ASCII byte is its own rune: nameByteASCII is isNameChar's
			// answer for it (TestNameByteASCIIMatchesIsNameChar), so this
			// is the loop below without the decoding.
			if c == ':' {
				if colon || !l.colonJoinsName() {
					break
				}
				colon = true
				l.pos++
				if l.src[l.pos] == '*' {
					break
				}
				continue
			}
			if nameByteASCII[c] {
				l.pos++
				continue
			}
			break
		}
		r, sz := utf8.DecodeRuneInString(l.src[l.pos:])
		if isNameChar(r) {
			l.pos += sz
			continue
		}
		break
	}
	text := l.src[start:l.pos]
	// Operator-name disambiguation: and/or/div/mod are operators only when an
	// operand precedes them.
	if isKeywordOp(text) && l.precededByOperand() {
		l.push(tOp, text)
		return
	}
	l.push(tName, text)
}

// colonJoinsName reports whether the ':' at l.pos, the first after an NCName,
// belongs to the name: the longest match consistent with the grammar (XPath
// 3.1 A.2) takes it only when an NCName follows directly (QName) or a '*'
// does ("prefix:*"; not in a variable name, which is an EQName). Any other
// ':' is a token of its own: an axis' "::", a binding's ":=", or the separator
// of a map entry (map{$q:1}, map{$q:$r}). Where the grammar has an NCName — a
// lookup's key specifier, the local part of "*:local" — no ':' joins it.
func (l *lexer) colonJoinsName() bool {
	last := tEOF
	if len(l.tokens) > 0 {
		last = l.tokens[len(l.tokens)-1].kind
	}
	if last == tQuestion || last == tStarCol {
		return false
	}
	if l.peek(1) == '*' {
		return last != tDollar
	}
	return l.ncNameStartsAt(l.pos + 1)
}

// precededByOperand reports whether the previous token allows the next '*' or
// name keyword to be treated as a binary operator.
func (l *lexer) precededByOperand() bool {
	if len(l.tokens) == 0 {
		return false
	}
	last := l.tokens[len(l.tokens)-1]
	if last.kind == tName && last.text != "" && (last.text[len(last.text)-1] == ':' || last.text[len(last.text)-1] == '}') {
		// An incomplete QName ("xsl:", "Q{uri}") is the PREFIX of a wildcard, so
		// the '*' that follows is a wildcard name test, not multiplication
		// (catalog-012: "self::xsl:* except self::xsl:output").
		return false
	}
	switch last.kind {
	case tLParen, tLBracket, tComma, tColonCol, tSlash, tSlashSlash, tAt, tDollar,
		tPipe, tPlus, tMinus, tEq, tNeq, tLt, tLe, tGt, tGe, tOp,
		tQuestion, tLBrace, tAssign, tConcat, tBang, tArrow, tColon, tStarCol, tHash:
		return false
	default:
		// Note: tStar is intentionally treated as an operand (it is only ever
		// emitted for a wildcard name test), so a following keyword/'*' is an
		// operator.
		return true
	}
}

// isKeywordOp reports whether a name is an infix/operator keyword (only treated
// as an operator when an operand precedes it).
func isKeywordOp(text string) bool {
	switch text {
	case "and", "or", "div", "mod", "to", "idiv",
		"eq", "ne", "lt", "le", "gt", "ge", "is",
		"union", "intersect", "except",
		"instance", "treat", "castable", "cast":
		return true
	}
	return false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isNameStart / isNameChar implement the XML NameStartChar / NameChar
// productions exactly (xmltree's tables, the same ones the XSD \i / \c regex
// escapes use). unicode.IsLetter would be WRONG here: it admits characters the
// XML Name production deliberately excludes — U+00B5 MICRO SIGN, for
// instance, is an Ll letter but not a NameStartChar, so an expression naming
// it is a syntax error (error-XPST0003o).
func isNameStart(r rune) bool { return xmltree.IsNameStartChar(r) }

func isNameChar(r rune) bool { return xmltree.IsNameChar(r) }

// nameByteASCII is isNameChar's answer for every ASCII byte (':' included —
// name() decides the colon itself first), built from the function so the two
// cannot disagree; the lexer's name scan reads it instead of decoding a rune.
var nameByteASCII = func() (t [utf8.RuneSelf]bool) {
	for c := range t {
		t[c] = isNameChar(rune(c))
	}
	return
}()
