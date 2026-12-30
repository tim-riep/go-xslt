package xsd

import (
	"context"
	"errors"
	"fmt"
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// Compile parses and assembles one or more schema documents into a Schema,
// resolving xs:include / xs:import / xs:redefine / xs:override against baseDir.
// A handful of not-yet-handled constructs yield ErrUnsupported; anything
// genuinely malformed yields a normal invalid error. No documents at all is
// a schema of the built-in components only: an instance validated against it
// is assessed by its own xsi:schemaLocation hints and xsi:type.
func Compile(docs []string, baseDir string, v Version) (*Schema, error) {
	return compile(context.Background(), suppliedDocs(docs), baseDir, v, false, nil, nil)
}

// emptySchemaDoc is the schema document an empty schema set compiles from.
const emptySchemaDoc = `<xs:schema xmlns:xs="http://www.w3.org/2001/XMLSchema"/>`

// CompileFS is Compile with every schema document it reads (xs:include,
// xs:import, xs:redefine, xs:override, and later the instance's
// xsi:schemaLocation hints) checked by files; nil checks nothing.
func CompileFS(docs []string, baseDir string, v Version, files *fsaccess.Guard) (*Schema, error) {
	return CompileContext(context.Background(), docs, baseDir, v, files)
}

// CompileContext is CompileFS that stops when ctx is done, with an error that wraps
// ctx.Err().
func CompileContext(ctx context.Context, docs []string, baseDir string, v Version, files *fsaccess.Guard) (*Schema, error) {
	return compile(ctx, suppliedDocs(docs), baseDir, v, false, files, nil)
}

// CompileWithDocs is Compile that also keeps what a tool reading the component
// model wants and a validator does not: the xs:documentation of declarations
// and types (see Documentation), and the source text of pattern facets. It
// compiles the same components, so the verdicts are identical.
func CompileWithDocs(docs []string, baseDir string, v Version) (*Schema, error) {
	return compile(context.Background(), suppliedDocs(docs), baseDir, v, true, nil, nil)
}

// CompileWithDocsFS is CompileWithDocs with CompileFS's file check.
func CompileWithDocsFS(docs []string, baseDir string, v Version, files *fsaccess.Guard) (*Schema, error) {
	return compile(context.Background(), suppliedDocs(docs), baseDir, v, true, files, nil)
}

// sourceDoc is a schema document handed to compile: its text and, for one an
// instance's xsi:schemaLocation names, the path it was read from. A document
// supplied as text only has no path.
type sourceDoc struct{ text, path string }

// suppliedDocs are the documents of a schema set given as text.
func suppliedDocs(texts []string) []sourceDoc {
	docs := make([]sourceDoc, len(texts))
	for i, t := range texts {
		docs[i].text = t
	}
	return docs
}

// dir is the directory the document's own relative schema locations are
// resolved against (Structures 1.1 §4.3.2: the base URI of the element that
// carries them): its own, or baseDir for a document without a path.
func (d sourceDoc) dir(baseDir string) string {
	if d.path != "" {
		return fileuri.Dir(d.path)
	}
	return baseDir
}

// followedKey is the mark in compile's visited set that the references of the
// schema document text have been followed from the directory dir.
func (c *compiler) followedKey(dir, text string) string {
	return "d:" + fileuri.Clean(dir) + "\x00" + c.textID(text)
}

// textID stands for the text of a schema document in the keys of compile's
// visited set, which would be copies of the document otherwise.
func (c *compiler) textID(text string) string {
	id, ok := c.texts[text]
	if !ok {
		if c.texts == nil {
			c.texts = map[string]string{}
		}
		id = strconv.Itoa(len(c.texts))
		c.texts[text] = id
	}
	return id
}

// compile is every Compile. prior holds schema documents read before, by path,
// which are taken instead of the files (nil: none; it is not written to).
func compile(ctx context.Context, docs []sourceDoc, baseDir string, v Version, keepDocs bool, files *fsaccess.Guard, prior map[string]loadedDoc) (*Schema, error) {
	return compileWith(ctx, docs, baseDir, v, keepDocs, files, prior, nil)
}

// compileWith is compile, or with found the second one of MoreErrors.
func compileWith(ctx context.Context, docs []sourceDoc, baseDir string, v Version, keepDocs bool, files *fsaccess.Guard, prior map[string]loadedDoc, found *schemaErrors) (_ *Schema, err error) {
	if len(docs) == 0 {
		// No schema documents: only the built-in components, and whatever the
		// instance's xsi:schemaLocation hints or xsi:type name (the msMeta
		// tests that have no schema test at all, attMd001: xsi:Type).
		sch, err := compile(ctx, []sourceDoc{{text: emptySchemaDoc}}, baseDir, v, keepDocs, files, prior)
		if sch != nil {
			sch.sourceDocs = nil
		}
		return sch, err
	}
	schemaTables.Do(makeSchemaTables)
	trees := schemaTrees{uris: new(xmltree.URIs)}
	root, err := trees.parse(docs[0].text)
	if err != nil {
		return nil, badDocument("", rootRule, "schema not well-formed: %v", err)
	}
	primary := xmltree.RootElement(root)
	if primary == nil {
		return nil, invalidf(rootRule, "the document has no element")
	}
	if primary.Space() != xsNS || primary.Local() != "schema" {
		return nil, invalidAt(primary, rootRule, "the document element is {%s}%s, not {%s}schema", primary.Space(), primary.Local(), xsNS)
	}

	sch := &Schema{
		version:      v,
		baseDir:      baseDir,
		files:        files,
		sourceDocs:   slices.Clone(docs),
		loaded:       make(map[string]loadedDoc, len(prior)),
		elements:     map[xname]*ElementDecl{},
		types:        map[xname]Type{},
		attributes:   map[xname]*AttributeDecl{},
		substMembers: map[xname][]*ElementDecl{},
		anon:         &anonReg{byType: map[Type]xname{}, byName: map[xname]Type{}},
	}
	maps.Copy(sch.loaded, prior)
	for _, d := range docs {
		// A document that refers to a hinted one gets the text already read. A
		// failed read of the compiled set stays one (compiler.readSchema).
		if _, known := sch.loaded[d.path]; d.path != "" && !known {
			sch.loaded[d.path] = loadedDoc{text: d.text}
		}
	}
	c := &compiler{
		found:      found,
		trees:      &trees,
		notations:  map[xname]bool{},
		madeBy:     map[any]*xmltree.Node{},
		docNames:   map[*xmltree.Node]string{},
		moved:      map[*xmltree.Node]*xmltree.Node{},
		keepDocs:   keepDocs,
		sch:        sch,
		groups:     map[xname]*modelGroup{},
		attrGroups: map[xname]*attrGroupDef{},
	}
	seedXSIAttributes(sch)
	defer func() { c.explainUnread(err); c.placeError(err) }()
	if ctx.Done() != nil {
		sch.interrupt = func() error { return ctx.Err() }
		defer func() {
			sch.interrupt = nil // it belongs to the call
			if r := recover(); r != nil {
				stop, ok := r.(canceled)
				if !ok {
					panic(r)
				}
				err = fmt.Errorf("compiling the schema stopped: %w", stop.err)
			}
		}()
	}

	// Resolve the include/import graph into a flat list of documents. Seed the
	// visited set with the primary's content so a cyclic import that resolves
	// back to it is not collected twice.
	var collected []*schemaDoc
	entryDir := docs[0].dir(baseDir)
	primaryNS, _ := primary.AttrLocal("targetNamespace")
	visited := map[string]bool{"c:" + c.textID(docs[0].text): true, c.contentKey(primaryNS, docs[0].text): true, c.followedKey(entryDir, docs[0].text): true}
	if err := c.collect(primary, entryDir, docs[0].path, &collected, visited, ""); err != nil {
		return nil, err
	}
	// Every supplied document contributes components, not just the entry one: a
	// test set may hand us several schema documents that reference each other by
	// namespace alone, with no schemaLocation for collect to follow. Documents
	// already reached through the include/import graph are skipped — collecting
	// one a second time standalone would lose the namespace it adopted there.
	for i, d := range docs[1:] {
		dir := d.dir(baseDir)
		// A hinted document may have the text of one already collected and lie
		// in another directory: its components are the same ones, but its
		// relative references name other files, so those are still followed.
		known := visited["c:"+c.textID(d.text)] || visited["overridden:"+c.textID(d.text)]
		if known && (d.path == "" || visited[c.followedKey(dir, d.text)]) {
			continue
		}
		visited["c:"+c.textID(d.text)] = true
		visited[c.followedKey(dir, d.text)] = true
		extra, err := c.trees.parse(d.text)
		if err != nil {
			// A supplementary document we cannot read (the suite has UTF-16 ones,
			// which our parser does not decode) simply contributes no components —
			// the same position we were in before reading it at all.
			continue
		}
		el := xmltree.RootElement(extra)
		if el == nil || el.Space() != xsNS || el.Local() != "schema" {
			continue
		}
		tns, _ := el.AttrLocal("targetNamespace")
		visited[c.contentKey(tns, d.text)] = true
		mark := len(collected)
		if d.path == "" {
			c.docNames[extra] = "Schemas[" + strconv.Itoa(i+1) + "]"
		}
		if err := c.collect(el, dir, d.path, &collected, visited, ""); err != nil {
			return nil, err
		}
		if known && len(collected) > mark {
			collected = slices.Delete(collected, mark, mark+1) // the document itself
		}
	}
	for _, sd := range collected {
		if found != nil {
			if err := c.checkGrammar(sd.el, map[string]bool{}); err != nil {
				return nil, err
			}
			continue
		}
		if err := validateAttrValues(sd.el, map[string]bool{}, sch.version); err != nil {
			return nil, err
		}
		if err := validateSchemaAttrs(sd.el, sch.version); err != nil {
			return nil, err
		}
	}

	// Pass 1: pre-register named top-level components across all documents.
	var simpleW, complexW, elemW, attrW, groupW, agW []work
	for _, sd := range collected {
		for _, ch := range sd.el.Children {
			if ch.Kind != xmltree.KindElement {
				continue
			}
			if ch.Space() != xsNS {
				return nil, ErrUnsupported
			}
			named := func() (xname, error) {
				name := declName(ch)
				if !isNCName(name) {
					return xname{}, invalidAt(ch, attInvalid, "invalid xs:%s name %q", ch.Local(), name)
				}
				return xname{sd.tns, name}, nil
			}
			switch ch.Local() {
			case "annotation", "include", "import", "redefine", "override":
				// resolved during collect / not modelled
			case "notation":
				nm := declName(ch)
				if !isNCName(nm) {
					return nil, invalidAt(ch, attInvalid, "xs:notation requires a valid name")
				}
				_, hasPub := ch.AttrLocal("public")
				_, hasSys := ch.AttrLocal("system")
				if !hasPub && !hasSys {
					return nil, invalidAt(ch, "n-props-correct", "xs:notation %q requires public or system", nm)
				}
				nk := xname{sd.tns, nm}
				if c.notations[nk] {
					if err := invalidAt(ch, "sch-props-correct.2", "duplicate notation %s", nk); !c.goOn(err) {
						return nil, err
					}
					continue
				}
				c.notations[nk] = true
			case "simpleType", "complexType":
				k, err := named()
				if err != nil {
					if c.goOn(err) {
						continue
					}
					return nil, err
				}
				if _, dup := sch.types[k]; dup {
					if err := invalidAt(ch, "sch-props-correct.2", "duplicate type definition %s", k); !c.goOn(err) {
						return nil, err
					}
					continue
				}
				if ch.Local() == "simpleType" {
					sch.types[k] = &SimpleType{name: k}
					simpleW = append(simpleW, work{sd, ch})
				} else {
					sch.types[k] = c.mem.newComplexType(ComplexType{name: k})
					complexW = append(complexW, work{sd, ch})
				}
			case "element":
				k, err := named()
				if err != nil {
					if c.goOn(err) {
						continue
					}
					return nil, err
				}
				if _, dup := sch.elements[k]; dup {
					if err := invalidAt(ch, "sch-props-correct.2", "duplicate element declaration %s", k); !c.goOn(err) {
						return nil, err
					}
					continue
				}
				decl := c.mem.newElement(ElementDecl{name: k})
				sch.elements[k] = decl
				c.globals = append(c.globals, decl)
				c.madeBy[decl] = ch
				elemW = append(elemW, work{sd, ch})
			case "attribute":
				k, err := named()
				if err != nil {
					if c.goOn(err) {
						continue
					}
					return nil, err
				}
				if k.Space == xsiNS {
					// no-xsi: a top-level attribute in an xsi-targeted schema
					// declares into the XSI namespace (attKa015).
					return nil, invalidAt(ch, "no-xsi", "an attribute declaration cannot target the XSI namespace")
				}
				if _, dup := sch.attributes[k]; dup {
					if err := invalidAt(ch, "sch-props-correct.2", "duplicate attribute declaration %s", k); !c.goOn(err) {
						return nil, err
					}
					continue
				}
				sch.attributes[k] = &AttributeDecl{name: k}
				attrW = append(attrW, work{sd, ch})
			case "group":
				k, err := named()
				if err != nil {
					if c.goOn(err) {
						continue
					}
					return nil, err
				}
				if _, dup := c.groups[k]; dup {
					if err := invalidAt(ch, "sch-props-correct.2", "duplicate group definition %s", k); !c.goOn(err) {
						return nil, err
					}
					continue
				}
				c.groups[k] = &modelGroup{}
				c.madeBy[c.groups[k]] = ch
				groupW = append(groupW, work{sd, ch})
			case "attributeGroup":
				k, err := named()
				if err != nil {
					if c.goOn(err) {
						continue
					}
					return nil, err
				}
				if _, dup := c.attrGroups[k]; dup {
					if err := invalidAt(ch, "sch-props-correct.2", "duplicate attributeGroup definition %s", k); !c.goOn(err) {
						return nil, err
					}
					continue
				}
				c.attrGroups[k] = &attrGroupDef{}
				agW = append(agW, work{sd, ch})
			case "defaultOpenContent":
				// Per-document default open content (1.1); the S4S checks ran
				// in validateSchemaAttrs, the semantics apply per complexType.
				sd.defaultOpenNode = ch
			default:
				return nil, ErrUnsupported
			}
		}
	}

	// Collect xs:redefine redefinition nodes. Group/attributeGroup redefinitions
	// are applied BEFORE complex-type bodies (which flatten attributeGroup/group
	// references by value, so they must see the redefined version); type
	// redefinitions are applied after, once the originals they reference are built.
	var groupRedefs, typeRedefs []work
	for _, sd := range collected {
		for _, rd := range sd.el.Children {
			if !isXS(rd, "redefine") {
				continue
			}
			for _, ch := range rd.Children {
				if ch.Kind == xmltree.KindElement && ch.Space() == xsNS {
					switch ch.Local() {
					case "group", "attributeGroup":
						groupRedefs = append(groupRedefs, work{sd, ch})
					case "simpleType", "complexType":
						typeRedefs = append(typeRedefs, work{sd, ch})
					}
				}
			}
		}
	}
	// redefined applies the redefinitions among redefs of the component k, which
	// has just been built: what is built after it and refers to it, and the
	// values checked against it, see the redefined one (Structures 1.1 §4.2.4).
	redefined := func(redefs *[]work, kind string, k xname) error {
		var of, rest []work
		for _, w := range *redefs {
			if w.node.Local() == kind && (xname{w.sd.tns, declName(w.node)}) == k {
				of = append(of, w)
			} else {
				rest = append(rest, w)
			}
		}
		if of == nil {
			return nil
		}
		*redefs = rest
		return c.applyRedefinitions(of)
	}
	c.redefineType = map[xname]Type{}
	c.redefineGroup = map[xname]*modelGroup{}
	c.redefineAttrGroup = map[xname]*attrGroupDef{}

	// Pass 2+: parse bodies. Each work item carries its document's namespace
	// context, applied via setDoc before parsing. simpleTypes are compiled in
	// dependency order (a restriction base / list itemType / union memberType is
	// built before the type deriving from it) so the base chain — and thus
	// resolvePrim/facet-applicability — is complete when each type is validated.
	simpleByName := make(map[xname]work, len(simpleW))
	for _, w := range simpleW {
		name := declName(w.node)
		simpleByName[xname{w.sd.tns, name}] = w
	}
	simpleOrder := make([]work, 0, len(simpleW))
	simpleVisited := make(map[xname]int, len(simpleW))
	var stack []xname                       // DFS path of type names currently being visited
	var edgeHard []bool                     // edgeHard[i]: is the edge stack[i] → stack[i+1] a hard (restriction/list) edge?
	var hardCycle, unionCycle *xmltree.Node // a type of a cycle of the kind
	var visitST func(xname)
	visitST = func(n xname) {
		if simpleVisited[n] == 1 {
			// Back-edge to a type on the current path: a circular derivation. In
			// 1.1 every cycle is invalid (cos-no-circular-unions; simple017/020,
			// s3_16_2si01/05 — known −1 price: ste110.i, whose valid twin is
			// queried-excluded). In 1.0 it is invalid only if some edge around
			// the loop is hard (restriction/list); a pure-union cycle is
			// tolerated so the suite's stE110 stays accepted.
			hardInLoop := edgeHard[len(edgeHard)-1] // the edge that just closed the loop
			for i := len(stack) - 1; i >= 0 && !hardInLoop; i-- {
				if stack[i] == n {
					break
				}
				hardInLoop = edgeHard[i-1]
			}
			if w := simpleByName[n]; hardInLoop && hardCycle == nil {
				hardCycle = w.node
			} else if sch.version == Version11 && unionCycle == nil {
				unionCycle = w.node
			}
			return
		}
		if simpleVisited[n] == 2 {
			return
		}
		simpleVisited[n] = 1
		stack = append(stack, n)
		if w, ok := simpleByName[n]; ok {
			deps := simpleTypeDeps(w.node)
			for _, r := range typeRedefs {
				if r.node.Local() != "simpleType" || (xname{r.sd.tns, declName(r.node)}) != n {
					continue
				}
				for _, dep := range simpleTypeDeps(r.node) {
					if dep.n != n { // its base, the type it redefines
						deps = append(deps, dep)
					}
				}
			}
			for _, dep := range deps {
				edgeHard = append(edgeHard, dep.hard)
				visitST(dep.n)
				edgeHard = edgeHard[:len(edgeHard)-1]
			}
			simpleOrder = append(simpleOrder, w)
		}
		stack = stack[:len(stack)-1]
		simpleVisited[n] = 2
	}
	for _, w := range simpleW {
		name := declName(w.node)
		visitST(xname{w.sd.tns, name})
	}
	if hardCycle != nil {
		return nil, locateSchemaError(errCircularST(), hardCycle)
	}
	if unionCycle != nil {
		return nil, locateSchemaError(errCircularUnion(), unionCycle)
	}
	for _, w := range simpleOrder {
		c.setDoc(w.sd)
		name := xname{w.sd.tns, declName(w.node)}
		st := sch.types[name].(*SimpleType) // made in pass 1
		c.startComponent(w.node)
		if err := c.parseSimpleTypeInto(st, w.node); !c.endComponent(name, err) {
			return nil, err
		}
		if err := redefined(&typeRedefs, "simpleType", name); err != nil {
			return nil, err
		}
	}
	for _, w := range attrW {
		c.setDoc(w.sd)
		c.startComponent(w.node)
		if err := c.parseGlobalAttribute(w.node); !c.endComponent(xname{w.sd.tns, declName(w.node)}, err) {
			return nil, err
		}
	}
	for _, w := range groupW {
		c.setDoc(w.sd)
		name := declName(w.node)
		c.startComponent(w.node)
		g, err := c.parseGroupBody(w.node)
		if !c.endComponent(xname{w.sd.tns, name}, err) {
			return nil, err
		}
		if g == nil {
			continue
		}
		*c.groups[xname{w.sd.tns, name}] = *g
	}
	if err := c.checkGroupCycles(); err != nil {
		return nil, err
	}
	if err := c.checkAttrGroupCycles(collected); err != nil {
		return nil, err
	}
	// Compile attributeGroups in dependency order: a group flattens the uses of
	// every attributeGroup it references by value, so each referenced group must be
	// built first. checkAttrGroupCycles has ruled out cycles, so a topological order
	// exists; the visited guard also degrades safely on any residual cycle.
	agByName := make(map[xname]work, len(agW))
	for _, w := range agW {
		name := declName(w.node)
		agByName[xname{w.sd.tns, name}] = w
	}
	agOrder := make([]work, 0, len(agW))
	agVisited := make(map[xname]int, len(agW))
	var visitAG func(xname)
	visitAG = func(n xname) {
		if agVisited[n] != 0 {
			return
		}
		agVisited[n] = 1
		visitRefs := func(node *xmltree.Node) {
			for _, ch := range node.Children {
				if isXS(ch, "attributeGroup") {
					if ref, ok := ch.AttrLocal("ref"); ok {
						visitAG(resolveQName(ch, ref))
					}
				}
			}
		}
		if w, ok := agByName[n]; ok {
			visitRefs(w.node)
			for _, r := range groupRedefs {
				if r.node.Local() == "attributeGroup" && declName(r.node) == declName(w.node) && r.sd.tns == w.sd.tns {
					visitRefs(r.node)
				}
			}
			agOrder = append(agOrder, w)
		}
		agVisited[n] = 2
	}
	for _, w := range agW {
		name := declName(w.node)
		visitAG(xname{w.sd.tns, name})
	}
	for _, w := range agOrder {
		c.setDoc(w.sd)
		name := declName(w.node)
		c.startComponent(w.node)
		ag, err := c.parseAttrGroupBody(w.node)
		if !c.endComponent(xname{w.sd.tns, name}, err) {
			return nil, err
		}
		if ag == nil {
			continue
		}
		*c.attrGroups[xname{w.sd.tns, name}] = *ag
		if err := redefined(&groupRedefs, "attributeGroup", xname{w.sd.tns, name}); err != nil {
			return nil, err
		}
	}
	// src-resolve for xs:schema/@defaultAttributes: the group must exist and be
	// reachable from the DECLARING document (open203/open204) — checked here so
	// it fires even when no complexType uses it.
	for _, sd := range collected {
		if !sd.hasDefaultAttrs {
			continue
		}
		if _, ok := c.attrGroups[sd.defaultAttrs]; !ok {
			return nil, invalidAt(sd.el, "src-resolve", "defaultAttributes group %s does not resolve", sd.defaultAttrs)
		}
		if ns := sd.defaultAttrs.Space; ns != sd.tns && ns != "" && !sd.imports[ns] {
			return nil, invalidAt(sd.el, "src-resolve", "defaultAttributes group %s is in a namespace this document does not import", sd.defaultAttrs)
		}
	}
	// Apply group/attributeGroup redefinitions now, so complex-type bodies below
	// pick up the redefined content when they flatten group references.
	if err := c.applyRedefinitions(groupRedefs); err != nil {
		return nil, err
	}
	if err := c.closeAttrGroups(); err != nil {
		return nil, err
	}
	// Compile complex types in dependency order: a simpleContent/complexContent
	// body reads its base's compiled content type while parsing (a restriction
	// declared BEFORE its base otherwise sees a half-built type and falls back
	// to anySimpleType — baseTD00101m). Cycles terminate via the emitted guard
	// and are rejected later by checkTypeCycles.
	ctIndex := make(map[xname]int, len(complexW))
	for i, w := range complexW {
		ctIndex[xname{w.sd.tns, declName(w.node)}] = i
	}
	// The bases of the type itself, then those of the anonymous types inside.
	var ctBases func(n *xmltree.Node, out []xname) []xname
	ctBases = func(n *xmltree.Node, out []xname) []xname {
		for _, ch := range n.Children {
			if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
				continue
			}
			switch ch.Local() {
			case "restriction", "extension":
				if b, ok := ch.AttrLocal("base"); ok {
					out = append(out, resolveQName(ch, b))
				}
			case "annotation":
				continue
			}
			out = ctBases(ch, out)
		}
		return out
	}
	ctOrder := make([]work, 0, len(complexW))
	emitted := make([]bool, len(complexW))
	var emitCT func(i int)
	emitCT = func(i int) {
		if emitted[i] {
			return
		}
		emitted[i] = true
		bases := ctBases(complexW[i].node, nil)
		for _, w := range typeRedefs {
			if w.node.Local() == "complexType" && declName(w.node) == declName(complexW[i].node) && w.sd.tns == complexW[i].sd.tns {
				bases = ctBases(w.node, bases)
			}
		}
		for _, b := range bases {
			if j, ok2 := ctIndex[b]; ok2 && j != i {
				emitCT(j)
			}
		}
		ctOrder = append(ctOrder, complexW[i])
	}
	for i := range complexW {
		emitCT(i)
	}
	for _, w := range ctOrder {
		c.setDoc(w.sd)
		name := xname{w.sd.tns, declName(w.node)}
		ct := sch.types[name].(*ComplexType) // made in pass 1
		c.startComponent(w.node)
		if err := c.parseComplexTypeInto(ct, w.node); !c.endComponent(name, err) {
			return nil, err
		}
		if err := redefined(&typeRedefs, "complexType", name); err != nil {
			return nil, err
		}
	}
	for _, w := range elemW {
		c.setDoc(w.sd)
		c.startComponent(w.node)
		if err := c.parseGlobalElement(w.node); !c.endComponent(xname{w.sd.tns, declName(w.node)}, err) {
			return nil, err
		}
	}
	if found != nil && len(found.errs) > 0 {
		return nil, errStopSchema // the checks below would report consequences
	}
	if err := c.applyRedefinitions(typeRedefs); err != nil { // those of no type
		return nil, err
	}
	c.buildSubstitutionGroups()
	if err := c.checkSubstGroupCycles(); err != nil {
		return nil, err
	}
	c.inheritSubstGroupTypes()
	c.fillAllWildcardSiblings()
	if err := c.checkTypeCycles(); err != nil {
		return nil, err
	}
	if err := c.checkModelSizes(); err != nil {
		return nil, err
	}
	sch.effMemo, sch.effParts = map[*ComplexType]effAttrSet{}, map[*ComplexType]*particle{}
	for _, check := range []func() error{
		c.checkElementValues,
		c.checkIDAttributeUses,
		c.checkDuplicateConstraints,
		c.checkRedefinedGroups,
		c.checkAllRestrictions,
		c.checkKeyrefs,
		c.checkSubstitutionGroups,
		c.checkFinalDerivation,
		c.checkAttrDerivation,
		c.checkAllUPA,
	} {
		if err := check(); err != nil && !c.goOn(err) {
			return nil, err
		}
	}
	// Element Declaration Properties Correct 7 (1.1): every type alternative's
	// {type definition} is xs:error or derived from the declaration's own.
	for _, e := range c.alternated {
		for _, alt := range e.alternatives {
			if st, ok := alt.typ.(*SimpleType); ok && st == xsErrorType {
				continue
			}
			if alt.typ != nil && e.typ != nil && !derivesFrom(alt.typ, e.typ) {
				return nil, invalidAt(c.madeBy[e], "e-props-correct.7",
					"a type alternative of %s is not derived from its declared type", e.name)
			}
			if m := blockedMethod(alt.typ, e.typ, e.blocked); m != "" {
				return nil, invalidAt(c.madeBy[e], "e-props-correct.7",
					"a type alternative of %s is derived by %s, which is blocked", e.name, m)
			}
		}
	}
	if found != nil {
		return nil, errStopSchema
	}
	sch.effMemo, sch.effParts = nil, nil
	trees.uris.Freeze()
	sch.uris = trees.uris
	sch.cacheSimpleTypes()
	sch.memory = new(sync.Pool)
	sch.hinted = new(atomic.Pointer[hintedSchema])
	sch.files = files.Fresh()
	trees.release()
	return sch, nil
}

type compiler struct {
	found     *schemaErrors // the errors of a compile that goes on after one; else nil
	trees     *schemaTrees
	blockSets map[string]map[string]bool // see blockSet
	mem       schemaMemory
	texts     map[string]string               // see textID
	builtins  [256]*SimpleType                // see builtinType
	scopes    map[*xmltree.Node]*xmltree.Node // see nsScope
	siblings  bool                            // a wildcard has ##definedSibling
	edc       edcCheck                        // see checkElementConsistency
	// madeBy is the element each complex type and global element declaration was
	// made of, for the position of an error found once all of them are complete.
	madeBy map[any]*xmltree.Node
	// globals are the global element declarations in the order of the documents:
	// what goes through all of them finds the same error first every time.
	globals []*ElementDecl
	// docNames says which document a tree is of (Error.Document), and moved
	// which element of another document an element put into one by an xs:override
	// was copied from.
	docNames           map[*xmltree.Node]string
	moved              map[*xmltree.Node]*xmltree.Node
	keepDocs           bool // keep xs:documentation / pattern sources (CompileWithDocs)
	sch                *Schema
	tns                string
	elementQualified   bool
	attributeQualified bool
	finalDefault       string
	blockDefault       string
	imports            map[string]bool
	curDoc             *schemaDoc            // the document currently being compiled (setDoc)
	allICs             []*identityConstraint // every identity constraint, for cross-checks
	groups             map[xname]*modelGroup
	attrGroups         map[xname]*attrGroupDef
	// redefine* hold the pre-redefine components: a reference to a redefined name
	// from INSIDE the xs:redefine block denotes the original, not the redefinition.
	redefineType      map[xname]Type
	redefineGroup     map[xname]*modelGroup
	redefineAttrGroup map[xname]*attrGroupDef
	// notations holds the names of the declared notations.
	notations map[xname]bool
	// open holds every simpleType whose definition is being parsed, with its
	// derivation kind ("restriction"/"list"/"union"): a reference to one from
	// inside its own definition (an inline type naming the enclosing one,
	// which visitST's QName ordering cannot see) is a circular derivation —
	// tolerated only as a union member in XSD 1.0, see closeUnion.
	open map[*SimpleType]string
	// tnsByPath caches each schema document's targetNamespace by resolved path,
	// so an include/import directive reaching an already-collected document
	// still has its namespace-consistency rules checked (schF6).
	tnsByPath map[string]string
	// redefTargets records, per redefined document path, the {kind, name}
	// identities redefined INTO it (for the mutual-cycle discriminator).
	redefTargets map[string]map[string]bool
	// icRefs holds 1.1 identity-constraint @ref placeholders awaiting
	// resolution in checkKeyrefs.
	icRefs []*identityConstraint
	// redefineEdges records which document redefines which (by path), for the
	// indirect-cycle rule of src-redefine.2.
	redefineEdges map[string][]string
	// allCTs collects every complex type as it is parsed — named AND anonymous
	// (inline in element declarations) — so whole-schema checks like the
	// restriction validator see inline derivations too.
	allCTs []*ComplexType
	unread []unreadDoc           // documents that could not be read
	absent map[xname]*SimpleType // see absentType
	// attrGroupRefs is set (XSD 1.1) where some attribute groups refer to each
	// other in a circle: which groups each refers to.
	attrGroupRefs map[xname][]xname
	// alternated are the element declarations with type alternatives.
	alternated []*ElementDecl
	valued     []valuedElement  // element declarations for checkElementValues
	inlined    []inlinedSimple  // for checkInlinedSimpleTypes
	regrouped  []redefinedGroup // for checkRedefinedGroups
}

// work is a pending top-level component to compile: its declaration node plus the
// document (namespace context) it came from.
// placeError says of a schema error which document its position is in, and lets
// go of the document's tree.
func (c *compiler) placeError(err error) {
	e, ok := err.(*Error)
	if !ok || e.at == nil {
		return
	}
	n := e.at
	for {
		if from := c.moved[n]; from != nil {
			n = from
		} else if n.Parent != nil {
			n = n.Parent
		} else {
			break
		}
	}
	e.Document, e.at = c.docNames[n], nil
}

// badDocument is the error of a schema document that is not well-formed, with
// the place in it.
func badDocument(document, code, format string, args ...any) error {
	e := invalidf(code, format, args...)
	e.Document = document
	if pe, ok := args[len(args)-1].(*xmltree.ParseError); ok {
		e.Line, e.Col = pe.Line, pe.Col
	}
	return e
}

// documentName is the path a schema document was read from as an error gives
// it: relative to the base directory of the schema set.
func (c *compiler) documentName(path string) string {
	if fileuri.IsRemote(path) {
		return path
	}
	if c.sch.baseDir != "" {
		if rel, err := filepath.Rel(c.sch.baseDir, path); err == nil {
			path = rel
		}
	}
	return filepath.ToSlash(path)
}

type work struct {
	sd   *schemaDoc
	node *xmltree.Node
}

// applyRedefinitions installs xs:redefine redefinitions over the fully-compiled
// originals. All originals are stashed first (so a self-reference resolves to the
// pre-redefine component), then each redefinition is compiled into a fresh slot
// under the same name.
// checkRedefineSyntax enforces the src-redefine rules that constrain the SHAPE
// of an xs:redefine: no name may be redefined twice in the same element, and a
// redefined group/attributeGroup may refer to itself at most once, with
// minOccurs = maxOccurs = 1 (the self-reference stands for the original, which
// cannot be repeated or made optional).
func (c *compiler) checkRedefineSyntax(redefs []work) error {
	seen := map[*xmltree.Node]map[string]bool{}
	for _, w := range redefs {
		name := declName(w.node)
		kind := w.node.Local()
		parent := w.node.Parent
		if seen[parent] == nil {
			seen[parent] = map[string]bool{}
		}
		if seen[parent][kind+" "+name] {
			return invalidAt(w.node, "sch-props-correct.2", "%s %q is redefined twice in one xs:redefine", kind, name)
		}
		seen[parent][kind+" "+name] = true

		if kind != "group" && kind != "attributeGroup" {
			continue
		}
		self := xname{w.sd.tns, name}
		refs := c.selfReferences(w.node, kind, self)
		if len(refs) > 1 {
			return invalidAt(w.node, selfReferenceRule(kind), "redefined %s %q refers to itself more than once", kind, name)
		}
		for _, r := range refs {
			min, hasMin := r.AttrLocal("minOccurs")
			max, hasMax := r.AttrLocal("maxOccurs")
			if (hasMin && min != "1") || (hasMax && max != "1") {
				return invalidAt(r, "src-redefine.6.1.2", "the self-reference in redefined %s %q must have minOccurs = maxOccurs = 1", kind, name)
			}
		}
	}
	return nil
}

func (c *compiler) applyRedefinitions(redefs []work) error {
	// Snapshot every original first (so a self-reference resolves to the
	// pre-redefine component even when redefinitions cross-reference). A
	// redefinition whose original is not found (e.g. a chameleon namespace case we
	// do not port) is skipped rather than treated as an error, to avoid rejecting a
	// valid schema.
	if err := c.checkRedefineSyntax(redefs); err != nil {
		return err
	}
	// Apply INNERMOST-first: `collected` lists documents outermost-first (a
	// document is appended before its redefine targets are collected), so the
	// reverse order builds a redefine CHAIN bottom-up — and each original is
	// snapshotted AT APPLICATION time, so an outer redefinition's self-reference
	// composes over the already-redefined inner component (stZ033: enum{2,3}
	// then enum{3}; schN10: the duplicated group members meet in one UPA check).
	applied := make([]work, len(redefs))
	for i, w := range redefs {
		applied[len(redefs)-1-i] = w
	}
	// Compile each redefinition INTO the original component (mutating it in place),
	// so existing references to the name now see the redefinition.
	for _, w := range applied {
		name := declName(w.node)
		k := xname{w.sd.tns, name}
		ok := false
		switch w.node.Local() {
		case "simpleType":
			if o, found := c.sch.types[k].(*SimpleType); found {
				cp := *o
				c.redefineType[k], ok = &cp, true
			}
		case "complexType":
			if o, found := c.sch.types[k].(*ComplexType); found {
				cp := *o
				c.redefineType[k], ok = &cp, true
				c.allCTs = append(c.allCTs, &cp) // the original has to be correct too
				c.madeBy[&cp] = c.madeBy[o]
			}
		case "group":
			if orig, found := c.groups[k]; found {
				cp := *orig
				c.redefineGroup[k], ok = &cp, true
			}
		case "attributeGroup":
			if orig, found := c.attrGroups[k]; found {
				cp := *orig
				c.redefineAttrGroup[k], ok = &cp, true
			}
		}
		if !ok {
			// src-redefine.6.1.1/7.1: a redefinition must have something to
			// redefine — the name has to exist in the document being redefined.
			return invalidAt(w.node, redefineTargetRule(w.node.Local()), "redefined %s %s is not present in the redefined schema", w.node.Local(), k)
		}
		c.setDoc(w.sd)
		switch w.node.Local() {
		case "simpleType":
			if !c.redefineSelfDerives(w.node, k) {
				return invalidAt(w.node, "src-redefine.5", "redefined simpleType %s must restrict itself", k)
			}
			st := c.sch.types[k].(*SimpleType)
			*st = SimpleType{name: k}
			if err := c.parseSimpleTypeInto(st, w.node); err != nil {
				return err
			}
		case "complexType":
			if !c.redefineSelfDerives(w.node, k) {
				return invalidAt(w.node, "src-redefine.5", "redefined complexType %s must derive from itself", k)
			}
			ct := c.sch.types[k].(*ComplexType)
			*ct = ComplexType{name: k}
			if err := c.parseComplexTypeInto(ct, w.node); err != nil {
				return err
			}
		case "group":
			g, err := c.parseGroupBody(w.node)
			if err != nil {
				return err
			}
			// src-redefine.6.2.2: with NO self-reference, the redefinition must
			// be a valid RESTRICTION of the original (schR5, schZ006, mgO013):
			// checkRedefinedGroups, once every group is what it will be.
			if len(c.selfReferences(w.node, "group", k)) == 0 {
				c.regrouped = append(c.regrouped, redefinedGroup{name: k, node: w.node, now: g, was: c.redefineGroup[k]})
			}
			*c.groups[k] = *g
		case "attributeGroup":
			ag, err := c.parseAttrGroupBody(w.node)
			if err != nil {
				return err
			}
			// src-redefine.7.2.2: with NO self-reference, the redefinition's
			// uses must be a valid restriction of the original's (schM10,
			// attgC028, attgZ002/Z003).
			if len(c.selfReferences(w.node, "attributeGroup", k)) == 0 {
				if err := c.sch.attrGroupRestrictsOK(ag, c.redefineAttrGroup[k], k); err != nil {
					return locateSchemaError(err, w.node)
				}
			}
			*c.attrGroups[k] = *ag
		}
	}
	return nil
}

// selfReferences returns the references to self in a redefinition of it (a group
// or an attribute group). In 1.1 one within an element does not count: it means
// the group as it is now (Structures 1.1 §4.2.4 clause 6.1).
func (c *compiler) selfReferences(node *xmltree.Node, kind string, self xname) (refs []*xmltree.Node) {
	for _, ch := range node.Children {
		if ch.Kind != xmltree.KindElement || c.sch.version == Version11 && isXS(ch, "element") {
			continue
		}
		if isXS(ch, kind) {
			if ref, ok := ch.AttrLocal("ref"); ok && resolveQName(ch, ref) == self {
				refs = append(refs, ch)
			}
		}
		refs = append(refs, c.selfReferences(ch, kind, self)...)
	}
	return refs
}

// attrGroupRestrictsOK enforces the restriction reading of src-redefine.7.2.2:
// the redefined attributeGroup may drop nothing required, add nothing new, and
// must preserve fixed values as fixed.
func (s *Schema) attrGroupRestrictsOK(nu, orig *attrGroupDef, k xname) error {
	if nu.wildcard != nil && (orig.wildcard == nil || !s.attrWildcardRestricts(nu.wildcard, orig.wildcard, false)) {
		return invalidf("src-redefine.7.2.2", "the wildcard of the redefined attributeGroup %s is not a restriction of the original's", k)
	}
	byName := map[xname]*attrUse{}
	for _, ou := range orig.uses {
		byName[ou.decl.name] = ou
	}
	newNames := map[xname]bool{}
	for _, u := range nu.uses {
		newNames[u.decl.name] = true
	}
	for _, ou := range orig.uses {
		if ou.required && !newNames[ou.decl.name] {
			return invalidf("src-redefine.7.2.2", "redefined attributeGroup %s drops required attribute %s", k, ou.decl.name)
		}
	}
	for _, u := range nu.uses {
		ou, ok := byName[u.decl.name]
		if !ok {
			if orig.wildcard == nil || !wildcardMatches(orig.wildcard, u.decl.name) {
				return invalidf("src-redefine.7.2.2", "redefined attributeGroup %s adds attribute %s", k, u.decl.name)
			}
			continue
		}
		if ou.required && !u.required {
			return invalidf("src-redefine.7.2.2", "redefined attributeGroup %s weakens required attribute %s", k, u.decl.name)
		}
		if ou.decl.typ != nil && u.decl.typ != nil && !typeRestrictsFrom(u.decl.typ, ou.decl.typ) {
			return invalidf("src-redefine.7.2.2", "redefined attributeGroup %s changes the type of %s to one not derived from the original", k, u.decl.name)
		}
		if ou.hasFixed {
			if u.hasDefault || !u.hasFixed || !sameFixed(ou.decl.typ, u.fixed, ou.fixed, u.vcScope, ou.vcScope) {
				return invalidf("src-redefine.7.2.2", "redefined attributeGroup %s does not preserve the fixed value of %s", k, u.decl.name)
			}
		}
	}
	return nil
}

// redefineSelfDerives enforces src-redefine.5/6: a redefined simpleType must be a
// restriction of the type it redefines, and a redefined complexType must derive
// (restriction or extension) from itself. A redefinition that instead derives from
// some other type — or does not derive at all — is invalid.
func (c *compiler) redefineSelfDerives(node *xmltree.Node, k xname) bool {
	var deriv *xmltree.Node
	switch node.Local() {
	case "simpleType":
		deriv = firstXSChild(node, "restriction")
	case "complexType":
		for _, model := range []string{"complexContent", "simpleContent"} {
			if m := firstXSChild(node, model); m != nil {
				if deriv = firstXSChild(m, "restriction"); deriv == nil {
					deriv = firstXSChild(m, "extension")
				}
				break
			}
		}
	}
	if deriv == nil {
		return false // no self-derivation (e.g. a bare complexType) is not a valid redefinition
	}
	base, ok := deriv.AttrLocal("base")
	if !ok {
		return false
	}
	bn := resolveQName(deriv, base)
	if bn == k {
		return true
	}
	return false
}

// setDoc switches the compiler's namespace context to a particular document.
func (c *compiler) setDoc(sd *schemaDoc) {
	c.curDoc = sd
	c.tns = sd.tns
	c.elementQualified = sd.elemQ
	c.attributeQualified = sd.attrQ
	c.finalDefault = sd.finalDefault
	c.blockDefault = sd.blockDefault
	c.imports = sd.imports
}

// reachableNS reports whether a reference in the current document may resolve
// into namespace ns: its own target namespace, one it imports, or the XSD
// namespace itself (src-resolve / "must be imported to be referenced").
func (c *compiler) reachableNS(ns string) bool {
	switch {
	case ns == c.tns || ns == xsNS || ns == xmlNS || ns == xsiNS:
		return true
	}
	return c.imports[ns]
}

type attrGroupDef struct {
	uses     []*attrUse
	wildcard *wildcard
}

// checkSubstGroupCycles rejects a substitution-group affiliation that loops back
// on itself (element A substitutes B substitutes … A). Walks the affiliation chain
// by name, so there is no typed-nil pointer risk.
func (c *compiler) checkSubstGroupCycles() error {
	// open is the path being walked, done what no cycle can be reached from.
	const open, done = 1, 2
	state := make(map[*ElementDecl]int8, len(c.globals))
	var walk func(d *ElementDecl) bool
	walk = func(d *ElementDecl) bool {
		if len(d.substGroups) == 0 || state[d] == done {
			return false
		}
		if state[d] == open {
			return true
		}
		state[d] = open
		for _, h := range d.substGroups {
			if hd := c.sch.elements[h]; hd != nil && walk(hd) {
				return true
			}
		}
		state[d] = done
		return false
	}
	for _, e := range c.globals {
		if walk(e) {
			return invalidAt(c.madeBy[e], c.sch.version.rule("e-props-correct.6", "e-props-correct.5"), "cyclic substitution group")
		}
	}
	return nil
}

// buildSubstitutionGroups indexes each head element to its (direct) members.
// inheritSubstGroupTypes gives an element declared with neither @type nor an
// inline type the {type definition} of its substitution-group head (walking up
// through heads that are themselves defaulted), per XSD §3.3.2.
func (c *compiler) inheritSubstGroupTypes() {
	given := make(map[*ElementDecl]bool, len(c.globals)) // those that have their type
	var chain []*ElementDecl
	for _, e := range c.globals {
		chain = chain[:0]
		// A defaulted type comes from the FIRST affiliation (§3.3.2). There is no
		// cycle (checkSubstGroupCycles).
		for cur := e; cur != nil && cur.typeDefaulted && len(cur.substGroups) > 0 && !given[cur]; {
			given[cur] = true
			chain = append(chain, cur)
			cur = c.sch.elements[cur.substGroups[0]]
		}
		for i := len(chain) - 1; i >= 0; i-- {
			if h := c.sch.elements[chain[i].substGroups[0]]; h != nil && h.typ != nil {
				chain[i].typ = h.typ
			}
		}
	}
}

// checkTypeCycles rejects a type that participates in its own derivation chain
// (st-props-correct.2 / ct-props-correct.3: base type definitions may not form
// a cycle — e.g. a complexType extending itself, addB101).
func (c *compiler) checkTypeCycles() error {
	// A cycle has a complex type in it: one of simple types alone was found
	// when they were put in order.
	done := make(map[*ComplexType]bool, len(c.allCTs))
	onPath := map[*ComplexType]bool{}
	for _, ct := range c.allCTs {
		c.sch.poll()
		clear(onPath)
		for cur := ct; cur != nil && !done[cur]; {
			if onPath[cur] {
				return invalidAt(c.madeBy[ct], "ct-props-correct.3", "circular type derivation involving %s", ct.name)
			}
			onPath[cur] = true
			cur, _ = cur.baseType.(*ComplexType)
		}
		for t := range onPath {
			done[t] = true
		}
	}
	return nil
}

// checkIDAttributeUses enforces ct-props-correct.5 (XSD 1.0 only): a complex
// type may not have two attribute uses whose types are or derive from xs:ID.
func (c *compiler) checkIDAttributeUses() error {
	if c.sch.version != Version10 {
		return nil
	}
	for _, ct := range c.allCTs {
		c.sch.poll()
		uses, _ := c.sch.effectiveAttrs(ct)
		n := 0
		for _, u := range uses {
			if u.prohibited || u.decl.typ == nil {
				continue
			}
			if u.decl.typ.resolvePrim() == xpath.XSid {
				if n++; n > 1 {
					return invalidAt(c.madeBy[ct], "ct-props-correct.5", "complex type %s has more than one ID-typed attribute", ct.name)
				}
			}
		}
	}
	return nil
}

func (c *compiler) buildSubstitutionGroups() {
	for _, e := range c.globals {
		for _, h := range e.substGroups {
			c.sch.substMembers[h] = append(c.sch.substMembers[h], e)
		}
	}
}

// --- global element / attribute ---------------------------------------------

func (c *compiler) parseGlobalElement(node *xmltree.Node) (err error) {
	defer locate(&err, node)
	decl := c.sch.elements[xname{c.tns, declName(node)}] // made in pass 1
	if err := c.fillElementCommon(decl, node); err != nil {
		return err
	}
	if err := c.checkElementValue(decl, node); err != nil {
		return err
	}
	if sg, ok := node.AttrLocal("substitutionGroup"); ok {
		if c.sch.version == Version10 {
			// 1.0: the attribute is a single QName.
			if !validQNameLexical(xmltree.TrimSpace(sg)) {
				return invalidf(attInvalid, "invalid QName in substitutionGroup %q", sg)
			}
			decl.substGroups = []xname{resolveQName(node, sg)}
		} else {
			// 1.1: xs:QNameList — the element joins EVERY named group.
			for _, tok := range xmltree.Fields(sg) {
				decl.substGroups = append(decl.substGroups, resolveQName(node, tok))
			}
		}
	}
	for _, h := range decl.substGroups {
		if c.sch.version == Version10 {
			if c.sch.elements[h] == nil && (h.Space == xsNS || !c.reachableNS(h.Space)) {
				return invalidAt(node, "src-resolve", "the substitution group head %s of element %s is in a namespace this schema does not import", h, decl.name.Local)
			}
			break // a missing component is no error of the schema (Structures 1.0 §5.3; missing001, missing003)
		}
		if c.sch.elements[h] == nil || !c.reachableNS(h.Space) {
			return invalidAt(node, "src-resolve", "the substitution group head %s of element %s is not declared", h, decl.name.Local)
		}
	}
	decl.abstract = attrIs(node, "abstract", "true")
	cs, err := c.parseIdentityConstraints(node)
	if err != nil {
		return err
	}
	decl.constraints = cs
	if decl.alternatives, err = c.parseAlternatives(node); err != nil {
		return err
	}
	if decl.alternatives != nil {
		c.alternated = append(c.alternated, decl)
	}
	return nil
}

// fillElementCommon resolves an element's type (type= | inline | default anyType)
// and nillable/default/fixed. Used for global and local elements.
func (c *compiler) fillElementCommon(decl *ElementDecl, node *xmltree.Node) (err error) {
	defer locate(&err, node)
	decl.docs = c.docsOf(node)
	decl.msgs = assertMessages(node)
	decl.nillable = attrIs(node, "nillable", "true")
	if b, ok := node.AttrLocal("block"); ok {
		decl.blocked = c.blockSet(b)
	} else if c.blockDefault != "" {
		decl.blocked = c.blockSet(c.blockDefault)
	}
	if f, ok := node.AttrLocal("final"); ok {
		decl.final = c.blockSet(f)
	} else if c.finalDefault != "" {
		decl.final = c.blockSet(c.finalDefault)
	}
	if d, ok := node.AttrLocal("default"); ok {
		decl.def, decl.hasDefault = d, true
	}
	if f, ok := node.AttrLocal("fixed"); ok {
		decl.fixed, decl.hasFixed = f, true
	}
	if decl.hasDefault || decl.hasFixed {
		decl.vcScope = c.nsScope(node)
	}
	if typeRef, ok := node.AttrLocal("type"); ok {
		t, err := c.resolveTypeTolerant(node, typeRef)
		if err != nil {
			return err
		}
		if st, ok := t.(*SimpleType); ok && !st.absent() {
			if err := c.checkNotationUsable(st); err != nil {
				return err
			}
		}
		decl.typ = t
		return nil
	}
	if st := firstXSChild(node, "simpleType"); st != nil {
		t := &SimpleType{}
		if err := c.parseSimpleTypeInto(t, st); err != nil {
			return err
		}
		decl.typ = t
		return nil
	}
	if ct := firstXSChild(node, "complexType"); ct != nil {
		t := &ComplexType{}
		if err := c.parseComplexTypeInto(t, ct); err != nil {
			return err
		}
		decl.typ = t
		return nil
	}
	// No type ⇒ xs:anyType: accept any content (a permissive complex type) —
	// unless a substitution-group affiliation supplies the head's type later.
	decl.typ = anyType()
	decl.typeDefaulted = true
	return nil
}

func (c *compiler) parseGlobalAttribute(node *xmltree.Node) (err error) {
	defer locate(&err, node)
	ad := c.sch.attributes[xname{c.tns, declName(node)}] // made in pass 1
	st, err := c.attributeType(node)
	if err != nil {
		return err
	}
	ad.typ = st
	ad.docs = c.docsOf(node)
	ad.msgs = assertMessages(node)
	ad.inheritable = boolAttrTrue(node, "inheritable")
	c.sch.hasInheritable = c.sch.hasInheritable || ad.inheritable
	if d, ok := node.AttrLocal("default"); ok {
		ad.def, ad.hasDefault, ad.vcScope = d, true, c.nsScope(node)
	}
	if f, ok := node.AttrLocal("fixed"); ok {
		ad.fixed, ad.hasFixed, ad.vcScope = f, true, c.nsScope(node)
	}
	if err := checkValueConstraint(st, node, c.sch.version); err != nil {
		return err
	}
	return nil
}

// inlinedSimple is the xs:simpleType written in a restriction of the simple
// content of base.
type inlinedSimple struct {
	st   *SimpleType
	node *xmltree.Node
	base Type
}

// checkInlinedSimpleTypes checks that they are derived from the content type
// they restrict (derivation-ok-restriction 5.2.2.1, 1.1 2.2.2.1; particlesZ018: a
// list of xs:int restricting xs:decimal content), once every type is complete.
// Mixed content has no type to derive from.
func (c *compiler) checkInlinedSimpleTypes() error {
	for _, in := range c.inlined {
		if ct, ok := in.base.(*ComplexType); !ok || ct.kind != contentSimple {
			continue
		}
		if bst := simpleContentType(in.base); bst != nil && !isURTypeSimple(bst) && !typeRestrictsFrom(in.st, bst) {
			return invalidAt(in.node, c.sch.version.rule("derivation-ok-restriction.5.2.2.1", "derivation-ok-restriction.2.2.2.1"),
				"the inline simple type is not derived from the base's content type")
		}
	}
	return nil
}

// redefinedGroup is a group that an xs:redefine declares anew without a reference
// to what it was.
type redefinedGroup struct {
	name     xname
	node     *xmltree.Node
	now, was *modelGroup
}

// checkRedefinedGroups checks that each is a restriction of what it was
// (src-redefine.6.2.2): XSD 1.0 compares the particles (Structures 1.0 §4.2.2), 1.1
// only asks that every sequence of elements the new group accepts is one the old
// group accepted (Structures 1.1 §4.2.4). The groups they refer to may be declared
// further down or in another document, so this waits until all are there.
func (c *compiler) checkRedefinedGroups() error {
	for _, g := range c.regrouped {
		rc := &restrictionChecker{sch: c.sch, sequences: true}
		now, was := &particle{min: 1, max: 1, term: g.now}, &particle{min: 1, max: 1, term: g.was}
		ok := false
		answer := subsetUnknown
		if c.sch.version == Version11 {
			answer = rc.contentSubset(now, nil, was, nil)
		}
		if ok = answer == subsetYes; answer == subsetUnknown {
			ok = rc.particleRestricts(now, was)
		}
		if !ok {
			return invalidAt(g.node, "src-redefine.6.2.2", "redefined group %s is not a valid restriction of the original%s", g.name, rc.refusal())
		}
	}
	return nil
}

// valuedElement is an element declaration with a default or fixed value.
type valuedElement struct {
	decl *ElementDecl
	node *xmltree.Node
}

// checkElementValue checks the value constraint of decl, declared by node: at
// once for a simple type, and once every type is complete for any other
// (checkElementValues), which may be declared further down.
func (c *compiler) checkElementValue(decl *ElementDecl, node *xmltree.Node) (err error) {
	defer locate(&err, node)
	if _, ok := decl.typ.(*SimpleType); ok || !decl.hasDefault && !decl.hasFixed {
		return checkValueConstraint(decl.typ, node, c.sch.version)
	}
	c.valued = append(c.valued, valuedElement{decl, node})
	return nil
}

func (c *compiler) checkElementValues() error {
	if err := c.checkInlinedSimpleTypes(); err != nil {
		return err
	}
	for _, v := range c.valued {
		if err := checkValueConstraint(v.decl.typ, v.node, c.sch.version); err != nil {
			if err = locateSchemaError(err, v.node); !c.goOn(err) {
				return err
			}
			continue
		}
		// cos-valid-default 2.2.2: the content that the value stands for has no
		// elements, so the mixed content model must admit that.
		if ct, ok := v.decl.typ.(*ComplexType); ok && ct.kind == contentMixed && !particleEmptiable(c.sch.effectiveParticle(ct), 0) {
			return invalidAt(v.node, "cos-valid-default.2.2.2", "element %s has a value constraint, but its type requires child elements", v.decl.name.Local)
		}
	}
	return nil
}

// checkValueConstraint verifies that a fixed/default value on node is a valid
// value of type t.
func checkValueConstraint(t Type, node *xmltree.Node, ver Version) error {
	v, ok := node.AttrLocal("fixed")
	if !ok {
		v, ok = node.AttrLocal("default")
	}
	if !ok {
		return nil
	}
	var st *SimpleType
	switch tt := t.(type) {
	case *SimpleType:
		st = tt
	case *ComplexType:
		if tt.kind == contentSimple {
			st = tt.simpleType
		} else if tt.kind == contentElementOnly || tt.kind == contentEmpty {
			// A value constraint supplies character content, which element-only
			// content has nowhere to put — in BOTH versions (1.1 only relaxed
			// the ID rule below, not this one; elemD004/elemG003/elemG004).
			return invalidf("cos-valid-default.2.1", "a value constraint requires simple or mixed content")
		}
	}
	if st == nil || st.absent() {
		return nil // complex/empty/absent content type: nothing to validate against
	}
	// An ID is unique per document, so a declaration that would hand the same ID
	// to every instance of itself cannot have a value constraint. XSD 1.1 dropped
	// the rule.
	if ver == Version10 && st.resolvePrim() == xpath.XSid {
		return invalidf(idValueRule(node), "an ID-typed declaration must not have a value constraint")
	}
	if err := st.validateIn(v, node); err != nil {
		return invalidf(valueConstraintRule(node, ver), "value constraint %q is not valid for the type: %v", v, err)
	}
	if ver == Version10 {
		return (&Schema{version: ver}).yearZeroOKSimple(st, v)
	}
	return nil
}

func (c *compiler) attributeType(node *xmltree.Node) (*SimpleType, error) {
	if typeRef, ok := node.AttrLocal("type"); ok {
		t, err := c.resolveTypeTolerant(node, typeRef)
		if err != nil {
			return nil, err
		}
		st, ok := t.(*SimpleType)
		if !ok {
			return nil, invalidf("src-resolve", "attribute type must be simple")
		}
		if !st.absent() {
			if err := c.checkNotationUsable(st); err != nil {
				return nil, err
			}
		}
		return st, nil
	}
	if inline := firstXSChild(node, "simpleType"); inline != nil {
		st := &SimpleType{}
		if err := c.parseSimpleTypeInto(st, inline); err != nil {
			return nil, err
		}
		return st, nil
	}
	return anySimpleType(), nil
}

// --- type resolution --------------------------------------------------------

func (c *compiler) resolveType(node *xmltree.Node, qname string) (Type, error) {
	n := resolveQName(node, qname)
	if n.Space == xsNS {
		if c.sch.version == Version10 && xsd11OnlyBuiltin[n.Local] {
			return nil, invalidf("src-resolve", "xs:%s is an XSD 1.1 type", n.Local)
		}
		if n.Local == "error" {
			return xsErrorType, nil // 1.1-only; the Version10 gate above rejected it there
		}
		if lt, ok := builtinList(n.Local); ok {
			return lt, nil
		}
		if at, ok := builtinAtom(n.Local); ok {
			if st := c.builtins[uint8(at)]; st != nil {
				return st, nil
			}
			st := &SimpleType{variety: vAtomic, baseBuiltin: true, prim: at}
			c.builtins[uint8(at)] = st
			if at == xpath.XSdateTimeStamp {
				// §3.4.28: dateTimeStamp carries {explicitTimezone: required,
				// fixed} (zone101/102, d3_4_28si11s). The facets keep linkBase
				// from collapsing restrictions of it, so the chain checks see it.
				st.facets.explicitTZ = "required"
				st.facets.fixed = map[string]bool{"explicitTimezone": true}
			}
			return st, nil
		}
		if n.Local == "anyType" {
			return anyType(), nil
		}
		// The XSD namespace is not closed to user declarations: XML Schema's
		// OWN schema-for-schemas (XMLSchema.xsd) declares a handful of global
		// simple types in it that are not datatypes — xs:derivationControl,
		// xs:blockSet, xs:formChoice, xs:namespaceList and friends — and a
		// schema that IMPORTS that document may legitimately reference them
		// (catalog-009: schema-for-xslt30.xsd imports XMLSchema.xsd because a
		// stylesheet may carry an inline xs:schema). Those live in the ordinary
		// global type table, so consult it before reporting a bad reference;
		// nothing changes for a schema that never imported it, which is every
		// case below.
		if t, ok := c.sch.types[n]; ok && !isNilType(t) {
			return t, nil
		}
		// Every real builtin resolved above: an unknown local in the XSD
		// namespace is a reference error, not a missing feature (stK002's
		// xsd:timeDuration, xsd003b.e's xsd:undefined, ctD024's
		// xs:timeInstant — all 1999-CR relics the suite expects rejected).
		return nil, invalidf("src-resolve", "unknown built-in type xs:%s%s", n.Local, builtinHint(n.Local))
	}
	if comp := redefinedAround(node); comp != nil && (comp.Local() == "simpleType" || comp.Local() == "complexType") && c.isRedefinition(comp, n) {
		// The base a redefined type gives is what it was; every other reference
		// to it means what it is now (§4.2.2).
		if by := node.Parent; by == comp || by != nil && by.Parent == comp && (by.Local() == "complexContent" || by.Local() == "simpleContent") {
			if orig, ok := c.redefineType[n]; ok {
				return orig, nil
			}
		}
	}
	if t, ok := c.sch.types[n]; ok {
		if !c.reachableNS(n.Space) {
			return nil, invalidf("src-resolve", "type %s is in a namespace this schema does not import", n)
		}
		return t, nil
	}
	return nil, invalidf("src-resolve", "unresolved type %s", n)
}

// redefinedAround returns the child of an xs:redefine that node lies in, nil if
// there is none.
func redefinedAround(node *xmltree.Node) *xmltree.Node {
	for n := node; n != nil && n.Parent != nil; n = n.Parent {
		if isXS(n.Parent, "redefine") {
			return n
		}
	}
	return nil
}

// isRedefinition reports whether comp, a child of an xs:redefine in the document
// being compiled, declares name anew. Only a reference of a component to itself
// means what it was: "only the redefined components are used, even when
// referenced from other incorporated components, whether redefined themselves or
// not" (Structures 1.0 §4.2.2, 1.1 §4.2.4).
func (c *compiler) isRedefinition(comp *xmltree.Node, name xname) bool {
	return declName(comp) == name.Local && c.tns == name.Space
}

func anyType() *ComplexType {
	return &ComplexType{name: xname{xsNS, "anyType"}, kind: contentMixed,
		particle:     &particle{min: 0, max: unbounded, term: &wildcard{nsMode: "any", process: "lax"}},
		attrWildcard: &wildcard{nsMode: "any", process: "lax"}}
}

// isURTypeSimple reports whether st is the bare ur-type sentinel a reference to
// xs:anySimpleType or xs:anyAtomicType produces — no name, no user derivation
// steps, no facets, ur-type primitive.
func isURTypeSimple(st *SimpleType) bool {
	return st != nil && st.baseBuiltin && st.base == nil && st.name.Local == "" &&
		st.variety == vAtomic && !st.facets.any() &&
		(st.prim == xpath.XSanyAtomicType || st.prim == xpath.XSuntypedAtomic)
}

func anySimpleType() *SimpleType {
	return &SimpleType{variety: vAtomic, baseBuiltin: true, prim: xpath.XSanyAtomicType}
}

// seedXSIAttributes declares the four attributes of the XSI namespace, which
// every schema implicitly contains (XSD §3.2.7). Without them a schema that
// references one — xs:attribute ref="xsi:type" — fails to resolve. Instance
// validation handles xsi:* separately, so these declarations only serve
// references from schema documents.
func seedXSIAttributes(sch *Schema) {
	builtin := func(t xpath.AtomType) *SimpleType {
		return &SimpleType{variety: vAtomic, baseBuiltin: true, prim: t}
	}
	uriList := &SimpleType{variety: vList, item: builtin(xpath.XSanyURI)}
	for name, typ := range map[string]*SimpleType{
		"type":                      builtin(xpath.XSqname),
		"nil":                       builtin(xpath.XSboolean),
		"schemaLocation":            uriList,
		"noNamespaceSchemaLocation": builtin(xpath.XSanyURI),
	} {
		n := xname{xsiNS, name}
		sch.attributes[n] = &AttributeDecl{name: n, typ: typ}
	}
}

// --- simple types (from M1) -------------------------------------------------

// stDep is a simpleType derivation dependency. hard marks a restriction @base or
// list @itemType edge — a cycle through one of those is an invalid circular
// derivation. A union @memberTypes edge is soft: a pure-union cycle (whose members
// still bottom out in concrete types) is permitted, so it orders but never rejects.
type stDep struct {
	n    xname
	hard bool
}

// simpleTypeDeps returns the named simpleTypes a definition derives from (the
// restriction @base, list @itemType, and union @memberTypes) so the compiler can
// order compilation base-first. Inline (anonymous) derivations and builtin
// references need no ordering and are simply resolved as encountered.
func simpleTypeDeps(node *xmltree.Node) []stDep {
	var deps []stDep
	add := func(ref string, on *xmltree.Node, hard bool) {
		for q, rest := xmltree.NextField(ref); q != ""; q, rest = xmltree.NextField(rest) {
			deps = append(deps, stDep{resolveQName(on, q), hard})
		}
	}
	// The anonymous types inside are built with the type, so what they are
	// derived from has to be there first as well.
	inline := func(n *xmltree.Node, hard bool) {
		for _, ch := range n.Children {
			if isXS(ch, "simpleType") {
				for _, d := range simpleTypeDeps(ch) {
					deps = append(deps, stDep{d.n, d.hard || hard})
				}
			}
		}
	}
	for _, ch := range node.Children {
		switch {
		case isXS(ch, "restriction"):
			if b, ok := ch.AttrLocal("base"); ok {
				add(b, ch, true)
			}
			inline(ch, true)
		case isXS(ch, "list"):
			if it, ok := ch.AttrLocal("itemType"); ok {
				add(it, ch, true)
			}
			inline(ch, true)
		case isXS(ch, "union"):
			if mt, ok := ch.AttrLocal("memberTypes"); ok {
				add(mt, ch, false)
			}
			inline(ch, false)
		}
	}
	return deps
}

func (c *compiler) parseSimpleTypeInto(st *SimpleType, node *xmltree.Node) (err error) {
	defer locate(&err, node)
	if err := checkSimpleTypeStructure(node); err != nil {
		return err
	}
	st.declared = true
	st.docs = c.docsOf(node)
	if f, ok := node.AttrLocal("final"); ok {
		st.final = parseSimpleFinal(f)
	} else if c.finalDefault != "" {
		st.final = parseSimpleFinal(c.finalDefault)
	}
	if c.open == nil {
		c.open = map[*SimpleType]string{}
	}
	defer delete(c.open, st)
	if r := firstXSChild(node, "restriction"); r != nil {
		c.open[st] = "restriction"
		return c.parseRestriction(st, r)
	}
	if l := firstXSChild(node, "list"); l != nil {
		c.open[st] = "list"
		return c.parseList(st, l)
	}
	if u := firstXSChild(node, "union"); u != nil {
		c.open[st] = "union"
		return c.parseUnion(st, u)
	}
	return invalidf(errElementContent, "simpleType without restriction/list/union")
}

// errCircularST is the verdict on a simpleType that derives from itself.
func errCircularST() error { return invalidf("st-props-correct.2", "circular simpleType derivation") }

// errCircularUnion is XSD 1.1's on a union that is a member of itself.
func errCircularUnion() error {
	return invalidf("cos-st-restricts.3.3", "circular simpleType derivation: the union is a member of itself")
}

// closeUnion ends the construction of union st's member list. XSD 1.0 does not
// forbid a cycle of unions: the ordering pass (visitST) tolerates one through
// named types (the suite's stE110), and one through an inline union naming an
// enclosing type never reaches that pass at all. Left in the component graph,
// such a cycle makes every later walk over members — validation, derivation
// checks, the model view — recurse until the stack overflows (a fatal error
// no recover catches; issue #12). A union's value space is the union of its
// members' value spaces, so the least fixed point of a cycle is simply the
// members from which st is NOT reachable, collected in member order through
// the cyclic ones: st takes those as its members, and the invariant that no
// cycle runs through a finished union holds, since a cycle closes at the
// union finished last, whose check sees every edge of it. XSD 1.1 forbids
// the cycle outright (cos-no-circular-unions), as visitST does for named ones.
func (c *compiler) closeUnion(st *SimpleType) error {
	if !unionReaches(st.members, st, map[*SimpleType]bool{st: true}) {
		return nil
	}
	if c.sch.version == Version11 {
		return errCircularST()
	}
	var members []*SimpleType
	seen := map[*SimpleType]bool{st: true}
	var collect func(ms []*SimpleType)
	collect = func(ms []*SimpleType) {
		for _, m := range ms {
			if m == nil || seen[m] {
				continue
			}
			seen[m] = true
			if unionReaches(m.members, st, map[*SimpleType]bool{m: true}) {
				collect(m.members)
				continue
			}
			members = append(members, m)
		}
	}
	collect(st.members)
	st.members = members
	return nil
}

// unionReaches reports whether target is reachable from ms along union
// membership (a restriction of a union carries its base's members, so that
// edge is covered too); seen holds the types already entered.
func unionReaches(ms []*SimpleType, target *SimpleType, seen map[*SimpleType]bool) bool {
	for _, m := range ms {
		if m == target {
			return true
		}
		if m == nil || seen[m] {
			continue
		}
		seen[m] = true
		if unionReaches(m.members, target, seen) {
			return true
		}
	}
	return false
}

func (c *compiler) parseRestriction(st *SimpleType, r *xmltree.Node) (err error) {
	defer locate(&err, r)
	st.variety = vAtomic
	if baseRef, ok := r.AttrLocal("base"); ok {
		base, err := c.resolveSimpleType(r, baseRef)
		if err != nil {
			return err
		}
		if _, open := c.open[base]; open {
			return errCircularST()
		}
		if err := checkSimpleFinal(base, "restriction", c.sch.version); err != nil {
			return err
		}
		linkBase(st, base)
	} else if inline := firstXSChild(r, "simpleType"); inline != nil {
		base := &SimpleType{}
		if err := c.parseSimpleTypeInto(base, inline); err != nil {
			return err
		}
		linkBase(st, base)
	} else {
		return invalidf("src-simple-type.2", "restriction without a base")
	}
	return c.restrictSimple(st, r)
}

// restrictSimple makes st, linked to its base, the restriction of it by the
// facets in r: an xs:restriction of a simple type or of simple content.
func (c *compiler) restrictSimple(st *SimpleType, r *xmltree.Node) (err error) {
	defer locate(&err, r)
	st.variety = vAtomic
	if !st.baseBuiltin && st.base != nil {
		switch st.base.variety {
		case vList:
			st.variety = vList
			st.item = st.base.item
		case vUnion:
			st.variety = vUnion
			st.members = st.base.members
			// The inline base union(st, …) of a type still being parsed
			// just handed st itself back as a member.
			if err := c.closeUnion(st); err != nil {
				return err
			}
		}
	}
	if err := c.parseFacets(st, r); err != nil {
		return err
	}
	if st.variety != vUnion && st.facets.hasEnum {
		// The values are those of the base type, white space normalized as it
		// says (Datatypes §4.3.5.2): "a  b" of an xs:token is "a b".
		ws := primitiveWhiteSpace(st.prim, st.variety)
		if st.base != nil {
			ws = st.base.effectiveWhiteSpace()
		}
		for i, e := range st.facets.enumeration {
			st.facets.enumeration[i] = applyWhiteSpace(ws, e)
		}
	}
	if err := checkFacetConsistency(st, c.sch.version); err != nil {
		return locateSchemaError(err, facetOf(r, err))
	}
	if err := c.checkFacetLiterals(st, r); err != nil {
		return err
	}
	if err := c.checkNotationUsable(st); err != nil {
		return err
	}
	if err := validateFacetValues(st, c.sch.version); err != nil {
		return locateSchemaError(err, facetOf(r, err))
	}
	return nil
}

// facetOf is the facet of the restriction r that err is about, where the name
// of its rule begins with the facet's (maxLength-valid-restriction), or r.
func facetOf(r *xmltree.Node, err error) *xmltree.Node {
	if name, ok := strings.CutSuffix(errCode(err), "-valid-restriction"); ok {
		if f := firstXSChild(r, name); f != nil {
			return f
		}
	}
	return r
}

// checkSimpleFinal rejects a derivation from a simple type whose {final} forbids
// that derivation method.
func checkSimpleFinal(base *SimpleType, method string, v Version) error {
	if base != nil && base.final[method] {
		return invalidf(simpleFinalRule(method, v), "derivation by %s from %s is forbidden by its final", method, base.name)
	}
	return nil
}

// checkNotationUsable enforces the NOTATION rule of XSD Part 2 §3.2.19: NOTATION
// may not be used directly in a schema, only through a restriction that pins it
// down with an enumeration facet. It applies both to a restriction of NOTATION
// (which must supply the enumeration) and to every place a type is USED — as an
// element or attribute type, a list item type, or a union member.
func (c *compiler) checkNotationUsable(st *SimpleType) error {
	if st == nil {
		return nil
	}
	// A union USED as a declaration's type may not carry a bare xs:NOTATION
	// as a DIRECT member (simple093); one nested a union deeper escapes —
	// particlesZ007 declares union(xsd:NOTATION) but only ever uses it inside
	// another union, and the suite holds that valid.
	if st.variety == vUnion {
		var err error
		st.anyBasic(func(m *SimpleType) bool {
			err = c.checkNotationUsable(m)
			return err != nil
		})
		return err
	}
	if st.variety != vAtomic || st.resolvePrim() != xpath.XSnotation {
		return nil
	}
	for s := st; s != nil; s = s.base {
		if s.facets.hasEnum {
			// Each enumeration value must name a declared notation.
			for i, v := range s.facets.enumeration {
				if !c.notations[s.facets.enumQName[i]] {
					return invalidf("enumeration-valid-notation", "enumeration value %q does not name a declared notation", v)
				}
			}
			return nil
		}
	}
	return invalidf("enumeration-required-notation", "xs:NOTATION may only be used through a restriction with an enumeration facet")
}

// checkFacetConsistency enforces that a restriction step's facets narrow (never
// loosen) the corresponding facets of its base: length/digit bounds move inward
// and whiteSpace may only strengthen (preserve → replace → collapse).
func checkFacetConsistency(st *SimpleType, ver Version) error {
	if st.base == nil && !st.baseBuiltin {
		return nil
	}
	f := &st.facets
	baseMaxLen, baseMinLen, baseTotal, baseFrac := -1, -1, -1, -1
	for b, n := st.base, 0; b != nil && n < maxDerivation; b, n = b.base, n+1 {
		bf := &b.facets
		if bf.hasMaxLength && (baseMaxLen < 0 || bf.maxLength < baseMaxLen) {
			baseMaxLen = bf.maxLength
		}
		if bf.hasMinLength && bf.minLength > baseMinLen {
			baseMinLen = bf.minLength
		}
		if bf.hasTotalDigits && (baseTotal < 0 || bf.totalDigits < baseTotal) {
			baseTotal = bf.totalDigits
		}
		if bf.hasFractionDigits && (baseFrac < 0 || bf.fractionDigits < baseFrac) {
			baseFrac = bf.fractionDigits
		}
		if b.baseBuiltin {
			break
		}
	}
	if f.hasMaxLength && baseMaxLen >= 0 && f.maxLength > baseMaxLen {
		return invalidf("maxLength-valid-restriction", "maxLength exceeds the base maxLength")
	}
	if f.hasMinLength && baseMinLen >= 0 && f.minLength < baseMinLen {
		return invalidf("minLength-valid-restriction", "minLength is below the base minLength")
	}
	// A derived maxLength below an INHERITED minLength empties the type
	// (NMTOKENS_maxLength001: maxLength=0 vs the built-in list's minLength=1).
	if f.hasMaxLength && baseMinLen >= 0 && f.maxLength < baseMinLen {
		return invalidf("minLength-less-than-equal-to-maxLength", "maxLength is below the base minLength")
	}
	// length may co-occur with minLength/maxLength ONLY when that facet is
	// inherited from an ancestor's {facets} (WG bug 6446: NMTOKENS_length006
	// valid — the built-in list carries minLength — while string_length006
	// and NMTOKENS_length007 stay invalid).
	if f.hasLength && f.hasMinLength && baseMinLen < 0 {
		return invalidf("length-minLength-maxLength", "length cannot appear with minLength unless minLength is inherited")
	}
	if f.hasLength && f.hasMaxLength && baseMaxLen < 0 {
		return invalidf("length-minLength-maxLength", "length cannot appear with maxLength unless maxLength is inherited")
	}
	if err := checkLengthFacets(st); err != nil {
		return err
	}
	if f.hasTotalDigits && baseTotal >= 0 && f.totalDigits > baseTotal {
		return invalidf("totalDigits-valid-restriction", "totalDigits exceeds the base totalDigits")
	}
	if f.hasFractionDigits && baseFrac >= 0 && f.fractionDigits > baseFrac {
		return invalidf("fractionDigits-valid-restriction", "fractionDigits exceeds the base fractionDigits")
	}
	if f.whiteSpace != "" {
		// The base's effective whiteSpace: from the base chain, or — for a direct
		// builtin restriction (st.base nil) — the builtin's own default.
		baseWS := primitiveWhiteSpace(st.resolvePrim(), st.variety)
		if st.base != nil {
			baseWS = st.base.effectiveWhiteSpace()
		}
		if wsRank(f.whiteSpace) < wsRank(baseWS) {
			return invalidf("whiteSpace-valid-restriction", "whiteSpace %q weakens the base whiteSpace %q", f.whiteSpace, baseWS)
		}
	}
	// Bounds narrowing: the derived step's value range must be a subset of the
	// base chain's range, across facet KINDS (a derived maxInclusive is checked
	// against a base maxExclusive too — e.g. maxInclusive=11 under maxExclusive=10
	// loosens). The nearest base bound of either kind is the effective one (each
	// prior step already narrowed). Compared in the resolved builtin's value space.
	var bHi, bLo string
	var bHiExcl, bLoExcl bool
	for b, n := st.base, 0; b != nil && n < maxDerivation; b, n = b.base, n+1 {
		bf := &b.facets
		if bHi == "" {
			if bf.hasMaxIncl {
				bHi, bHiExcl = bf.maxIncl, false
			} else if bf.hasMaxExcl {
				bHi, bHiExcl = bf.maxExcl, true
			}
		}
		if bLo == "" {
			if bf.hasMinIncl {
				bLo, bLoExcl = bf.minIncl, false
			} else if bf.hasMinExcl {
				bLo, bLoExcl = bf.minExcl, true
			}
		}
		if b.baseBuiltin {
			break
		}
	}
	prim := st.resolvePrim()
	cmp := func(dv, bv string) (int, bool) {
		d, e1 := xpath.CastTo(xpath.NewString(applyWhiteSpace("collapse", dv)), prim)
		bb, e2 := xpath.CastTo(xpath.NewString(applyWhiteSpace("collapse", bv)), prim)
		if e1 != nil || e2 != nil {
			return 0, false
		}
		return compareBounds(d, bb, prim)
	}
	dHi, dHiExcl, dHasHi := f.maxIncl, false, f.hasMaxIncl
	if f.hasMaxExcl {
		dHi, dHiExcl, dHasHi = f.maxExcl, true, true
	}
	dLo, dLoExcl, dHasLo := f.minIncl, false, f.hasMinIncl
	if f.hasMinExcl {
		dLo, dLoExcl, dHasLo = f.minExcl, true, true
	}
	if dHasHi && bHi != "" {
		if c, ok := cmp(dHi, bHi); ok {
			// Loosening: derived upper bound above the base's, or equal to an
			// exclusive base bound while itself admitting that value.
			// (An exclusive derived bound equal to an inclusive base bound is a
			// valid narrowing; equal exclusive/exclusive or incl/incl is a no-op.)
			if c > 0 || (c == 0 && bHiExcl && !dHiExcl) {
				return invalidf(boundRestrictionRule("max", dHiExcl), "upper bound %q loosens the base upper bound %q", dHi, bHi)
			}
		}
	}
	if dHasLo && bLo != "" {
		if c, ok := cmp(dLo, bLo); ok {
			if c < 0 || (c == 0 && bLoExcl && !dLoExcl) {
				return invalidf(boundRestrictionRule("min", dLoExcl), "lower bound %q loosens the base lower bound %q", dLo, bLo)
			}
		}
	}
	// Cross-direction: a derived upper bound below the base's lower bound (or vice
	// versa) yields an empty value space — the spec words this as e.g. maxInclusive
	// must be ≥ the base's minInclusive (Datatypes §4.3.7.4 pt. 2 etc.).
	if dHasHi && bLo != "" {
		if c, ok := cmp(dHi, bLo); ok {
			if c < 0 || (c == 0 && (dHiExcl || bLoExcl)) {
				return invalidf(boundRestrictionRule("max", dHiExcl), "upper bound %q is below the base lower bound %q", dHi, bLo)
			}
		}
	}
	if dHasLo && bHi != "" {
		if c, ok := cmp(dLo, bHi); ok {
			// (An exclusive one equal to an inclusive base bound is an error since
			// 1.1 only: Datatypes 1.0 §4.3.9.4 has "greater", 1.1 "greater
			// than or equal to".)
			if c > 0 || (c == 0 && (dLoExcl && ver != Version10 || bHiExcl)) {
				return invalidf(boundRestrictionRule("min", dLoExcl), "lower bound %q is above the base upper bound %q", dLo, bHi)
			}
		}
	}
	// Builtin implicit bounds: the bounded integer types carry implicit
	// minInclusive/maxInclusive (positiveInteger ≥ 1, byte ∈ [-128,127], …). A
	// derived bound emptying that range is invalid. Compared as xs:integer so a
	// bound lexically outside the builtin's own range still compares.
	if isIntegerLike(prim) {
		iLo, iHi := builtinIntBounds(prim)
		icmp := func(a, b string) (int, bool) {
			x, e1 := xpath.CastTo(xpath.NewString(applyWhiteSpace("collapse", a)), xpath.XSinteger)
			y, e2 := xpath.CastTo(xpath.NewString(applyWhiteSpace("collapse", b)), xpath.XSinteger)
			if e1 != nil || e2 != nil {
				return 0, false
			}
			return xpath.CompareAtomic(x, y)
		}
		if dHasHi && iLo != "" {
			if c, ok := icmp(dHi, iLo); ok && (c < 0 || (c == 0 && dHiExcl)) {
				return invalidf(boundRestrictionRule("max", dHiExcl), "upper bound %q empties the %s value space", dHi, prim)
			}
		}
		if dHasLo && iHi != "" {
			if c, ok := icmp(dLo, iHi); ok && (c > 0 || (c == 0 && dLoExcl && ver != Version10)) {
				return invalidf(boundRestrictionRule("min", dLoExcl), "lower bound %q empties the %s value space", dLo, prim)
			}
		}
	}
	// explicitTimezone Valid Restriction (§4.3.16.4): a base required/prohibited
	// pins the value — the nearest base declaration wins (zone004/005/408/409,
	// d4_3_16si03s; xs:dateTimeStamp's synthetic {required, fixed} covers
	// zone101/102 and d3_4_28si11s).
	if f.explicitTZ != "" {
		for b, n := st.base, 0; b != nil && n < maxDerivation; b, n = b.base, n+1 {
			if bz := b.facets.explicitTZ; bz != "" {
				if (bz == "required" || bz == "prohibited") && f.explicitTZ != bz {
					return invalidf("timezone-valid-restriction", "explicitTimezone %q cannot loosen the base's %q", f.explicitTZ, bz)
				}
				break
			}
		}
	}
	// Fixed-facet preservation: a facet declared fixed="true" anywhere in the
	// base chain may not take a DIFFERENT value in a restriction step
	// (d4_3_16si04s, d3_4_26si11s).
	for b, n := st.base, 0; b != nil && n < maxDerivation; b, n = b.base, n+1 {
		for name := range b.facets.fixed {
			bv, bok := scalarFacet(&b.facets, name)
			dv, dok := scalarFacet(f, name)
			if bok && dok && dv != bv {
				if strings.HasSuffix(name, "clusive") { // the bounds are values, not literals
					if c, ok := cmp(dv, bv); ok && c == 0 {
						continue
					}
				}
				return invalidf(facetsRestrict, "facet %s is fixed to %q in the base type", name, bv)
			}
		}
	}
	return nil
}

// holdsList reports whether st is a list or a union with a list among its
// members, at any depth: no item type for a list (Datatypes §2.5.1.2).
func holdsList(st *SimpleType) bool {
	return st.anyBasic(func(m *SimpleType) bool { return m.variety == vList })
}

// holdsQName reports whether a value of st can be or hold an xs:QName or
// xs:NOTATION.
func holdsQName(st *SimpleType) bool {
	return st.anyBasic(func(m *SimpleType) bool {
		if m.variety == vList {
			return m.item != nil && holdsQName(m.item)
		}
		p := m.resolvePrim()
		return p == xpath.XSqname || p == xpath.XSnotation
	})
}

// lengthFacets are the facets length, minLength and maxLength of a type, its
// own or its base's; -1 for none.
type lengthFacets struct{ length, min, max int }

func lengthFacetsOf(st *SimpleType) lengthFacets {
	l := lengthFacets{-1, -1, -1}
	for b, n := st, 0; b != nil && n < maxDerivation; b, n = b.base, n+1 {
		f := &b.facets
		if f.hasLength && l.length < 0 {
			l.length = f.length
		}
		if f.hasMinLength && l.min < 0 {
			l.min = f.minLength
		}
		if f.hasMaxLength && l.max < 0 {
			l.max = f.maxLength
		}
		if b.baseBuiltin {
			break
		}
	}
	return l
}

// checkLengthFacets enforces "length and minLength or maxLength" (Datatypes
// §4.3.1.4, the same in 1.0 and 1.1): beside a length, a minLength may not be
// greater nor a maxLength less, whichever of them is inherited. The other half
// of the rule, that a minLength or maxLength beside a length has to come from
// a type without the length, is enforced within one restriction only: the
// conformance suite holds a maxLength added to an inherited length of the same
// value valid (errF001, W3C bug 4681), and no value can tell the difference.
func checkLengthFacets(st *SimpleType) error {
	l := lengthFacetsOf(st)
	if !st.facets.hasLength && !st.facets.hasMinLength && !st.facets.hasMaxLength {
		return nil
	}
	if st.facets.hasLength {
		for b, n := st.base, 0; b != nil && n < maxDerivation; b, n = b.base, n+1 {
			if b.facets.hasLength && b.facets.length != l.length { // length valid restriction
				return invalidf("length-valid-restriction", "length %d is not the length %d of the base type", l.length, b.facets.length)
			}
		}
	}
	if l.min >= 0 && l.max >= 0 && l.min > l.max { // §4.3.2.4
		return invalidf("minLength-less-than-equal-to-maxLength", "minLength %d is greater than maxLength %d", l.min, l.max)
	}
	if l.length < 0 {
		return nil
	}
	if l.min > l.length {
		return invalidf("length-minLength-maxLength", "minLength %d is greater than length %d", l.min, l.length)
	}
	if l.max >= 0 && l.max < l.length {
		return invalidf("length-minLength-maxLength", "maxLength %d is less than length %d", l.max, l.length)
	}
	return nil
}

// checkFacetLiterals checks the values written in the enumeration and bounding
// facets of the restriction r of st: each is read as a value of the base type
// (Datatypes §4.3.5.2, §4.3.7.2), so it has to be one of its literals.
func (c *compiler) checkFacetLiterals(st *SimpleType, r *xmltree.Node) error {
	scoped := st.facets.hasEnum && st.base != nil && st.base.variety != vAtomic && holdsQName(st.base)
	literals := 0
	for _, f := range r.Children {
		if f.Kind != xmltree.KindElement || f.Space() != xsNS {
			continue
		}
		enum := false
		switch f.Local() {
		case "enumeration":
			enum = true
			if scoped {
				st.facets.enumScope = append(st.facets.enumScope, c.nsScope(f))
			}
		case "minInclusive", "maxInclusive", "minExclusive", "maxExclusive":
		default:
			continue
		}
		val, _ := f.AttrLocal("value")
		var err error
		if st.base != nil {
			if literals++; literals == enumIndexMin {
				st.base.indexEnums()
			}
			c.sch.poll()
			err = st.base.validateIn(val, f)
			switch errCode(err) {
			case "cvc-minInclusive-valid", "cvc-maxInclusive-valid", "cvc-minExclusive-valid", "cvc-maxExclusive-valid":
				if !enum {
					err = nil // the bounds are compared in checkFacetConsistency
				}
			}
		} else if prim := st.resolvePrim(); enum && (prim == xpath.XSqname || prim == xpath.XSnotation) {
			err = checkQNamePrefixBound(xmltree.TrimSpace(val), prim, f)
		}
		if err == nil {
			err = c.sch.yearZeroOKSimple(st, val)
		}
		if err != nil {
			return invalidAt(f, f.Local()+"-valid-restriction", "%s value %q is not a value of the base type: %v", f.Local(), val, err)
		}
	}
	return nil
}

// scalarFacet reads a facet's declared value by element name, for the
// fixed-facet comparison.
func scalarFacet(fs *facetSet, name string) (string, bool) {
	switch name {
	case "whiteSpace":
		return fs.whiteSpace, fs.whiteSpace != ""
	case "explicitTimezone":
		return fs.explicitTZ, fs.explicitTZ != ""
	case "length":
		return strconv.Itoa(fs.length), fs.hasLength
	case "minLength":
		return strconv.Itoa(fs.minLength), fs.hasMinLength
	case "maxLength":
		return strconv.Itoa(fs.maxLength), fs.hasMaxLength
	case "totalDigits":
		return strconv.Itoa(fs.totalDigits), fs.hasTotalDigits
	case "fractionDigits":
		return strconv.Itoa(fs.fractionDigits), fs.hasFractionDigits
	case "minInclusive":
		return fs.minIncl, fs.hasMinIncl
	case "maxInclusive":
		return fs.maxIncl, fs.hasMaxIncl
	case "minExclusive":
		return fs.minExcl, fs.hasMinExcl
	case "maxExclusive":
		return fs.maxExcl, fs.hasMaxExcl
	}
	return "", false
}

// builtinIntBounds returns the implicit inclusive bounds of a bounded builtin
// integer type ("" for an unbounded side).
func builtinIntBounds(t xpath.AtomType) (lo, hi string) {
	switch t {
	case xpath.XSpositiveInteger:
		return "1", ""
	case xpath.XSnonNegativeInteger:
		return "0", ""
	case xpath.XSnegativeInteger:
		return "", "-1"
	case xpath.XSnonPositiveInteger:
		return "", "0"
	case xpath.XSlong:
		return "-9223372036854775808", "9223372036854775807"
	case xpath.XSint:
		return "-2147483648", "2147483647"
	case xpath.XSshort:
		return "-32768", "32767"
	case xpath.XSbyte:
		return "-128", "127"
	case xpath.XSunsignedLong:
		return "0", "18446744073709551615"
	case xpath.XSunsignedInt:
		return "0", "4294967295"
	case xpath.XSunsignedShort:
		return "0", "65535"
	case xpath.XSunsignedByte:
		return "0", "255"
	}
	return "", ""
}

func nonNegInt(s string) (int, bool) {
	s = xmltree.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func (c *compiler) parseList(st *SimpleType, l *xmltree.Node) (err error) {
	defer locate(&err, l)
	st.variety = vList
	if itemRef, ok := l.AttrLocal("itemType"); ok {
		var it *SimpleType
		t, err := c.resolveTypeTolerant(l, itemRef)
		if err != nil {
			return err
		}
		if it, ok = t.(*SimpleType); !ok {
			return invalidf("src-resolve", "expected a simple type, got complex %s", itemRef)
		}
		if !it.absent() {
			if _, open := c.open[it]; open {
				return errCircularST()
			}
			if err := c.checkNotationUsable(it); err != nil {
				return err
			}
			if err := checkSimpleFinal(it, "list", c.sch.version); err != nil {
				return err
			}
			if holdsList(it) {
				return invalidf(c.sch.version.rule("cos-list-of-atomic", "cos-st-restricts.2.1"), "a list's item type must be atomic or a union (not a list)")
			}
			// Nor is an ur-type a legal item type (simple052: a list of
			// xs:anyAtomicType; the union path enforces the same rule).
			if c.sch.version == Version11 && isURTypeSimple(it) {
				return invalidf("cos-st-restricts.2.1", "an ur-type is not a valid list item type")
			}
		}
		st.item = it
	} else if inline := firstXSChild(l, "simpleType"); inline != nil {
		it := &SimpleType{}
		if err := c.parseSimpleTypeInto(it, inline); err != nil {
			return err
		}
		if holdsList(it) {
			return invalidf(c.sch.version.rule("cos-list-of-atomic", "cos-st-restricts.2.1"), "a list's item type must be atomic or a union (not a list)")
		}
		st.item = it
	} else {
		return invalidf("src-simple-type.3", "list without an item type")
	}
	return nil
}

// parseUnion builds a union. A member that is a restricted union keeps its
// facets in both versions: 1.0 replaces such a member by its own members (Part 1
// §3.14.2), which loses them, and 1.1 calls that an error of 1.0 it has corrected
// (Part 1 §G.1.8, "all restrictions of unions are correctly enforced").
func (c *compiler) parseUnion(st *SimpleType, u *xmltree.Node) (err error) {
	defer locate(&err, u)
	st.variety = vUnion
	if mt, ok := u.AttrLocal("memberTypes"); ok {
		for _, ref := range xmltree.Fields(mt) {
			m, err := c.resolveSimpleType(u, ref)
			if err != nil {
				return err
			}
			// A member still being parsed is an enclosing type: through a
			// restriction or list that is a circular derivation; a pure-union
			// cycle is cos-no-circular-unions in 1.1 and closeUnion's in 1.0.
			if kind, open := c.open[m]; open {
				if kind != "union" {
					return errCircularST()
				}
				if c.sch.version == Version11 {
					return errCircularUnion()
				}
			}
			// XSD 1.1: xs:anySimpleType / xs:anyAtomicType may not be a union
			// member type (Part 2 §2.4.1 note; stE053 — 1.0 tolerates it).
			if c.sch.version == Version11 && isURTypeSimple(m) {
				return invalidf("cos-st-restricts.3.1", "%s is not a valid union member type", ref)
			}
			// Bare xs:NOTATION as a union MEMBER is legal (particlesZ007's
			// union memberTypes="xsd:NOTATION"); the enumeration-required
			// rule applies where a type is USED as an element/attribute type.
			if err := checkSimpleFinal(m, "union", c.sch.version); err != nil {
				return err
			}
			st.members = append(st.members, m)
		}
	}
	for _, ch := range u.Children {
		if isXS(ch, "simpleType") {
			m := &SimpleType{}
			if err := c.parseSimpleTypeInto(m, ch); err != nil {
				return err
			}
			st.members = append(st.members, m)
		}
	}
	if len(st.members) == 0 {
		return invalidf("src-union-memberTypes-or-simpleTypes", "union without members")
	}
	return c.closeUnion(st)
}

func (c *compiler) parseFacets(st *SimpleType, r *xmltree.Node) (err error) {
	at := r
	defer func() { locate(&err, at) }()
	var patternGroup []*xpath.FacetPattern
	var patternSrc []string
	seen := map[string]bool{}
	for _, f := range r.Children {
		if f.Kind != xmltree.KindElement || f.Space() != xsNS {
			continue
		}
		at = f
		// A simpleContent restriction body mixes facets with attribute uses and
		// asserts; those are parsed separately (parseAttributes/parseAsserts), so
		// they are not facets here. (Their invalid appearance in a *pure* simpleType
		// restriction is rejected by the schema-for-schemas grammar check.)
		switch f.Local() {
		case "attribute", "attributeGroup", "anyAttribute", "assert":
			continue
		}
		// A single-valued facet may appear at most once (pattern/enumeration/
		// assertion may repeat).
		switch f.Local() {
		case "annotation", "simpleType", "pattern", "enumeration", "assertion":
		default:
			if seen[f.Local()] {
				return invalidf(c.sch.version.rule("src-single-facet-value", "src-simple-type.1"), "facet xs:%s specified more than once", f.Local())
			}
			seen[f.Local()] = true
		}
		val, _ := f.AttrLocal("value")
		switch f.Local() {
		case "annotation", "simpleType":
		case "pattern":
			if err := validateXSDRegex(val, c.sch.version); err != nil {
				return err // an XSD-invalid pattern makes the schema invalid
			}
			re, err := compileXSDPattern(val, c.sch.version)
			if err != nil {
				return ErrUnsupported
			}
			patternGroup = append(patternGroup, re)
			if c.keepDocs {
				patternSrc = append(patternSrc, val)
			}
		case "enumeration":
			if len(st.facets.enumeration) == 0 {
				n := 0
				for _, e := range r.Children {
					if isXS(e, "enumeration") {
						n++
					}
				}
				st.facets.enumeration, st.facets.enumQName = make([]string, 0, n), make([]xname, 0, n)
			}
			st.facets.enumeration = append(st.facets.enumeration, val)
			// Expanded here, where the facet element's own namespace bindings
			// are in hand; consulted only for a QName/NOTATION-based type.
			st.facets.enumQName = append(st.facets.enumQName, resolveQName(f, val))
			st.facets.hasEnum = true
		case "minInclusive":
			st.facets.minIncl, st.facets.hasMinIncl = val, true
		case "maxInclusive":
			st.facets.maxIncl, st.facets.hasMaxIncl = val, true
		case "minExclusive":
			st.facets.minExcl, st.facets.hasMinExcl = val, true
		case "maxExclusive":
			st.facets.maxExcl, st.facets.hasMaxExcl = val, true
		case "length", "minLength", "maxLength", "fractionDigits":
			n, ok := nonNegInt(val)
			if !ok {
				return invalidf(attInvalid, "facet xs:%s has an invalid value %q", f.Local(), val)
			}
			switch f.Local() {
			case "length":
				st.facets.length, st.facets.hasLength = n, true
			case "minLength":
				st.facets.minLength, st.facets.hasMinLength = n, true
			case "maxLength":
				st.facets.maxLength, st.facets.hasMaxLength = n, true
			case "fractionDigits":
				st.facets.fractionDigits, st.facets.hasFractionDigits = n, true
			}
		case "totalDigits":
			// totalDigits must be a positiveInteger (>= 1).
			n, ok := nonNegInt(val)
			if !ok || n < 1 {
				return invalidf(attInvalid, "facet xs:totalDigits has an invalid value %q", val)
			}
			st.facets.totalDigits, st.facets.hasTotalDigits = n, true
		case "whiteSpace":
			st.facets.whiteSpace = applyWhiteSpace("collapse", val)
		case "explicitTimezone":
			if c.sch.version != Version11 {
				return invalidf(errElementContent, "unknown facet xs:explicitTimezone")
			}
			st.facets.explicitTZ = applyWhiteSpace("collapse", val)
		case "assertion":
			// XSD 1.1 simple-type assertion facet; 1.0 has no such facet.
			if c.sch.version != Version11 {
				return invalidf(errElementContent, "unknown facet xs:assertion")
			}
			a, err := c.parseAssert(f)
			if err != nil {
				return err
			}
			st.assertions = append(st.assertions, a)
		default:
			return invalidf(errElementContent, "unknown facet xs:%s", f.Local())
		}
		// A facet declared fixed="true" pins its value for every further
		// restriction step (d4_3_16si04s, d3_4_26si11s).
		if fx, ok := f.AttrLocal("fixed"); ok {
			switch applyWhiteSpace("collapse", fx) {
			case "true", "1":
				if st.facets.fixed == nil {
					st.facets.fixed = map[string]bool{}
				}
				st.facets.fixed[f.Local()] = true
			}
		}
	}
	if len(patternGroup) > 0 {
		st.facets.patterns = [][]*xpath.FacetPattern{patternGroup}
		if c.keepDocs {
			st.facets.patternSrc = [][]string{patternSrc}
		}
	}
	return nil
}

func linkBase(st, base *SimpleType) {
	if base.baseBuiltin && base.base == nil && base.name.Local == "" && !base.facets.any() &&
		len(base.assertions) == 0 && base.variety == vAtomic {
		st.baseBuiltin = true
		st.prim = base.prim
		return
	}
	st.base = base
}

// absentType makes the sentinel bound where an element/attribute @type or a list
// @itemType names a component the schema set does not contain (the
// Missing family): XSD 1.0's missing-sub-components rules keep such a schema
// usable, and the error surfaces only when a declaration carrying the absent
// type is actually exercised at validation time (SimpleType.check refuses it).
// restriction/extension bases and every @ref stay fatal at compile time.
// There is one per name, and its own name says after a NUL which type is missing
// and, if a schema document of its namespace was not read, why.
func (c *compiler) absentType(n xname) *SimpleType {
	if st := c.absent[n]; st != nil {
		return st
	}
	if c.absent == nil {
		c.absent = map[xname]*SimpleType{}
	}
	st := &SimpleType{name: xname{Local: "\x00" + n.String() + c.whyUnread(n.Space)}}
	c.absent[n] = st
	return st
}

// isAbsent reports whether t stands for a type the schema does not have.
func isAbsent(t Type) bool {
	st, ok := t.(*SimpleType)
	return ok && st.absent()
}

func (st *SimpleType) absent() bool {
	return st != nil && st.name.Local != "" && st.name.Local[0] == 0
}

// xsErrorType is XSD 1.1's xs:error: the type with an EMPTY value space. Any
// element or attribute it governs is invalid — its whole purpose is the
// always-fail branch of conditional type assignment (cta0010/0011/0013,
// s3_12ii05) and vc-gated declarations (vc014, vc_007).
var xsErrorType = &SimpleType{name: xname{xsNS, "error"}, variety: vAtomic}

// resolveTypeTolerant resolves a type reference, mapping a clean "no such
// component" miss to an absentType. The tolerance never applies to
// the XSD namespace (ctZ002: xs:strong) or to a namespace the referring
// document cannot reach (addB009 stays a src-resolve error).
func (c *compiler) resolveTypeTolerant(node *xmltree.Node, qname string) (Type, error) {
	t, err := c.resolveType(node, qname)
	if err == nil {
		return t, nil
	}
	if c.sch.version != Version10 {
		// 1.1 keeps the compile-time error: its version-gated sets carry
		// counter-tests (s3_12si02s, simple006) the 1.0 sweep verified absent.
		return nil, err
	}
	n := resolveQName(node, qname)
	if _, exists := c.sch.types[n]; !exists && n.Space != xsNS && c.reachableNS(n.Space) &&
		!errors.Is(err, ErrUnsupported) && validQNameLexical(xmltree.TrimSpace(qname)) {
		return c.absentType(n), nil
	}
	return nil, err
}

func (c *compiler) resolveSimpleType(node *xmltree.Node, qname string) (*SimpleType, error) {
	t, err := c.resolveType(node, qname)
	if err != nil {
		return nil, err
	}
	st, ok := t.(*SimpleType)
	if !ok {
		return nil, invalidf("src-resolve", "expected a simple type, got complex %s", qname)
	}
	return st, nil
}

// --- shared helpers ---------------------------------------------------------

func resolveQName(node *xmltree.Node, q string) xname {
	q = xmltree.TrimSpace(q)
	if i := strings.IndexByte(q, ':'); i >= 0 {
		ns, _ := node.LookupPrefix(q[:i])
		return xname{ns, q[i+1:]}
	}
	ns, _ := node.LookupPrefix("")
	return xname{ns, q}
}

// nsScope returns an element node of its own that has the namespaces in scope
// at node declared on it: what resolveQName needs once compiling is done,
// without keeping the schema document's tree.
func (c *compiler) nsScope(node *xmltree.Node) *xmltree.Node {
	for node.Parent != nil && node.Parent.Kind == xmltree.KindElement && len(node.NSDecls()) == 0 {
		node = node.Parent
	}
	if scope := c.scopes[node]; scope != nil {
		return scope
	}
	scope := &xmltree.Node{Kind: xmltree.KindElement}
	for prefix, uri := range node.InScopeNamespaces() {
		ns := &xmltree.Node{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: prefix}, Value: uri}
		scope.AddNS(ns)
	}
	if c.scopes == nil {
		c.scopes = map[*xmltree.Node]*xmltree.Node{}
	}
	c.scopes[node] = scope
	return scope
}

// xsd11OnlyBuiltin lists the built-in datatypes XSD 1.1 added; naming one in a
// 1.0 schema is a reference to a type that does not exist.
var xsd11OnlyBuiltin = map[string]bool{
	// xs:anyAtomicType is deliberately absent: the suite expects 1.0 processors
	// to tolerate it (simple050).
	"dateTimeStamp": true, "dayTimeDuration": true,
	"yearMonthDuration": true, "precisionDecimal": true, "error": true,
}

// builtinList synthesizes the three built-in LIST types (xs:NMTOKENS /
// xs:IDREFS / xs:ENTITIES): a list of the corresponding atomic item type with
// minLength 1, exactly the datatypes schema's own definition. The name is set
// because every reference mints a fresh copy and derivation membership is
// decided by name (typeRestrictsFromDepth); declared stays false — these are
// builtins, not user components.
func builtinList(local string) (*SimpleType, bool) {
	var item xpath.AtomType
	switch local {
	case "NMTOKENS":
		item = xpath.XSnmtoken
	case "IDREFS":
		item = xpath.XSidref
	case "ENTITIES":
		item = xpath.XSentity
	default:
		return nil, false
	}
	st := &SimpleType{
		name:    xname{xsNS, local},
		variety: vList,
		item:    &SimpleType{variety: vAtomic, baseBuiltin: true, prim: item},
	}
	st.facets.minLength = 1
	st.facets.hasMinLength = true
	return st, true
}

func builtinAtom(local string) (xpath.AtomType, bool) {
	switch local {
	case "anySimpleType", "anyAtomicType":
		return xpath.XSanyAtomicType, true
	case "anyType":
		return 0, false
	}
	return xpath.AtomTypeByName(local)
}

func firstXSChild(node *xmltree.Node, local string) *xmltree.Node {
	for _, ch := range node.Children {
		if isXS(ch, local) {
			return ch
		}
	}
	return nil
}

func isXS(n *xmltree.Node, local string) bool {
	return n.Kind == xmltree.KindElement && n.Space() == xsNS && n.Local() == local
}

func attrIs(node *xmltree.Node, name, want string) bool {
	v, _ := node.AttrLocal(name)
	if want == "true" {
		return v == "true" || v == "1"
	}
	return v == want
}

func atoiOr(s string) int {
	n, _ := strconv.Atoi(xmltree.TrimSpace(s))
	return n
}

// isNCName reports whether s is a usable no-colon name. It is deliberately
// conservative (rejects the clear violations: empty, contains a colon or space,
// or starts with a digit/'.'/'-') so it never rejects a valid Unicode name.
func isNCName(s string) bool {
	// ASCII chars are checked strictly ([A-Za-z_] first, [A-Za-z0-9._-] after —
	// attC006's name="'" must be rejected); non-ASCII stays permissive to avoid
	// Unicode-class false rejections.
	return permissiveNCName(s)
}

func (f facetSet) any() bool {
	return f.hasEnum || f.hasLength || f.hasMinLength || f.hasMaxLength ||
		f.hasMinIncl || f.hasMaxIncl || f.hasMinExcl || f.hasMaxExcl ||
		f.hasTotalDigits || f.hasFractionDigits || len(f.patterns) > 0 ||
		f.whiteSpace != "" || f.explicitTZ != ""
}

// declName returns a declaration's @name with the whiteSpace facet of xs:NCName
// applied. The schema for schemas types @name as an NCName, so the value is
// collapsed before it is used or checked — "sub2-elem " names the same component
// as "sub2-elem" (addB193).
func declName(n *xmltree.Node) string {
	v, _ := n.AttrLocal("name")
	return applyWhiteSpace("collapse", v)
}
