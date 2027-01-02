package xslt

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/netfetch"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// fileResolver implements xpath.ResourceResolver against the local filesystem,
// resolving relative URIs (from fn:doc / fn:unparsed-text / document()) against
// the run's base directory. Parsed documents are cached so repeated doc() calls
// share node identity (as fn:doc requires for stable document order).
type fileResolver struct {
	baseAbs  bool // baseDir is absolute
	baseDir  string
	streamed map[string]bool // the documents read as a stream, by docKey
	docs     map[string]*xmltree.Node
	ss       *Stylesheet
	// space are the xsl:strip-space rules applied to every resolved document
	// too (document-1502): the principal package's, but for the resolvers
	// withSpace makes for packages with other rules. Those are in views, each
	// with documents of its own, and point back through main.
	space *spaceRules
	views map[*spaceRules]*fileResolver
	main  *fileResolver
	// collections holds the host-supplied fn:collection() bindings, keyed by
	// resolved absolute path ("" = the default collection).
	collections map[string][]string
	// docVal holds the host's per-document schema-validation requests (see
	// Entry.DocValidation), keyed by resolved absolute path; valSchemas are
	// the schema documents to validate them against.
	docVal     map[string]string
	valSchemas []string
	// net retrieves http(s) URIs under the host's network policy; nil means
	// no network access, and such a URI is never looked for on disk either.
	net *netfetch.Fetcher
	// files checks every local file this resolver reads; nil checks nothing.
	files *fsaccess.Guard
	// why says why the resource asked for last was not there.
	why error
}

// LastResourceError implements xpath.ResourceErrors.
func (r *fileResolver) LastResourceError() error { return r.why }

var errNoRoot = errors.New("not a well-formed document: it needs one element at the top and no text beside it")

func newFileResolver(baseDir string, ss *Stylesheet) *fileResolver {
	// Normalized to an absolute path (path) so it always agrees with the
	// module Base CompileFrom computes (also via filepath.Abs) from the SAME
	// baseDir string: a relative href reaching path() via two different
	// routes — already resolved against ctx.BaseURI (module Base, absolute)
	// vs falling through to this baseDir unresolved (no static base in
	// scope, e.g. the Context a match pattern evaluates against) — must land
	// on the IDENTICAL cache key either way, or the two routes parse and
	// cache the SAME file as two DIFFERENT node objects, breaking the node
	// identity fn:doc/document() guarantees (match-052/070/071: a pattern
	// like match="doc('x.xml')" compares the pattern's own doc() call by
	// pointer against the candidate node).
	// (When the first reference is resolved: asking for the working directory takes
	// system calls, and most runs read no file.)
	r := &fileResolver{baseDir: baseDir, docs: map[string]*xmltree.Node{}, ss: ss, space: keepAllSpace}
	if ss != nil {
		r.files, r.net = ss.files, ss.files.Network()
		r.space = &ss.space
	}
	return r
}

// withSpace is the resolver for a package with the given white space rules.
func (r *fileResolver) withSpace(rules *spaceRules) *fileResolver {
	if r.main != nil {
		r = r.main
	}
	if rules == r.space || len(rules.strip) == 0 && len(r.space.strip) == 0 {
		return r
	}
	if len(rules.strip) == 0 {
		rules = keepAllSpace
	}
	v := r.views[rules]
	if v == nil {
		c := *r
		v = &c
		v.docs, v.views, v.space, v.main = map[string]*xmltree.Node{}, nil, rules, r
		if r.views == nil {
			r.views = map[*spaceRules]*fileResolver{}
		}
		r.views[rules] = v
	}
	return v
}

// setDocValidation records the host's per-document validation requests (see
// Entry.DocValidation), keyed by the RESOLVED path so a request written as a
// relative href still matches however the stylesheet spells the same URI.
func (r *fileResolver) setDocValidation(byHref map[string]string, schemas []string) {
	if len(byHref) == 0 {
		return
	}
	r.docVal = make(map[string]string, len(byHref))
	for href, mode := range byHref {
		r.docVal[r.path(href)] = mode
	}
	r.valSchemas = schemas
}

// path maps a (possibly relative, possibly file://) URI to a filesystem path.
func (r *fileResolver) path(uri string) string {
	u := xmltree.TrimSpace(uri)
	// A fragment identifier is stripped before determining document identity
	// (document-1503): it addresses a part of the retrieved resource, not a
	// different resource, and it is never a real filesystem path component.
	if i := strings.IndexByte(u, '#'); i >= 0 {
		u = u[:i]
	}
	if !r.baseAbs {
		r.baseAbs = true
		if abs, err := filepath.Abs(r.baseDir); err == nil {
			r.baseDir = abs
		}
	}
	return fileuri.Join(r.baseDir, r.files.Locate(u))
}

// network reports whether uri is to be retrieved from the network: no catalog has a
// file for it.
func (r *fileResolver) network(uri string) bool {
	return netfetch.IsNetworkURI(uri) && r.files.Locate(uri) == uri
}

// missing reports whether there is no local file at uri, as opposed to one
// that may not or cannot be read.
func (r *fileResolver) missing(uri string) bool {
	if r.network(uri) {
		return false
	}
	_, err := r.files.ReadFile(r.path(uri))
	return errors.Is(err, fs.ErrNotExist)
}

func (r *fileResolver) ResolveText(uri string) (string, bool) { return r.ResolveTextIn(uri, "") }

// ResolveTextIn is ResolveText with the encoding a caller names.
func (r *fileResolver) ResolveTextIn(uri, encoding string) (string, bool) {
	if r.network(uri) {
		resp, err := r.net.Fetch(uri)
		if err != nil {
			r.why = err
			return "", false
		}
		if encoding == "" || resp.Charset != "" { // ("external encoding information" comes first)
			return xmltree.DecodeRetrievedTextAs(resp.Body, resp.Charset), true
		}
		return r.decodeIn(resp.Body, encoding)
	}
	b, err := r.files.ReadFile(r.path(uri))
	if err != nil {
		r.why = fsaccess.Reason(err)
		return "", false
	}
	// A byte-order mark identifies the resource's encoding and is not part of
	// its text (unparsed-text-2001: UTF-16 files written with byte-order-mark
	// ="yes" must read back as the same characters as their UTF-8 twins).
	if encoding != "" {
		return r.decodeIn(b, encoding)
	}
	return xmltree.DecodeRetrievedText(b), true
}

// decodeIn is the text b in the encoding a caller names.
func (r *fileResolver) decodeIn(b []byte, encoding string) (string, bool) {
	s, err := xmltree.DecodeTextIn(b, encoding)
	if err != nil {
		r.why = err
	}
	return s, err == nil
}

// WasRead reports whether uri (resolved the same way fn:doc/document() would)
// has already been read via fn:doc/document() during this run — used to
// detect a read/write conflict on xsl:result-document (err:XTDE1500).
func (r *fileResolver) WasRead(uri string) bool {
	if r.main != nil {
		r = r.main
	}
	key := r.docKey(uri)
	if _, ok := r.docs[key]; ok || r.streamed[key] {
		return true
	}
	for _, v := range r.views {
		if _, ok := v.docs[key]; ok {
			return true
		}
	}
	return false
}

// docKey is the document-identity key of uri: the filesystem path for a local
// resource, the URI without its fragment for a network one.
func (r *fileResolver) docKey(uri string) string {
	if r.network(uri) {
		u := xmltree.TrimSpace(uri)
		if i := strings.IndexByte(u, '#'); i >= 0 {
			u = u[:i]
		}
		return u
	}
	return r.path(uri)
}

// resolveNetDoc retrieves and parses a network document. It is parsed with NO
// base directory, which is what keeps a remote DOCTYPE from reading local
// files: every external-subset and external-entity lookup in xmltree is
// skipped when the base directory is empty.
func (r *fileResolver) resolveNetDoc(key string) (*xmltree.Node, bool) {
	resp, err := r.net.Fetch(key)
	if err != nil {
		r.why = err
		return nil, false
	}
	doc, err := xmltree.ParseLenient11WithBaseStripSpace(string(resp.Body), "", r.stripHook())
	if err == nil {
		err = xmltree.Include(doc, string(resp.Body), key, "", r.files)
	}
	if r.why = err; err == nil && !hasDocumentElement(doc) {
		r.why = errNoRoot
	}
	if r.why != nil {
		return nil, false
	}
	r.space.apply(doc)
	doc.SetBase(key)
	r.docs[key] = doc
	return doc, true
}

// ParseText implements xpath.TextParser.
func (r *fileResolver) ParseText(src, base string) (*xmltree.Node, bool, error) {
	if !r.files.TextEntities() || fileuri.IsRemote(base) {
		return nil, false, nil
	}
	doc, err := xmltree.ParseWithBaseFS(src, fileuri.SourceDir(base, r.baseDir), r.files)
	return doc, true, err
}

func (r *fileResolver) stripHook() xmltree.StripSpaceHook {
	return r.space.hook(r.ss != nil && r.ss.feat.SchemaAware)
}

// hasDocumentElement reports whether a parsed resource is a well-formed XML
// document: exactly one element at the top level and no character data
// outside it. The lenient parser accepts plain text, but fn:doc of a resource
// that is not well-formed XML is FODC0002 and doc-available() is false
// (F&O 3.1 §14.6.1, §14.6.4).
func hasDocumentElement(doc *xmltree.Node) bool {
	elems := 0
	for _, c := range doc.Children {
		switch c.Kind {
		case xmltree.KindElement:
			elems++
		case xmltree.KindText:
			if strings.TrimLeft(c.Value, " \t\r\n") != "" {
				return false
			}
		}
	}
	return elems == 1
}

func (r *fileResolver) ResolveDoc(uri string) (*xmltree.Node, bool) {
	if r.network(uri) {
		key := r.docKey(uri)
		if d, ok := r.docs[key]; ok {
			return d, true
		}
		return r.resolveNetDoc(key)
	}
	p := r.path(uri)
	if d, ok := r.docs[p]; ok {
		return d, true
	}
	if r.ss != nil && !r.ss.feat.SchemaAware && !r.files.Virtual() { // (which writes types into the tree)
		return r.ss.kept.resolve(r, p)
	}
	return r.readDoc(p, r.files)
}

// readDoc reads and parses the local file p.
func (r *fileResolver) readDoc(p string, files *fsaccess.Guard) (*xmltree.Node, bool) {
	text, err := files.ReadText(p)
	if err != nil {
		r.why = fsaccess.Reason(err)
		if r.main != nil {
			// A document the host supplied (the source, under its URI).
			d, ok := r.main.docs[p]
			return d, ok
		}
		return nil, false
	}
	// Parsed with its OWN directory as the base, so a DOCTYPE naming an
	// external subset (a local .dtd of entity declarations) resolves relative
	// to the retrieved document, not to the stylesheet (catalog-004).
	//
	// xsl:strip-space is a whitespace-stripping rule for every tree the
	// stylesheet processes, not just the principal source document — a
	// document() / fn:doc() result is subject to it exactly like the primary
	// input (document-1502), so this parse gets the same early skip
	// transformEntryInto's own source-document parse does.
	doc, err := xmltree.ParseLenient11WithBaseStripSpaceFS(text, filepath.Dir(p), files, r.stripHook())
	if err == nil {
		err = xmltree.Include(doc, text, fileuri.EscapedFromPath(p), "", files)
	}
	if r.why = err; err == nil && !hasDocumentElement(doc) {
		r.why = errNoRoot
	}
	if r.why != nil {
		return nil, false
	}
	// Validation first, whitespace stripping second — the same order (and for
	// the same reasons) as the primary source document, whose own comment in
	// transformEntryInto spells them out.
	if r.ss != nil {
		if mode := r.docVal[p]; mode != "" {
			if verr := r.ss.validateSourceDocument(doc, mode, r.valSchemas); verr != nil {
				// A document the host said was valid but is not is a real
				// error, and fn:doc has no way to report one from here; the
				// resource is reported unavailable instead, which is what
				// every other failure in this function does.
				r.why = verr
				return nil, false
			}
		}
	}
	r.space.apply(doc)
	// This document's own retrieval location becomes its intrinsic base-uri
	// (fn:base-uri of any node in it, absent a closer xml:base override) AND
	// its document-uri (a genuinely retrieved resource, unlike a constructed
	// temporary tree — see xmltree.Node.Ephemeral).
	doc.SetBase(fileURI(p))
	r.docs[p] = doc
	return doc, true
}

// streamResolver is an OPTIONAL capability a resource resolver may implement
// (mirroring xpath.CollectionResolver): hand back a document's raw bytes as a
// stream instead of a parsed tree, so xsl:source-document streamable="yes" can
// consume it incrementally. A resolver that does not implement it simply never
// streams — every caller falls back to ResolveDoc.
type streamResolver interface {
	ResolveStream(uri string) (io.ReadCloser, bool)
}

// ResolveStream opens uri for incremental reading.
//
// It deliberately bypasses r.docs. That cache exists to give fn:doc/document()
// the stable node identity the spec requires from repeated calls on one URI —
// but a streamed document is read once, destructively, and is missing most of
// its nodes at any given moment, so caching it would hand a later fn:doc call
// a hollow tree with the identity of a real one. A stylesheet that wants both
// must read the document twice, which is exactly what it is asking for.
func (r *fileResolver) ResolveStream(uri string) (io.ReadCloser, bool) {
	if r.files.Includes() {
		return nil, false // what is included is known only when the document has been read
	}
	if r.main != nil {
		r = r.main
	}
	if r.streamed == nil {
		r.streamed = map[string]bool{}
	}
	r.streamed[r.docKey(uri)] = true // (read here or, if this fails, by ResolveDoc)
	if r.network(uri) {
		resp, err := r.net.Fetch(uri)
		if err != nil {
			return nil, false
		}
		return io.NopCloser(bytes.NewReader(resp.Body)), true
	}
	f, err := r.files.Open(r.path(uri))
	if err != nil {
		return nil, false
	}
	return f, true
}

// dirCollection lists the files a directory collection URI names ("dir?select=*.xml",
// see fsaccess.Collection).
func dirCollection(files *fsaccess.Guard, path func(string) string, uri string) (*fsaccess.Collection, error) {
	if uri == "" {
		return nil, errors.New("there is no default collection")
	}
	if netfetch.IsNetworkURI(files.Locate(uri)) {
		return nil, errors.New("only a directory can be read as a collection")
	}
	dir, query, _ := strings.Cut(uri, "?")
	c, err := files.Collection(path(dir), query)
	if err != nil {
		return nil, fsaccess.Reason(err)
	}
	return c, nil
}

// ReadCollection reads the documents of a directory collection with r.
func ReadCollection(r xpath.ResourceResolver, files *fsaccess.Guard, path func(string) string, uri string) ([]*xmltree.Node, error) {
	c, err := dirCollection(files, path, uri)
	if err != nil {
		return nil, err
	}
	out := make([]*xmltree.Node, 0, len(c.Files))
	for _, f := range c.Files {
		// (As a URI: a name may hold what has a meaning there, "#" or "%".)
		if doc, ok := r.ResolveDoc(fileuri.EscapedFromPath(f)); ok {
			out = append(out, doc)
		} else if !c.SkipBad {
			return nil, fmt.Errorf("%s%s", f, xpath.WhyMissing(r))
		}
	}
	return out, nil
}

// ListCollection gives the URIs of a directory collection's files.
func ListCollection(files *fsaccess.Guard, path func(string) string, uri string) ([]string, error) {
	c, err := dirCollection(files, path, uri)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(c.Files))
	for i, f := range c.Files {
		out[i] = fileuri.EscapedFromPath(f)
	}
	return out, nil
}

// setCollections records the host's fn:collection() bindings, keyed by the
// same absolute path form ResolveDoc uses so a base-resolved lookup URI finds
// them. The default collection keeps the empty key.
func (r *fileResolver) setCollections(m map[string][]string) {
	if len(m) == 0 {
		return
	}
	r.collections = map[string][]string{}
	for uri, hrefs := range m {
		key := ""
		if uri != "" {
			key = r.path(uri)
		}
		r.collections[key] = hrefs
	}
}

// ResolveCollection implements xpath.CollectionResolver: each href in the
// named collection is retrieved (and stripped) exactly like a document()
// result, and a fragment identifier selects the element it identifies inside
// that document rather than the document node itself (collection-004).
func (r *fileResolver) ResolveCollection(uri string) ([]*xmltree.Node, error) {
	key := uri
	if key != "" {
		key = r.path(uri)
	}
	hrefs, ok := r.collections[key]
	if !ok {
		return ReadCollection(r, r.files, r.path, uri)
	}
	out := make([]*xmltree.Node, 0, len(hrefs))
	for _, href := range hrefs {
		doc, ok := r.ResolveDoc(href)
		if !ok {
			continue
		}
		frag := ""
		if i := strings.IndexByte(href, '#'); i >= 0 {
			frag = href[i+1:]
		}
		if frag == "" {
			out = append(out, doc)
			continue
		}
		if el := elementByID(doc, frag); el != nil {
			out = append(out, el)
		}
	}
	return out, nil
}

// CollectionURIs implements xpath.CollectionResolver.
func (r *fileResolver) CollectionURIs(uri string) ([]string, error) {
	key := uri
	if key != "" {
		key = r.path(uri)
	}
	hrefs, ok := r.collections[key]
	if !ok {
		return ListCollection(r.files, r.path, uri)
	}
	out := make([]string, len(hrefs))
	for i, href := range hrefs {
		if out[i] = r.docKey(href); !r.network(href) {
			out[i] = fileURI(out[i])
		}
	}
	return out, nil
}

// elementByID finds the element identified by an ID within doc: an xml:id
// attribute, or a DTD ID-typed attribute, whose value is id.
func elementByID(n *xmltree.Node, id string) *xmltree.Node {
	if n.Kind == xmltree.KindElement {
		for _, a := range n.Attrs {
			if a.Value != id {
				continue
			}
			if a.IDKind() == xmltree.IDKindID ||
				(a.Local() == "id" && a.Space() == "http://www.w3.org/XML/1998/namespace") {
				return n
			}
		}
	}
	for _, c := range n.Children {
		if el := elementByID(c, id); el != nil {
			return el
		}
	}
	return nil
}
