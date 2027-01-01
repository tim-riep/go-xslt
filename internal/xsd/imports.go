package xsd

import (
	"errors"
	"io/fs"
	"strconv"
	"strings"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// schemaDoc is one schema document (the primary plus any transitively
// included/imported/redefined documents), with its own namespace context.
type schemaDoc struct {
	el           *xmltree.Node
	tns          string
	elemQ        bool
	attrQ        bool
	finalDefault string
	blockDefault string
	baseDir      string
	// imports holds the namespaces this document itself declares an xs:import for
	// (the empty string for an import with no @namespace). A QName reference may
	// only reach a namespace that is this document's own or one of these.
	imports map[string]bool
	// defaultAttrs: xs:schema/@defaultAttributes (1.1) — the attribute group
	// every complexType of THIS document gains unless it opts out with
	// defaultAttributesApply="false" (§3.4.2.1, open035/044/045, s3_4_2_4).
	defaultAttrs    xname
	hasDefaultAttrs bool
	// defaultOpenNode: this document's xs:defaultOpenContent element (1.1),
	// materialized per complexType in applyOpenContent; appliesToEmpty extends
	// it to empty content models (§4.2.2, open009-013/031/040-043).
	defaultOpenNode *xmltree.Node
}

// collect resolves the include/import/redefine/override graph starting from a
// schema element, appending every reachable schema document to out. Missing
// files are skipped (import without a resolvable location is legal). A visited
// set (by absolute path) breaks cycles.
// vcNS is the XSD versioning namespace: vc:minVersion / vc:maxVersion mark
// schema elements for conditional inclusion — a processor RETAINS an element
// iff minVersion <= its version < maxVersion, and must otherwise remove it
// before any other processing (so a 1.0 processor never sees a guarded
// xs:assert, and a guarded alternative never reaches the 1.1 grammar checks).
const vcNS = "http://www.w3.org/2007/XMLSchema-versioning"

// stripVersioning removes, in place, every descendant element excluded by its
// vc:minVersion/vc:maxVersion for processor version ver. It reports whether the
// root element itself is retained — an excluded document element means the whole
// document contributes no components (§4.2.1: conditional inclusion is applied
// before any other processing). Under 1.1 a lexically-invalid vc attribute value
// is a schema error (vc901/vc902: 1.0 tolerates the same value, bug 13906).
func stripVersioning(el *xmltree.Node, ver Version) (bool, error) {
	our := 1.0
	if ver == Version11 {
		our = 1.1
	}
	var vcErr error
	setErr := func(err error) {
		if vcErr == nil {
			vcErr = err
		}
	}
	// vcDecimal parses a vc version number, recording a 1.1 schema error on a
	// value that is not a lexical xs:decimal.
	vcDecimal := func(n *xmltree.Node, v, attr string) (float64, bool) {
		v = xmltree.TrimSpace(v)
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || strings.ContainsAny(v, "eExX+") {
			if ver == Version11 {
				setErr(invalidAt(n, "src-cip", "invalid vc:%s value %q", attr, v))
			}
			return 0, false
		}
		return f, true
	}
	// vcQNames checks each token of a vc type/facet list: it must be a lexical
	// QName whose prefix (if any) is declared in scope (vc904/vc905, 1.1 only).
	vcQNames := func(n *xmltree.Node, v, attr string) {
		if ver != Version11 {
			return
		}
		for _, tok := range xmltree.Fields(v) {
			if !validQNameLexical(tok) {
				setErr(invalidAt(n, "src-cip", "invalid QName %q in vc:%s", tok, attr))
				return
			}
			if i := strings.IndexByte(tok, ':'); i >= 0 {
				if _, ok := n.LookupPrefix(tok[:i]); !ok {
					setErr(invalidAt(n, "src-cip", "undeclared prefix %q in vc:%s", tok[:i], attr))
					return
				}
			}
		}
	}
	// available answers the vc: attributes of one element.
	available := func(n *xmltree.Node) bool {
		if v, ok := n.Attr(vcNS, "minVersion"); ok {
			if f, ok := vcDecimal(n, v, "minVersion"); ok && our < f {
				return false
			}
		}
		if v, ok := n.Attr(vcNS, "maxVersion"); ok {
			if f, ok := vcDecimal(n, v, "maxVersion"); ok && our >= f {
				return false
			}
		}
		if v, ok := n.Attr(vcNS, "facetAvailable"); ok {
			vcQNames(n, v, "facetAvailable")
			for _, f := range xmltree.Fields(v) {
				if !vcFacetSupported(resolveQName(n, f), ver) {
					return false
				}
			}
		}
		if v, ok := n.Attr(vcNS, "facetUnavailable"); ok {
			vcQNames(n, v, "facetUnavailable")
			// Retained iff at least one named facet is unsupported.
			all := true
			for _, f := range xmltree.Fields(v) {
				if !vcFacetSupported(resolveQName(n, f), ver) {
					all = false
					break
				}
			}
			if all {
				return false
			}
		}
		if v, ok := n.Attr(vcNS, "typeAvailable"); ok {
			vcQNames(n, v, "typeAvailable")
			for _, t := range xmltree.Fields(v) {
				if !vcTypeAvailable(resolveQName(n, t), ver) {
					return false
				}
			}
		}
		if v, ok := n.Attr(vcNS, "typeUnavailable"); ok {
			vcQNames(n, v, "typeUnavailable")
			// Retained iff at least one named type is unavailable (vc013: a mix
			// of known and unknown types keeps the element).
			all := true
			for _, t := range xmltree.Fields(v) {
				if !vcTypeAvailable(resolveQName(n, t), ver) {
					all = false
					break
				}
			}
			if all {
				return false
			}
		}
		return true
	}
	var keep func(n *xmltree.Node) bool
	keep = func(n *xmltree.Node) bool {
		if n.Kind != xmltree.KindElement {
			return true
		}
		if hasVersioning(n) && !available(n) {
			return false
		}
		kept := n.Children[:0]
		for _, ch := range n.Children {
			if keep(ch) {
				kept = append(kept, ch)
			}
		}
		n.Children = kept
		return true
	}
	rootKept := keep(el)
	return rootKept, vcErr
}

// hasVersioning reports whether el has an attribute of the versioning namespace,
// which nearly no element has.
func hasVersioning(el *xmltree.Node) bool {
	for _, a := range el.Attrs {
		if a.Space() == vcNS {
			return true
		}
	}
	return false
}

// vcFacetSupported reports whether this processor, at version ver, supports the
// constraining facet of that name, which is that of the element applying it.
func vcFacetSupported(name xname, ver Version) bool {
	if name.Space != xsNS {
		return false
	}
	switch name.Local {
	case "length", "minLength", "maxLength", "pattern", "enumeration",
		"whiteSpace", "totalDigits", "fractionDigits",
		"minInclusive", "maxInclusive", "minExclusive", "maxExclusive":
		return true
	case "assertion", "explicitTimezone":
		return ver == Version11
	}
	return false
}

// vcTypeAvailable reports whether the processor knows a type of that name
// without a schema for it, at version ver.
func vcTypeAvailable(name xname, ver Version) bool {
	if name.Space != xsNS {
		return false
	}
	switch name.Local {
	case "NMTOKENS", "IDREFS", "ENTITIES", "anyType":
		return true
	case "error":
		return ver == Version11
	}
	_, ok := builtinAtom(name.Local)
	return ok && (ver == Version11 || !xsd11OnlyBuiltin[name.Local])
}

// readSchema reads the schema document at path, which loc names, behind the Schema's file guard,
// once per compile, and records the outcome in Schema.loaded. A merge with an
// instance's hints starts from the record of the compiled schema, a failed
// read included: the documents of the compiled set are not read again.
func (c *compiler) readSchema(loc, path string) (string, error) {
	if c.sch.files.Unread(path) {
		return "", c.sch.files.Remote()
	}
	if d, ok := c.sch.loaded[path]; ok {
		return d.text, d.err
	}
	data, err := c.sch.files.ReadText(path)
	d := loadedDoc{text: data, err: err}
	c.sch.loaded[path] = d
	return d.text, d.err
}

// unreadDoc is a schema document for the namespace ns that could not be read. That
// is no error in itself (Structures 1.1 §4.2.6.2), but why its components are missing.
type unreadDoc struct {
	ns, loc string
	err     error
}

// explainUnread adds to the error of a name that nothing declares which document of
// its namespace could not be read, and why.
func (c *compiler) explainUnread(err error) {
	e, ok := err.(*Error)
	if !ok || e.Code != "src-resolve" {
		return
	}
	for _, d := range c.unread {
		if d.ns != "" && strings.Contains(e.Message, "{"+d.ns+"}") || d.ns == "" && !strings.Contains(e.Message, "{") {
			e.Message += d.why()
			return
		}
	}
}

// whyUnread says which schema document of the namespace ns was not read, and why, or
// nothing.
func (c *compiler) whyUnread(ns string) string {
	for _, d := range c.unread {
		if d.ns == ns {
			return d.why()
		}
	}
	return ""
}

func (d unreadDoc) why() string {
	why := "it could not be read"
	switch {
	case errors.Is(d.err, fileuri.ErrRemote):
		why = "it is not a local file"
		if s := strings.TrimPrefix(d.err.Error(), fileuri.ErrRemote.Error()); s != "" {
			why += s
		}
	case errors.Is(d.err, fsaccess.ErrOutsideRoots):
		why = "it is outside of the allowed directories"
	case errors.Is(d.err, fs.ErrNotExist):
		why = "it does not exist"
	case fileuri.IsRemote(d.loc):
		why = d.err.Error()
	}
	return " (the schema document " + strconv.Quote(xmltree.TrimSpace(d.loc)) + " was not used: " + why + ")"
}

func (c *compiler) collect(el *xmltree.Node, baseDir, selfPath string, out *[]*schemaDoc, visited map[string]bool, adoptNs string) error {
	if selfPath != "" {
		root := el
		for root.Parent != nil {
			root = root.Parent
		}
		c.docNames[root] = c.documentName(selfPath)
	}
	if adoptNs != "" {
		adoptNamespace(el, adoptNs)
	}
	rootKept, vcErr := stripVersioning(el, c.sch.version)
	if vcErr != nil {
		return vcErr
	}
	if !rootKept {
		// The document element itself is vc-excluded: the document contributes
		// no components, and its includes/imports are never followed (vc006).
		return nil
	}
	sd := &schemaDoc{
		el:      el,
		baseDir: baseDir,
		elemQ:   attrIs(el, "elementFormDefault", "qualified"),
		attrQ:   attrIs(el, "attributeFormDefault", "qualified"),
	}
	var hasTns bool
	sd.tns, hasTns = el.AttrLocal("targetNamespace")
	sd.tns = c.trees.uris.Intern(sd.tns)
	if hasTns && sd.tns == "" {
		// A no-namespace schema omits @targetNamespace; the empty string is not a
		// namespace name.
		return invalidAt(el, attInvalid, "targetNamespace must not be the empty string")
	}
	sd.imports = map[string]bool{}
	for _, ch := range el.Children {
		if ch.Kind == xmltree.KindElement && ch.Space() == xsNS && ch.Local() == "import" {
			ns, _ := ch.AttrLocal("namespace")
			sd.imports[ns] = true
		}
	}
	sd.finalDefault, _ = el.AttrLocal("finalDefault")
	sd.blockDefault, _ = el.AttrLocal("blockDefault")
	if v, ok := el.AttrLocal("defaultAttributes"); ok && c.sch.version == Version11 {
		sd.defaultAttrs = resolveQName(el, v)
		sd.hasDefaultAttrs = true
	}
	*out = append(*out, sd)

	for _, ch := range el.Children {
		if ch.Kind != xmltree.KindElement || ch.Space() != xsNS {
			continue
		}
		switch ch.Local() {
		case "include", "import", "redefine", "override":
			// src-import: an import whose @namespace is absent may only appear in a
			// schema that itself has a target namespace.
			if ch.Local() == "import" {
				ns, hasNs := ch.AttrLocal("namespace")
				if !hasNs && sd.tns == "" {
					return invalidAt(ch, "src-import.1.2", "import without a namespace requires a targetNamespace")
				}
				// src-import.1.1/1.2: the namespace must differ from the importing
				// schema's own, and the empty string is not a namespace name.
				if hasNs && ns == "" {
					return invalidAt(ch, "src-import.1.2", "xs:import namespace must not be the empty string")
				}
				if hasNs && ns == sd.tns {
					return invalidAt(ch, "src-import.1.1", "a schema may not import its own target namespace %q", ns)
				}
			}
			loc, ok := ch.AttrLocal("schemaLocation")
			if !ok && ch.Local() != "import" {
				// schemaLocation is optional only on xs:import (schB3).
				return invalidAt(ch, attMustAppear, "xs:%s requires a schemaLocation", ch.Local())
			}
			if !ok || baseDir == "" && c.sch.files.NoFile(loc) {
				continue // import with no location: components simply unavailable
			}
			path := fileuri.Clean(c.sch.files.Resolve(baseDir, xmltree.TrimSpace(loc)))
			if ch.Local() == "override" && c.sch.version == Version11 {
				// src-override: distinct {kind, name} among one override's
				// children (over021).
				if err := checkOverrideUniqueness(ch); err != nil {
					return locateSchemaError(err, ch)
				}
				// An override WITH component children goes through the §4.2.5
				// transformation; a childless one keeps the include-like path
				// below (over023a). 1.0 never sees xs:override semantics.
				if len(overrideComponents(ch)) > 0 {
					if err := c.collectOverride(ch, sd, path, loc, out, visited); err != nil {
						return locateSchemaError(err, ch)
					}
					continue
				}
			}
			again := false // redefines a component that another xs:redefine did
			if ch.Local() == "redefine" {
				if path == selfPath {
					// src-redefine.1: a schema document cannot redefine itself.
					return invalidAt(ch, "src-redefine.1", "xs:redefine targets its own schema document")
				}
				if c.redefineEdges == nil {
					c.redefineEdges = map[string][]string{}
				}
				c.redefineEdges[selfPath] = append(c.redefineEdges[selfPath], path)
				// Remember WHICH components this directive redefines in the
				// target document, for the mutual-cycle discriminator below.
				if c.redefTargets == nil {
					c.redefTargets = map[string]map[string]bool{}
				}
				if c.redefTargets[path] == nil {
					c.redefTargets[path] = map[string]bool{}
				}
				for comp := range redefChildNames(ch) {
					again = again || c.redefTargets[path][comp]
					c.redefTargets[path][comp] = true
				}
				// src-redefine.2 for INDIRECT cycles: documents redefining each
				// other (s4_2_4si01s/bs), at any distance.
				seen := map[string]bool{path: true}
				stack := []string{path}
				for len(stack) > 0 {
					cur := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					for _, nxt := range c.redefineEdges[cur] {
						if nxt == selfPath {
							return invalidAt(ch, "src-redefine.2", "circular xs:redefine between schema documents")
						}
						if !seen[nxt] {
							seen[nxt] = true
							stack = append(stack, nxt)
						}
					}
				}
			}
			if c.tnsByPath == nil {
				c.tnsByPath = map[string]string{}
			}
			// adopted returns the namespace the document's components get here: a
			// document without one of its own is another schema document for
			// each namespace that it is included into (§4.2.3 clause 2.3), and
			// for an import, which leaves it as it is.
			adopted := func(tns string) string {
				if tns == "" && ch.Local() != "import" {
					return sd.tns
				}
				return tns
			}
			cached, seen := c.tnsByPath[path]
			if seen && (cached != "" || visited[path+"\x00"+adopted("")]) {
				// Already collected via another route — the namespace-consistency
				// rules still apply to THIS directive (schF6). A document that is
				// included in one place and redefined in another gives the
				// redefined components, whichever comes first ("only the redefined
				// components are used", §4.2.2; the schemas of DITA 1.3 are written
				// so); two redefinitions of one component are a conflict (schN7).
				if again {
					return invalidAt(ch, "src-redefine.2", "a component of the schema document %s is redefined twice", loc)
				}
				if err := directiveTnsOK(ch, sd.tns, cached, loc); err != nil {
					return locateSchemaError(err, ch)
				}
				continue
			}
			if visited[path] && !seen {
				continue // it could not be read
			}
			visited[path] = true
			data, err := c.readSchema(loc, path)
			if err != nil {
				ns, _ := ch.AttrLocal("namespace")
				if ch.Local() != "import" {
					ns = sd.tns
				}
				c.unread = append(c.unread, unreadDoc{ns, loc, err})
				continue // unresolvable location — skip
			}
			doc, err := c.trees.parse(data)
			if err != nil {
				return badDocument(c.documentName(path), resolvedDocRule(ch.Local()), "included schema %s not well-formed: %v", loc, err)
			}
			sub := xmltree.RootElement(doc)
			if sub == nil || sub.Space() != xsNS || sub.Local() != "schema" {
				return invalidAt(ch, resolvedDocRule(ch.Local()), "included %s is not a schema", loc)
			}
			subTns, _ := sub.AttrLocal("targetNamespace")
			c.tnsByPath[path] = subTns
			if err := directiveTnsOK(ch, sd.tns, subTns, loc); err != nil {
				return locateSchemaError(err, ch)
			}
			visited[path+"\x00"+adopted(subTns)] = true
			ckey := c.contentKey(adopted(subTns), data)
			// Dedupe by content too: a cyclic import that resolves back to an
			// already-collected document (including the primary) must not be
			// re-collected, or its components would register twice. A REDEFINE
			// resolving back here is a mutual-redefine cycle: it is an error
			// exactly when the two arcs redefine the SAME component — c1 both
			// ways is a non-well-founded derivation (ibm s4_2_4si01/si01b) —
			// while disjoint arcs stay tolerated (schU1, disputed-test 4135,
			// redefines a different attributeGroup in each direction).
			if visited[ckey] {
				if ch.Local() == "redefine" {
					for comp := range redefChildNames(ch) {
						if c.redefTargets[selfPath][comp] {
							return invalidAt(ch, "src-redefine.2",
								"mutual xs:redefine of the same component %s", comp)
						}
					}
				}
				continue
			}
			visited["c:"+c.textID(data)], visited[ckey] = true, true
			visited[c.followedKey(fileuri.Dir(path), data)] = true
			// (moved) An include/redefine/override of a no-namespace schema adopts this
			// document's target namespace (chameleon); an import keeps its own.
			subAdopt := ""
			if ch.Local() != "import" {
				subAdopt = sd.tns
			}
			if err := c.collect(sub, fileuri.Dir(path), path, out, visited, subAdopt); err != nil {
				return err
			}
		}
	}
	return nil
}

// collectOverride loads the target of an xs:override carrying component
// children, applies the override transformation, and collects the REWRITTEN
// document. The visited/dedup keys carry the override's signature: the same
// path under a DIFFERENT override is a fresh collection (over022's duplicate
// globals), while the merge fixpoint in override cycles terminates because a
// repeated (path, signature) pair is skipped (over023 valid, over024's
// mutating cycle still surfaces its duplicates).
func (c *compiler) collectOverride(ch *xmltree.Node, sd *schemaDoc, path, loc string, out *[]*schemaDoc, visited map[string]bool) error {
	sig := ovSignature(ch)
	key := "ov:" + path + "\x00" + sd.tns + "\x00" + sig
	if visited[key] {
		return nil
	}
	visited[key] = true
	data, err := c.readSchema(loc, path)
	if err != nil {
		c.unread = append(c.unread, unreadDoc{sd.tns, loc, err})
		return nil // unresolvable location: components simply unavailable
	}
	doc, err := c.trees.parse(data)
	if err != nil {
		return badDocument(c.documentName(path), "src-override.1", "overridden schema %s not well-formed: %v", loc, err)
	}
	sub := xmltree.RootElement(doc)
	if sub == nil || sub.Space() != xsNS || sub.Local() != "schema" {
		return invalidAt(ch, "src-override.1", "overridden %s is not a schema", loc)
	}
	subTns, _ := sub.AttrLocal("targetNamespace")
	if c.tnsByPath == nil {
		c.tnsByPath = map[string]string{}
	}
	if _, seen := c.tnsByPath[path]; !seen {
		c.tnsByPath[path] = subTns
	}
	if err := directiveTnsOK(ch, sd.tns, subTns, loc); err != nil {
		return err
	}
	ckey := "ovc:" + sig + "\x00" + c.textID(data)
	if subTns == "" {
		ckey = sd.tns + "\x00" + ckey
	}
	if visited[ckey] {
		return nil
	}
	visited[ckey] = true
	// Mark the ORIGINAL content as consumed-by-override: a supplementary
	// document handed to Compile that is also an override target (the suite's
	// role="overridden") contributes only its TRANSFORMED self, never its
	// plain components alongside (s3_4_2_4ii08/ii10).
	visited["overridden:"+c.textID(data)] = true
	visited[c.followedKey(fileuri.Dir(path), data)] = true
	if sd.tns != "" {
		adoptNamespace(sub, sd.tns) // before the override: its children are not of sub
	}
	transformed := applyOverride(sub, ch, c.moved)
	mark := len(*out)
	if err := c.collect(transformed, fileuri.Dir(path), path, out, visited, sd.tns); err != nil {
		return err
	}
	// Bug 17574: QName references inside the transplanted override children
	// must also reach the namespaces the OVERRIDING document imports
	// (over029's spc:points).
	if len(*out) > mark {
		tsd := (*out)[mark]
		for ns := range sd.imports {
			tsd.imports[ns] = true
		}
	}
	return nil
}

// contentKey is the mark in compile's visited set that the components of the
// schema document text were collected with the target namespace tns.
func (c *compiler) contentKey(tns, text string) string {
	return "c:" + tns + "\x00" + c.textID(text)
}

// adoptNamespace makes the schema document el, if it has no target namespace,
// one with the target namespace ns of the document that includes, redefines or
// overrides it: chameleon pre-processing (Structures 1.1 §F.1, 1.0 §4.2.1
// clause 3.2). References to components without a namespace name one of ns from
// here on; values of type QName, such as an enumeration's, are left alone.
func adoptNamespace(el *xmltree.Node, ns string) {
	if _, ok := el.AttrLocal("targetNamespace"); ok {
		return
	}
	scope := el.InScopeNamespaces()
	prefix := "p"
	for n := 0; ; n++ {
		if _, taken := scope[prefix]; !taken {
			break
		}
		prefix = "p" + strconv.Itoa(n)
	}
	el.SetAttr(xmltree.Name{Local: "targetNamespace"}, ns)
	el.AddNS(&xmltree.Node{Kind: xmltree.KindNamespace, NameRef: &xmltree.Name{Local: prefix}, Value: ns})
	var walk func(n *xmltree.Node)
	walk = func(n *xmltree.Node) {
		if n.Kind != xmltree.KindElement || n.Space() != xsNS || n.Local() == "annotation" {
			return
		}
		for _, a := range n.Attrs {
			if a.Space() != "" {
				continue
			}
			switch a.Local() {
			case "ref", "base", "type", "refer", "itemType", "memberTypes", "substitutionGroup", "notQName", "defaultAttributes":
				if d, _ := n.LookupPrefix(""); d == "" {
					toks := xmltree.Fields(a.Value)
					for i, t := range toks {
						if isNCName(t) {
							toks[i] = prefix + ":" + t
						}
					}
					a.Value = strings.Join(toks, " ")
				}
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	walk(el)
}

// redefChildNames returns the {kind, name} identities of the components an
// xs:redefine element redefines, as "kind name" strings.
func redefChildNames(ch *xmltree.Node) map[string]bool {
	out := map[string]bool{}
	for _, sub := range ch.Children {
		if sub.Kind != xmltree.KindElement || sub.Space() != xsNS {
			continue
		}
		switch sub.Local() {
		case "simpleType", "complexType", "group", "attributeGroup":
			if n, ok := sub.AttrLocal("name"); ok {
				out[sub.Local()+" "+applyWhiteSpace("collapse", n)] = true
			}
		}
	}
	return out
}

// directiveTnsOK checks the namespace-consistency rules between an
// include/redefine/override/import directive and the targetNamespace of the
// document it resolves to — also when that document was already collected.
func directiveTnsOK(ch *xmltree.Node, ownTns, subTns, loc string) error {
	switch ch.Local() {
	case "include", "redefine", "override":
		// The referenced schema must share this document's target namespace
		// or have none (a "chameleon" inclusion).
		if subTns != "" && subTns != ownTns {
			return invalidf(namespaceRule(ch), "included schema namespace %q does not match %q", subTns, ownTns)
		}
	case "import":
		// The import's @namespace must equal the imported document's target
		// namespace (both absent means importing no-namespace components).
		impNs, _ := ch.AttrLocal("namespace")
		if subTns != impNs {
			return invalidf(namespaceRule(ch), "imported schema namespace %q does not match import namespace %q", subTns, impNs)
		}
	}
	return nil
}
