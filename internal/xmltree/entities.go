package xmltree

import (
	"cmp"
	"fmt"
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"io"
	"slices"
	"strings"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
)

// The general entities of a document (XML 1.0 §4), as the DTD reader found them
// (dtd.go). A reference to one is replaced in two ways:
//
//   - an entity whose text is character data alone keeps its reference; the
//     tokenizer puts the text in (tokenizer.entity, entityAttr);
//   - one whose text holds markup, its own or that of an entity it refers to,
//     and every external one is spliced into the source before it is tokenized,
//     as far down as there is markup.
//
// What a reference stands for differs with its place (§4.4): in content the
// text is parsed as if it stood there, which is why "&#38;#60;" in a
// declaration gives a "<" that is no markup; in the value of an attribute white
// space becomes a space (§3.3.3), a "<" is refused, and so is an external
// entity. Only what the document refers to is worked out.

// An entity is a general or a parameter entity.
type entity struct {
	name     string
	text     string // the replacement text (§4.5)
	path     string // the file of an external one
	public   string // and its public identifier
	external bool
	unparsed bool
	loaded   bool // text was read, or missing is set
	missing  bool // the file cannot be read
	outside  bool // declared outside the document, or in a parameter entity
	open     bool // a parameter entity being read

	// What resolve found out. markup: the reference is spliced. value and
	// attr are the text for content and for the value of an attribute, spliced
	// the text to put in with the places external entities have in it.
	state       uint8
	markup      bool
	value, attr string
	spliced     string
	spans       []entitySpan
	volume      int // what a reference to it costs
	// bad says why there may be no reference to it, badText and badAttr why
	// there may be none in content and in the value of an attribute.
	bad, badText, badAttr string
}

const (
	entityNew = iota
	entityOpen
	entityDone
)

// entityExpansionFloor is the least text entity expansion may produce; see
// expansionLimit.
const entityExpansionFloor = 16 << 20

// expansionLimit bounds how many bytes entity expansion may produce for a
// document of inputLen bytes: eight times the input, but at least 16 MiB.
// Without it a few hundred bytes of mutually referring entity declarations
// ("billion laughs") expand exponentially and take the whole process down
// with them; no ordinary document comes near the bound.
func expansionLimit(inputLen int) int {
	if l := 8 * inputLen; l > entityExpansionFloor {
		return l
	}
	return entityExpansionFloor
}

// errEntityExpansion reports a document whose entities expand past
// expansionLimit.
func errEntityExpansion(limit int) error {
	return &ParseError{Msg: fmt.Sprintf("entity expansion exceeds %d bytes (the limit for this document)", limit)}
}

// indexDoctype is strings.Index(src, "<!DOCTYPE"). It looks for the '!'
// rather than the '<': in markup '<' is everywhere, which keeps the generic
// search stopping at false starts, while '!' is rare.
func indexDoctype(src string) int {
	for off := 0; ; {
		i := strings.IndexByte(src[off:], '!')
		if i < 0 {
			return -1
		}
		i += off
		if i > 0 && src[i-1] == '<' && strings.HasPrefix(src[i+1:], "DOCTYPE") {
			return i - 1
		}
		off = i + 1
	}
}

func skipSpace(s string, i int) int {
	for i < len(s) && isXMLSpace(s[i]) {
		i++
	}
	return i
}

func isXMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// predefined holds the entities of §4.6, which the tokenizer knows itself.
var predefined = map[string]string{"lt": "<", "gt": ">", "amp": "&", "apos": "'", "quot": `"`}

// referenced returns the names of the entities e's text refers to: where it
// holds markup, not those in comments, processing instructions and CDATA
// sections (§2.4).
func (e *entity) referenced() []string {
	if strings.IndexByte(e.text, '&') < 0 {
		return nil
	}
	var names []string
	for i := 0; ; {
		i = nextReference(e.text, i)
		if i < 0 {
			return names
		}
		if n := nameLen(e.text[i+1:]); n > 0 && i+1+n < len(e.text) && e.text[i+1+n] == ';' {
			names = append(names, e.text[i+1:i+1+n])
		}
		i++
	}
}

// resolve works out what a reference to the entity name stands for; nil if
// nothing declares it. Entities may refer to each other in a chain of any
// length: the walk keeps a stack of its own.
func (d *dtd) resolve(name string, files *fsaccess.Guard, xml11 bool) (*entity, error) {
	root := d.lookup(name)
	if root == nil || root.state == entityDone {
		return root, nil
	}
	type frame struct {
		e    *entity
		refs []string
	}
	begin := func(e *entity) (frame, error) {
		e.state = entityOpen
		if e.external && !e.unparsed && !e.loaded {
			e.loaded = true
			text, ok, err := d.loadFile(e.path, files)
			if err != nil {
				if p, is := err.(*ParseError); is {
					e.bad = p.Msg
				} else {
					return frame{}, err
				}
			}
			e.text, e.missing = normalizeLineEnds(text), !ok
		}
		return frame{e, e.referenced()}, nil
	}
	f, err := begin(root)
	if err != nil {
		return nil, err
	}
	for stack := []frame{f}; len(stack) > 0; {
		top := &stack[len(stack)-1]
		if len(top.refs) == 0 {
			if err := d.finish(top.e, xml11); err != nil {
				return nil, err
			}
			stack = stack[:len(stack)-1]
			continue
		}
		next := d.lookup(top.refs[0])
		top.refs = top.refs[1:]
		if next == nil {
			continue
		}
		switch next.state {
		case entityNew:
			f, err := begin(next)
			if err != nil {
				return nil, err
			}
			stack = append(stack, f)
		case entityOpen:
			// WFC: No Recursion (§4.1), directly or indirectly: whatever
			// is open leads to the cycle.
			for _, f := range stack {
				f.e.bad = "recursive reference to entity &" + f.e.name + "; (WFC: No Recursion)"
			}
		}
	}
	return root, nil
}

// finish works e out, every entity it refers to being done.
func (d *dtd) finish(e *entity, xml11 bool) error {
	e.state = entityDone
	switch {
	case e.bad != "":
	case e.unparsed:
		e.bad = "reference to the unparsed entity " + e.name
	case e.missing:
		e.bad = "the external entity " + e.name + " cannot be read"
	}
	if e.bad != "" {
		return nil
	}
	if e.external {
		e.markup, e.badAttr = true, "reference to the external entity "+e.name+" in the value of an attribute"
	}
	text := e.text
	if strings.IndexByte(text, '<') >= 0 {
		e.markup = true
		if e.badAttr == "" {
			e.badAttr = `the text of the entity ` + e.name + ` in the value of an attribute holds a "<"`
		}
	}
	names := e.referenced()
	size := len(text)
	for _, name := range names {
		if predefined[name] != "" {
			continue
		}
		f := d.lookup(name)
		if f == nil {
			e.bad = "the entity " + name + ", which the entity " + e.name + " refers to, is not declared"
			return nil
		}
		if f.bad != "" {
			e.bad = f.bad
			return nil
		}
		e.markup = e.markup || f.markup
		if e.badAttr == "" {
			e.badAttr = f.badAttr
		}
		if e.badText == "" {
			e.badText = f.badText
		}
		if size += f.volume; size > d.budget.limit() {
			break // which add reports
		}
	}
	if err := d.budget.add(size); err != nil {
		return err
	}
	if e.markup {
		err := d.splice(e)
		e.volume = len(e.spliced) + 32*len(e.spans)
		return err
	}
	var value, attr strings.Builder
	spaces := false
	for i := 0; i < len(text); {
		c := text[i]
		if c != '&' {
			value.WriteByte(c)
			if c == '\t' || c == '\n' || c == '\r' {
				c, spaces = ' ', true
			}
			attr.WriteByte(c)
			i++
			continue
		}
		n, char, err := readReference(text[i:], xml11)
		if err != nil {
			e.bad = "in the text of the entity " + e.name + ": " + err.(*ParseError).Msg
			return nil
		}
		ref := text[i+1 : i+n-1]
		if char == "" {
			char = predefined[ref]
		}
		if char != "" {
			value.WriteString(char)
			attr.WriteString(char)
		} else {
			f := d.lookup(ref)
			value.WriteString(f.value)
			attr.WriteString(f.attr)
			spaces = spaces || f.attr != f.value
		}
		i += n
	}
	e.value = value.String()
	e.attr = e.value
	if spaces {
		e.attr = attr.String()
	}
	e.volume = len(e.value)
	if strings.Contains(text, "]]>") {
		e.badText = `the text of the entity ` + e.name + ` holds "]]>", which may not stand in content`
	}
	return nil
}

// splice makes the text to put in for the reference to an entity with markup.
// It must be content by itself (§4.3.2): elements begin and end within it.
func (d *dtd) splice(e *entity) error {
	if strings.IndexByte(e.text, '&') < 0 {
		e.spliced = e.text
	} else {
		var b strings.Builder
		from := 0
		for i := 0; ; i++ {
			if i = nextReference(e.text, i); i < 0 {
				break
			}
			n := nameLen(e.text[i+1:])
			if n == 0 || i+1+n >= len(e.text) || e.text[i+1+n] != ';' {
				continue // a character reference, or what the tokenizer refuses
			}
			f := d.lookup(e.text[i+1 : i+1+n])
			if f == nil || !f.markup {
				continue
			}
			b.WriteString(e.text[from:i])
			e.spans = appendSpans(e.spans, f, b.Len())
			b.WriteString(f.spliced)
			from = i + n + 2
		}
		b.WriteString(e.text[from:])
		e.spliced = b.String()
	}
	if msg := d.checkContent(e.spliced); msg != "" {
		e.bad = "in the text of the entity " + e.name + ": " + msg
	}
	// A carriage return that a reference put here is no line end.
	e.spliced = strings.ReplaceAll(e.spliced, "\r", "&#13;")
	if e.external {
		e.spans = append(e.spans, entitySpan{start: 0, end: len(e.spliced), path: e.path})
	}
	return nil
}

// appendSpans adds the places of the external entities in f, whose text is put
// in at offset at. An inner one comes before the one around it.
func appendSpans(to []entitySpan, f *entity, at int) []entitySpan {
	for _, s := range f.spans {
		to = append(to, entitySpan{start: at + s.start, end: at + s.end, path: s.path})
	}
	return to
}

// checkContent says what keeps text from being content ([43]) by itself.
func (d *dtd) checkContent(text string) string {
	tz := newTokenizer("<x>"+text+"</x>", nil)
	tz.strict, tz.noDecode = true, true
	tz.entity, tz.entityAttr = d.values(), d.values()
	depth := 0
	for {
		// Within the element around the text the tokenizer takes references
		// and CDATA sections; expectEnd is never the text's own end tag.
		kind, err := tz.next()
		if err == io.EOF {
			return "an element does not end"
		}
		if err != nil {
			return strings.TrimPrefix(err.Error(), "XML syntax error on ")
		}
		switch kind {
		case tokStart:
			depth++
			tz.expectEnd = " "
		case tokDirective:
			return "a markup declaration may stand only in a DTD"
		case tokEnd:
			if depth--; depth == 0 {
				if tz.pos < len(tz.s) {
					return "an end tag without its start tag"
				}
				if tz.rawName != "x" {
					return "an element does not end"
				}
				return ""
			}
		}
	}
}

// values are the texts of the entities worked out, for a check that asks only
// whether there is one.
func (d *dtd) values() map[string]string {
	if d.known == nil {
		d.known = make(map[string]string, len(d.entities))
		for name := range d.entities {
			d.known[name] = ""
		}
	}
	return d.known
}

// attrValue is the value the literal of a default gives an attribute (§3.3.3).
func (r *dtdReader) attrValue(lit string, xml11 bool) (string, error) {
	if r.bad = strings.IndexByte(lit, '<'); r.bad >= 0 {
		return "", bad(`"<" in the value of an attribute`)
	}
	if !strings.ContainsAny(lit, "&\t\r\n") {
		return lit, nil
	}
	var b strings.Builder
	for i := 0; i < len(lit); {
		r.bad = i
		c := lit[i]
		if c != '&' {
			if isXMLSpace(c) {
				c = ' '
			}
			b.WriteByte(c)
			i++
			continue
		}
		n, char, err := readReference(lit[i:], xml11)
		if err != nil {
			return "", err
		}
		name := lit[i+1 : i+n-1]
		i += n
		if char == "" {
			char = predefined[name]
		}
		if char == "" {
			// The declaration must come before (WFC: Entity Declared).
			e, err := r.resolve(name, r.files, xml11)
			switch {
			case err != nil:
				return "", err
			case e == nil:
				return "", bad("the entity %s is not declared before the default that refers to it", name)
			case e.bad != "":
				return "", bad("%s", e.bad)
			case e.badAttr != "":
				return "", bad("%s", e.badAttr)
			}
			if err := r.budget.add(e.volume); err != nil {
				return "", err
			}
			char = e.attr
		}
		b.WriteString(char)
	}
	return b.String(), nil
}

// expand prepares the document element and what stands beside it, src from the
// end of the document type declaration on, for the tokenizer: entities with
// markup are spliced in, and the texts of the others returned, for content and
// for the values of attributes. Where nothing declares an entity the reference
// stays, and the tokenizer reports it.
func (d *dtd) expand(src string, files *fsaccess.Guard, xml11 bool) (out string, err error) {
	if len(d.entities) == 0 && d.unread == "" && !d.xhtml {
		return src, nil
	}
	fail := func(at int, msg string) error {
		line, col := lineColAt(src, at)
		return &ParseError{Line: line, Col: col, Msg: msg}
	}
	standalone := xmlDeclOf(src).standalone
	var b strings.Builder
	from := d.end
	depth := 0
	// reference handles the one at i, and returns the offset behind it.
	reference := func(i int, inTag bool) (int, error) {
		n := nameLen(src[i+1:])
		if n == 0 || i+1+n >= len(src) || src[i+1+n] != ';' {
			return i + 1, nil
		}
		name := src[i+1 : i+1+n]
		next := i + n + 2
		if predefined[name] != "" || depth == 0 && !inTag {
			return next, nil // (outside the element: the tokenizer refuses it)
		}
		e, err := d.resolve(name, files, xml11)
		switch {
		case err != nil:
			return next, err
		case e == nil && d.unread != "":
			return next, fail(i, "the entity "+name+" is not declared: the external subset "+d.unread+" of the DTD was not read")
		case e == nil:
			return next, nil
		case e.bad != "":
			return next, fail(i, e.bad)
		case inTag && e.badAttr != "":
			return next, fail(i, e.badAttr)
		case !inTag && e.badText != "":
			return next, fail(i, e.badText)
		case e.outside && standalone:
			return next, fail(i, "the document is standalone, but the entity "+name+" is declared outside it")
		}
		if err := d.budget.add(e.volume); err != nil || !e.markup {
			return next, err
		}
		b.WriteString(src[from:i])
		start := d.end + b.Len()
		d.spans = appendSpans(d.spans, e, start)
		d.spliced = append(d.spliced, splice{start: start, end: start + len(e.spliced), at: i, next: next})
		b.WriteString(e.spliced)
		from = next
		return next, nil
	}
	for i := d.end; i < len(src); {
		lt := strings.IndexByte(src[i:], '<')
		if lt < 0 {
			lt = len(src) - i
		}
		if amp := strings.IndexByte(src[i:i+lt], '&'); amp >= 0 {
			if i, err = reference(i+amp, false); err != nil {
				return "", err
			}
			continue
		}
		if i += lt; i >= len(src) {
			break
		}
		end := ""
		switch rest := src[i:]; {
		case strings.HasPrefix(rest, "<!--"):
			end = "-->"
		case strings.HasPrefix(rest, "<?"):
			end = "?>"
		case strings.HasPrefix(rest, "<![CDATA["):
			end = "]]>"
		}
		if end != "" {
			k := strings.Index(src[i+2:], end)
			if k < 0 {
				break // the tokenizer reports it
			}
			i += 2 + k + len(end)
			continue
		}
		if strings.HasPrefix(src[i:], "</") {
			depth--
			i += 2
			continue
		}
		depth++
		quote := byte(0)
		for i++; i < len(src); {
			c := src[i]
			switch {
			case quote != 0 && c == '&':
				if i, err = reference(i, true); err != nil {
					return "", err
				}
				continue
			case c == quote:
				quote = 0
			case quote != 0:
			case c == '"' || c == '\'':
				quote = c
			case c == '>':
				if src[i-1] == '/' {
					depth--
				}
			}
			i++
			if quote == 0 && c == '>' {
				break
			}
		}
	}
	d.content, d.attrs = map[string]string{}, map[string]string{}
	for name, e := range d.entities {
		if e.state == entityDone && e.bad == "" {
			if !e.markup && e.badText == "" {
				d.content[name] = e.value
			}
			if e.badAttr == "" {
				d.attrs[name] = e.attr
			}
		}
	}
	if from == d.end {
		return src, nil
	}
	b.WriteString(src[from:])
	return src[:d.end] + b.String(), nil
}

// nextReference is the offset of the first "&" of document content at or after
// from that is markup, or -1: in a comment, a processing instruction and a CDATA
// section it is a character like any other (XML 1.0 §2.4).
func nextReference(text string, from int) int {
	amp := -1
	for i := from; ; {
		if amp < i {
			n := strings.IndexByte(text[i:], '&')
			if n < 0 {
				return -1
			}
			amp = i + n
		}
		n := strings.IndexByte(text[i:amp], '<')
		if n < 0 {
			return amp
		}
		i += n + 1
		end := ""
		switch rest := text[i:]; {
		case strings.HasPrefix(rest, "!--"):
			end = "-->"
		case strings.HasPrefix(rest, "?"):
			end = "?>"
		case strings.HasPrefix(rest, "![CDATA["):
			end = "]]>"
		default:
			continue
		}
		if n = strings.Index(text[i:], end); n < 0 {
			return -1
		}
		i += n + len(end)
	}
}

// entitySpan records where one external entity's replacement text landed in
// the expanded source, so the nodes parsed out of it can be given the
// entity's own base URI.
type entitySpan struct {
	start, end int
	path       string
}

// splice is an entity whose text stands in the expanded source from start to
// end, for the reference that is in the source from at to next.
type splice struct{ start, end, at, next int }

// places takes the places of the expanded source back to the source: what the
// text of an entity gave has the place of its reference. The places asked for
// come in the order of the document.
type places struct {
	outLines []int
	srcLines []int
	spliced  []splice
	spans    []entitySpan // by start, an outer one before one within it
	open     []entitySpan // those the last offset is in
}

func newPlaces(d *dtd, src, out string) *places {
	p := &places{outLines: lineStartOffsets(out), srcLines: lineStartOffsets(src), spliced: d.spliced, spans: d.spans}
	slices.Reverse(p.spans)
	slices.SortStableFunc(p.spans, func(a, b entitySpan) int {
		return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(b.end, a.end))
	})
	return p
}

// move replaces a place of the expanded source by the one in the source, and
// returns the offset it was at.
func (p *places) move(line, col *int) int {
	if *line < 1 || *line > len(p.outLines) {
		return 0
	}
	off := p.outLines[*line-1] + *col - 1
	k, _ := slices.BinarySearchFunc(p.spliced, off, func(s splice, off int) int {
		if s.start <= off {
			return -1
		}
		return 1
	})
	if k == 0 {
		return off
	}
	to := 0
	if s := p.spliced[k-1]; off < s.end {
		to = s.at
	} else {
		to = s.next + off - s.end
	}
	n, exact := slices.BinarySearch(p.srcLines, to)
	if !exact {
		n--
	}
	*line, *col = n+1, to-p.srcLines[n]+1
	return off
}

// settle gives the nodes of the parsed document their places in the source,
// and those that come out of an external entity the base URI of its file.
func (p *places) settle(n *Node) {
	if n.Line > 0 {
		line, col := int(n.Line), int(n.Col)
		off := p.move(&line, &col)
		n.Line, n.Col = int32(line), int32(col)
		if n.Kind == KindElement || n.Kind == KindPI {
			for len(p.spans) > 0 && p.spans[0].start <= off {
				p.open, p.spans = append(p.open, p.spans[0]), p.spans[1:]
			}
			for len(p.open) > 0 && p.open[len(p.open)-1].end <= off {
				p.open = p.open[:len(p.open)-1]
			}
			if len(p.open) > 0 && n.EntityBase() == "" {
				n.SetEntityBase(fileuri.FromPath(p.open[len(p.open)-1].path))
			}
		}
	}
	for _, a := range n.Attrs {
		a.Line, a.Col = n.Line, n.Col
	}
	for _, c := range n.Children {
		p.settle(c)
	}
}

// lineStartOffsets are the offsets the lines of s begin at.
func lineStartOffsets(s string) []int {
	offs := []int{0}
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			offs = append(offs, i+1)
		}
	}
	return offs
}
