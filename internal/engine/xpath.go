package engine

import (
	"context"
	"fmt"
	"iter"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// XPathRequest evaluates a standalone XPath 3.1 expression, optionally against
// an XML context document.
type XPathRequest struct {
	// Expression is the XPath 3.1 expression to evaluate.
	Expression string `json:"expression"`
	// Source is an optional XML document. When non-empty its document node is
	// the context item, so path expressions like /root/child work; when empty
	// the expression is evaluated with no context item (e.g. 1 + 2,
	// current-dateTime(), string-length('abc')).
	Source string `json:"source"`
	// SourceURI is where Source was read from, a path or URI: it is the document's
	// document-uri and base-uri. Empty: the document has no document-uri, and its
	// relative references are resolved against BaseDir.
	SourceURI string `json:"sourceURI,omitempty"`
	// BaseDir resolves relative URIs in fn:doc/fn:unparsed-text/fn:collection.
	// Empty disables disk resolution (those functions report the resource as
	// unavailable rather than erroring).
	BaseDir string `json:"baseDir"`
	// Security limits which files and network resources the expression may
	// read; the zero value allows files under BaseDir only, and no network.
	Security Security `json:"security"`
	// Namespaces binds prefixes for the expression (prefix → namespace URI),
	// e.g. {"inv": "urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"}.
	// Bound as well, unless an entry here says otherwise: the prefixes the
	// document element of Source declares, and xml, xs, xsi, fn, math, map,
	// array and err. A prefix bound nowhere is the error XPST0081. Without a
	// prefix, Q{uri}local names any namespace.
	Namespaces map[string]string `json:"namespaces,omitempty"`
	// DefaultElementNamespace is the namespace of element names written
	// without a prefix; empty, the default, means no namespace.
	DefaultElementNamespace string `json:"defaultElementNamespace,omitempty"`
	// Variables binds $name to a string. A name may have a prefix bound in
	// Namespaces ("p:name") or be written "Q{uri}name".
	Variables map[string]string `json:"variables,omitempty"`
	// VariableExprs binds $name to the value of an XPath expression, so it
	// can be typed or a node: "42", "xs:date('2026-01-31')", "//item[1]".
	// It is evaluated like Expression, against Source, but cannot refer to
	// other variables. A name here wins over the same name in Variables.
	VariableExprs map[string]string `json:"variableExprs,omitempty"`
}

// predeclaredNS are the prefixes every standalone expression may use.
var predeclaredNS = map[string]string{
	"xml":   "http://www.w3.org/XML/1998/namespace",
	"xs":    "http://www.w3.org/2001/XMLSchema",
	"xsi":   "http://www.w3.org/2001/XMLSchema-instance",
	"fn":    "http://www.w3.org/2005/xpath-functions",
	"math":  "http://www.w3.org/2005/xpath-functions/math",
	"map":   "http://www.w3.org/2005/xpath-functions/map",
	"array": "http://www.w3.org/2005/xpath-functions/array",
	"err":   "http://www.w3.org/2005/xqt-errors",
}

// nsBindings is the static namespace context of a standalone expression.
type nsBindings map[string]string

func (m nsBindings) ResolveNS(prefix string) (string, bool) {
	uri, ok := m[prefix]
	return uri, ok
}

// expand gives the expanded form of a variable's name: "Q{uri}local", or the
// local name alone where there is no namespace. A prefix is as the parser hands
// it on, "Q{uri}" included; one that is bound nowhere stays as it is.
func (m nsBindings) expand(prefix, local string) string {
	if uri, ok := m[prefix]; ok && prefix != "" {
		prefix = "Q{" + uri + "}"
	}
	if prefix == "Q{}" {
		prefix = ""
	}
	return prefix + local
}

// expandName is expand for a name as a request writes it: "local",
// "prefix:local" or "Q{uri}local".
func (m nsBindings) expandName(name string) string {
	if i := strings.IndexByte(name, '}'); i > 0 && strings.HasPrefix(name, "Q{") {
		return m.expand(name[:i+1], name[i+1:])
	}
	if prefix, local, ok := strings.Cut(name, ":"); ok {
		return m.expand(prefix, local)
	}
	return name
}

// varBindings holds the variables of a standalone expression by expanded name.
type varBindings struct {
	ns   nsBindings
	vals map[string]xpath.Object
}

// names yields the local names of the variables.
func (b varBindings) names() iter.Seq[string] {
	return func(yield func(string) bool) {
		for k := range b.vals {
			if !yield(k[strings.LastIndexByte(k, '}')+1:]) {
				return
			}
		}
	}
}

func (b varBindings) ResolveVar(prefix, local string) (xpath.Object, bool) {
	v, ok := b.vals[b.ns.expand(prefix, local)]
	return v, ok
}

// XPathItem is one item of the result sequence.
type XPathItem struct {
	// Type is a short label: a node kind ("element", "attribute", …), an atomic
	// type QName ("xs:integer", …), or "map"/"array"/"function".
	Type string `json:"type"`
	// Value is the item's string value (element/attribute string value; atomic
	// lexical form).
	Value string `json:"value"`
}

// XPathResult is the outcome of an XPath evaluation.
type XPathResult struct {
	// Value is the string value of the whole result sequence.
	Value string `json:"value"`
	// Items is one entry per item in the result sequence.
	Items []XPathItem `json:"items"`
	// Count is the number of items in the result sequence.
	Count int `json:"count"`
	// Diagnostics carries parse/eval errors (non-empty on failure).
	Diagnostics []Diagnostic `json:"diagnostics"`
	// DurationMs is wall-clock evaluation time in milliseconds.
	DurationMs int64 `json:"durationMs"`
}

// HasErrors reports whether the result contains any error-severity diagnostic.
func (r XPathResult) HasErrors() bool {
	for _, d := range r.Diagnostics {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

// EvalXPath parses and evaluates req.Expression. It never panics: any internal
// panic is recovered and surfaced as an error diagnostic.
func EvalXPath(req XPathRequest) XPathResult {
	return EvalXPathContext(context.Background(), req)
}

// EvalXPathContext is EvalXPath that stops when ctx is done, like
// TransformContext.
func EvalXPathContext(ctx context.Context, req XPathRequest) (res XPathResult) {
	start := time.Now()
	defer func() {
		if r := recover(); r != nil {
			res.Diagnostics = append(res.Diagnostics, panicDiag(r, "run", "internal engine error: "))
		}
		res.DurationMs = time.Since(start).Milliseconds()
	}()
	return runXPath(ctx, req)
}

func runXPath(cctx context.Context, req XPathRequest) XPathResult {
	req.BaseDir, req.SourceURI = VirtualDir(req.Security, req.BaseDir), req.Security.virtualURI(req.SourceURI)
	var names xpath.NameUses
	parsed, err := xpath.ParseNames(req.Expression, nil, &names)
	if err != nil {
		d := xpathDiag("parse", err)
		if d.Code == "" {
			d.Code = "XPST0003" // a grammar error; other static errors carry their own code
		}
		return XPathResult{Diagnostics: []Diagnostic{d}}
	}
	ctx := &xpath.Context{Pos: 1, Size: 1, ArgStack: new(xpath.ArgStack)} // (with it come the indexes, too)
	var mem *xmltree.ParseMemory
	if cctx.Done() != nil {
		var ended atomic.Bool // (read far more often than the context itself could be)
		ended.Store(cctx.Err() != nil)
		defer context.AfterFunc(cctx, func() { ended.Store(true) })()
		ctx.Interrupt = func() error {
			if ended.Load() {
				return fmt.Errorf("evaluation stopped: %w", cctx.Err())
			}
			return nil
		}
	}
	if strings.TrimSpace(req.Source) != "" {
		// ParseLenient11WithBase (not the plain Parse EvalXPath used before)
		// so a DOCTYPE's external SYSTEM subset is read, as for the source of a
		// transformation.
		mem = xmltree.NewParseMemory()
		files := guardUntil(cctx, req.Security, req.BaseDir)
		doc, perr := xmltree.ParseIn(mem, req.Source, fileuri.SourceDir(req.SourceURI, req.BaseDir), files, nil)
		if perr == nil {
			perr = xmltree.Include(doc, req.Source, sourceURIOf(req.SourceURI), req.BaseDir, files)
		}
		if perr != nil {
			d := xpathDiag("parse", perr)
			if pe, ok := perr.(*xmltree.ParseError); ok {
				d.Line, d.Col = pe.Line, pe.Col
			}
			return XPathResult{Diagnostics: []Diagnostic{d}}
		}
		if uri := sourceURIOf(req.SourceURI); uri != "" {
			doc.SetBase(uri)
		} else {
			doc.SetNoDocURI(true)
		}
		ctx.Node = doc
	} else {
		ctx.NoFocus = true
	}
	ns := nsBindings{}
	for p, uri := range predeclaredNS {
		ns[p] = uri
	}
	if ctx.Node != nil {
		if root := xmltree.RootElement(ctx.Node); root != nil {
			for _, d := range root.NSDecls() {
				if d.Local() != "" && d.Value != "" {
					ns[d.Local()] = d.Value
				}
			}
		}
	}
	for p, uri := range req.Namespaces {
		ns[p] = uri
	}
	ctx.NS = ns
	ctx.DefaultElemNS = req.DefaultElementNamespace
	if strings.TrimSpace(req.BaseDir) != "" {
		r := newStandaloneResolver(req.BaseDir)
		r.files = guardUntil(cctx, req.Security, req.BaseDir)
		r.net = r.files.Network()
		ctx.Resolver = r
		ctx.BaseURI = baseDirURI(req.BaseDir)
	} else if f := req.Security.fetcher().Until(cctx); f != nil || len(req.Security.Catalogs) > 0 {
		// No directory, but the network is allowed, or there is a catalog: absolute
		// URIs still resolve, and nothing else is ever read from disk.
		r := newStandaloneResolver("")
		r.net, r.noDisk = f, true
		if len(req.Security.Catalogs) > 0 {
			r.files = guardUntil(cctx, req.Security, "")
		}
		ctx.Resolver = r
	}
	vars := varBindings{ns: ns, vals: map[string]xpath.Object{}}
	if len(req.Variables) > 0 || len(req.VariableExprs) > 0 {
		for name, val := range req.Variables {
			vars.vals[ns.expandName(name)] = xpath.NewString(val)
		}
		for name, expr := range req.VariableExprs {
			p, err := xpath.Parse(expr)
			var val xpath.Object
			if err == nil {
				val, err = p.Eval(ctx)
			}
			if err != nil {
				d := xpathDiag("parse", err)
				if d.Code == "" {
					d.Code = "XPST0003"
				}
				d.Message = fmt.Sprintf("variable $%s: %s", name, d.Message)
				return XPathResult{Diagnostics: []Diagnostic{d}}
			}
			vars.vals[ns.expandName(name)] = val
		}
		ctx.Vars = vars
	}
	if err := checkNames(names.List, vars); err != nil {
		return XPathResult{Diagnostics: []Diagnostic{xpathDiag("parse", err)}}
	}
	v, eerr := parsed.Eval(ctx)
	if eerr != nil {
		return XPathResult{Diagnostics: []Diagnostic{xpathDiag("run", eerr)}}
	}
	if err := cctx.Err(); err != nil { // what is not retrieved is not available
		return XPathResult{Diagnostics: []Diagnostic{xpathDiag("run", fmt.Errorf("evaluation stopped: %w", err))}}
	}
	items := xpath.Items(v)
	res := XPathResult{Count: len(items)}
	parts := make([]string, len(items))
	for i, it := range items {
		s := xpath.ItemString(it)
		parts[i] = s
		res.Items = append(res.Items, XPathItem{Type: xpath.ItemKind(it), Value: s})
	}
	// Build the whole-sequence preview from the per-item host strings rather
	// than xpath.ToString, which is empty for maps/arrays (they have no string
	// value) and returns only the first item for multi-item sequences.
	res.Value = strings.Join(parts, "\n")
	if mem != nil {
		mem.Release() // the result holds texts only
	}
	return res
}

// checkNames reports the first name of an expression that nothing declares, a
// static error whether or not that part of it is evaluated (XPath 3.1 §2.3.1).
func checkNames(names []xpath.NameUse, vars varBindings) error {
	for _, u := range names {
		uri, braced := "", strings.HasPrefix(u.Prefix, "Q{")
		switch {
		case braced:
			uri = u.Prefix[2 : len(u.Prefix)-1]
		case u.Prefix != "":
			var ok bool
			if uri, ok = vars.ns[u.Prefix]; !ok {
				return fmt.Errorf("err:XPST0081: the prefix %q has no namespace binding", u.Prefix)
			}
		case u.Kind == xpath.UseFunc:
			uri = predeclaredNS["fn"]
		}
		switch u.Kind {
		case xpath.UseVar:
			if _, ok := vars.ResolveVar(u.Prefix, u.Local); !ok {
				return fmt.Errorf("err:XPST0008: the variable $%s is not declared%s", u, xpath.DidYouMean(u.Local, vars.names()))
			}
		case xpath.UseFunc:
			u.Rebind(uri)
			_, known, arityOK := xpath.StandardFunction(uri, u.Local, u.Arity)
			if !known || !arityOK {
				return xpath.NoSuchFunction(u, uri, nil)
			}
		case xpath.UseNodeType:
			if err := xpath.NodeTypeError(u, uri); err != nil {
				return err
			}
		case xpath.UseType:
			if uri != predeclaredNS["xs"] {
				return fmt.Errorf("err:XPST0051: there is no type %s", u)
			}
		}
	}
	return nil
}

// xpathDiag turns an XPath parse/eval error into a Diagnostic, extracting a
// leading "err:CODE:" prefix (or a bare "XPST0003"-shaped token) into Code.
func xpathDiag(phase string, err error) Diagnostic {
	msg := err.Error()
	code := ""
	if rest, ok := strings.CutPrefix(msg, "err:"); ok {
		if i := strings.IndexByte(rest, ':'); i > 0 {
			code = rest[:i]
			msg = strings.TrimSpace(rest[i+1:])
		}
	} else if i := strings.Index(msg, "err:"); i >= 0 {
		// A code inside the message (the parser prefixes the expression).
		if j := strings.IndexByte(msg[i+4:], ':'); j > 0 {
			code = msg[i+4 : i+4+j]
		}
	}
	return Diagnostic{Severity: SeverityError, Phase: phase, Code: code, Message: msg}
}
