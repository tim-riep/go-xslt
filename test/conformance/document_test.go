package conformance

import (
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xsd"
	"github.com/tim-riep/go-xslt/internal/xslt"
)

// With DOCUMENTS=1 the XSLT and XSD harnesses hand every source and instance to
// the engine as a shared document (engine.ParseDocument) in place of its text.
// The verdicts must be the same, no run may write to a node of a document, and
// a result as a document must be what parsing the serialized result gives.
var asDocuments = os.Getenv("DOCUMENTS") == "1"

var (
	documentsUsed, resultsCompared, resultsSerialized atomic.Int64
	bothForms, bothFormsNone, memoryReused            atomic.Int64

	documentErrMu sync.Mutex
	documentErrs  []string
)

func documentErr(format string, args ...any) {
	documentErrMu.Lock()
	defer documentErrMu.Unlock()
	documentErrs = append(documentErrs, fmt.Sprintf(format, args...))
}

// reportDocuments fails t for what the harness found out about documents.
func reportDocuments(t *testing.T) {
	if !asDocuments {
		return
	}
	t.Logf("documents: %d used, %d results compared, %d results only by serialization, %d as text and document, %d without a document, %d with memory used again", documentsUsed.Load(), resultsCompared.Load(), resultsSerialized.Load(), bothForms.Load(), bothFormsNone.Load(), memoryReused.Load())
	documentErrMu.Lock()
	defer documentErrMu.Unlock()
	for _, e := range documentErrs {
		t.Error("DOCUMENT " + e)
	}
	documentErrs = nil
}

// fingerprint is a hash of all fields of all nodes of a tree, addresses too.
func fingerprint(root *xmltree.Node) uint64 {
	h := fnv.New64a()
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		fmt.Fprintf(h, "%#v|%q|%v|%v|%v|", *n, n.Base(), n.TypeAnno(), n.SchemaType(), n.IDKind())
		for _, l := range [][]*xmltree.Node{n.NSDecls(), n.Attrs, n.Children} {
			io.WriteString(h, "(")
			for _, c := range l {
				walk(c)
			}
		}
	}
	walk(root)
	return h.Sum64()
}

func checkUntouched(name string, d *xmltree.Document, before uint64) {
	documentsUsed.Add(1)
	if fingerprint(d.Root()) != before {
		documentErr("%s: the run wrote to a shared document", name)
	}
}

// describe writes what XPath sees of a tree: names (without the prefix), values,
// order and the namespaces in scope.
func describe(content []*xmltree.Node) string {
	var b strings.Builder
	var walk func(n *xmltree.Node, scope map[string]string)
	walk = func(n *xmltree.Node, scope map[string]string) {
		fmt.Fprintf(&b, "%d {%s}%s=%q", n.Kind, n.Space(), n.Local(), n.Value)
		if ds := n.NSDecls(); len(ds) > 0 {
			in := map[string]string{}
			for p, u := range scope {
				in[p] = u
			}
			for _, d := range ds {
				if in[d.Local()] = d.Value; d.Value == "" {
					delete(in, d.Local())
				}
			}
			scope = in
		}
		if n.Kind == xmltree.KindElement {
			var l []string
			for p, u := range scope {
				l = append(l, p+"="+u)
			}
			sort.Strings(l)
			fmt.Fprint(&b, l)
		}
		for _, a := range n.Attrs {
			b.WriteString(" @")
			walk(a, nil)
		}
		b.WriteString("\n")
		for _, c := range n.Children {
			walk(c, scope)
		}
	}
	for _, c := range content {
		walk(c, nil)
	}
	return b.String()
}

// checkResultDocument compares the document made of a result tree with the one
// its serialization gives.
func checkResultDocument(name string, root *xmltree.Node) {
	if root == nil {
		return
	}
	d := xmltree.NewDocument(root)
	if d == nil {
		resultsSerialized.Add(1)
		return
	}
	resultsCompared.Add(1)
	text := xmltree.Serialize(root, xmltree.SerializeOptions{Method: "xml", OmitXMLDeclaration: true})
	// (Within an element, for a result may be text or several elements.)
	parsed, err := xmltree.ParseDocument("<w>"+text+"</w>", "", "", nil)
	if err != nil {
		documentErr("%s: a document was made of a result that does not parse: %v", name, err)
		return
	}
	if got, want := describe(d.Root().Children), describe(xmltree.RootElement(parsed.Root()).Children); got != want {
		g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := range min(len(g), len(w)) {
			if g[i] != w[i] {
				documentErr("%s: the result document differs from the parsed one:\n got %.300s\nwant %.300s", name, g[i], w[i])
				return
			}
		}
		documentErr("%s: the result document has %d nodes, the parsed one %d", name, len(g), len(w))
	}
}

// checkBothForms runs a case again for the text and the document from one run:
// the text must be the one of the plain run, output.
func checkBothForms(name string, ss *xslt.Stylesheet, srcXML string, e xslt.Entry, dir, output string) {
	both := e
	both.OutputAndDocument = true
	rr, err := ss.TransformEntry(srcXML, both, dir)
	if err != nil {
		// Only where the result has no document at all.
		bothFormsNone.Add(1)
		only := e
		only.ResultDocument = true
		if _, oerr := ss.TransformEntry(srcXML, only, dir); oerr == nil {
			documentErr("%s: text and document: %v, though the document alone can be had", name, err)
		}
		return
	}
	bothForms.Add(1)
	if rr.Document == nil {
		documentErr("%s: text and document: no document", name)
	}
	if rr.Output != output {
		// (Unless every run gives another text: the time, a random number.)
		if again, err := ss.TransformEntry(srcXML, e, dir); err != nil || again.Output == output {
			documentErr("%s: the text differs when the document is asked for too", name)
		}
	}
}

// checkReusedMemory runs the transformation twice more with memory that serves one
// run after the other, as the facade does where only texts leave it: a node kept
// by anything that lives longer than a run shows in the second one, all the more
// with GO_XSLT_POISON=1.
func checkReusedMemory(name string, ss *xslt.Stylesheet, srcXML string, e xslt.Entry, dir, output string) {
	e.Document = nil
	texts := func(mem *xmltree.ParseMemory) string {
		e.SourceMemory = mem
		rr, err := ss.TransformEntry(srcXML, e, dir)
		if err != nil {
			return "error " + err.Error()
		}
		if mem != nil {
			mem.Release()
		}
		out := rr.Output
		for _, sec := range rr.Secondary {
			out += "\n" + sec.Href + "\n" + sec.Content
		}
		return out
	}
	for range 2 {
		if got := texts(xmltree.NewParseMemory()); !strings.HasPrefix(got, output) {
			if texts(nil) == texts(nil) { // it does not give another text each time
				documentErr("%s: another text with memory used again", name)
			}
			return
		}
	}
	memoryReused.Add(1)
}

// validateInstance validates one instance of the XSD suite.
func validateInstance(sch *xsd.Schema, instance string) (*xsd.Result, error) {
	if asDocuments {
		if d, err := xmltree.ParseDocument(instance, "", "", nil); err == nil {
			before := fingerprint(d.Root())
			defer func() { checkUntouched("instance", d, before) }()
			return sch.ValidateDocument(context.Background(), d, "", 0)
		}
	}
	return sch.Validate(instance)
}
