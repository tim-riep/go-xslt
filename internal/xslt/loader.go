package xslt

import (
	"errors"
	"fmt"
	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/lazyre"
	"os"
	"path/filepath"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// xmlURI is the reserved XML namespace (xml:id / xml:base on an embedded
// stylesheet module).
const xmlURI = "http://www.w3.org/XML/1998/namespace"

// modChildren is one stylesheet module's top-level children at a given import
// precedence (its position in the returned slice).
type modChildren struct {
	children []*xmltree.Node
	baseDir  string
	// importLo is the lowest import precedence this module transitively
	// IMPORTS. Because gatherModules appends a module's imported subtrees
	// contiguously just before the module itself, [importLo, ownPrecedence)
	// is exactly the set of modules imported (directly or indirectly) by this
	// one — which is what xsl:apply-imports may reach, as opposed to every
	// module of lower precedence anywhere in the stylesheet (import-1601).
	importLo int
}

// gatherModules expands xsl:import/xsl:include and returns the modules in
// import-precedence order, lowest first. Imported modules precede the importing
// module; xsl:include splices the included module's own declarations into the
// including module at the same precedence (its imports become lower modules).
func (c *compiler) gatherModules(root *xmltree.Node, baseDir string, seen map[string]bool) ([]modChildren, error) {
	var mods []modChildren
	var own []*xmltree.Node
	var incRoots []*xmltree.Node
	if v, ok := root.AttrLocal("input-type-annotations"); ok && v != "unspecified" {
		if c.inputTypeAnn == "" {
			c.inputTypeAnn = v
		} else if c.inputTypeAnn != v {
			return nil, errAt(root, "err:XTSE0265: conflicting input-type-annotations value %q (another module specifies %q)", v, c.inputTypeAnn)
		}
	}

	for _, child := range elementChildren(root) {
		if child.Space() == NS && child.Local() == "use-package" {
			sub, overrides, err := c.gatherUsedPackage(child, seen)
			if err != nil {
				return nil, err
			}
			// A used package's modules sit BELOW the using module, exactly as
			// an imported module does: that is what makes an overriding
			// template rule win, and what xsl:next-match/xsl:apply-imports
			// walk down into (use-package-172/173).
			base := len(mods)
			for i := range sub {
				sub[i].importLo += base
			}
			mods = append(mods, sub...)
			// xsl:override's own declarations belong to the USING module, at
			// its precedence — they override the used package's components.
			own = append(own, overrides...)
			continue
		}
		if child.Space() == NS && (child.Local() == "import" || child.Local() == "include") {
			// The include/import element is consumed here, so validate it now
			// (empty content, no stray attributes — XTSE0260/XTSE0090).
			if err := validateAlone(child); err != nil {
				return nil, err
			}
			href, _ := child.AttrLocal("href")
			hrefBase := baseDir
			// applyEntityBases records an entity-spliced node's origin on
			// EntityBase (Node.Base is reserved for an already-computed base
			// URI); either answers "where did this element come from?".
			ownBase := child.Base()
			if ownBase == "" {
				ownBase = child.EntityBase()
			}
			if ownBase != "" {
				// This xsl:import/xsl:include element itself came from an
				// external general entity spliced into the module
				// (xmltree.applyEntityBases sets Node.Base to the entity's own
				// location) — its href must resolve relative to the ENTITY's
				// directory, not the enclosing module's (include-0101:
				// xinc01c.xsl's own <xsl:import href="xinc01d.xsl"/> must find
				// x/xinc01d.xsl, not a sibling of the outer include-0101b.xsl).
				hrefBase = fileuri.Dir(fileuri.StripFile(ownBase))
			}
			if hrefBase != "" || c.files.Network() != nil {
				hrefBase = embeddedBaseDir(child, hrefBase, c.files.Network() != nil) // (include-0103)
			}
			subRoot, subBase, abs, err := c.loadFile(href, hrefBase, seen)
			if ce, ok := err.(*CompileError); ok && ce.module != "" {
				return nil, err
			}
			if err != nil {
				return nil, errAt(child, "err:%s: %s", moduleErrCode(child, err), strings.TrimPrefix(err.Error(), "err:XTSE0165: "))
			}
			if subRoot.Space() != NS {
				// An included/imported SIMPLIFIED stylesheet (a literal result
				// element carrying xsl:version) is equivalent to a module
				// whose single declaration is <xsl:template match="/"> around
				// that element (XSLT §3.7) — the principal-module path in
				// Compile already does this, and a secondary module needs the
				// same treatment (include-0401, include-0601,
				// embedded-stylesheet-016/017).
				subRoot = simplifiedModuleRoot(subRoot)
			}
			sub, err := c.gatherModules(subRoot, subBase, seen)
			// An included/imported module is part of THIS package: what its
			// own xsl:use-package elements hide counts for the whole package,
			// and the hiding applies to code written in that module too.
			if err == nil && child.Local() == "import" {
				// XSLT 3.0 §3.5: an xsl:use-package is only usable in the
				// package it is written in (or modules it includes); reaching
				// one through xsl:import would make the used package's
				// components visible in a way the packaging rules forbid.
				for _, r := range append([]*xmltree.Node{subRoot}, c.incRoots[subRoot]...) {
					for _, ch := range elementChildren(r) {
						if ch.Space() == NS && ch.Local() == "use-package" {
							return nil, errAt(child, "err:XTSE3008: the module imported here contains an xsl:use-package; use xsl:include to bring one in")
						}
					}
				}
			}
			incRoots = append(incRoots, subRoot)
			incRoots = append(incRoots, c.incRoots[subRoot]...)
			if u := c.uses[subRoot]; len(u) > 0 {
				c.uses[root] = append(c.uses[root], u...)
			}
			// Un-mark abs once this subtree is fully gathered: "seen" guards
			// against a TRUE cycle (a module transitively importing/including
			// itself, still on the current load stack), not against the same
			// module being imported twice from unrelated places in the graph
			// — attribute-set-1815 imports the same module via two sibling
			// xsl:import elements, which XSLT explicitly allows (it creates
			// two copies at different import precedences).
			delete(seen, abs)
			if err != nil {
				return nil, err
			}
			// sub's importLo values are relative to sub's own start; rebase
			// them onto this module's list so they stay absolute precedences.
			base := len(mods)
			for i := range sub {
				sub[i].importLo += base
			}
			if child.Local() == "import" {
				// imported modules (all of them) get lower precedence
				mods = append(mods, sub...)
			} else if len(sub) > 0 {
				// include: the included module's imports are lower modules; its
				// own declarations merge into this module at the same precedence.
				mods = append(mods, sub[:len(sub)-1]...)
				own = append(own, sub[len(sub)-1].children...)
			}
			continue
		}
		own = append(own, child)
	}
	if c.incRoots == nil {
		c.incRoots = map[*xmltree.Node][]*xmltree.Node{}
	}
	c.incRoots[root] = incRoots
	if c.pkgOf == nil {
		c.pkgOf = map[*xmltree.Node]*xmltree.Node{}
	}
	// The top element of an embedded module is another one, and so is that of
	// a simplified stylesheet, which keeps its place in its document.
	c.pkgOf[root], c.pkgOf[topElement(root)] = root, root
	for _, r := range incRoots {
		c.pkgOf[r], c.pkgOf[topElement(r)] = root, root
		if len(r.Children) == 1 && len(r.Children[0].Children) == 1 {
			if lit := r.Children[0].Children[0]; lit.Parent != r.Children[0] {
				c.pkgOf[topElement(lit)] = root // simplifiedModuleRoot's
			}
		}
	}
	// This module sits above everything gathered so far, all of which it
	// imported (directly, or indirectly through an xsl:include).
	mods = append(mods, modChildren{children: own, baseDir: baseDir, importLo: 0})
	c.moduleRoots = append(c.moduleRoots, root)
	return mods, nil
}

// gatherUsedPackage expands one xsl:use-package element: it resolves the named
// library package against the host-supplied registry (packages.go), gathers
// that package's own modules (recursively, so a package that itself uses other
// packages works), and returns them lowest-precedence-first together with the
// declarations contributed by any xsl:override children.
//
// What a name means across the boundary is settled in link.go.
func (c *compiler) gatherUsedPackage(el *xmltree.Node, seen map[string]bool) ([]modChildren, []*xmltree.Node, error) {
	if err := validateAlone(el); err != nil {
		return nil, nil, err
	}
	name, _ := el.AttrLocal("name")
	name = xmltree.TrimSpace(name)
	verSpec := "*"
	if v, ok := el.AttrLocal("package-version"); ok {
		verSpec = xmltree.TrimSpace(v)
	}
	src, err := c.resolvePackage(name, verSpec)
	if err != nil {
		return nil, nil, errAt(el, "%v", err)
	}
	abs, err := filepath.Abs(src.Path)
	if err != nil {
		return nil, nil, errAt(el, "%v", err)
	}
	if seen[abs] {
		// A package that transitively uses itself (XTSE3005).
		return nil, nil, errAt(el, "err:XTSE3005: package %q is used recursively", name)
	}
	seen[abs] = true
	defer delete(seen, abs)
	var root *xmltree.Node
	var sub []modChildren
	if err := c.ownStatics(func() (err error) {
		if root, err = c.loadPackageRoot(abs); err != nil {
			return errAt(el, "%v", err)
		}
		sub, err = c.gatherModules(root, filepath.Dir(abs), seen)
		return err
	}); err != nil {
		return nil, nil, err
	}
	child, err := c.newPackage(abs, root, sub)
	if err != nil {
		return nil, nil, err
	}
	if err := checkUsePackage(el, child.exports, child.private); err != nil {
		return nil, nil, err
	}
	c.newUsedPkg(el, child)
	var overrides []*xmltree.Node
	for _, ch := range elementChildren(el) {
		switch ch.Local() { // no other child: validateXSLTElement
		case "override":
			decls := elementChildren(ch)
			overrides = append(overrides, decls...)
			if c.overrideNodes == nil {
				c.overrideNodes = map[*xmltree.Node]bool{}
			}
			for _, d := range decls {
				c.overrideNodes[d] = true
			}
		case "accept":
			// xsl:accept only adjusts the visibility a component is accepted
			// with; since every component of a used package is already
			// visible here, there is nothing to do beyond validating it.
			if err := validateAlone(ch); err != nil {
				return nil, nil, err
			}
		}
	}
	return sub, overrides, nil
}

// loadPackageRoot reads and parses a library package module, returning its
// xsl:package root with static parameters bound and use-when subtrees pruned
// (the same preparation loadFile does for an imported module).
func (c *compiler) loadPackageRoot(abs string) (*xmltree.Node, error) {
	data, err := os.ReadFile(abs) // a file the host named
	if err != nil {
		return nil, errAt(nil, "err:XTSE3000: package module %q cannot be read: %v", abs, err)
	}
	doc, err := xmltree.ParseLenient11WithBaseFS(string(data), filepath.Dir(abs), c.files)
	if err != nil {
		return nil, errAt(nil, "err:XTSE3000: package module %q cannot be read: %v", abs, err)
	}
	registerModule(doc, c.feat, abs)
	doc.SetBase(fileURI(abs))
	root := xmltree.RootElement(doc)
	if root == nil {
		return nil, errAt(nil, "package module %q has no root element", abs)
	}
	if root.Space() != NS || root.Local() != "package" {
		return nil, errAt(root, "err:XTSE0165: %q is not an xsl:package module", abs)
	}
	if hasSecondaryModules(root) {
		if err := c.collectStaticsTreeOrder(root, filepath.Dir(abs)); err != nil {
			return nil, err
		}
	}
	if err := c.applyStatic(root, false); err != nil {
		return nil, err
	}
	if err := checkPackageAttrs(root); err != nil {
		return nil, err
	}
	return root, nil
}

// simplifiedModuleRoot wraps a simplified stylesheet's literal result element
// in the xsl:stylesheet/xsl:template match="/" module it abbreviates, so that
// gatherModules and the declaration compiler can treat it like any other
// module. The literal element keeps its ORIGINAL parent link, so its in-scope
// namespaces, xpath-default-namespace and exclude-result-prefixes still
// resolve against the document it was actually written in.
func simplifiedModuleRoot(lit *xmltree.Node) *xmltree.Node {
	tmpl := xmltree.NewElement(xmltree.Name{Space: NS, Local: "template", Prefix: "xsl"})
	tmpl.SetAttr(xmltree.Name{Local: "match"}, "/")
	tmpl.Children = []*xmltree.Node{lit}
	root := xmltree.NewElement(xmltree.Name{Space: NS, Local: "stylesheet", Prefix: "xsl"})
	if v, ok := lit.Attr(NS, "version"); ok {
		root.SetAttr(xmltree.Name{Local: "version"}, v)
	}
	root.Parent = lit.Parent
	root.SetBase(lit.Base())
	root.Children = []*xmltree.Node{tmpl}
	tmpl.Parent = root
	return root
}

// findEmbeddedModule locates the embedded stylesheet module identified by a
// fragment identifier: the element carrying an ID-typed attribute (declared by
// the document's internal DTD subset) whose value is id. Failing that — a
// document with no ATTLIST declaration at all — an attribute literally named
// "id" is accepted, which is how every real embedded-stylesheet document in
// the wild is written.
func findEmbeddedModule(n *xmltree.Node, id string) *xmltree.Node {
	if n.Kind == xmltree.KindElement {
		for _, a := range n.Attrs {
			if a.Value != id {
				continue
			}
			if a.IDKind() == xmltree.IDKindID ||
				(a.Space() == "" && a.Local() == "id") ||
				(a.Space() == xmlURI && a.Local() == "id") {
				return n
			}
		}
	}
	for _, ch := range n.Children {
		if m := findEmbeddedModule(ch, id); m != nil {
			return m
		}
	}
	return nil
}

// otherScheme reports whether the URI reference u has a scheme other than file.
func otherScheme(u string) bool {
	i := strings.IndexByte(u, ':')
	return i > 1 && !strings.EqualFold(u[:i], "file") && strings.IndexByte(u[:i], '/') < 0
}

// embeddedBaseDir applies the xml:base attributes in scope on an element of a
// stylesheet module (outermost first) to the directory of the document,
// following relative-reference semantics: a base that does not end in "/"
// contributes only its directory part. A base on the network counts if remote says that
// it can be read.
func embeddedBaseDir(el *xmltree.Node, dir string, remote bool) string {
	var chain []string
	for cur := el; cur != nil; cur = cur.Parent {
		if cur.Kind != xmltree.KindElement {
			continue
		}
		if cur.EntityBase() != el.EntityBase() {
			break // outside of the entity el is written in
		}
		if v, ok := cur.Attr(xmlURI, "base"); ok {
			chain = append(chain, v)
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		b := chain[i]
		if remote && (fileuri.IsRemote(b) || fileuri.IsRemote(dir) && !otherScheme(b)) {
			dir = fileuri.Dir(fileuri.Join(dir, b))
			continue
		}
		if j := strings.LastIndexByte(b, '/'); j >= 0 {
			b = b[:j]
		} else {
			b = ""
		}
		if b == "" || otherScheme(b) {
			continue // (what is read is a file)
		}
		if b = fileuri.Join(dir, b); dir != "" || filepath.IsAbs(b) {
			dir = b
		}
	}
	return dir
}

// errModuleCycle is loadFile's error for a module that is being loaded already.
var errModuleCycle = errors.New("import/include cycle")

var staticErrCode = lazyre.New(`err:((?:XPST|XPTY|XPDY|XTSE|XTTE|XTDE|FO[A-Z]{2})\d{4})`)

// moduleErrCode is the code of the error err of loading the module the
// xsl:include or xsl:import child names (XSLT 3.0 §3.11).
func moduleErrCode(child *xmltree.Node, err error) string {
	switch {
	case !errors.Is(err, errModuleCycle):
		if m := staticErrCode().FindStringSubmatch(err.Error()); m != nil {
			return m[1] // an error in the module's own static expressions
		}
		return "XTSE0165"
	case child.Local() == "import":
		return "XTSE0210"
	}
	return "XTSE0180"
}

// moduleError is the error err of a module that is no well-formed document: its place is
// in that file, not at the xsl:include that names it.
func moduleError(err error, path string) error {
	pe, ok := err.(*xmltree.ParseError)
	if !ok {
		return err
	}
	return &CompileError{Line: pe.Line, Col: pe.Col, module: path,
		Msg: "err:XTSE0165: the module is not well-formed: " + pe.Msg}
}

// parseModule parses the module at path. One from the network reads no DTD or entity
// (an empty base directory), as every document from there.
func (c *compiler) parseModule(text, path string) (*xmltree.Node, error) {
	dir := ""
	if !fileuri.IsRemote(path) {
		dir = filepath.Dir(path)
	}
	return xmltree.ParseLenient11WithBaseFS(text, dir, c.files)
}

// loadFile resolves href against baseDir, reads + parses the stylesheet, and
// returns its root element, the directory to resolve nested references, and
// its own resolved absolute path (for the caller to un-mark in seen once the
// subtree rooted at it has been fully gathered — see gatherModules).
func (c *compiler) loadFile(href, baseDir string, seen map[string]bool) (*xmltree.Node, string, string, error) {
	// An href of the form "doc.xml#id" selects an EMBEDDED stylesheet module:
	// the element in that document whose ID-typed attribute has that value
	// (XSLT §3.10 — include-0102/0103).
	path, fragment := href, ""
	if i := strings.IndexByte(path, '#'); i >= 0 {
		path, fragment = path[:i], path[i+1:]
	}
	if baseDir == "" && c.files.NoFile(path) {
		return nil, "", "", errAt(nil, "cannot resolve %q: no workspace directory", href)
	}
	path = c.files.Resolve(baseDir, xmltree.TrimSpace(path))
	if c.files.Unread(path) {
		return nil, "", "", fmt.Errorf("cannot read %s: %w", path, c.files.Remote())
	}
	abs, err := fileuri.Abs(path)
	if err != nil {
		return nil, "", "", err
	}
	if seen[abs] {
		return nil, "", "", fmt.Errorf("%w at %q", errModuleCycle, href)
	}
	seen[abs] = true
	var doc *xmltree.Node
	if q := c.staticParsed[abs]; len(q) > 0 {
		// Parsed by the static pass already (loadStaticModule): take that
		// tree instead of reading and parsing the file a second time.
		doc, c.staticParsed[abs] = q[0], q[1:]
	} else {
		data, err := c.files.ReadText(abs)
		if err != nil {
			return nil, "", "", err
		}
		doc, err = c.parseModule(data, abs)
		if err != nil {
			return nil, "", "", moduleError(err, abs)
		}
	}
	registerModule(doc, c.feat, abs)
	// This module's own retrieval location (its exact file, known here unlike
	// the primary module's) becomes its intrinsic base-uri: document()/doc()
	// calls with a relative href in THIS module resolve against ITS OWN
	// directory, not the primary stylesheet's (document-1901), and doc('')
	// inside it returns ITS OWN tree (document-1001/1002 — see fnDoc's
	// HomeDoc special case, which doesn't even need this, but static-base-uri
	// and any other relative resolution here does).
	doc.SetBase(fileURI(abs))
	if fragment != "" {
		el := findEmbeddedModule(doc, fragment)
		if el == nil {
			return nil, "", "", errAt(nil, "err:XTSE0165: %q contains no element with ID %q", path, fragment)
		}
		if err := c.applyStatic(el, false); err != nil {
			return nil, "", "", err
		}
		c.exclSeen = true // the module's root lies deeper than elsewhere
		return el, fileuri.Dir(abs), abs, nil
	}
	root := xmltree.RootElement(doc)
	if root == nil {
		return nil, "", "", errAt(nil, "%q has no root element", href)
	}
	// The target must be a stylesheet module: xsl:stylesheet/xsl:transform, or
	// a simplified stylesheet (literal root with xsl:version) — XTSE0165.
	if root.Space() != NS || (root.Local() != "stylesheet" && root.Local() != "transform") {
		if _, ok := root.Attr(NS, "version"); !ok {
			return nil, "", "", errAt(root, "err:XTSE0165: %q is not an XSLT stylesheet module", href)
		}
	}
	// Bind any static parameters this module adds and prune its use-when subtrees
	// before it is gathered/compiled.
	if err := c.applyStatic(root, false); err != nil {
		return nil, "", "", err
	}
	return root, fileuri.Dir(abs), abs, nil
}
