package xsd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

const xmlNS = "http://www.w3.org/XML/1998/namespace"

// Validate validates the instance XML against the compiled schema. A parse error
// or a schema-validity failure yields res.Valid == false (a genuine "invalid"
// verdict); err is non-nil only when the verdict cannot be determined
// (ErrUnsupported).
func (s *Schema) Validate(instance string) (*Result, error) {
	return s.ValidateOpts(instance, "", 0)
}

// ValidateLang is Validate with a preferred xml:lang for the msg:message
// entries of failed assertions (see messages.go). The language only selects
// the wording of a diagnostic; it never changes the verdict.
func (s *Schema) ValidateLang(instance, lang string) (*Result, error) {
	return s.ValidateOpts(instance, lang, 0)
}

// ValidateOpts is ValidateLang that stops after maxErrors errors (0 = no
// limit). Result.Errors lists every error found, in document order.
func (s *Schema) ValidateOpts(instance, lang string, maxErrors int) (res *Result, rerr error) {
	return s.ValidateOptsCtx(context.Background(), instance, lang, maxErrors)
}

// canceled carries a cancellation out of the validation walk as a panic, so
// that it ends the call instead of being collected as one more error.
type canceled struct{ err error }

// poll ends a compile whose context is done (see compileWith).
func (s *Schema) poll() {
	if s.interrupt != nil {
		if err := s.interrupt(); err != nil {
			panic(canceled{err})
		}
	}
}

// pollSome is poll for what is called very often.
func (s *Schema) pollSome() {
	if s.interrupt != nil {
		if s.polls++; s.polls&255 == 0 {
			s.poll()
		}
	}
}

// ValidateOptsCtx is ValidateOpts that stops when ctx is done, returning an
// error that wraps ctx.Err().
func (s *Schema) ValidateOptsCtx(ctx context.Context, instance, lang string, maxErrors int) (res *Result, rerr error) {
	mem := xmltree.NewParseMemory()
	mem.SetURIs(s.uris)
	doc, err := xmltree.ParseLenient11In(mem, instance)
	if err != nil {
		mem.Release()
		return notWellFormed(err), nil
	}
	if err := xmltree.Include(doc, instance, "", s.baseDir, s.files); err != nil {
		return notWellFormed(err), nil
	}
	unparsed := xmltree.UnparsedEntities(xmltree.DecodeBOM(instance))
	if s.files.Includes() {
		unparsed = unparsedOf(doc)
	}
	res, rerr = s.validateTree(ctx, doc, unparsed, lang, maxErrors)
	mem.Release() // the result holds texts and places, no node (not after a panic)
	return res, rerr
}

// ValidateDocument is ValidateOptsCtx for a parsed document, which it only
// reads. The verdict is that of the document's text: a DTD is read again, for
// it counts for less here than for the source of a transformation.
func (s *Schema) ValidateDocument(ctx context.Context, d *xmltree.Document, lang string, maxErrors int) (*Result, error) {
	if text, ok := d.Source(); ok {
		return s.ValidateOptsCtx(ctx, text, lang, maxErrors)
	}
	if !d.WellFormed() {
		return notWellFormed(errors.New("a document has exactly one document element and no text outside it")), nil
	}
	return s.validateTree(ctx, d.Root(), unparsedOf(d.Root()), lang, maxErrors)
}

func notWellFormed(err error) *Result {
	e := Error{Message: "instance not well-formed: " + err.Error()}
	if pe, ok := err.(*xmltree.ParseError); ok {
		e.Line, e.Col = pe.Line, pe.Col
	}
	return &Result{Valid: false, Errors: []Error{e}}
}

// validateTree validates the document doc, to whose nodes it does not write;
// unparsed are the names of its unparsed entities.
func (s *Schema) validateTree(ctx context.Context, doc *xmltree.Node, unparsed map[string]bool, lang string, maxErrors int) (res *Result, rerr error) {
	root := xmltree.RootElement(doc)
	if root == nil {
		return &Result{Valid: false, Errors: []Error{{Message: "no document element"}}}, nil
	}
	s = s.withHints(ctx, root)
	if err := ctx.Err(); err != nil { // the hinted documents may not be there
		return nil, fmt.Errorf("validation stopped: %w", err)
	}
	if err := s.checkLateHints(root); err != nil {
		return &Result{Valid: false, Errors: []Error{*err}}, nil
	}
	// Validate against a shallow copy so the ID/IDREF binding of this instance
	// stays private to this call (the component maps are read-only here).
	mem := s.takeMemory()
	res, rerr = s.validateIn(mem, ctx, doc, root, unparsed, lang, maxErrors)
	s.giveMemory(mem) // (not after a panic)
	return res, rerr
}

// validateIn is validateTree with the per-call copy of the Schema in mem.
func (s *Schema) validateIn(mem *callMemory, ctx context.Context, doc, root *xmltree.Node, unparsed map[string]bool, lang string, maxErrors int) (res *Result, rerr error) {
	local := &mem.schema
	local.noXSI = doc.BindsNoXSI()
	local.unparsed = unparsed
	if local.version == Version11 && local.hasAsserts {
		// Recorded only where assertTree can ever read them: see
		// Schema.hasAsserts.
		local.assertAnnos = map[*xmltree.Node]assertAnno{}
	}
	// Populated on THIS path too, although only ValidateNode writes the
	// supplied attributes back to a caller's tree (supplyDefaults): assertion
	// evaluation reads them as well, and the two entry points must reach the
	// identical verdict on the identical document — the invariant
	// TestValidateNodeMatchesValidate pins across 51,245 instances.
	local.coll = &collector{max: maxErrors}
	if ctx.Done() != nil {
		polls := 0
		local.interrupt = func() error {
			polls++
			if polls&255 == 0 && ctx.Err() != nil {
				return fmt.Errorf("validation stopped: %w", ctx.Err())
			}
			return nil
		}
		local.xpathInterrupt = func() error {
			if err := local.interrupt(); err != nil {
				panic(canceled{err})
			}
			return nil
		}
	}
	s = local
	finish := func() *Result {
		for _, e := range s.coll.errs {
			e.pickMessage(lang)
		}
		return &Result{Valid: false, Errors: s.coll.sorted()}
	}
	// Once an error is known, anything further the walk trips over (an
	// unsupported construct, a panic) must not turn that verdict into "no
	// verdict": the instance IS invalid, the list just ends early.
	defer func() {
		if r := recover(); r != nil {
			if len(s.coll.errs) == 0 {
				panic(r)
			}
			res, rerr = finish(), nil
		}
	}()
	// Registered after the recover above, so it runs first and a
	// cancellation is never mistaken for one more validation error.
	defer func() {
		if r := recover(); r != nil {
			c, ok := r.(canceled)
			if !ok {
				panic(r)
			}
			res, rerr = nil, c.err
		}
	}()
	if verr := s.validateElement(root); verr != nil && verr != errStopped {
		if errors.Is(verr, ErrUnsupported) {
			if len(s.coll.errs) > 0 {
				return finish(), nil
			}
			return nil, ErrUnsupported
		}
		if cont, ret := s.soft(verr, root); !cont && ret != errStopped {
			return nil, ret
		}
	}
	if len(s.coll.errs) > 0 {
		return finish(), nil
	}
	if verr := s.checkIDRefs(); verr != nil && verr != errStopped {
		return nil, verr
	}
	if len(s.coll.errs) > 0 {
		return finish(), nil
	}
	return &Result{Valid: true}, nil
}

// checkLateHints enforces XSD 1.0's rule on where schema location hints may
// appear (Structures §4.3.2): an xsi:schemaLocation or
// xsi:noNamespaceSchemaLocation on an element is an error when an element or
// attribute in a namespace it addresses already appeared before that element
// within the validation root (addB156/158; addB157's hint on the first
// element of its namespace is fine). A hint that repeats a namespace and
// location given earlier names nothing new and is no error (addB163; the
// suite's verdicts saying otherwise are all "queried"). XSD 1.1 dropped the
// rule, so it is a no-op there.
func (s *Schema) checkLateHints(root *xmltree.Node) *Error {
	if s.version != Version10 || noXSIBelow(root) || !hintBelow(root) {
		// A hint on the validation root itself is always the first thing
		// of its namespaces seen (nothing precedes it), so only a hint on
		// an element below the root can break the rule — and the walk that
		// records every namespace runs only when there is one.
		return nil
	}
	seen := map[string]bool{}      // namespaces of the elements and attributes so far
	hinted := map[[2]string]bool{} // {namespace, location} pairs hinted so far
	var lastSeen string            // the namespace recorded in seen last (see below)
	haveLast := false
	var walk func(el *xmltree.Node) *Error
	walk = func(el *xmltree.Node) *Error {
		var addressed [][2]string
		// Both hint attributes in one pass over the attributes (each the
		// first of its name, as el.Attr finds it), not one pass per hint for
		// every element of the instance.
		loc, hasLoc, noNS, hasNoNS := "", false, "", false
		for _, a := range el.Attrs {
			if a.Space() != xsiNS {
				continue
			}
			switch a.Local() {
			case "schemaLocation":
				if !hasLoc {
					loc, hasLoc = a.Value, true
				}
			case "noNamespaceSchemaLocation":
				if !hasNoNS {
					noNS, hasNoNS = a.Value, true
				}
			}
		}
		if hasLoc {
			f := xmltree.Fields(loc)
			for i := 0; i+1 < len(f); i += 2 {
				addressed = append(addressed, [2]string{f[i], f[i+1]})
			}
		}
		if hasNoNS {
			addressed = append(addressed, [2]string{"", xmltree.TrimSpace(noNS)})
		}
		for _, h := range addressed {
			first := !hinted[h]
			hinted[h] = true
			if ns := h[0]; seen[ns] && first {
				e := &Error{Line: int(el.Line), Col: int(el.Col), Path: s.coll.path(el),
					Message: fmt.Sprintf("a schema location hint for namespace %q comes after an element or attribute in that namespace (XSD 1.0 §4.3.2)", ns)}
				return e
			}
		}
		// Recording a namespace already recorded changes nothing, and almost
		// every element and attribute repeats the one just recorded — so that
		// one is remembered and only a different namespace reaches the map.
		if !haveLast || el.Space() != lastSeen {
			seen[el.Space()] = true
			lastSeen, haveLast = el.Space(), true
		}
		for _, a := range el.Attrs {
			if !haveLast || a.Space() != lastSeen {
				seen[a.Space()] = true
				lastSeen, haveLast = a.Space(), true
			}
		}
		for _, c := range el.Children {
			if c.Kind == xmltree.KindElement {
				if e := walk(c); e != nil {
					return e
				}
			}
		}
		return nil
	}
	return walk(root)
}

// noXSIBelow reports whether root is the document element of a parsed
// document that binds nothing to the xsi namespace (xmltree.Node.BindsNoXSI),
// so that no element below it can carry an attribute in it: hintBelow's
// answer without its walk. False whenever that is not known.
func noXSIBelow(root *xmltree.Node) bool {
	d := root.Parent
	return d != nil && d.Kind == xmltree.KindDocument && d.BindsNoXSI()
}

// hintBelow reports whether an element below el (not el itself) carries an
// xsi:schemaLocation or xsi:noNamespaceSchemaLocation attribute.
func hintBelow(el *xmltree.Node) bool {
	for _, c := range el.Children {
		if c.Kind != xmltree.KindElement {
			continue
		}
		for _, a := range c.Attrs {
			if a.Space() == xsiNS && (a.Local() == "schemaLocation" || a.Local() == "noNamespaceSchemaLocation") {
				return true
			}
		}
		if len(c.Children) > 0 && hintBelow(c) {
			return true
		}
	}
	return false
}

// withHints returns the schema that governs the instance with document element
// root: s itself, or, when the instance's xsi:schemaLocation hints supply schema
// documents beyond the compiled set, a new Schema of both. s is not changed: it
// may be validating other instances at the same time. Hints can only ADD
// components, and a broken hint never invalidates the instance
// (targetNS00101m1_p).
//
// The documents s was compiled from are not read again (Schema.loaded), and
// everything the hinted ones refer to is read behind s's file guard, like the
// hinted documents themselves. A hinted document's own relative references are
// resolved against its directory, not against baseDir (sourceDoc.dir).
func (s *Schema) withHints(ctx context.Context, root *xmltree.Node) *Schema {
	files := s.files.Fresh() // (a compiled Schema outlives the call)
	files.Network().Until(ctx)
	hinted := slices.DeleteFunc(s.hintDocs(root, files), s.holdsDoc)
	if len(hinted) == 0 {
		return s
	}
	if s.hinted != nil && files.Network() == nil {
		if h := s.hinted.Load(); h != nil && slices.Equal(h.docs, hinted) && s.current(h.schema, files) {
			return h.schema
		}
	}
	merged := slices.Concat(s.sourceDocs, hinted)
	ms, err := compile(ctx, merged, s.baseDir, s.version, false, files, s.loaded)
	if err != nil {
		return s
	}
	if s.hinted != nil && files.Network() == nil {
		s.hinted.Store(&hintedSchema{hinted, ms})
	}
	return ms
}

// hintedSchema is the Schema of a compiled one and the documents an instance named.
type hintedSchema struct {
	docs   []sourceDoc
	schema *Schema
}

// current reports whether every document that ms was compiled from beyond those of s
// still has the text it had then.
func (s *Schema) current(ms *Schema, files *fsaccess.Guard) bool {
	for path, d := range ms.loaded {
		if _, own := s.loaded[path]; own {
			continue
		}
		if text, err := files.ReadText(path); d.err != nil || err != nil || text != d.text {
			return false
		}
	}
	return true
}

// holdsDoc reports whether the hinted document is one s was compiled from, so
// that adding it gives the same schema again: a file the compile read, or a
// document of the same text whose references, if it has any, were resolved
// against the same directory. The empty schema set holds none: there a hinted
// document becomes the entry document.
func (s *Schema) holdsDoc(doc sourceDoc) bool {
	if len(s.sourceDocs) == 0 {
		return false
	}
	if d, ok := s.loaded[doc.path]; ok && d.err == nil {
		return true
	}
	dir := fileuri.Dir(doc.path)
	// The attribute's name stands in the text of every document that refers
	// to another one by location.
	noRefs := !strings.Contains(xmltree.DecodeBOM(doc.text), "schemaLocation")
	for _, d := range s.sourceDocs {
		if d.text == doc.text && (noRefs || fileuri.Clean(d.dir(s.baseDir)) == dir) {
			return true
		}
	}
	for path, d := range s.loaded {
		if d.err == nil && d.text == doc.text && (noRefs || fileuri.Dir(path) == dir) {
			return true
		}
	}
	return false
}

// hintDocs reads the schema documents referenced by the document element's
// xsi:schemaLocation / xsi:noNamespaceSchemaLocation whose namespaces the
// schema does not already hold components for, with their paths. Unreadable
// hints are ignored.
func (s *Schema) hintDocs(root *xmltree.Node, files *fsaccess.Guard) []sourceDoc {
	if s.baseDir == "" && files.Network() == nil {
		return nil
	}
	var locs []string
	if v, ok := root.Attr(xsiNS, "schemaLocation"); ok {
		f := xmltree.Fields(v)
		for i := 0; i+1 < len(f); i += 2 {
			locs = append(locs, f[i+1]) // a known namespace may still gain decls
		}
	}
	if v, ok := root.Attr(xsiNS, "noNamespaceSchemaLocation"); ok {
		locs = append(locs, xmltree.TrimSpace(v))
	}
	var out []sourceDoc
	for _, loc := range locs {
		path := fileuri.Clean(files.Resolve(s.baseDir, loc))
		if files.Unread(path) || s.baseDir == "" && !fileuri.IsRemote(path) {
			continue
		}
		if d, ok := s.loaded[path]; ok && d.err == nil {
			out = append(out, sourceDoc{d.text, path}) // part of the compiled set
			continue
		}
		data, err := files.ReadText(path)
		if err != nil {
			continue // hints are hints
		}
		out = append(out, sourceDoc{data, path})
	}
	return out
}

// bindID records that el carries an ID with value v, sourced from node src
// (the attribute node, or the element itself for content IDs). The SAME
// source repeating a value (one list value holding an ID twice) is never a
// conflict. Beyond that, 1.1 tolerates two bindings of one value on the SAME
// element (several ID attributes on one element are legal there); 1.0 keeps
// strict document-wide uniqueness (elemZ016, idConstrDefs00301m2_n: two
// same-valued ID children of one parent are duplicates).
func (t *idTable) bindID(v string, el, src *xmltree.Node, ver Version) error {
	if prev, ok := t.bound[v]; ok && prev.src != src && !t.elementScope {
		if ver != Version11 || prev.el != el {
			return invalidf("cvc-id.2", "duplicate ID value %q", v)
		}
	}
	t.bound[v] = idBinding{el: el, src: src}
	return nil
}

func (t *idTable) addRef(v string, at *xmltree.Node) { t.refs = append(t.refs, idRef{v, at}) }

// checkIDRefs resolves the collected IDREF values against the bound IDs.
func (s *Schema) checkIDRefs() error {
	for _, r := range s.ids.refs {
		if _, ok := s.ids.bound[r.value]; !ok {
			at := r.at
			if at.Kind == xmltree.KindAttribute {
				at = at.Parent
			}
			err := invalidf("cvc-id.1", "IDREF %q does not match any ID", r.value)
			if cont, ret := s.soft(err, at); !cont {
				return ret
			}
		}
	}
	return nil
}

// noteIDValues records the ID / IDREF values a validated simple value carries,
// so the document-level ID/IDREF binding can be checked once the whole instance
// has been assessed. bind is the element the ID binds to: the element carrying
// the attribute, or — for an ID in element content — that element's parent, so
// that several ID children of one element may share a value.
//
// The common answer — an atomic type that is none of these — is given by an
// inlined test (idLike, recorded with the type's cache); every other value
// goes through noteIDValuesSlow.
func (s *Schema) noteIDValues(st *SimpleType, value string, bind, src *xmltree.Node) error {
	// The ID table's presence is tested in the slow path: with it here the
	// test was over the inlining budget (check -gcflags=-m).
	if st == nil || st.cacheOK && !st.idLike {
		return nil
	}
	return s.noteIDValuesSlow(st, value, bind, src)
}

func (s *Schema) noteIDValuesSlow(st *SimpleType, value string, bind, src *xmltree.Node) error {
	if s.ids == nil {
		return nil
	}
	switch st.variety {
	case vAtomic:
		prim := st.resolvePrim()
		if prim != xpath.XSid && prim != xpath.XSidref && prim != xpath.XSentity {
			return nil // (and spare collapsing a value that may be megabytes long)
		}
		v := applyWhiteSpace("collapse", value)
		switch prim {
		case xpath.XSid:
			if bind == nil {
				return nil // root-content ID: nothing to bind to (idBindingParent)
			}
			return s.ids.bindID(v, bind, src, s.version)
		case xpath.XSidref:
			s.ids.addRef(v, src)
		case xpath.XSentity:
			// Structures 1.0 §3.14.4 clause 2.1 (1.1: §3.16.4), String Valid: an
			// ENTITY value names an unparsed entity of the instance's DTD.
			if !s.lenientEntities && !s.unparsed[v] {
				return invalidf("cvc-datatype-valid", "%q does not name an unparsed entity", v)
			}
		}
	case vList:
		if st.item == nil {
			return nil
		}
		// Recurse per item token: the item type may itself be a union whose
		// members carry ID/IDREF (id006/id007 — a list of union(ID, integer)).
		for _, tok := range xmlFields(value) {
			if err := s.noteIDValues(st.item, tok, bind, src); err != nil {
				return err
			}
		}
	case vUnion:
		// The value belongs to the first member type it validates against; only
		// that member decides whether it is an ID or an IDREF.
		for _, m := range st.members {
			if m.accepts(value, nil) {
				return s.noteIDValues(m, value, bind, src)
			}
		}
	}
	return nil
}

// markUnassessed records a subtree absorbed by a skip wildcard: identity
// constraints must not select into it (1.1; a no-op map keeps 1.0 semantics —
// the filter below is version-gated anyway).
func (s *Schema) markUnassessed(el *xmltree.Node) {
	if s.unassessed != nil && s.version == Version11 {
		s.unassessed[el] = true
		s.icVisible = [2]*xmltree.Node{}
	}
}

// icFilter drops identity-constraint-selected nodes that sit inside a
// skip-absorbed subtree (1.1 §3.11.4: only strictly-assessed nodes reach the
// target/qualified node set — wild101/102/103). Decided declaratively per
// ancestor step, because key tables are built before the subtree is validated.
//
// nodes is not written to (it may be the evaluator's own set, see
// evalNodes): the result is nodes itself when nothing is dropped, else a
// copy without the dropped ones.
func (s *Schema) icFilter(nodes []*xmltree.Node) []*xmltree.Node {
	if s.version != Version11 {
		return nodes
	}
	var out []*xmltree.Node
	for i, n := range nodes {
		if s.icNodeVisible(n) {
			if out != nil {
				out = append(out, n)
			}
			continue
		}
		if out == nil {
			out = make([]*xmltree.Node, i, len(nodes)-1)
			copy(out, nodes[:i])
		}
	}
	if out == nil {
		return nodes
	}
	return out
}

func (s *Schema) icNodeVisible(n *xmltree.Node) bool {
	// unassessed is empty for a document without a skip wildcard's child:
	// then the lookup is spared (a call, for every ancestor of every node).
	skipped := len(s.unassessed) > 0
	for cur := n; cur != nil && cur.Kind == xmltree.KindElement && cur != s.icVisible[0] && cur != s.icVisible[1]; cur = cur.Parent {
		if skipped && s.unassessed[cur] {
			return false
		}
		par := cur.Parent
		if par == nil || par.Kind != xmltree.KindElement {
			break
		}
		pt, ok := s.elementTypeOf(par).(*ComplexType)
		if !ok {
			continue
		}
		nn := nameOf(cur)
		// The parent type's declared children and skip wildcards (open
		// content included), as validateChildren sees them — childModelOf
		// keeps them for the call.
		cm := s.childModelOf(pt)
		if _, declared := cm.declAgain(nn); declared {
			continue
		}
		// Mirror validateChildren's attribution order: a skip wildcard absorbs
		// the child BEFORE the global-declaration fallback is consulted.
		if matchesAnyWildcard(cm.skipWc, nn) {
			return false
		}
	}
	s.icVisible = [2]*xmltree.Node{n, n.Parent}
	return true
}

// annotateAssertType records the type a simple-typed element's or attribute's
// content validated against, feeding the typed-XDM view of later assertion
// evaluations (assert018/assert022). Unions stay untyped.
//
// A LIST is recorded as such (assertAnno.list): its typed value is a SEQUENCE
// of item-typed values, which one primitive cannot describe — the same reframe
// Node.ListTyped applies everywhere else, and without it an assertion reading
// a list-valued attribute sees ONE untyped string holding every token. The
// W3C's own schema-for-xslt30.xsd depends on the distinction: its
// xsl:transform assertion is `every $prefix in (@exclude-result-prefixes...)
// satisfies ... = in-scope-prefixes(.)`, and @exclude-result-prefixes is
// declared xsl:prefix-list, an xs:list — so with the whole attribute
// atomizing to the single string "xs csv" no conformant stylesheet using two
// prefixes could ever satisfy it.
func (s *Schema) annotateAssertType(el *xmltree.Node, st *SimpleType) {
	if st == nil || el == nil || s.assertAnnos == nil || s.assertOpen == 0 {
		// Nothing records annotations on this path, or nothing recorded now
		// would ever be read (see setAssertAnno), so the union resolution
		// below — which re-validates against each member — would be pure
		// cost. This test is inlined at the call sites; the recording is
		// annotateAssertTypeSlow.
		return
	}
	s.annotateAssertTypeSlow(el, st)
}

func (s *Schema) annotateAssertTypeSlow(el *xmltree.Node, st *SimpleType) {
	// A UNION's typed value is an instance of whichever MEMBER actually
	// accepted the lexical form (XDM 3.1 §3.3.1.2), so it is the member — not
	// the union — that decides between one atomic value and a list's sequence.
	// The same "first member that accepts wins" resolution typeAnnoForNode
	// already uses for the annotation written onto a real tree; a member that
	// is itself a union keeps the old conservative "record nothing".
	//
	// schema-for-xslt30.xsd needs exactly this: @exclude-result-prefixes is
	// xsl:prefix-list-or-all, a union of the xs:list xsl:prefix-list with an
	// enumeration of "#all".
	if st.variety == vUnion {
		text, supplied := s.suppliedText[el]
		if !supplied {
			text = el.StringValue()
		}
		m := acceptingUnionMember(st, text, el)
		if m == nil {
			return
		}
		st = m
	}
	if st.variety == vList {
		it := listItemSimpleType(st)
		if it == nil {
			return
		}
		p := listItemPrim(it)
		if p == 0 {
			return
		}
		s.setAssertAnno(el, assertAnno{prim: int32(p), list: true})
		if item := s.listItemTypeName(st); item != nil {
			if s.assertListItems == nil {
				s.assertListItems = map[*xmltree.Node]*xmltree.SchemaTypeName{}
			}
			s.assertListItems[el] = item
		}
		return
	}
	if st.variety != vAtomic {
		return
	}
	if p := st.resolvePrim(); p != 0 {
		s.setAssertAnno(el, assertAnno{prim: int32(p)})
	}
}

// listItemPrim is the built-in primitive every token of a list whose item type
// is it atomizes through, or 0 when no single primitive covers them all.
//
// An ATOMIC item type simply resolves. A UNION item type is the case that
// matters in practice — xsl:prefix-list's item type is xsl:prefix-or-default,
// a union of xs:NCName with an enumeration of "#default" — and it is only
// answerable at all because one TypeAnno describes every token of the list:
// so the members must AGREE on a primitive (here both are xs:string), and
// when they do not, this reports 0 and the list is left unannotated, exactly
// as before. That is the conservative answer, never a guessed one.
func listItemPrim(it *SimpleType) xpath.AtomType {
	return listItemPrimIn(it, 0)
}

func listItemPrimIn(it *SimpleType, depth int) xpath.AtomType {
	if it == nil || depth > 8 {
		return 0
	}
	switch it.variety {
	case vAtomic:
		return it.resolvePrim()
	case vUnion:
		var got xpath.AtomType
		allStrings := true
		for cur := it; cur != nil; cur = cur.base {
			for _, m := range cur.members {
				p := listItemPrimIn(m, depth+1)
				if p == 0 {
					return 0
				}
				if !isStringFamily(p) {
					allStrings = false
				}
				if got == 0 {
					got = p
				} else if got != p {
					got = -1 // members disagree
				}
			}
			if len(cur.members) > 0 {
				break
			}
		}
		if got != -1 {
			return got
		}
		// The members disagree, and one TypeAnno describes EVERY token of the
		// list, so the only sound answer is a type they all derive from. Within
		// the string family that ancestor exists and is exact — xs:string is
		// the base of every one of them — so each token still casts, and the
		// item type's own NAME travels separately in ListItemType, keeping
		// `data(@a) instance of my:itemType*` answerable precisely.
		// xsl:prefix-list's item type is exactly this shape: a union of
		// xs:NCName with an enumeration restricting xs:token.
		//
		// Outside the string family there is no such ancestor to name without
		// inventing one, so the list is left unannotated — the conservative
		// answer this whole path has always given.
		if allStrings {
			return xpath.XSstring
		}
		return 0
	}
	// A list whose item type is itself a list is not a legal XSD type.
	return 0
}

// isStringFamily reports whether t is one of the built-in types derived from
// xs:string, so that xs:string is a genuine ancestor of it. Kept local rather
// than exported from internal/xpath: this is the only caller, and the list is
// closed by the XSD 1.1 built-in hierarchy itself.
func isStringFamily(t xpath.AtomType) bool {
	switch t {
	case xpath.XSstring, xpath.XSnormalizedString, xpath.XStoken, xpath.XSlanguage,
		xpath.XSname, xpath.XSncname, xpath.XSid, xpath.XSidref, xpath.XSentity,
		xpath.XSnmtoken:
		return true
	}
	return false
}

// idBindingParent returns the element an ID carried as el's *content* binds to,
// or nil for the document element: with no parent ELEMENT the ID binds nothing
// at all — it establishes no binding an IDREF could resolve against
// (s3_3_4ii26i/ii27i: idref_attr pointing at a root-content ID is dangling).
func idBindingParent(el *xmltree.Node) *xmltree.Node {
	if el.Parent != nil && el.Parent.Kind == xmltree.KindElement {
		return el.Parent
	}
	return nil
}

// validateElement validates a top-level (document) element against its global
// declaration.
// stampLoc gives err a source location — the innermost element being assessed
// when it occurred — if it doesn't already carry one. validateElement and
// validateElementAgainst are the two entry points every instance element (root
// and every descendant, via validateChildren's recursive calls back into
// validateElementAgainst) flows through, so deferring this there gives every
// instance-validation *Error a Line/Col without touching each of the ~150
// invalidf call sites individually. The deepest failing element stamps first;
// an ancestor's defer then sees Line/Col already set and leaves it alone.
func stampLoc(err *error, el *xmltree.Node, c *collector) {
	if *err == nil {
		return
	}
	var e *Error
	if errors.As(*err, &e) {
		if e.Line == 0 && e.Col == 0 {
			e.Line, e.Col = int(el.Line), int(el.Col)
		}
		if e.Path == "" {
			e.Path = c.path(el)
		}
		if e.more != nil {
			e.Message += e.more()
			e.more = nil
		}
	}
}

// errAbstractElement enforces cvc-elt.2, for an element governed by a global
// declaration: the document element, or one that a wildcard admitted.
func errAbstractElement(decl *ElementDecl) error {
	if !decl.abstract {
		return nil
	}
	return invalidf("cvc-elt.2", "abstract element %s cannot appear directly", decl.name)
}

func (s *Schema) validateElement(el *xmltree.Node) (err error) {
	defer stampLoc(&err, el, s.coll)
	name := nameOf(el)
	decl, ok := s.elements[name]
	if !ok {
		// A document element with no governing declaration may still be assessed
		// against an explicit xsi:type (validation "as a type").
		if xt, hasType := el.Attr(xsiNS, "type"); hasType {
			t, err := s.resolveInstanceType(el, xt)
			if err != nil {
				return err
			}
			return s.validateAgainstType(t, el, nil)
		}
		return s.errNotDeclared(name, el)
	}
	if err := errAbstractElement(decl); err != nil {
		return err
	}
	return s.validateElementAgainst(decl, el)
}

// validateElementAgainst validates el against element declaration decl, honouring
// xsi:type, xsi:nil, and the declaration's identity constraints.
func (s *Schema) validateElementAgainst(decl *ElementDecl, el *xmltree.Node, extraFixed ...string) error {
	// The location is stamped on the way out by this wrapper, not by a
	// deferred call in the body: a defer per element validated cost more
	// than the call it arranged. A panic (cancellation, a limit) passes
	// through both the same way, with no error to stamp.
	err := s.validateElementAgainstIn(decl, el, extraFixed...)
	if err != nil {
		stampLoc(&err, el, s.coll)
	}
	return err
}

func (s *Schema) validateElementAgainstIn(decl *ElementDecl, el *xmltree.Node, extraFixed ...string) error {
	typ := decl.typ
	// The two xsi attributes this function reads are found in one pass over
	// the element's attributes (each the first of its name, as el.Attr finds
	// it) instead of a pass per attribute for every element.
	xt, hasType, hasNil := "", false, false
	if !s.noXSI { // a document with nothing in the xsi namespace has neither
		for _, a := range el.Attrs {
			if a.Space() != xsiNS {
				continue
			}
			switch a.Local() {
			case "type":
				if !hasType {
					xt, hasType = a.Value, true
				}
			case "nil":
				hasNil = true
			}
		}
	}
	if hasType {
		t, err := s.resolveInstanceType(el, xt)
		if err != nil {
			return err
		}
		// cvc-elt.4.3 (1.1: cvc-elt.4): an xsi:type must be validly derived from
		// the element's declared type, in 1.1 from the one that its type
		// alternatives select.
		declared := decl.typ
		if s.version == Version11 && len(decl.alternatives) > 0 {
			if alt := s.selectAlternativeType(decl, el); alt != nil {
				declared = alt
			}
		}
		if declared != nil && !derivesFrom(t, declared) {
			return invalidf("cvc-elt.4.3", "xsi:type is not derived from the declared type of %s", decl.name)
		}
		if m := blockedMethod(t, declared, decl.blocked); m != "" {
			return invalidf("cvc-elt.4.3", "xsi:type substitution by %s is blocked on %s", m, decl.name)
		}
		typ = t
	} else if s.version == Version11 && len(decl.alternatives) > 0 {
		// selectAlternativeType's own first test, made here so that the
		// call is spared for every element without alternatives.
		if alt := s.selectAlternativeType(decl, el); alt != nil {
			typ = alt // XSD 1.1 conditional type assignment
		}
	}
	nilled := false
	if hasNil && !decl.undeclared { // cvc-elt.3 is about a declaration (elemZ033b)
		// cvc-elt.3.1: xsi:nil may APPEAR only on a nillable element — its
		// value does not matter (elemO011, nillable00201m2).
		if !decl.nillable {
			return invalidf("cvc-elt.3.1", "element %s is not nillable", decl.name)
		}
		if isNilled(el) {
			// cvc-elt.3.2.1 (1.1: 3.2.3.1) demands no character children at
			// all, white space included (all004.n02).
			if elementHasContent(el) {
				return invalidf("cvc-elt.3.2.1", "nilled element %s must be empty", decl.name)
			}
			// cvc-elt.3.2.2: a nilled element must not carry a fixed value
			// constraint (addB065 — the suite places this error at instance
			// level, exactly as its own annotation says).
			if decl.hasFixed {
				return invalidf("cvc-elt.3.2.2", "nilled element %s has a fixed value constraint", decl.name)
			}
			nilled = true
		} else if v, _ := el.Attr(xsiNS, "nil"); checkPrimitiveLexical(xpath.XSboolean, xmltree.TrimSpace(v)) != nil {
			// cvc-elt.3.2.2: neither false nor true
			return invalidf("cvc-datatype-valid", "xsi:nil=%q is not a valid xs:boolean", v)
		}
	}

	// Build this element's key/unique tables, extending the in-scope set for any
	// keyref in this element or its descendants. own holds only the tables
	// whose scope element is THIS element: a keyref resolves against the node
	// table at its own scope, and tables propagate UPWARD only — a key on an
	// ancestor is not visible to a descendant's keyref (idZ010, addB049, TSTF).
	// own stays nil for an element declared without constraints,
	// nearly every element: a map made for each would draw a hash seed from
	// the runtime's random source (see ctSeen in content.go).
	var own *icScope
	if len(decl.constraints) > 0 {
		var err error
		if own, err = s.openScope(decl, el); err != nil {
			return err
		}
	}

	if nilled {
		// cvc-type still applies to a nilled element — only the VALUE checks
		// are waived (typeDef01201m/01202m: an undeclared attribute stays an
		// error even under xsi:nil) — and so do the identity constraints
		// around it (cvc-elt clause 6). The fixed-value checks below do not
		// concern it: cvc-elt.3.2.2 left no fixed value.
		if err := s.assessNilledElement(typ, el); err != nil {
			return err
		}
		// The element is nilled and its type accepts it: record the XDM
		// [nilled] property for the in-place annotation path. It keeps its
		// type annotation (noted by assessNilledElement) — nilled says the
		// element has no value, not that it has no type.
		s.noteNodeNilled(el)
	} else if err := s.validateAgainstType(typ, el, decl); err != nil {
		if own == nil {
			return err
		}
		// The keyrefs of the element are checked all the same.
		if cont, ret := s.soft(err, el); !cont {
			return ret
		}
		return s.closeScope(decl, el, own)
	}

	// cvc-elt.5.2.2.2: an element with a fixed value constraint and simple content
	// must have that exact value (compared in the type's value space). When the
	// content model holds several same-named declarations with different fixed
	// values and attributeDecls could not tell which one governs the element,
	// matching any of them is enough (extraFixed).
	// cvc-elt.5.2.2.1: an element with a fixed value must have no element
	// children at all, whatever its type (an element-only one can govern it
	// through xsi:type or a type alternative).
	if decl.hasFixed && hasChildElements(el) {
		return invalidf("cvc-elt.5.2.2.1", "element %s has a fixed value and must have no element children", decl.name.Local)
	}
	// cvc-elt.5.1.1: where the value constraint supplies the content and
	// xsi:type the type, the one must be a valid default for the other. (A
	// type alternative is no instance-specified type, and clause 5.1 leaves
	// a nilled element out.)
	if hasType && !nilled && (decl.hasFixed || decl.hasDefault) && !elementHasContent(el) && !validDefaultFor(decl, typ, el) {
		return invalidf("cvc-elt.5.1.1", "the value constraint of element %s is not a valid default for its xsi:type", decl.name.Local)
	}
	// The clause has a case for simple content (compared by value, white space
	// normalized as the type says) and one for mixed content (the initial value
	// must match as it is written); xsi:type can also bring in an element-only
	// type, whose white space is not compared with anything.
	if decl.hasFixed && (isMixed(typ) || simpleContentType(typ) != nil) && !hasChildElements(el) && elementHasContent(el) {
		content := elementText(el)
		st := simpleContentType(typ)
		match := func(fixed string) bool {
			if st != nil {
				return st.fixedEqual(content, fixed, el, decl.vcScope)
			}
			return content == fixed
		}
		eq := match(decl.fixed)
		for _, alt := range extraFixed {
			eq = eq || match(alt)
		}
		if !eq {
			return invalidf("cvc-elt.5.2.2.2", "element %s must have its fixed value %s, not %s", decl.name.Local, xpath.ShortText(decl.fixed), xpath.ShortText(content))
		}
	}

	if own != nil {
		return s.closeScope(decl, el, own)
	}
	return nil
}

// icScope is what an element with identity constraints of its own keeps while
// its content is validated: its key and unique tables, and the number of node
// tables (Schema.icTables) there were before it.
type icScope struct {
	tables []icTable // read by the keyrefs of the element: kept if it has any
	mark   int
}

func (o *icScope) table(name xname) *keyTable {
	for _, t := range slices.Backward(o.tables) {
		if t.name == name {
			return t.tbl
		}
	}
	return nil
}

// openScope builds the key and unique tables of el.
func (s *Schema) openScope(decl *ElementDecl, el *xmltree.Node) (*icScope, error) {
	own := &icScope{mark: len(s.icTables)}
	refs := slices.ContainsFunc(decl.constraints, func(ic *identityConstraint) bool { return ic.kind == "keyref" })
	if s.icHost == nil && refs {
		s.icHost = el
	}
	for _, ic := range decl.constraints {
		if ic.kind == "keyref" {
			continue
		}
		tbl, err := s.buildKeyTable(ic, el)
		if err != nil {
			return nil, err
		}
		if refs {
			own.tables = append(own.tables, icTable{el, ic.name, tbl})
		}
		if s.icHost != nil && s.icHost != el && ic.referred {
			s.icTables = append(s.icTables, icTable{el, ic.name, tbl})
		}
	}
	return own, nil
}

// closeScope checks the keyrefs of el, whose content has been validated.
func (s *Schema) closeScope(decl *ElementDecl, el *xmltree.Node, own *icScope) error {
	for _, ic := range decl.constraints {
		if ic.kind != "keyref" {
			continue
		}
		if err := s.checkKeyref(ic, el, own); err != nil {
			return err
		}
	}
	if s.icHost == el {
		clear(s.icTables)
		s.icTables, s.icHost, s.icIndexes = s.icTables[:0], nil, nil
	}
	return nil
}

// assessNilledElement runs the type checks that survive xsi:nil="true": the
// type must not be abstract (cvc-type 2), then the
// attribute assessment (cvc-type 3.1.1 for simple types, the full attribute
// rules for complex ones) and, in 1.1, the complex type's assertions. Content
// and value-constraint checks are waived.
func (s *Schema) assessNilledElement(typ Type, el *xmltree.Node) error {
	// A nilled element keeps its declared type annotation — only the VALUE
	// checks are waived, so the annotation is as real as any other element's.
	s.noteNodeType(el, typ)
	switch t := typ.(type) {
	case *SimpleType:
		for _, a := range el.Attrs {
			if isInstanceAttr(a.Space(), a.Local()) {
				continue
			}
			return invalidf("cvc-type.3.1.1", "attribute %s not allowed on a simple-typed element", a.Local())
		}
	case *ComplexType:
		if t.abstract {
			return invalidf("cvc-type.2", "type is abstract and cannot be used directly")
		}
		return s.assessNilledComplex(t, el)
	}
	return nil
}

// assessNilledComplex is validateComplex for a nilled element. XSD 1.1
// cvc-complex-type (Structures §3.4.4.2) waives only its clause 1, the
// content, for one: the attributes (clauses 2-4) and the assertions (clause
// 6) apply as to any element, and an assertion's $value is then the empty
// sequence (cvc-assertion 2.3.2, §3.13.4.1).
func (s *Schema) assessNilledComplex(ct *ComplexType, el *xmltree.Node) error {
	if s.assertAnnos == nil { // no assertions to evaluate (always so in 1.0)
		return s.validateAttributes(ct, el)
	}
	cm := s.childModelOf(ct)
	if len(cm.asserts) == 0 {
		return s.validateAttributes(ct, el)
	}
	// Open before the attributes are assessed: their annotations are
	// recorded only while an asserting element is.
	s.openAsserts(el)
	err := s.validateAttributes(ct, el)
	cont := err == nil
	if !cont {
		cont, err = s.soft(err, el)
	}
	if cont {
		err = s.checkAssertsIn(ct, el, cm, true)
	}
	s.assertOpen--
	if s.assertOpen == 0 {
		s.clearAssertAnnos()
	}
	return err
}

func (s *Schema) validateAgainstType(typ Type, el *xmltree.Node, decl *ElementDecl) error {
	if s.interrupt != nil {
		if err := s.interrupt(); err != nil {
			panic(canceled{err})
		}
	}
	// Every element reaches its governing type here, with xsi:type,
	// conditional type assignment and substitution already resolved — the one
	// place ValidateNode's annotation can learn what a node was ACTUALLY
	// assessed against (no-op on the Validate path; see noteNodeType).
	s.noteNodeType(el, typ)
	switch t := typ.(type) {
	case *SimpleType:
		if t == xsErrorType {
			return invalidf("cvc-type", "element %s must not occur like this: its type is xs:error, for which nothing is valid", el.Local())
		}
		for _, a := range el.Attrs {
			if isInstanceAttr(a.Space(), a.Local()) {
				continue
			}
			err := invalidf("cvc-type.3.1.1", "attribute %s not allowed on a simple-typed element", a.Local())
			if cont, ret := s.soft(err, el); !cont {
				return ret
			}
		}
		if hasChildElements(el) {
			return invalidf("cvc-type.3.1.2", "simple-typed element must not have child elements")
		}
		text := effectiveSimpleText(decl, el)
		if err := s.yearZeroOKSimple(t, text); err != nil {
			return err
		}
		if err := t.validateIn(text, el); err != nil {
			return err
		}
		s.noteSuppliedText(decl, el)
		s.annotateAssertType(el, t)
		return s.noteIDValues(t, text, idBindingParent(el), el)
	case *ComplexType:
		return s.validateComplex(t, el, decl)
	}
	return ErrUnsupported
}

// effectiveSimpleText returns the value to validate as an element's simple
// content. cvc-elt.5.1: an element with neither element nor character children
// but a default or fixed value constraint on its declaration takes the
// constraint value as its schema-normalized value. White space is character
// children: such an element keeps it as its value.
func effectiveSimpleText(decl *ElementDecl, el *xmltree.Node) string {
	// The content is looked at only for a declaration with a value
	// constraint (few have one): without one the answer is the text.
	if decl != nil && (decl.hasFixed || decl.hasDefault) && !elementHasContent(el) {
		if decl.hasFixed {
			return decl.fixed
		}
		if decl.hasDefault {
			return decl.def
		}
	}
	return elementText(el)
}

// constraintText is the {lexical form} of decl's value constraint: the value
// written in the schema, normalized as the declared type says (for content
// that is not simple, as xs:string: not at all). el resolves prefixes.
func constraintText(decl *ElementDecl, el *xmltree.Node) string {
	v := decl.def
	if decl.hasFixed {
		v = decl.fixed
	}
	st := simpleContentType(decl.typ)
	for st != nil && st.variety == vUnion {
		st = acceptingUnionMember(st, v, el)
	}
	if st == nil {
		return v
	}
	return applyWhiteSpace(st.effectiveWhiteSpace(), v)
}

// validDefaultFor reports whether decl's value constraint is a valid default
// for typ, the type el names with xsi:type (Element Default Valid
// (Immediate): 1.0 §3.3.6, 1.1 §3.3.6.2), as far as validating el against typ
// has not decided it: that the value is valid for simple content was checked
// there, and so was that a mixed type's particle is emptiable, since el
// matched it without children.
func validDefaultFor(decl *ElementDecl, typ Type, el *xmltree.Node) bool {
	if ct, ok := typ.(*ComplexType); ok && ct.kind != contentSimple {
		return ct.kind == contentMixed
	}
	// The value must be in the type's lexical space as it stands, without the
	// normalization an element's own content gets: " x " is no xs:token. (For
	// a list or union the validation's answer is kept.)
	st := simpleContentType(typ)
	if st == nil || st.variety != vAtomic {
		return true
	}
	v := constraintText(decl, el)
	return applyWhiteSpace(st.effectiveWhiteSpace(), v) == v
}

// noteSuppliedText records that decl's value constraint supplied el's simple
// content, for the assertions of the elements open around it and its own
// (see Schema.suppliedText).
func (s *Schema) noteSuppliedText(decl *ElementDecl, el *xmltree.Node) {
	if s.assertOpen == 0 || decl == nil || !(decl.hasFixed || decl.hasDefault) {
		return
	}
	s.noteSuppliedTextSlow(decl, el)
}

func (s *Schema) noteSuppliedTextSlow(decl *ElementDecl, el *xmltree.Node) {
	if elementHasContent(el) {
		return
	}
	if s.suppliedText == nil {
		s.suppliedText = map[*xmltree.Node]string{}
	}
	s.suppliedText[el] = constraintText(decl, el)
}

func (s *Schema) validateComplex(ct *ComplexType, el *xmltree.Node, decl *ElementDecl) error {
	kids := len(s.scratchBuf.kids)
	if s.assertAnnos == nil {
		err := s.validateComplexContent(ct, el, decl, nil)
		s.scratchBuf.kids = s.scratchBuf.kids[:kids]
		return err
	}
	// An annotation is read by assertTree alone, for the subtree of an
	// element whose type has assertions, once that element's content is
	// validated. So while no open element has assertions, nothing recorded
	// so far — this element's subtree included — is ever read again, and
	// the map is emptied rather than left to grow by one entry per
	// simple-typed node of the instance (a 200,000-record document put 2.4
	// million entries in it, rehashed on the way up and scanned by every
	// collection). clear keeps the buckets, so the map settles at the size
	// of the largest asserted subtree and allocates nothing further.
	cm := s.childModelOf(ct)
	open := len(cm.asserts) > 0
	if open {
		s.openAsserts(el)
	}
	err := s.validateComplexContent(ct, el, decl, cm)
	s.scratchBuf.kids = s.scratchBuf.kids[:kids]
	if open {
		s.assertOpen--
	}
	if s.assertOpen == 0 && (len(s.assertAnnos) > 0 || len(s.assertList) > 0) {
		s.clearAssertAnnos()
	}
	if s.assertOpen == 0 && len(s.suppliedText) > 0 {
		clear(s.suppliedText)
	}
	return err
}

// openAsserts counts el, whose type has assertions, as open: annotations are
// recorded from here until the matching decrement of assertOpen.
func (s *Schema) openAsserts(el *xmltree.Node) {
	if s.assertOpen == 0 {
		// The outermost asserting element: its descendants' annotations
		// are filed by order from here (see Schema.assertList).
		s.assertBase, s.assertBaseTree = el.Order(), el.Tree()
	}
	s.assertOpen++
}

// clearAssertAnnos empties the recorded annotations, once no asserting
// element is open any more (see validateComplex).
func (s *Schema) clearAssertAnnos() {
	clear(s.assertAnnos)
	clear(s.assertListItems)
	clear(s.assertList)
	s.assertList = s.assertList[:0]
}

// assertAnnoIndex is n's index in Schema.assertList, or -1 for a node the
// list cannot hold (no asserting element is open, n is not of its tree, or
// not numbered after it): its annotation then goes to assertAnnos. The
// writer (setAssertAnno) and the reader (assertCopier.note) both ask here,
// so they agree on where an annotation is.
func (s *Schema) assertAnnoIndex(n *xmltree.Node) int {
	if s.assertBaseTree == 0 || n.Tree() != s.assertBaseTree {
		return -1
	}
	if i := n.Order() - s.assertBase; i > 0 {
		return i
	}
	return -1
}

// setAssertAnno records el's typed-XDM annotation for assertTree. While no
// element with assertions is open, nothing recorded would ever be read (see
// validateComplex), and annotateAssertType records nothing.
func (s *Schema) setAssertAnno(el *xmltree.Node, a assertAnno) {
	i := s.assertAnnoIndex(el)
	if i < 0 {
		s.assertAnnos[el] = a
		return
	}
	if i >= len(s.assertList) {
		if i >= cap(s.assertList) {
			grown := make([]assertAnno, i+1, max(2*cap(s.assertList), i+1, 64))
			copy(grown, s.assertList)
			s.assertList = grown
		} else {
			s.assertList = s.assertList[:i+1] // the tail is zero: cleared with the rest
		}
	}
	s.assertList[i] = a
}

// validateComplexContent is validateComplex proper; see there for the
// assertion-annotation bookkeeping around it. cm is ct's child model when
// the caller has looked it up already (nil otherwise): the model is memoised
// per type, and this element's validation looked it up three times.
func (s *Schema) validateComplexContent(ct *ComplexType, el *xmltree.Node, decl *ElementDecl, cm *childModel) error {
	if ct.abstract {
		if cont, ret := s.soft(invalidf("cvc-type.2", "type is abstract and cannot be used directly"), el); !cont {
			return ret
		}
	}
	if err := s.validateAttributes(ct, el); err != nil {
		if cont, ret := s.soft(err, el); !cont {
			return ret
		}
	}
	// The element children and whether any text child is more than white
	// space, both in one pass (contentElementOnly asked them separately).
	kids, nonWS := s.childElementsAndText(el)
	switch ct.kind {
	case contentEmpty:
		// An EMPTY content type opened by appliesToEmpty admits wildcard
		// children (s3_4_1v01, open009-013); character data stays forbidden.
		if s.effectiveOpenContent(ct) != nil {
			if nonWS {
				err := invalidf("cvc-complex-type.2.1", "open empty content admits no character data")
				if cont, ret := s.soft(err, el); !cont {
					return ret
				}
			}
			if err := s.validateChildrenIn(ct, el, kids, cm); err != nil {
				return s.afterModelError(err, ct, el, kids)
			}
			break
		}
		if len(kids) > 0 || nonWS {
			return invalidf("cvc-complex-type.2.1", "element must be empty")
		}
		// cvc-complex-type 2.1 (1.1: 1.1) forbids EVERY character information
		// item in empty content, white space included, in both versions
		// (open012.n3; no 1.0 case of the suite asks for tolerance).
		if elementHasContent(el) {
			return invalidf("cvc-complex-type.2.1", "empty content admits no character data at all")
		}
	case contentSimple:
		if len(kids) > 0 {
			return invalidf("cvc-complex-type.2.2", "simple content must not contain child elements")
		}
		if ct.simpleType != nil {
			text := effectiveSimpleText(decl, el)
			if err := s.yearZeroOKSimple(ct.simpleType, text); err != nil {
				return err
			}
			if err := ct.simpleType.validateIn(text, el); err != nil {
				return err
			}
			s.noteSuppliedText(decl, el)
			s.annotateAssertType(el, ct.simpleType)
			if err := s.noteIDValues(ct.simpleType, text, idBindingParent(el), el); err != nil {
				return err
			}
		}
	case contentElementOnly:
		if nonWS {
			err := s.errTextInContent(el)
			if cont, ret := s.soft(err, el); !cont {
				return ret
			}
		}
		// A model such as <xs:sequence/> IS the empty {content type} per the
		// mapping rules, so white space is not allowed there either
		// (open012.n3: "Invalid, even whitespace is not allowed"). With element
		// children the model itself says no.
		if len(kids) == 0 && !nonWS && elementHasContent(el) &&
			s.effectiveOpenContent(ct) == nil && s.emptyContentType(ct) {
			return invalidf("cvc-complex-type.2.1", "empty content admits no character data at all")
		}
		if err := s.validateChildrenIn(ct, el, kids, cm); err != nil {
			return s.afterModelError(err, ct, el, kids)
		}
	case contentMixed:
		if err := s.validateChildrenIn(ct, el, kids, cm); err != nil {
			return s.afterModelError(err, ct, el, kids)
		}
	}
	return s.checkAssertsIn(ct, el, cm, false)
}

// yearZeroPrim reports whether yearZeroOKSimple has anything to check for a value
// of primitive prim (for a list or a union: of its item or a member).
func yearZeroPrim(prim xpath.AtomType) bool {
	switch prim {
	case xpath.XSdate, xpath.XSdateTime, xpath.XSgYear, xpath.XSgYearMonth, xpath.XSfloat, xpath.XSdouble, xpath.XSanyURI:
		return true
	}
	return false
}

// yearZeroOKSimple rejects what XSD 1.0 has not in the lexical space of a type and
// 1.1 has: the year 0000 in the date family (1.1 adopts the proleptic calendar
// where it is valid), "+INF", an xs:anyURI that is no URI reference (Part 2
// §3.2.17.1). A type the compile pass cached answers without resolving its
// primitive.
func (s *Schema) yearZeroOKSimple(st *SimpleType, raw string) error {
	if s.version != Version10 || st.cacheOK && !st.yearZero {
		return nil // inlined at the call sites; the rule itself is below
	}
	return s.yearZeroOKSlow(st, raw)
}

func (s *Schema) yearZeroOKSlow(st *SimpleType, raw string) error {
	if st.variety != vAtomic {
		if !strings.Contains(raw, "0000") && !strings.Contains(raw, "+INF") &&
			validAnyURI10(raw) && (st.variety == vUnion || !strings.Contains(raw, ":")) {
			return nil
		}
		if st.variety == vList {
			if st.item != nil {
				for _, it := range xmlFields(raw) {
					if err := s.yearZeroOKSimple(st.item, it); err != nil {
						return err
					}
				}
			}
			return nil
		}
		// A union: a value of a member counts only if the member has it in 1.0.
		var first error
		for _, m := range st.scan() {
			if !m.accepts(raw, nil) {
				continue
			}
			err := s.yearZeroOKSimple(m, raw)
			if err == nil {
				return nil
			}
			if first == nil {
				first = err
			}
		}
		return first // nil when no member takes the value: validateIn reports that
	}
	switch st.resolvePrim() {
	case xpath.XSdate, xpath.XSdateTime, xpath.XSgYear, xpath.XSgYearMonth:
		v := xmltree.TrimSpace(raw)
		v = strings.TrimPrefix(v, "-")
		if strings.HasPrefix(v, "0000") {
			return invalidf("cvc-datatype-valid", "year 0000 is not a valid year in XSD 1.0")
		}
	case xpath.XSfloat, xpath.XSdouble:
		// "+INF" entered the float/double lexical space only in 1.1
		// (float018/double018; the 1.1-valid twins are version-gated).
		if xmltree.TrimSpace(raw) == "+INF" {
			return invalidf("cvc-datatype-valid", "\"+INF\" is not a valid float/double lexical in XSD 1.0")
		}
	case xpath.XSanyURI:
		if v := collapseWhiteSpace(raw); !validAnyURI10(v) {
			return invalidf("cvc-datatype-valid", "%q is not a valid xs:anyURI in XSD 1.0", v)
		}
	}
	return nil
}

// contextTypeOK reports a child taken by a strict or lax wildcard whose type,
// given by xsi:type or its global declaration, is not derived from tc, the type
// the content model declares for its name.
func (s *Schema) contextTypeOK(tc Type, kid *xmltree.Node, nn xname) error {
	var tg Type
	if xt, ok := kid.Attr(xsiNS, "type"); ok {
		t, err := s.resolveInstanceType(kid, xt)
		if err != nil {
			return err
		}
		tg = t
	} else if g, ok := s.elements[nn]; ok {
		tg = g.typ
	}
	if tg != nil && tc != nil && !derivesFrom(tg, tc) {
		return invalidf("cvc-assess-elt",
			"element %s: governing type is not validly derived from its context-determined type", nn)
	}
	return nil
}

// contextType is the ·locally declared type· of an element named nn in ct, whose
// child model is cm (Structures 1.1 §3.4.4.1): that of the like-named particle
// of its content model or, a restriction having dropped it, of the nearest base
// that has one. nil: none.
func (s *Schema) contextType(ct *ComplexType, cm *childModel, nn xname) Type {
	if d, ok := cm.decl(nn); ok {
		return d.typ
	}
	if !cm.baseTypesDone {
		cm.baseTypesDone = true
		for c, n := ct, 0; n < maxDerivation; n++ {
			base, ok := c.baseType.(*ComplexType)
			if !ok || base == nil || base == c {
				break
			}
			decls := map[xname]*ElementDecl{}
			s.contentDecls(s.effectiveParticle(base), decls)
			for name, d := range decls {
				if _, have := cm.baseTypes[name]; !have {
					if cm.baseTypes == nil {
						cm.baseTypes = map[xname]Type{}
					}
					cm.baseTypes[name] = d.typ
				}
			}
			c = base
		}
	}
	return cm.baseTypes[nn]
}

// childModel is the static, per-complex-type part of validateChildren: what
// it used to recompute (five maps and three walks of the particle tree) for
// every element of the instance.
type childModel struct {
	baseTypes     map[xname]Type // contextType's, of the base types
	baseTypesDone bool
	p             *particle
	oc            *openContent
	decls         map[xname]*ElementDecl
	// declList holds decls as a list when it is small (smallDeclList): most
	// content models declare a handful of names, which a comparison per
	// entry finds faster than hashing the two strings of every child's name.
	// It lives in the childModel itself, so a model costs no allocation
	// beyond the one it already is. The entries are in the order the
	// particle declares the names, and the scan starts after the entry found
	// last (next): the children of a sequence arrive in that order, so the
	// first comparison finds the next child. A hint only, so a wrong one
	// costs comparisons, never the answer.
	declList [smallDeclList]declEntry
	nDecls   int // entries of declList in use; 0 when decls is larger (or empty)
	next     int // the entry decl compares first
	last     int // the entry declAgain found last
	// uniqueDecls: every element particle of the model is the declaration
	// decls holds for its name (no two particles of one name with different
	// declarations), so the declaration the matcher matched a child by
	// under its own name is decl's answer for that name (bigRun.decls).
	uniqueDecls bool
	// split holds the names whose declaration in decls need not be the one
	// governing a child (declmatch.go), nil for nearly every model.
	split                   map[xname]bool
	fixedsByName            map[xname][]string
	skipWc, laxWc, strictWc []*wildcard
	asserts                 []*assertion // the type's effective assertions (1.1)
	reads                   *xpath.Reads // what they read below the element (nil: anything)
}

type declEntry struct {
	name xname
	decl *ElementDecl
}

// smallDeclList is the largest decls a childModel also keeps as a list.
const smallDeclList = 8

// decl is decls[nn] (see declList).
func (cm *childModel) decl(nn xname) (*ElementDecl, bool) {
	if n := cm.nDecls; n > 0 {
		i := cm.next
		for k := 0; k < n; k++ {
			if e := &cm.declList[i]; e.name == nn {
				if i++; i == n {
					i = 0
				}
				cm.next = i
				return e.decl, true
			}
			if i++; i == n {
				i = 0
			}
		}
		return nil, false
	}
	d, ok := cm.decls[nn]
	return d, ok
}

// declAgain is decl for a caller that asks for the same few names over and
// over (the identity-constraint evaluation resolving the type of every
// target's field): the scan starts at the entry found last, so a repeated
// name is the first comparison, and leaves decl's rotation alone.
func (cm *childModel) declAgain(nn xname) (*ElementDecl, bool) {
	if n := cm.nDecls; n > 0 {
		i := cm.last
		for k := 0; k < n; k++ {
			if e := &cm.declList[i]; e.name == nn {
				cm.last = i
				return e.decl, true
			}
			if i++; i == n {
				i = 0
			}
		}
		return nil, false
	}
	d, ok := cm.decls[nn]
	return d, ok
}

// listDecls fills cm.declList with cm.decls' names in the order p declares
// them (contentDecls' walk), each once.
func (s *Schema) listDecls(p *particle, cm *childModel) {
	if p == nil {
		return
	}
	switch t := p.term.(type) {
	case *ElementDecl:
		for i := range cm.declList[:cm.nDecls] {
			if cm.declList[i].name == t.name {
				return
			}
		}
		cm.declList[cm.nDecls] = declEntry{t.name, cm.decls[t.name]}
		cm.nDecls++
	case *modelGroup:
		for _, sub := range t.particles {
			s.listDecls(sub, cm)
		}
	}
}

// checkMatchDecls (XSD_CHECK_DECLS=1) makes validateChildrenRec compare
// every declaration the matcher recorded with the model's lookup of the
// child's name, which it must equal; the conformance suites are run with it
// on when the matcher or the model changes.
var checkMatchDecls = os.Getenv("XSD_CHECK_DECLS") == "1"

// uniqueDecls reports whether every element particle under p is the
// declaration decls holds for its name (contentDecls keeps the last one).
func uniqueDecls(p *particle, decls map[xname]*ElementDecl) bool {
	if p == nil {
		return true
	}
	switch t := p.term.(type) {
	case *ElementDecl:
		return decls[t.name] == t
	case *modelGroup:
		for _, sub := range t.particles {
			if !uniqueDecls(sub, decls) {
				return false
			}
		}
	}
	return true
}

// childModelOf returns ct's childModel, from the per-call cache when there is
// one.
func (s *Schema) childModelOf(ct *ComplexType) *childModel {
	if cm, ok := s.childModels[ct]; ok {
		return cm
	}
	cm := &childModel{p: s.effectiveParticle(ct), oc: s.effectiveOpenContent(ct)}
	cm.decls = map[xname]*ElementDecl{}
	s.contentDecls(cm.p, cm.decls)
	cm.uniqueDecls = len(cm.decls) > 0 && uniqueDecls(cm.p, cm.decls)
	if len(cm.decls) > 0 && (!cm.uniqueDecls || len(s.substMembers) > 0) {
		cm.split = s.splitNames(cm.p, cm.decls)
	}
	if n := len(cm.decls); n > 0 && n <= smallDeclList {
		// In particle order (see declList), each name once, with the
		// declaration the map holds for it.
		s.listDecls(cm.p, cm)
	}
	cm.fixedsByName = map[xname][]string{}
	collectFixedsByName(cm.p, cm.fixedsByName, map[*modelGroup]bool{})
	collectWildcards(cm.p, "skip", &cm.skipWc)
	collectWildcards(cm.p, "lax", &cm.laxWc)
	collectWildcards(cm.p, "strict", &cm.strictWc)
	if s.version == Version11 && s.hasAsserts {
		cm.asserts = s.effectiveAsserts(ct)
		cm.reads = readsOf(cm.asserts)
	}
	if oc := cm.oc; oc != nil && oc.wc != nil {
		// Children admitted by the open-content wildcard are assessed per its
		// processContents, exactly like model wildcards.
		switch oc.wc.process {
		case "skip":
			cm.skipWc = append(cm.skipWc, oc.wc)
		case "lax":
			cm.laxWc = append(cm.laxWc, oc.wc)
		default:
			cm.strictWc = append(cm.strictWc, oc.wc)
		}
	}
	if s.childModels != nil {
		s.childModels[ct] = cm
	}
	return cm
}

// validateChildren checks the child element sequence against the content model
// and recursively validates each child against its governing declaration.
// validateChildrenIn is validateChildren given ct's child model when the
// caller holds it (nil: looked up here).
func (s *Schema) validateChildrenIn(ct *ComplexType, el *xmltree.Node, kids []*xmltree.Node, cm *childModel) error {
	if cm == nil {
		cm = s.childModelOf(ct)
	}
	// The matcher records the declaration it matched each child by
	// (bigRun.decls) in a region of the per-call stack, which the loop
	// below reads in place of decl's lookup of the same name; a child it
	// did not record (another matcher decided, a substitution-group
	// member) is looked up as before. The region outlives the children's
	// own validation, which takes regions of its own above it, and is
	// given back when this element is done.
	if sc := s.scratchSpace(); sc != nil && (cm.uniqueDecls || cm.split != nil) && len(kids) > 0 {
		base := len(sc.declStack)
		sc.declStack = slices.Grow(sc.declStack, len(kids))[:base+len(kids)]
		rec := sc.declStack[base:]
		clear(rec)
		err := s.validateChildrenRec(ct, el, kids, cm, rec)
		sc.declStack = sc.declStack[:base]
		return err
	}
	return s.validateChildrenRec(ct, el, kids, cm, nil)
}

// validateChildrenRec is validateChildrenIn given the region the matcher
// records the children's declarations in (nil: none; see there).
func (s *Schema) validateChildrenRec(ct *ComplexType, el *xmltree.Node, kids []*xmltree.Node, cm *childModel, rec []*ElementDecl) error {
	p, oc := cm.p, cm.oc
	var matched, ok bool
	if rec != nil {
		sc := &s.scratchBuf
		sc.matchDecls = rec
		matched, ok = s.contentMatchesOpen(p, kids, oc)
		sc.matchDecls = nil
	} else {
		matched, ok = s.contentMatchesOpen(p, kids, oc)
	}
	if !ok {
		return ErrUnsupported // pathological content model — no verdict
	}
	if !matched {
		if s.coll == nil {
			return s.errContentModel(el, p, kids)
		}
		// Collecting: say precisely what is wrong when that can be worked out
		// (a model the explainer can express); the generic message is
		// the fallback.
		if cards := s.cardinalityErrors(el, p, kids, oc); len(cards) > 0 {
			for _, ce := range cards {
				if cont, ret := s.soft(ce, el); !cont {
					return ret
				}
			}
			return errModelMismatch
		}
		if cont, ret := s.soft(s.errContentModel(el, p, kids), el); !cont {
			return ret
		}
		return errModelMismatch
	}
	if cm.split != nil {
		if rec == nil {
			rec = make([]*ElementDecl, len(kids))
		}
		s.attributeDecls(cm, kids, rec)
	}
	fixedsByName := cm.fixedsByName
	skipWc, laxWc, strictWc := cm.skipWc, cm.laxWc, cm.strictWc
	wilds := len(skipWc) > 0 || len(laxWc) > 0 || len(strictWc) > 0
	// What takes each child, asked for when its name leaves that open.
	var takers []term
	for i, kid := range kids {
		nn := nameOf(kid)
		d, ok := (*ElementDecl)(nil), false
		if rec != nil && rec[i] != nil {
			d, ok = rec[i], true // the matcher's record (see validateChildrenIn)
			if checkMatchDecls && cm.split == nil && cm.decls[nn] != d {
				panic(fmt.Sprintf("xsd: recorded declaration of %v differs from the model's", nn))
			}
		} else {
			d, ok = cm.decl(nn)
		}
		skip, lax, strict := false, false, false
		if wilds && (rec == nil || rec[i] == nil) {
			skip, lax, strict = matchesAnyWildcard(skipWc, nn), matchesAnyWildcard(laxWc, nn), matchesAnyWildcard(strictWc, nn)
			// The name leaves it open which particle takes the child if it is an
			// element's (its own, or by substitution) and a wildcard's, or that of
			// wildcards of several kinds; the model and the children before it say
			// (modelauto.go).
			if (skip || lax || strict) && (ok || len(s.substMembers) > 0 || skip && lax || skip && strict || lax && strict) {
				if takers == nil {
					takers = s.takers(p, oc, kids)
				}
				switch t := takers[i].(type) {
				case *ElementDecl:
					skip, lax, strict = false, false, false
					if t.name != nn {
						d, ok = nil, false // a member of t's substitution group
					}
				case *wildcard:
					skip, lax, strict = t.process == "skip", t.process == "lax", t.process != "skip" && t.process != "lax"
					ok = false
				}
			}
		}
		if ok {
			snap := s.collected()
			// The fixed values by name are an empty map for most models:
			// looked up only when there are any (a lookup in an empty map
			// is still a call).
			var fixeds []string
			if len(fixedsByName) > 0 && (cm.split == nil || rec[i] == nil) {
				fixeds = fixedsByName[nn]
			}
			// validateElementAgainst's body, not a call to it: a frame per
			// child validated for a wrapper that does nothing without an error.
			var err error
			if d.abstract { // (XSD 1.1: takesName)
				err = errAbstractElement(d)
			} else {
				err = s.validateElementAgainstIn(d, kid, fixeds...)
			}
			if err != nil {
				stampLoc(&err, kid, s.coll)
			}
			if err != nil || s.collected() > snap {
				if err == errStopped {
					return err
				}
				if err != nil {
					if cont, ret := s.soft(err, kid); !cont {
						return ret
					}
				}
			}
			continue
		}
		// A child matched by a processContents="skip" wildcard is not assessed.
		if skip {
			s.markUnassessed(kid)
			continue
		}
		var tc Type
		if s.version == Version11 && (lax || strict) {
			// Element Declarations Consistent for what a wildcard takes, a rule of
			// 1.1 (cvc-complex-type 5; wild062.n1-n3, wild063, wild068.n1,
			// s3_8_6v01i/ii01i): the child's type must be derived from the one
			// declared here for its name.
			if tc = s.contextType(ct, cm, nn); tc != nil {
				if err := s.contextTypeOK(tc, kid, nn); err != nil {
					if cont, ret := s.soft(err, kid); !cont {
						return ret
					}
					continue
				}
			}
		}
		// Substitution-group member or a strict/lax wildcard match: its own global
		// declaration governs, if one exists.
		if g, ok := s.elements[nn]; ok {
			err := errAbstractElement(g)
			if err == nil {
				err = s.validateElementAgainst(g, kid)
			}
			if err != nil {
				if cont, ret := s.soft(err, kid); !cont {
					return ret
				}
			}
			continue
		}
		if err := s.assessUndeclared(kid, nn, tc, strict); err != nil {
			if cont, ret := s.soft(err, kid); !cont {
				return ret
			}
		}
	}
	return nil
}

// assessUndeclared assesses an element a strict or lax wildcard admits and for
// which there is no declaration. An xsi:type that names a type governs it all
// the same (cvc-assess-elt, 1.0 §3.3.4 clause 1.2). Else a strict wildcard has
// asked for something that cannot be done, and under a lax one the element is
// governed by tc, the type its parent declares for its name (1.1, governing type
// definition 7), and without one ·laxly assessed· (clause 2): it has no type of its own, but its children are
// each assessed against their own global declaration where one can be found.
func (s *Schema) assessUndeclared(el *xmltree.Node, nn xname, tc Type, strict bool) error {
	if xt, ok := el.Attr(xsiNS, "type"); ok {
		if _, err := s.resolveInstanceType(el, xt); err == nil {
			return s.validateElementAgainst(&ElementDecl{name: nn, typ: tc, undeclared: true}, el)
		} else if strict {
			return err
		}
	}
	if strict {
		return invalidf("cvc-assess-elt", "element %s has no declaration to assess it against", nn)
	}
	if tc != nil {
		return s.validateElementAgainst(&ElementDecl{name: nn, typ: tc, undeclared: true}, el)
	}
	return s.laxAssessSubtree(el)
}

// laxAssessSubtree carries out ·lax assessment· (XSD 1.0 §3.3.4 clause 2)
// below an element that a lax wildcard admitted but no declaration governs:
// each descendant element is assessed against its own global declaration as
// soon as one can be found, and descended into otherwise.
//
// Without it a lax region is a black hole rather than a lenient one. An XSLT
// stylesheet validated against schema-for-xslt20.xsd is the standard case:
// literal result elements reach the sequence constructor through
// <xs:any namespace="##local" processContents="lax"/> and have no declaration
// of their own, so every xsl:* instruction nested inside one used to come out
// untyped — count(//schema-element(xsl:instruction)) gave 57 of the document's
// 108 instructions, exactly those with no literal result element above them
// (validation-0501/0601/0701).
//
// Its attributes are assessed the same way: one with a global declaration must
// be valid against it (1.1 §3.3.4.6: "the schema-validity of E's [attributes] and
// [children] is assessed as described in clause 2 and clause 3"; 1.0 §3.3.4, clause 2).
func (s *Schema) laxAssessSubtree(n *xmltree.Node) error {
	if len(n.Attrs) > 0 && len(s.attributes) > 0 {
		if err := s.validateAttributes(laxType, n); err != nil {
			return err
		}
	}
	for _, kid := range n.Children {
		if kid.Kind != xmltree.KindElement {
			continue
		}
		nn := nameOf(kid)
		if g, ok := s.elements[nn]; ok {
			err := errAbstractElement(g)
			if err == nil {
				err = s.validateElementAgainst(g, kid)
			}
			if err != nil {
				if cont, ret := s.soft(err, kid); !cont {
					return ret
				}
			}
			continue
		}
		if err := s.assessUndeclared(kid, nn, nil, false); err != nil {
			if cont, ret := s.soft(err, kid); !cont {
				return ret
			}
		}
	}
	return nil
}

// laxType is what an element without a declaration or type is assessed with, xs:anyType:
// read only.
var laxType = anyType()

// errContentModel says of el that its children do not match p, without the
// particulars.
func (s *Schema) errContentModel(el *xmltree.Node, p *particle, kids []*xmltree.Node) *Error {
	allowed := s.describeAllowedNames(p)
	e := invalidf("cvc-complex-type.2.4", "element %s: content does not match its content model (%s; allowed child elements: %s)",
		nameOf(el), describeChildren(kids), allowed)
	if len(kids) == 0 && allowed == "(none)" && !takesAny(p) {
		// (minOccurs="0" is what makes a choice of nothing optional.)
		e = invalidf("cvc-complex-type.2.4", "element %s can never be valid: its content model requires one member of an xs:choice that has none", nameOf(el))
	}
	e.Line, e.Col = int(el.Line), int(el.Col)
	return e
}

// takesAny reports whether an element particle or a wildcard is anywhere in p.
func takesAny(p *particle) bool {
	if p == nil {
		return false
	}
	g, ok := p.term.(*modelGroup)
	if !ok {
		return true
	}
	return slices.ContainsFunc(g.particles, takesAny) // (no group contains itself)
}

// describedMost is the number of names that a message lists.
const describedMost = 40

// describeChildren renders the actual child element sequence for a
// cvc-complex-type.2.4 diagnostic ("found: a, b, c" / "found: (none)").
func describeChildren(kids []*xmltree.Node) string {
	if len(kids) == 0 {
		return "found: (none)"
	}
	var names []string
	for i, k := range kids {
		if i == describedMost {
			names = append(names, "…")
			break
		}
		names = append(names, nameOf(k).String())
	}
	return "found: " + strings.Join(names, ", ")
}

// describeAllowedNames renders the (deduplicated, sorted) set of element names
// that appear anywhere in a content model, for a cvc-complex-type.2.4
// diagnostic. It is a coarse "what's legal here at all" hint, not a
// position-exact expectation — the matcher doesn't track a failure position.
func (s *Schema) describeAllowedNames(p *particle) string {
	decls := map[xname]*ElementDecl{}
	s.contentDecls(p, decls)
	if len(decls) == 0 {
		return "(none)"
	}
	names := make([]string, 0, len(decls))
	for n := range decls {
		names = append(names, n.String())
	}
	sort.Strings(names)
	if len(names) > describedMost {
		names = append(names[:describedMost], "…")
	}
	return strings.Join(names, ", ")
}

// collectFixedsByName records, per element name in the content model, every fixed
// value carried by a declaration of that name (used to tolerate several same-named
// declarations with different fixed values).
func collectFixedsByName(p *particle, out map[xname][]string, seen map[*modelGroup]bool) {
	if p == nil {
		return
	}
	switch t := p.term.(type) {
	case *ElementDecl:
		if t.hasFixed {
			out[t.name] = append(out[t.name], t.fixed)
		}
	case *modelGroup:
		if seen[t] {
			return
		}
		seen[t] = true
		for _, sub := range t.particles {
			collectFixedsByName(sub, out, seen)
		}
	}
}

// collectWildcards gathers every wildcard leaf of p whose processContents is proc.
func collectWildcards(p *particle, proc string, out *[]*wildcard) {
	if p == nil {
		return
	}
	switch t := p.term.(type) {
	case *wildcard:
		if t.process == proc {
			*out = append(*out, t)
		}
	case *modelGroup:
		for _, sub := range t.particles {
			collectWildcards(sub, proc, out)
		}
	}
}

func matchesAnyWildcard(ws []*wildcard, nn xname) bool {
	for _, w := range ws {
		if wildcardMatches(w, nn) {
			return true
		}
	}
	return false
}

// instanceAnyType is xs:anyType as an xsi:type names it.
var instanceAnyType = anyType()

func (s *Schema) resolveInstanceType(el *xmltree.Node, q string) (Type, error) {
	q = xmltree.TrimSpace(q)
	if i := strings.IndexByte(q, ':'); i >= 0 {
		if _, bound := el.LookupPrefix(q[:i]); !bound {
			return nil, invalidf("cvc-elt.4.1", "undefined namespace prefix in xsi:type %q", q)
		}
	}
	n := resolveQName(el, q)
	if n.Space == xsNS {
		// XDM-only types are not schema types, and 1.1-only built-ins do not
		// resolve under 1.0 — same gate as the schema-side resolveType.
		if n.Local == "untypedAtomic" || n.Local == "untyped" ||
			(s.version == Version10 && xsd11OnlyBuiltin[n.Local]) {
			return nil, invalidf("cvc-elt.4.2", "xsi:type %s is not a schema type", n)
		}
		if n.Local == "error" {
			return xsErrorType, nil
		}
		if lt, ok := builtinList(n.Local); ok {
			return lt, nil
		}
		if at, ok := builtinAtom(n.Local); ok {
			return builtinType(at), nil
		}
		if n.Local == "anyType" {
			return instanceAnyType, nil
		}
		return nil, invalidf("cvc-elt.4.2", "xsi:type names an unknown built-in xs:%s", n.Local)
	}
	if t, ok := s.types[n]; ok {
		return t, nil
	}
	return nil, invalidf("cvc-elt.4.2", "xsi:type %s cannot be resolved", n)
}

// --- node helpers -----------------------------------------------------------

// parseBlockSet parses a block value into the set of blocked derivation methods.
func parseBlockSet(v string) map[string]bool {
	out := map[string]bool{}
	for _, tok := range xmltree.Fields(v) {
		if tok == "#all" {
			out["restriction"], out["extension"], out["substitution"] = true, true, true
		} else {
			out[tok] = true
		}
	}
	return out
}

// parseSimpleFinal is parseBlockSet for the {final} of a simple type, where "#all"
// stands for {restriction, extension, list, union} (§3.16.2; 1.0 without extension).
func parseSimpleFinal(v string) map[string]bool {
	out := parseBlockSet(v)
	if out["substitution"] {
		delete(out, "substitution")
		out["list"], out["union"] = true, true
	}
	return out
}

// blockSet is parseBlockSet with one set per value for the whole compile, which
// nobody writes to: most come from the defaults of a document.
func (c *compiler) blockSet(v string) map[string]bool {
	set, ok := c.blockSets[v]
	if !ok {
		if c.blockSets == nil {
			c.blockSets = map[string]map[string]bool{}
		}
		set = parseBlockSet(v)
		c.blockSets[v] = set
	}
	return set
}

// blockedMethod returns a method by which t is derived from base although it is
// blocked: by the element's {disallowed substitutions}, or by the {prohibited
// substitutions} of base, a complex type. It is "" if there is none.
func blockedMethod(t, base Type, blocked map[string]bool) string {
	bc, _ := base.(*ComplexType)
	if t == base || len(blocked) == 0 && (bc == nil || len(bc.block) == 0) {
		return ""
	}
	for m := range derivationMethodsTo(t, base) {
		if blocked[m] || bc != nil && bc.block[m] {
			return m
		}
	}
	return ""
}

// derivationMethodsTo returns the derivation methods used walking t's type chain
// down to base (empty if base is not reached).
func derivationMethodsTo(t, base Type) map[string]bool {
	anyTypeBase := false
	if bc, ok := base.(*ComplexType); ok && bc != nil && bc.name == (xname{xsNS, "anyType"}) {
		anyTypeBase = true
	}
	methods := map[string]bool{}
	cur := t
	for i := 0; cur != nil && i < maxDerivation; i++ {
		if typeIdentityEqual(cur, base) {
			return methods
		}
		switch c := cur.(type) {
		case *ComplexType:
			if c == nil {
				return map[string]bool{}
			}
			if c.derivation != "" {
				methods[c.derivation] = true
				cur = c.baseType
			} else if c.name != (xname{xsNS, "anyType"}) {
				// A complexType with no explicit derivation is an implicit
				// RESTRICTION of xs:anyType (particlesIg003: block="restriction"
				// bars an xsi:type whose chain passes through a plain type).
				methods["restriction"] = true
				if anyTypeBase {
					return methods
				}
				cur = nil
			} else {
				cur = c.baseType
			}
		case *SimpleType:
			if c == nil {
				return map[string]bool{}
			}
			methods["restriction"] = true
			if c.base != nil {
				cur = c.base
			} else {
				// The user chain bottomed out on a BUILT-IN base. If the target
				// base is a direct builtin reference the remaining steps are the
				// builtin restriction ladder — reached iff c's builtin derives
				// from it (disallowedSubst00501m2: a facet-less restriction of
				// xs:string IS derived-by-restriction from xs:string).
				if bs, ok := base.(*SimpleType); ok && bs != nil && bs.builtinRef() &&
					(c.baseBuiltin && xpath.AtomDerivesFrom(c.prim, bs.prim) ||
						c.variety != vAtomic && bs.prim == xpath.XSanyAtomicType) {
					return methods
				}
				// A simple-type root's ultimate base is xs:anySimpleType → xs:anyType,
				// reached by restriction.
				if anyTypeBase {
					return methods
				}
				cur = nil
			}
		default:
			cur = nil
		}
	}
	// Union-member substitutability counts as derivation BY RESTRICTION, so an
	// element blocking restriction also blocks the member route (elemT074).
	if bs, ok := base.(*SimpleType); ok && bs.variety == vUnion {
		if ts, ok := t.(*SimpleType); ok && simpleDerivesFrom(ts, bs) {
			return map[string]bool{"restriction": true}
		}
	}
	return map[string]bool{} // base not reached — no blocked path
}

// typeIdentityEqual reports whether two type references denote the same named
// type (or are the same instance). Named types are single instances but built-in
// wrappers may be distinct, so names are compared as a fallback.
func typeIdentityEqual(a, b Type) bool {
	if a == b {
		return true
	}
	switch av := a.(type) {
	case *ComplexType:
		if bv, ok := b.(*ComplexType); ok {
			return !av.name.zero() && av.name == bv.name
		}
	case *SimpleType:
		if bv, ok := b.(*SimpleType); ok {
			if !av.name.zero() && av.name == bv.name {
				return true
			}
			// Two direct references to the same built-in denote the same type
			// (each reference materializes its own sentinel struct).
			return av.builtinRef() && bv.builtinRef() && av.prim == bv.prim
		}
	}
	return false
}

// builtinRef reports whether st stands for a reference to a built-in atomic type,
// not for a type that a schema declares, be it anonymous and without facets.
// xs:dateTimeStamp has a facet all the same.
func (st *SimpleType) builtinRef() bool {
	return st.baseBuiltin && st.base == nil && st.name.zero() && !st.declared
}

// derivesFrom reports whether type t is base, or is derived from base through a
// chain of extension/restriction. A nil base or xs:anyType base matches anything.
func derivesFrom(t, base Type) bool { return derivesFromMode(t, base, true) }

// derivesFromMode is derivesFrom with the XSD "a union's member type is
// substitutable for the union" clause (cos-st-derived-ok 2.2.4) switchable.
//
// XSD needs it: an xsi:type naming a member of a union is valid against that
// union. XPath does NOT use the same relation — its own derives-from(AT, ET)
// (XPath 3.1 §2.5.6) admits a union only when ET is a PURE union type, i.e.
// one whose member types are all atomic (or themselves pure unions) — so the
// XSLT bridge asks with unionSubst false and applies the narrower rule itself
// (see xpathDerivesFrom).
func derivesFromMode(t, base Type, unionSubst bool) bool {
	if base == nil {
		return true
	}
	if bc, ok := base.(*ComplexType); ok && bc.name == (xname{xsNS, "anyType"}) {
		return true
	}
	if bs, ok := base.(*SimpleType); ok {
		// Every type derives from xs:anySimpleType, which resolves to a fresh
		// unnamed wrapper on each reference — so identity/name comparison down the
		// chain would never find it.
		if bs.name.zero() && bs.baseBuiltin && bs.base == nil && !bs.facets.any() &&
			bs.variety == vAtomic && bs.prim == xpath.XSanyAtomicType {
			// …but no complex type without simple content.
			tc, ok := t.(*ComplexType)
			return !ok || tc.kind == contentSimple
		}
		// Simple→simple substitution follows the atomic hierarchy; a complex type
		// with simple content deriving from a simple base falls through to the
		// general chain walk below.
		if ts, ok := t.(*SimpleType); ok {
			return simpleDerivesFromMode(ts, bs, unionSubst)
		}
	}
	cur := t
	for i := 0; !isNilType(cur) && i < maxDerivation; i++ {
		if typeIdentityEqual(cur, base) {
			return true
		}
		switch c := cur.(type) {
		case *ComplexType:
			cur = c.baseType
			// Type Derivation OK (Complex) 2.3.2: from a simple type on, the
			// relation is the one of simple types.
			if cs, ok := cur.(*SimpleType); ok && cs != nil {
				if bs, ok := base.(*SimpleType); ok && simpleDerivesFromMode(cs, bs, unionSubst) {
					return true
				}
			}
		case *SimpleType:
			cur = c.base
		default:
			cur = nil
		}
	}
	return false
}

// isNilType reports whether a Type is absent — either a nil interface or an
// interface holding a nil *SimpleType / *ComplexType, which a plain `!= nil`
// test would let through (a builtin's base is such a typed nil).
func isNilType(t Type) bool {
	switch v := t.(type) {
	case nil:
		return true
	case *SimpleType:
		return v == nil
	case *ComplexType:
		return v == nil
	}
	return false
}

// simpleDerivesFrom reports whether simple type t is, or restricts (directly or
// transitively), the simple type base. Atomic types fall back to the built-in
// atomic hierarchy; list/union derivations are accepted conservatively.
func simpleDerivesFrom(t, base *SimpleType) bool { return simpleDerivesFromMode(t, base, true) }

func simpleDerivesFromMode(t, base *SimpleType, unionSubst bool) bool {
	for s := t; s != nil; s = s.base {
		if s == base || (!s.name.zero() && s.name == base.name) {
			return true
		}
	}
	// A member of a union (or a type derived from one) is substitutable for the
	// union via xsi:type, even though it is not "derived" from it — but only
	// while the union carries NO facets of its own: a restriction of the union
	// constrains the value space, and a member type escapes those facets
	// (cos-st-derived-ok 2.2.4; stZ073b).
	if base.variety == vUnion && !unionFacets(base) {
		if !unionSubst {
			return false
		}
		for _, m := range base.members {
			if simpleDerivesFrom(t, m) {
				return true
			}
		}
		return false
	}
	// The atomic-hierarchy fallback applies only when the base is a built-in
	// primitive (unnamed wrapper). For a named user simple type, the name walk
	// above is authoritative — sharing a primitive does NOT imply derivation.
	if base.builtinRef() {
		bp := base.resolvePrim()
		if bp == xpath.XSanyAtomicType {
			return true // everything derives from xs:anySimpleType/anyAtomicType
		}
		return t.variety == vAtomic && xpath.AtomDerivesFrom(t.resolvePrim(), bp)
	}
	// A named user base the name walk did not connect is not a valid derivation.
	return false
}

// unionFacets reports whether the union st has a facet of its own or of a type
// it is a restriction of.
func unionFacets(st *SimpleType) bool {
	for s := st; s != nil && s.variety == vUnion; s = s.base {
		if s.facets.any() || len(s.assertions) > 0 {
			return true
		}
	}
	return false
}

func isNilled(el *xmltree.Node) bool {
	v, ok := el.Attr(xsiNS, "nil")
	if !ok || v == "true" || v == "1" {
		return ok
	}
	v = xmltree.TrimSpace(v)
	return v == "true" || v == "1"
}

// childElements returns el's element children, in order. The result is
// read-only (validateChildren copies it before probing a child
// out, see pinned): when every child is an element it is el.Children itself,
// capped so an append could not write into it; otherwise one exact-size copy.
func childElements(el *xmltree.Node) []*xmltree.Node {
	n := 0
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement {
			n++
		}
	}
	switch n {
	case 0:
		return nil
	case len(el.Children):
		return el.Children[:n:n]
	}
	out := make([]*xmltree.Node, 0, n)
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement {
			out = append(out, ch)
		}
	}
	return out
}

// childElementsAndText is childElements(el) together with whether el has a
// text child that nonWSText holds of, in one pass over the children.
//
// Where text stands between them, the children are gathered on the call's stack
// (validateScratch.kids), which validateComplex takes back.
func (s *Schema) childElementsAndText(el *xmltree.Node) (kids []*xmltree.Node, nonWS bool) {
	n := 0
	for _, ch := range el.Children {
		switch ch.Kind {
		case xmltree.KindElement:
			n++
		case xmltree.KindText:
			if !nonWS && nonWSText(ch.Value) {
				nonWS = true
			}
		}
	}
	switch n {
	case 0:
		return nil, nonWS
	case len(el.Children):
		return el.Children[:n:n], nonWS
	}
	var out []*xmltree.Node
	base, sc := 0, s.scratchSpace()
	if sc != nil {
		sc.kids = slices.Grow(sc.kids, n)
		out, base = sc.kids, len(sc.kids)
	} else {
		out = make([]*xmltree.Node, 0, n)
	}
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement {
			out = append(out, ch)
		}
	}
	if sc != nil {
		sc.kids = out
	}
	return out[base:len(out):len(out)], nonWS
}

func hasChildElements(el *xmltree.Node) bool {
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement {
			return true
		}
	}
	return false
}

// nonWSText reports whether the text holds a character that is not XML white
// space (cvc-complex-type 2.3, 1.1: 1.3; issue 62: a no-break space is
// character data), decided from the first byte for nearly every text node.
func nonWSText(s string) bool {
	return len(s) > 0 && (!xmltree.IsSpace(s[0]) || xmltree.TrimSpace(s) != "")
}

func elementText(el *xmltree.Node) string {
	if len(el.Children) == 1 && el.Children[0].Kind == xmltree.KindText {
		return el.Children[0].Value // the common leaf: no copy needed
	}
	var b strings.Builder
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindText {
			b.WriteString(ch.Value)
		}
	}
	return b.String()
}

// elementHasContent reports whether el has element or character children.
// White space is character children like any other text; comments and
// processing instructions are neither.
func elementHasContent(el *xmltree.Node) bool {
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement {
			return true
		}
		if ch.Kind == xmltree.KindText && ch.Value != "" {
			return true
		}
	}
	return false
}
