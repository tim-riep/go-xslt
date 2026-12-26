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

// documentParam returns the value of the global parameter vd that the host
// supplied as a document (Entry.ParamDocuments).
func (eng *engine) documentParam(vd *VarDef) (v xpath.Object, ok bool, err error) {
	doc := eng.paramDocs()[vd.name.Local]
	if doc == nil {
		return nil, false, nil
	}
	v = xpath.NodeSet{doc.Root()}
	if vd.as != "" {
		cv, fits := eng.coerceAs(vd.as, v, vd.el)
		if !fits {
			return nil, true, errAt(vd.el, "err:XTTE0590: the document supplied for parameter $%s does not match the required type %q", vd.name.Local, vd.as)
		}
		v = cv
	}
	return v, true, nil
}

// suppliedParams are the parameters the host gave as XPath expressions
// (Entry.ParamSelects) and as documents.
type suppliedParams struct {
	selects map[string]string
	docs    map[string]*xmltree.Document
}

func (eng *engine) paramSelect(name string) (sel string, ok bool) {
	if eng.params != nil {
		sel, ok = eng.params.selects[name]
	}
	return sel, ok
}

func (eng *engine) paramDocs() map[string]*xmltree.Document {
	if eng.params == nil {
		return nil
	}
	return eng.params.docs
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
	doc := (*xmltree.Document)(nil)
	if !cfg.HasItemSeparator {
		doc = xmltree.NewDocument(root)
	}
	if doc == nil {
		out, c0 := xmltree.SerializeChecking(root, xmltree.SerializeOptions{Method: "xml", OmitXMLDeclaration: true,
			SeparateItems: cfg.HasItemSeparator, ItemSeparator: cfg.ItemSeparator})
		if c0 {
			if c, bad := firstIllegalXML10Char(root); bad {
				return nil, fmt.Errorf("err:SERE0006: character #x%X cannot be serialized as XML 1.0", c)
			}
		}
		var err error
		if doc, err = xmltree.ParseDocument(out, "", "", nil); err != nil {
			return nil, fmt.Errorf("the result is not a well-formed document: %w", err)
		}
	}
	method := cfg.Method
	if method == "" {
		method = autoMethod(root)
	}
	return &RunResult{Document: doc, Encoding: xmltree.OutputEncodingName(cfg.Encoding), Method: method, Messages: eng.messages, Secondary: eng.secondary}, nil
}
