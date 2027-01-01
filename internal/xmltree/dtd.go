package xmltree

import (
	"encoding/xml"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// This file reads a document type declaration (XML 1.0 §2.8, §3.2 to §3.4,
// §4.2 to §4.7): the internal subset, the external one and the external
// parameter entities, where the file guard lets them be read. dtdReader is the
// ONE reader of declarations; what it finds is a dtd, which the parsers ask.
//
// Whatever does not follow the grammar is an error, wherever it stands. What
// only a validating processor must report (a "validity constraint") is not.

// A dtd is what a document type declaration says.
type dtd struct {
	end      int // the offset behind the declaration in the source
	entities map[string]*entity
	attlists map[string]*attlist // by the element's name as written
	// elemOnly holds the elements declared with element content: a children
	// content model, so neither EMPTY nor ANY nor mixed.
	elemOnly map[string]bool
	unparsed map[string]UnparsedEntity

	external bool   // declares or refers to something outside the document
	xhtml    bool   // has the character entities of XHTML (see lookup)
	unread   string // the external subset, if it was not read
	baseDir  string
	repair   *strings.Replacer // see parseRepairing
	budget   *expansion
	// What expand found: the texts of the entities that are character data
	// alone, in content and in attribute values, the entities whose text was
	// put into the source, and the external ones among them and in them.
	content, attrs map[string]string
	spliced        []splice
	spans          []entitySpan
	known          map[string]string // see values
}

// An attlist holds the declared attributes of an element, in the order of their
// declarations.
type attlist struct {
	atts   []attDecl
	byName map[string]int
	extra  bool // an attribute has a default
}

type attDecl struct {
	raw        string // the name as written
	name       xml.Name
	idKind     uint8 // IDKindID, …, or 0
	tokenized  bool  // not CDATA: its value is collapsed (§3.3.3)
	hasDefault bool
	value      string
}

// An expansion bounds what the entities of one document may grow to, together:
// expansionLimit of the text read.
type expansion struct {
	read, used int
}

func (x *expansion) limit() int { return expansionLimit(x.read) }

// add charges n bytes, and a few for the reference itself, since an entity may
// be empty. It is asked BEFORE anything is built.
func (x *expansion) add(n int) error {
	if x.used += n + 16; x.used > x.limit() || x.used < 0 {
		return errEntityExpansion(x.limit())
	}
	return nil
}

// A dtdInput is a text declarations are read from: the document, the external
// subset or the replacement text of a parameter entity.
type dtdInput struct {
	text string
	pos  int
	what string  // for messages: "" for the document
	dir  string  // what the system identifiers written here are relative to
	pe   *entity // the parameter entity whose text this is
	file bool    // text as it was in a file: line ends are to be normalized
	// between: the reference stood between declarations, so that the text
	// must hold whole declarations (WFC: PE Between Declarations).
	between bool
}

type dtdReader struct {
	*dtd
	in      []dtdInput
	params  map[string]*entity
	files   *fsaccess.Guard
	xml11   bool
	include int    // open INCLUDE sections
	public  string // the public identifier of the external subset
	bad     int    // how far entityValue or attrValue came in the literal
}

// doctypeAt returns the offset of src's document type declaration, -1 if there
// is none where one may stand (§2.8): behind the XML declaration, comments and
// processing instructions only.
func doctypeAt(src string) int {
	if indexDoctype(src) < 0 { // the common case, without a look at the markup
		return -1
	}
	for i := skipSpace(src, 0); ; i = skipSpace(src, i) {
		end := ""
		switch rest := src[i:]; {
		case strings.HasPrefix(rest, "<!DOCTYPE"):
			return i
		case strings.HasPrefix(rest, "<!--"):
			i, end = i+len("<!--"), "-->"
		case strings.HasPrefix(rest, "<?"):
			i, end = i+len("<?"), "?>"
		default:
			return -1
		}
		n := strings.Index(src[i:], end)
		if n < 0 {
			return -1
		}
		i += n + len(end)
	}
}

// readDTD reads the document type declaration at offset at of src. Nothing
// outside src is read if baseDir is empty, except what a catalog names.
func readDTD(src string, at int, baseDir string, files *fsaccess.Guard, repair *strings.Replacer) (*dtd, error) {
	r := &dtdReader{
		dtd: &dtd{
			entities: map[string]*entity{}, attlists: map[string]*attlist{},
			elemOnly: map[string]bool{}, unparsed: map[string]UnparsedEntity{},
			budget: &expansion{read: len(src)}, baseDir: baseDir, repair: repair,
		},
		params: map[string]*entity{}, files: files, xml11: declaresXML11(src),
	}
	r.in = append(r.in, dtdInput{text: src, pos: at + len("<!DOCTYPE"), dir: baseDir, file: true})
	sys, err := r.document()
	if err == nil {
		r.end, r.in[0].pos = r.in[0].pos, at
		err = r.externalSubset(sys)
	}
	if err != nil {
		return nil, r.place(err)
	}
	return r.dtd, nil
}

// place gives err the position in the document that was reached: of a text that
// came from elsewhere, where the reference to it stands.
func (r *dtdReader) place(err error) error {
	e, ok := err.(*ParseError)
	if !ok || e.Line != 0 {
		return err
	}
	doc := r.in[0]
	e.Line, e.Col = lineColAt(doc.text, doc.pos)
	if in := r.top(); in.what != "" {
		line, col := lineColAt(in.text, in.pos)
		e.Msg += fmt.Sprintf(" (%s, line %d, column %d)", in.what, line, col)
	}
	return e
}

func bad(format string, args ...any) error { return &ParseError{Msg: fmt.Sprintf(format, args...)} }

func (r *dtdReader) top() *dtdInput { return &r.in[len(r.in)-1] }

// inDocument says that the text read is the document's own.
func (r *dtdReader) inDocument() bool { return len(r.in) == 1 && r.in[0].what == "" }

// at is the byte that comes next, 0 at the end of the text.
func (r *dtdReader) at() byte {
	if in := r.top(); in.pos < len(in.text) {
		return in.text[in.pos]
	}
	return 0
}

// take reads s if it comes next.
func (r *dtdReader) take(s string) bool {
	in := r.top()
	if strings.HasPrefix(in.text[in.pos:], s) {
		in.pos += len(s)
		return true
	}
	return false
}

// space skips white space within a declaration, parameter entities being
// replaced by their text with a space on either side (§4.4.8). It says whether
// there was any.
func (r *dtdReader) space() (bool, error) {
	got := false
	for {
		in := r.top()
		p := skipSpace(in.text, in.pos)
		got = got || p > in.pos
		in.pos = p
		switch {
		case p == len(in.text):
			if len(r.in) == 1 || in.between {
				return got, nil
			}
			r.pop()
		case in.text[p] == '%' && startsName(in.text[p+1:]):
			if r.inDocument() {
				return got, bad("a parameter entity reference may stand only between the declarations of the internal subset")
			}
			if err := r.reference(false); err != nil {
				return got, err
			}
		default:
			return got, nil
		}
		got = true
	}
}

func startsName(s string) bool {
	c, _ := utf8.DecodeRuneInString(s)
	return IsNameStartChar(c)
}

// needSpace is space where the grammar demands some, before what.
func (r *dtdReader) needSpace(what string) error {
	got, err := r.space()
	if err == nil && !got {
		return bad("white space is missing before %s", what)
	}
	return err
}

// close reads the end of a declaration.
func (r *dtdReader) close(what string) error {
	if _, err := r.space(); err != nil {
		return err
	}
	if !r.take(">") {
		return bad("the declaration of %s does not end here", what)
	}
	return nil
}

func (r *dtdReader) pop() {
	if pe := r.top().pe; pe != nil {
		pe.open = false
	}
	r.in = r.in[:len(r.in)-1]
}

// reference reads the parameter entity reference that comes next and goes on in
// its text. One that nothing declares, or that cannot be read, is passed over:
// a non-validating processor need not read it (§5.1).
func (r *dtdReader) reference(between bool) error {
	in := r.top()
	n := nameLen(in.text[in.pos+1:])
	if n == 0 || in.pos+1+n >= len(in.text) || in.text[in.pos+1+n] != ';' {
		return bad("invalid parameter entity reference")
	}
	pe, err := r.param(in.text[in.pos+1 : in.pos+1+n])
	if err != nil {
		return err
	}
	in.pos += n + 2
	if pe == nil {
		return nil
	}
	pe.open = true
	dir := in.dir
	if pe.external {
		dir = filepath.Dir(pe.path)
	}
	r.in = append(r.in, dtdInput{text: pe.text, pe: pe, dir: dir, between: between, file: pe.external,
		what: "in the parameter entity %" + pe.name + ";"})
	return nil
}

// param returns the parameter entity name with its text, charged for one
// reference to it, or nil where there is none to be had.
func (r *dtdReader) param(name string) (*entity, error) {
	pe := r.params[name]
	if pe == nil {
		return nil, nil
	}
	if pe.open {
		return nil, bad("recursive reference to the parameter entity %%%s;", name)
	}
	if pe.external && !pe.loaded {
		if err := r.load(pe); err != nil {
			return nil, err
		}
	}
	if pe.missing {
		return nil, nil
	}
	return pe, r.budget.add(len(pe.text))
}

// loadFile reads the file of an external entity, if it may and can be read.
func (d *dtd) loadFile(path string, files *fsaccess.Guard) (string, bool, error) {
	if path == "" {
		return "", false, nil
	}
	data, err := files.ReadText(path)
	if err != nil {
		return "", false, nil
	}
	d.budget.read += len(data)
	text, err := decodeEntity(data)
	if d.repair != nil {
		text = d.repair.Replace(text)
	}
	return text, true, err
}

func (r *dtdReader) load(e *entity) error {
	e.loaded = true
	text, ok, err := r.loadFile(e.path, r.files)
	e.text, e.missing = text, !ok
	r.xhtml = r.xhtml || !ok && xhtmlPublic(e.public)
	return err
}

// decodeEntity is the text of an external parsed entity or of an external
// subset, read as its byte-order mark or its text declaration says (§4.3.3),
// without that declaration, which is no part of it (§4.3.1).
func decodeEntity(s string) (string, error) {
	s = decodeBOM(s)
	if !strings.HasPrefix(s, "<?xml") || len(s) > 5 && !isXMLSpace(s[5]) {
		return s, nil
	}
	end := strings.Index(s, "?>")
	if end < 0 {
		return "", bad("the text declaration does not end")
	}
	decl := s[len("<?xml"):end]
	if !strings.HasPrefix(trimLeft(decl), "version") {
		decl = ` version="1.0"` + decl
	}
	x, msg := parseXMLDecl(decl)
	if msg != "" || x.encoding == "" || strings.Contains(decl, "standalone") {
		return "", bad("a text declaration holds a version, if any, and an encoding")
	}
	s = s[end+2:]
	in := strings.NewReader(s)
	if out := charsetReader(x.encoding, in); out != io.Reader(in) {
		b, err := io.ReadAll(out)
		if err != nil {
			return "", err
		}
		s = string(b)
	}
	return s, nil
}

// document reads the document's own part of the declaration, from behind
// "<!DOCTYPE" (productions [28] to [28b]), and returns the system identifier of
// the external subset.
func (r *dtdReader) document() (sys string, err error) {
	if err := r.needSpace("the name of the document type"); err != nil {
		return "", err
	}
	if _, err := r.name("the document type", true); err != nil {
		return "", err
	}
	got, err := r.space()
	if err != nil {
		return "", err
	}
	if got && (r.at() == 'S' || r.at() == 'P') {
		public := ""
		if public, sys, err = r.externalID(false); err != nil {
			return "", err
		}
		r.external, r.public = true, public
		if _, err := r.space(); err != nil {
			return "", err
		}
	}
	if r.take("[") {
		if err := r.subset(); err != nil {
			return "", err
		}
		if _, err := r.space(); err != nil {
			return "", err
		}
	}
	if !r.take(">") {
		return "", bad("the document type declaration does not end here")
	}
	return sys, nil
}

func (r *dtdReader) externalSubset(sys string) error {
	if sys == "" {
		return nil
	}
	path := r.path(r.baseDir, r.public, sys)
	text, ok, err := r.loadFile(path, r.files)
	if err != nil || !ok {
		r.unread, r.xhtml = sys, r.xhtml || xhtmlPublic(r.public)
		return err
	}
	r.in = append(r.in, dtdInput{text: text, dir: filepath.Dir(path), file: true, between: true, what: "in the external subset " + sys})
	return r.subset()
}

// path is the file an external identifier written in dir means, or "" if there is no
// directory: then only what a catalog knows is read.
func (r *dtdReader) path(dir, public, sys string) string {
	loc := r.files.LocateExternal(public, sys)
	if dir == "" && loc == sys {
		return ""
	}
	return entityPath(dir, loc)
}

// entityPath is the file a system identifier written in dir means. It becomes
// the entity's base URI (applyEntityBases), so it has to be absolute.
func entityPath(dir, sys string) string {
	if sys = fileuri.Join(dir, sys); fileuri.IsRemote(sys) {
		return "" // (not read, whatever else may be)
	}
	if abs, err := filepath.Abs(sys); err == nil {
		return abs
	}
	return sys
}

// subset reads declarations: of the document's internal subset up to the "]"
// ([28b]), of another text to its end ([31]).
func (r *dtdReader) subset() error {
	base := len(r.in)
	for {
		in := r.top()
		in.pos = skipSpace(in.text, in.pos)
		rest := in.text[in.pos:]
		var err error
		switch {
		case rest == "":
			if len(r.in) == base {
				switch {
				case base == 1:
					return bad("the internal subset does not end")
				case r.include > 0:
					return bad("a conditional section does not end")
				}
				r.pop()
				return nil
			}
			r.pop()
		case rest[0] == ']' && r.inDocument():
			in.pos++
			return nil
		case rest[0] == '%':
			err = r.reference(true)
		case strings.HasPrefix(rest, "<!--"):
			err = r.comment()
		case strings.HasPrefix(rest, "<?"):
			err = r.pi()
		case strings.HasPrefix(rest, "<![") && !r.inDocument():
			err = r.conditional()
		case strings.HasPrefix(rest, "]]>") && r.include > 0:
			in.pos += 3
			r.include--
		case r.take("<!ENTITY"):
			err = r.entityDecl()
		case r.take("<!ELEMENT"):
			err = r.elementDecl()
		case r.take("<!ATTLIST"):
			err = r.attlistDecl()
		case r.take("<!NOTATION"):
			err = r.notationDecl()
		default:
			err = bad("no markup declaration begins here")
		}
		if err != nil {
			return err
		}
	}
}

func (r *dtdReader) comment() error {
	in := r.top()
	text := in.text[in.pos+len("<!--"):]
	n := strings.Index(text, "--")
	if n < 0 || !strings.HasPrefix(text[n:], "-->") {
		return bad(`a comment ends with "-->" and holds no "--"`)
	}
	if err := r.chars(text[:n]); err != nil {
		return err
	}
	in.pos += len("<!--") + n + len("-->")
	return nil
}

func (r *dtdReader) pi() error {
	in := r.top()
	text := in.text[in.pos+len("<?"):]
	n := strings.Index(text, "?>")
	k := nameLen(text)
	switch {
	case n < 0:
		return bad("a processing instruction does not end")
	case k == 0:
		return bad("a processing instruction without a target")
	case strings.EqualFold(text[:k], "xml"):
		return bad("a processing instruction must not be called %s", text[:k])
	case k < n && !isXMLSpace(text[k]):
		return bad("white space is missing behind the processing instruction target %s", text[:k])
	case strings.IndexByte(text[:k], ':') >= 0:
		return bad("the processing instruction target %s contains a colon", text[:k])
	}
	if err := r.chars(text[:n]); err != nil {
		return err
	}
	in.pos += len("<?") + n + len("?>")
	return nil
}

// chars refuses a character that is none of XML's (§2.2).
func (r *dtdReader) chars(s string) error {
	for i, c := range s {
		if c >= ' ' && c < utf8.RuneSelf || isXMLChar(c) && c != utf8.RuneError {
			continue
		}
		if c == utf8.RuneError {
			if _, n := utf8.DecodeRuneInString(s[i:]); n == 1 {
				return bad("invalid UTF-8")
			}
			continue
		}
		return bad("illegal character code %U", c)
	}
	return nil
}

// conditional reads the beginning of a conditional section, and all of one that
// is to be ignored (§3.4).
func (r *dtdReader) conditional() error {
	r.top().pos += len("<![")
	if _, err := r.space(); err != nil {
		return err
	}
	ignore := r.take("IGNORE")
	if !ignore && !r.take("INCLUDE") {
		return bad("a conditional section is INCLUDE or IGNORE")
	}
	if _, err := r.space(); err != nil {
		return err
	}
	if !r.take("[") {
		return bad(`"[" is missing in a conditional section`)
	}
	if !ignore {
		r.include++
		return nil
	}
	in := r.top()
	for depth := 1; depth > 0; {
		rest := in.text[in.pos:]
		end := strings.Index(rest, "]]>")
		if end < 0 {
			return bad("a conditional section does not end")
		}
		if open := strings.Index(rest[:end], "<!["); open >= 0 {
			depth++
			in.pos += open + len("<![")
			continue
		}
		depth--
		in.pos += end + len("]]>")
	}
	return nil
}

// nameLen is the length of the name s begins with ([5]).
func nameLen(s string) int {
	for i, c := range s {
		if i == 0 && !IsNameStartChar(c) || i > 0 && !IsNameChar(c) {
			return i
		}
	}
	return len(s)
}

// name reads the name of what. A colon may stand in the names of elements and
// attributes only, one at most (Namespaces in XML §7).
func (r *dtdReader) name(what string, qualified bool) (string, error) {
	in := r.top()
	n := nameLen(in.text[in.pos:])
	if n == 0 {
		return "", bad("the name of %s is missing", what)
	}
	name := in.text[in.pos : in.pos+n]
	if i := strings.IndexByte(name, ':'); i >= 0 {
		if !qualified {
			return "", bad("the name %s of %s contains a colon", name, what)
		}
		if i == 0 || i == n-1 || strings.IndexByte(name[i+1:], ':') >= 0 || !startsName(name[i+1:]) {
			return "", bad("the name %s is no qualified name", name)
		}
	}
	in.pos += n
	return name, nil
}

// literal reads a quoted text as it is written.
func (r *dtdReader) literal(what string) (string, error) {
	in := r.top()
	q := r.at()
	if q != '"' && q != '\'' {
		return "", bad("%s is missing", what)
	}
	n := strings.IndexByte(in.text[in.pos+1:], q)
	if n < 0 {
		return "", bad("%s does not end", what)
	}
	lit := in.text[in.pos+1 : in.pos+1+n]
	if err := r.chars(lit); err != nil {
		return "", err
	}
	in.pos += n + 2
	if in.file {
		lit = normalizeLineEnds(lit)
	}
	return lit, nil
}

// normalizeLineEnds is §2.11.
func normalizeLineEnds(s string) string {
	if strings.IndexByte(s, '\r') < 0 {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// externalID reads production [75]; a notation may have a public identifier
// alone ([83]).
func (r *dtdReader) externalID(notation bool) (public, system string, err error) {
	switch {
	case r.take("SYSTEM"):
	case r.take("PUBLIC"):
		if err := r.needSpace("the public identifier"); err != nil {
			return "", "", err
		}
		if public, err = r.literal("the public identifier"); err != nil {
			return "", "", err
		}
		for i := 0; i < len(public); i++ {
			if !isPubidChar(public[i]) {
				return "", "", bad("the public identifier %q holds a character that may not stand in one", public)
			}
		}
		public = strings.Join(Fields(public), " ")
		if notation {
			got, err := r.space()
			if err != nil || r.at() == '>' {
				return public, "", err
			}
			if !got {
				return "", "", bad("white space is missing before the system identifier")
			}
			system, err = r.literal("the system identifier")
			return public, system, err
		}
	default:
		return "", "", bad("SYSTEM or PUBLIC is missing")
	}
	if err := r.needSpace("the system identifier"); err != nil {
		return "", "", err
	}
	system, err = r.literal("the system identifier")
	return public, system, err
}

// isPubidChar is production [13].
func isPubidChar(c byte) bool {
	return c == ' ' || c == '\r' || c == '\n' || isASCIILetter(c) || c >= '0' && c <= '9' ||
		c < utf8.RuneSelf && strings.IndexByte("-'()+,./:=?;!*#@$_%", c) >= 0
}

func (r *dtdReader) notationDecl() error {
	const what = "a notation"
	if err := r.needSpace("the name of " + what); err != nil {
		return err
	}
	name, err := r.name(what, false)
	if err != nil {
		return err
	}
	if err := r.needSpace("SYSTEM or PUBLIC"); err != nil {
		return err
	}
	if _, _, err := r.externalID(true); err != nil {
		return err
	}
	return r.close("the notation " + name)
}

// entityDecl reads productions [70] to [76]. The first declaration of an entity
// counts (§4.2).
func (r *dtdReader) entityDecl() error {
	if err := r.needSpace("the name of an entity"); err != nil {
		return err
	}
	param := r.take("%")
	if param {
		if err := r.needSpace("the name of a parameter entity"); err != nil {
			return err
		}
	}
	name, err := r.name("an entity", false)
	if err != nil {
		return err
	}
	if err := r.needSpace("the value of the entity " + name); err != nil {
		return err
	}
	e := &entity{name: name, outside: !r.inDocument()}
	all := r.entities
	if param {
		all = r.params
	}
	if c := r.at(); c == '"' || c == '\'' {
		inDocument, start := r.inDocument(), r.top().pos+1
		lit, err := r.literal("the value of the entity " + name)
		if err != nil {
			return err
		}
		if e.text, err = r.entityValue(lit, inDocument, 0); err != nil {
			r.back(start)
			return err
		}
	} else {
		dir := r.top().dir
		public, sys, err := r.externalID(false)
		if err != nil {
			return err
		}
		e.external, e.path, e.public = true, r.path(dir, public, sys), public
		got, err := r.space()
		if err != nil {
			return err
		}
		if !param && got && r.take("NDATA") {
			if err := r.needSpace("the name of a notation"); err != nil {
				return err
			}
			if _, err := r.name("a notation", false); err != nil {
				return err
			}
			e.unparsed = true
			if all[name] == nil {
				r.unparsed[name] = UnparsedEntity{SystemID: sys, PublicID: public}
			}
		}
		r.external = true
	}
	if all[name] == nil {
		all[name] = e
	}
	return r.close("the entity " + name)
}

// back puts the place of an error in a literal, whose text begins at start, to
// where the error is.
func (r *dtdReader) back(start int) { r.top().pos = start + r.bad }

// maxParamDepth bounds how deeply parameter entities may stand within each
// other's text in the value of an entity.
const maxParamDepth = 200

// entityValue makes the replacement text of an entity from its literal value
// (§4.5): character references and parameter entities are replaced, references
// to general entities stay as they are.
func (r *dtdReader) entityValue(lit string, inDocument bool, depth int) (string, error) {
	if strings.IndexByte(lit, '&') < 0 && strings.IndexByte(lit, '%') < 0 {
		return lit, nil
	}
	var b strings.Builder
	b.Grow(len(lit))
	if err := r.writeValue(&b, lit, inDocument, depth); err != nil {
		return "", err
	}
	return b.String(), nil
}

func (r *dtdReader) writeValue(b *strings.Builder, lit string, inDocument bool, depth int) error {
	if depth > maxParamDepth {
		return bad("parameter entities nested more than %d deep (implementation limit)", maxParamDepth)
	}
	for i := 0; i < len(lit); {
		if depth == 0 {
			r.bad = i
		}
		c := lit[i]
		if c != '&' && c != '%' {
			b.WriteByte(c)
			i++
			continue
		}
		if c == '&' {
			n, char, err := readReference(lit[i:], r.xml11)
			if err != nil {
				return err
			}
			if char != "" {
				if r.repair != nil {
					char = r.repair.Replace(char)
				}
				b.WriteString(char)
			} else {
				b.WriteString(lit[i : i+n])
			}
			i += n
			continue
		}
		n := nameLen(lit[i+1:])
		switch {
		case inDocument:
			return bad(`"%%" may not stand in the value of an entity of the internal subset`)
		case n == 0 || i+1+n >= len(lit) || lit[i+1+n] != ';':
			return bad("invalid parameter entity reference")
		}
		pe, err := r.param(lit[i+1 : i+1+n])
		if err != nil {
			return err
		}
		i += n + 2
		if pe == nil {
			continue
		}
		pe.open = true
		text := pe.text
		if pe.external {
			text = normalizeLineEnds(text)
		}
		err = r.writeValue(b, text, false, depth+1)
		pe.open = false
		if err != nil {
			return err
		}
	}
	return nil
}

// readReference reads the reference s begins with ([66] to [68]): its length
// and, for a character reference, the character.
func readReference(s string, xml11 bool) (n int, char string, err error) {
	end := strings.IndexByte(s, ';')
	if strings.HasPrefix(s, "&#") {
		if end < 0 {
			return 0, "", bad("a character reference does not end")
		}
		digits, base, set := s[2:end], 10, "0123456789"
		if strings.HasPrefix(digits, "x") {
			digits, base, set = digits[1:], 16, "0123456789abcdefABCDEF"
		}
		c, ok := rune(0), false
		if digits != "" && strings.Trim(digits, set) == "" {
			c, ok = charRefValue(digits, base)
		}
		// (A control character is one of XML 1.1, if only by reference.)
		if !ok || !isXMLChar(c) && !(xml11 && c > 0 && c < 0x20) {
			return 0, "", bad("illegal character reference %s", s[:min(end+1, 40)])
		}
		return end + 1, string(c), nil
	}
	n = nameLen(s[1:])
	if n == 0 || 1+n >= len(s) || s[1+n] != ';' {
		return 0, "", bad(`"&" that begins no reference`)
	}
	return n + 2, "", nil
}

// elementDecl reads productions [45] to [51].
func (r *dtdReader) elementDecl() error {
	if err := r.needSpace("the name of an element"); err != nil {
		return err
	}
	name, err := r.name("an element", true)
	if err != nil {
		return err
	}
	what := "the element " + name
	if err := r.needSpace("the content model of " + what); err != nil {
		return err
	}
	switch {
	case r.take("EMPTY"), r.take("ANY"):
		return r.close(what)
	case !r.take("("):
		return bad("the content model of %s is missing", what)
	}
	if _, err := r.space(); err != nil {
		return err
	}
	if r.take("#PCDATA") {
		if err := r.mixed(what); err != nil {
			return err
		}
		return r.close(what)
	}
	if err := r.children(what); err != nil {
		return err
	}
	r.elemOnly[name] = true
	return r.close(what)
}

// mixed reads the rest of [51], from behind #PCDATA.
func (r *dtdReader) mixed(what string) error {
	names := false
	for {
		if _, err := r.space(); err != nil {
			return err
		}
		if r.take(")") {
			if !r.take("*") && names {
				return bad(`the mixed content of %s must end with ")*"`, what)
			}
			return nil
		}
		if !r.take("|") {
			return bad(`"|" or ")" is missing in the content model of %s`, what)
		}
		if _, err := r.space(); err != nil {
			return err
		}
		if _, err := r.name("an element", true); err != nil {
			return err
		}
		names = true
	}
}

// children reads [47] to [50] from behind the first "(". The open groups are
// kept as their separators, not on the Go stack.
func (r *dtdReader) children(what string) error {
	groups := []byte{0}
	for {
		// A content particle ...
		if _, err := r.space(); err != nil {
			return err
		}
		if r.take("(") {
			groups = append(groups, 0)
			continue
		}
		if _, err := r.name("an element", true); err != nil {
			return err
		}
		r.occurrence()
		// ... and what follows it.
		for again := false; !again; {
			if _, err := r.space(); err != nil {
				return err
			}
			sep := &groups[len(groups)-1]
			switch c := r.at(); {
			case c == ')':
				r.top().pos++
				r.occurrence()
				if groups = groups[:len(groups)-1]; len(groups) == 0 {
					return nil
				}
			case (c == ',' || c == '|') && (*sep == 0 || *sep == c):
				*sep = c
				r.top().pos++
				again = true
			case c == ',' || c == '|':
				return bad(`"," and "|" in one group of the content model of %s`, what)
			default:
				return bad(`",", "|" or ")" is missing in the content model of %s`, what)
			}
		}
	}
}

func (r *dtdReader) occurrence() {
	if c := r.at(); c == '?' || c == '*' || c == '+' {
		r.top().pos++
	}
}

// attlistDecl reads productions [52] to [60]. The first declaration of an
// attribute counts (§3.3).
func (r *dtdReader) attlistDecl() error {
	if err := r.needSpace("the name of an element"); err != nil {
		return err
	}
	elem, err := r.name("an element", true)
	if err != nil {
		return err
	}
	list := r.attlists[elem]
	if list == nil {
		list = &attlist{byName: map[string]int{}}
		r.attlists[elem] = list
	}
	for {
		got, err := r.space()
		if err != nil {
			return err
		}
		if r.take(">") {
			return nil
		}
		if !got {
			return bad("white space is missing before the name of an attribute")
		}
		a, err := r.attribute()
		if err != nil {
			return err
		}
		if _, seen := list.byName[a.raw]; !seen {
			list.byName[a.raw] = len(list.atts)
			list.atts = append(list.atts, a)
			list.extra = list.extra || a.hasDefault
		}
	}
}

func (r *dtdReader) attribute() (a attDecl, err error) {
	if a.raw, err = r.name("an attribute", true); err != nil {
		return a, err
	}
	a.name = splitName(a.raw)
	if err := r.needSpace("the type of the attribute " + a.raw); err != nil {
		return a, err
	}
	in := r.top()
	n := 0
	for n < len(in.text)-in.pos && isASCIILetter(in.text[in.pos+n]) {
		n++
	}
	a.tokenized = true
	switch typ := in.text[in.pos : in.pos+n]; typ {
	case "CDATA":
		a.tokenized = false
	case "ID":
		a.idKind = IDKindID
	case "IDREF":
		a.idKind = IDKindIDREF
	case "IDREFS":
		a.idKind = IDKindIDREFS
	case "ENTITY", "ENTITIES", "NMTOKEN", "NMTOKENS", "":
	case "NOTATION":
	default:
		return a, bad("%s is no type of an attribute", typ)
	}
	in.pos += n
	if notation := in.text[in.pos-n:in.pos] == "NOTATION"; notation || n == 0 {
		if notation {
			if err := r.needSpace("the notations of the attribute " + a.raw); err != nil {
				return a, err
			}
		}
		if err := r.enumeration(a.raw, notation); err != nil {
			return a, err
		}
	}
	if err := r.needSpace("the default of the attribute " + a.raw); err != nil {
		return a, err
	}
	switch {
	case r.take("#REQUIRED"), r.take("#IMPLIED"):
		return a, nil
	case r.take("#FIXED"):
		if err := r.needSpace("the value of the attribute " + a.raw); err != nil {
			return a, err
		}
	}
	start := r.top().pos + 1
	lit, err := r.literal("the default of the attribute " + a.raw)
	if err != nil {
		return a, err
	}
	if a.value, err = r.attrValue(lit, r.xml11); err != nil {
		r.back(start)
		return a, err
	}
	if a.tokenized {
		a.value = collapseSpaces(a.value)
	}
	a.hasDefault = true
	return a, nil
}

// enumeration reads the parenthesized list of [58] or [59].
func (r *dtdReader) enumeration(attr string, notation bool) error {
	if !r.take("(") {
		return bad("the type of the attribute %s is missing", attr)
	}
	for {
		if _, err := r.space(); err != nil {
			return err
		}
		if notation {
			if _, err := r.name("a notation", false); err != nil {
				return err
			}
		} else {
			in := r.top()
			start := in.pos
			for in.pos < len(in.text) {
				c, n := utf8.DecodeRuneInString(in.text[in.pos:])
				if !IsNameChar(c) {
					break
				}
				in.pos += n
			}
			if in.pos == start {
				return bad("a value of the attribute %s is missing", attr)
			}
		}
		if _, err := r.space(); err != nil {
			return err
		}
		if r.take(")") {
			return nil
		}
		if !r.take("|") {
			return bad(`"|" or ")" is missing in the values of the attribute %s`, attr)
		}
	}
}

// splitName is the split the tokenizer gives a qualified name.
func splitName(raw string) xml.Name {
	if i := strings.IndexByte(raw, ':'); i >= 0 {
		return xml.Name{Space: raw[:i], Local: raw[i+1:]}
	}
	return xml.Name{Local: raw}
}

// collapseSpaces is the last step of §3.3.3 for an attribute that is not CDATA:
// spaces at either end go, several become one. (Only spaces: another white
// space character was written as a reference.)
func collapseSpaces(v string) string {
	if v == "" || v[0] != ' ' && v[len(v)-1] != ' ' && !strings.Contains(v, "  ") {
		return v
	}
	var b strings.Builder
	for _, f := range strings.Split(v, " ") {
		if f == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(f)
	}
	return b.String()
}

// apply brings the attributes of the tag just read, of an element declared so,
// into the form the declarations ask for: values are collapsed (§3.3.3), and
// what is not there but has a default is added (§3.3.2), a namespace
// declaration like any other (Namespaces in XML §3).
func (l *attlist) apply(tz *tokenizer) {
	n := len(tz.attrs)
	tz.tagAttrs = tz.tagAttrs[:n]
	for i := 0; i < n; i++ {
		if k, ok := l.byName[tz.tagAttrs[i].raw]; ok && l.atts[k].tokenized {
			tz.attrs[i].Value = collapseSpaces(tz.attrs[i].Value)
		}
	}
	if !l.extra {
		return
	}
add:
	for i := range l.atts {
		a := &l.atts[i]
		if !a.hasDefault {
			continue
		}
		for _, k := range tz.tagAttrs[:n] {
			if k.raw == a.raw {
				continue add
			}
		}
		k := tz.names.find(a.raw, a.name, false)
		tz.attrs = append(tz.attrs, xml.Attr{Name: k.name, Value: a.value})
		tz.tagAttrs = append(tz.tagAttrs, k)
		tz.attrNS = tz.attrNS || k.isNS
	}
}

// idKind is the ID type of the attribute written raw.
func (l *attlist) idKind(raw string) uint8 {
	if k, ok := l.byName[raw]; ok {
		return l.atts[k].idKind
	}
	return 0
}

// UnparsedEntity is one <!ENTITY … NDATA …> declaration's external identifier:
// the (possibly relative) system identifier and the public identifier, if any.
type UnparsedEntity struct {
	SystemID string
	PublicID string
}

// UnparsedEntities returns the names of the unparsed (NDATA) entities declared
// in the document's DOCTYPE internal subset — the xs:ENTITY value space.
func UnparsedEntities(src string) map[string]bool {
	at := doctypeAt(src)
	if at < 0 {
		return nil
	}
	d, err := readDTD(src, at, "", nil, nil)
	if err != nil || len(d.unparsed) == 0 {
		return nil
	}
	out := make(map[string]bool, len(d.unparsed))
	for name := range d.unparsed {
		out[name] = true
	}
	return out
}
