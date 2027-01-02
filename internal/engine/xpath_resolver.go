package engine

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/netfetch"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xslt"
)

// standaloneResolver implements xpath.ResourceResolver (+ CollectionResolver)
// for the standalone XPath playground (EvalXPath): fn:doc/fn:unparsed-text/
// fn:collection resolve relative URIs against BaseDir, exactly as the XSLT
// engine's own resolver does (see internal/xslt/resolver.go), but without
// that resolver's stylesheet-aware strip-space concerns.
type standaloneResolver struct {
	baseDir string
	// net retrieves http(s) URIs; nil means no network access.
	net *netfetch.Fetcher
	// noDisk is set when there is no BaseDir: then no local file is read.
	noDisk bool
	// files checks every local file read; nil checks nothing.
	files *fsaccess.Guard
	// docs are the documents read: one URI is one node (F&O 3.1 §14.6.1).
	docs map[string]*xmltree.Node
	// why says why the resource asked for last was not there.
	why error
}

func newStandaloneResolver(baseDir string) *standaloneResolver {
	if abs, err := filepath.Abs(baseDir); err == nil {
		baseDir = abs
	}
	return &standaloneResolver{baseDir: baseDir, docs: map[string]*xmltree.Node{}}
}

// baseDirURI turns baseDir into the "file:" directory URI used as
// Context.BaseURI, so a relative href a core function resolves via
// resolveAgainstBase(c.BaseURI, href) lands on the same absolute path this
// resolver's own path() would join it to. The trailing slash is required:
// without it, URI reference resolution treats the last path segment as a
// filename to be replaced rather than a directory to resolve within (RFC
// 3986 §5.3) — "file:///a/proj" + "input.xml" would wrongly yield
// "file:///a/input.xml", dropping "proj".
func baseDirURI(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	uri := fileuri.FromPath(abs)
	if !strings.HasSuffix(uri, "/") {
		uri += "/"
	}
	return uri
}

// sourceURIOf turns Request.SourceURI into the URI of the source document: a
// string with a URI scheme of two or more letters ("file:", "https:") is taken
// as it is, anything else is a file path and becomes an absolute "file:" URI
// the same way BaseDir does (a single letter before the colon is a Windows
// drive, not a scheme). Empty stays empty.
func sourceURIOf(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if fileuri.HasScheme(s) {
		return s
	}
	abs, err := filepath.Abs(s)
	if err != nil {
		abs = s
	}
	return fileuri.FromPath(abs)
}

func (r *standaloneResolver) path(uri string) string {
	u := strings.TrimSpace(uri)
	if i := strings.IndexByte(u, '#'); i >= 0 {
		u = u[:i]
	}
	return fileuri.Join(r.baseDir, r.files.Locate(u))
}

// located returns the file URI a catalog has for uri, and whether it is to be
// retrieved from the network.
func (r *standaloneResolver) located(uri string) (loc string, net, known bool) {
	loc = r.files.Locate(uri)
	return loc, netfetch.IsNetworkURI(loc), loc != uri
}

func (r *standaloneResolver) ResolveText(uri string) (string, bool) { return r.ResolveTextIn(uri, "") }

// ResolveTextIn is ResolveText with the encoding a caller names.
func (r *standaloneResolver) ResolveTextIn(uri, encoding string) (string, bool) {
	uri, net, known := r.located(uri)
	if net {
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
	if r.noDisk && !known {
		r.why = errNoBaseDir
		return "", false
	}
	b, err := r.files.ReadFile(r.path(uri))
	if err != nil {
		r.why = fsaccess.Reason(err)
		return "", false
	}
	if encoding != "" {
		return r.decodeIn(b, encoding)
	}
	return xmltree.DecodeRetrievedText(b), true
}

// decodeIn is the text b in the encoding a caller names.
func (r *standaloneResolver) decodeIn(b []byte, encoding string) (string, bool) {
	s, err := xmltree.DecodeTextIn(b, encoding)
	if err != nil {
		r.why = err
	}
	return s, err == nil
}

// ParseText implements xpath.TextParser.
func (r *standaloneResolver) ParseText(src, base string) (*xmltree.Node, bool, error) {
	if !r.files.TextEntities() || fileuri.IsRemote(base) {
		return nil, false, nil
	}
	dir := r.baseDir
	if r.noDisk {
		dir = ""
	}
	doc, err := xmltree.ParseWithBaseFS(src, fileuri.SourceDir(base, dir), r.files)
	return doc, true, err
}

func (r *standaloneResolver) ResolveDoc(uri string) (*xmltree.Node, bool) {
	uri, net, known := r.located(uri)
	if net {
		key, _, _ := strings.Cut(strings.TrimSpace(uri), "#")
		if d := r.docs[key]; d != nil {
			return d, true
		}
		resp, err := r.net.Fetch(uri)
		if err != nil {
			r.why = err
			return nil, false
		}
		// No base directory: a remote DOCTYPE never reads a local file.
		doc, err := xmltree.ParseLenient11WithBase(string(resp.Body), "")
		if err == nil {
			err = xmltree.Include(doc, string(resp.Body), key, "", r.files)
		}
		if err != nil {
			r.why = err
			return nil, false
		}
		doc.SetBase(key)
		r.docs[key] = doc
		return doc, true
	}
	if r.noDisk && !known {
		r.why = errNoBaseDir
		return nil, false
	}
	p := r.path(uri)
	if d := r.docs[p]; d != nil {
		return d, true
	}
	text, err := r.files.ReadText(p)
	if err != nil {
		r.why = fsaccess.Reason(err)
		return nil, false
	}
	doc, err := xmltree.ParseLenient11WithBaseFS(text, filepath.Dir(p), r.files)
	if err == nil {
		err = xmltree.Include(doc, text, fileuri.EscapedFromPath(p), "", r.files)
	}
	if err != nil {
		r.why = err
		return nil, false
	}
	doc.SetBase(fileuri.FromPath(p))
	r.docs[p] = doc
	return doc, true
}

// ResolveCollection reads a directory as a collection, like the resolver of
// internal/xslt; a standalone expression has no collections named by the host.
func (r *standaloneResolver) ResolveCollection(uri string) ([]*xmltree.Node, error) {
	if r.noDisk {
		return nil, errNoBaseDir
	}
	return xslt.ReadCollection(r, r.files, r.path, uri)
}

// CollectionURIs implements xpath.CollectionResolver.
func (r *standaloneResolver) CollectionURIs(uri string) ([]string, error) {
	if r.noDisk {
		return nil, errNoBaseDir
	}
	return xslt.ListCollection(r.files, r.path, uri)
}

var errNoBaseDir = errors.New("no file is read without a base directory")

// LastResourceError implements xpath.ResourceErrors.
func (r *standaloneResolver) LastResourceError() error { return r.why }
