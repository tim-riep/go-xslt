package xslt

import (
	"fmt"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// documentSource returns the tree of e.Document as the source of this run: the
// shared one, or one of its own if the run changes it, for the whitespace this
// stylesheet strips and for the annotations of a validation.
func (ss *Stylesheet) documentSource(e *Entry) (*xmltree.Node, error) {
	validates := e.SourceValidation != "" && ss.feat.SchemaAware
	if len(ss.space.strip) == 0 && !validates {
		return e.Document.Root(), nil
	}
	d, err := e.Document.Private(ss.space.hook(ss.feat.SchemaAware))
	if err != nil {
		return nil, err // (the text was parsed once: a file its DTD names has gone)
	}
	if err := ss.validateSourceDocument(d, e.SourceValidation, e.SourceSchemas); err != nil {
		return nil, err
	}
	ss.space.apply(d)
	return d, nil
}

// suppliedValue returns the value of the global parameter vd that the host
// supplied as a value (Entry.paramValues) or a document (Entry.ParamDocuments).
func (eng *engine) suppliedValue(vd *VarDef) (v xpath.Object, ok bool, err error) {
	if eng.params == nil {
		return nil, false, nil
	}
	if v, ok = eng.params.values[clark(vd.name.Space, vd.name.Local)]; !ok {
		doc, _ := hostParam(eng.params.docs, vd.name)
		if doc == nil {
			return nil, false, nil
		}
		v = xpath.NodeSet{doc.Root()}
	}
	v, err = eng.givenParam(vd, v)
	return v, true, err
}

// suppliedParams are the parameters the host gave as XPath expressions
// (Entry.ParamSelects) and documents, by the names hostParam knows, and as values,
// by expanded name.
type suppliedParams struct {
	selects map[string]string
	results map[string]xpath.Object
	docs    map[string]*xmltree.Document
	values  map[string]xpath.Object
}

func (eng *engine) paramSelect(name xmltree.Name) (sel string, ok bool) {
	if eng.params != nil {
		sel, ok = hostParam(eng.params.selects, name)
	}
	return sel, ok
}

// hostParam is what the host supplied for the parameter of the given name: under
// its expanded name, written {uri}local or Q{uri}local, else under its local name
// alone, which stands for a parameter of that name in any namespace.
func hostParam[T any](m map[string]T, name xmltree.Name) (v T, ok bool) {
	if len(m) == 0 {
		return v, false
	}
	braced := "{" + name.Space + "}" + name.Local
	if v, ok = m[braced]; ok {
		return v, ok
	}
	if v, ok = m["Q"+braced]; ok {
		return v, ok
	}
	v, ok = m[name.Local]
	return v, ok
}

// finishDocument is finishRun for a run whose result is wanted as a document
// (Entry.ResultDocument).
func (ss *Stylesheet) finishDocument(eng *engine, root *xmltree.Node) (*RunResult, error) {
	cfg := ss.output
	if eng.rdOutput != nil {
		cfg = *eng.rdOutput
	}
	if outputIsRaw(cfg) {
		return nil, fmt.Errorf("the result of the output method %s is not a tree and cannot be a document", cfg.Method)
	}
	if err := checkResultContent(cfg, root); err != nil {
		return nil, err
	}
	doc := (*xmltree.Document)(nil)
	if !cfg.HasItemSeparator {
		doc = xmltree.NewDocument(root)
	}
	if doc == nil {
		out, c0 := xmltree.SerializeChecking(root, xmltree.SerializeOptions{Method: "xml", OmitXMLDeclaration: true,
			SeparateItems: cfg.HasItemSeparator, ItemSeparator: cfg.ItemSeparator})
		if c0 {
			if c, bad := xmltree.IllegalXML10Char(root); bad {
				return nil, fmt.Errorf("err:SERE0006: character #x%X cannot be serialized as XML 1.0", c)
			}
		}
		var err error
		if doc, err = xmltree.ParseResult(out); err != nil {
			return nil, fmt.Errorf("the result is not a well-formed document: %w", err)
		}
	}
	method := cfg.Method
	if method == "" {
		method = autoMethod(root)
	}
	return &RunResult{Document: doc, Encoding: xmltree.OutputEncodingName(cfg.Encoding), Method: method, Messages: eng.messages, Secondary: eng.secondary}, nil
}

// finishBoth is finishRun for a run whose result is wanted as text and as a
// document (Entry.OutputAndDocument): what finishRun gives, with the document
// finishDocument gives. It fails where one of them does.
func (ss *Stylesheet) finishBoth(eng *engine, root *xmltree.Node) (*RunResult, error) {
	// (First, for it only reads the tree.)
	d, derr := ss.finishDocument(eng, root)
	rr, err := ss.finishRun(eng, root)
	if err == nil {
		err = derr
	}
	if err != nil {
		return nil, err
	}
	rr.Document = d.Document
	return rr, nil
}
