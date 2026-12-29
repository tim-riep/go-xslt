package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// Where several packages take part (Stylesheet.pkgs is not nil), what a package
// declares is filed under a name qualified by the package (link.go says which
// names mean what elsewhere). Keys, decimal formats, accumulators, namespace
// aliases, character maps and xsl:output are never seen outside their package
// (XSLT 3.0 §3.5): they are looked up under the package of the element that
// names them. The names of the principal package, and so those of a stylesheet
// without packages, are the plain ones.

const pkgSep = "\x1f"

func scopedName(pk, name string) string {
	if pk == "" {
		return name
	}
	return pk + pkgSep + name
}

func splitScoped(s string) (pk, name string) {
	for i := 0; i < len(s); i++ {
		if s[i] == pkgSep[0] {
			return s[:i], s[i+1:]
		}
	}
	return "", s
}

// pkgKey is the qualifier for the package el is written in: "" for the
// principal package, and so when only one package is involved.
func (ss *Stylesheet) pkgKey(el *xmltree.Node) string { return pkgKeyIn(ss.pkgs, el) }
func (c *compiler) pkgKey(el *xmltree.Node) string    { return pkgKeyIn(c.pkgs, el) }

func pkgKeyIn(pkgs map[*xmltree.Node]*pkgInst, el *xmltree.Node) string {
	if pkgs != nil && el != nil {
		if p := pkgs[topElement(el)]; p != nil {
			return p.id
		}
	}
	return ""
}

// inPrincipal reports whether el is written in the principal package.
func (ss *Stylesheet) inPrincipal(el *xmltree.Node) bool { return ss.pkgKey(el) == "" }

// decimalFormatsFor is the set of xsl:decimal-format declarations visible to an
// expression written at el: its own package's when several packages take part.
func (ss *Stylesheet) decimalFormatsFor(el *xmltree.Node) map[string]xpath.DecimalFormat {
	if pk := ss.pkgKey(el); pk != "" {
		return ss.decFmtsPkg[pk]
	}
	return ss.decFmts
}

// nsAliasTables returns the xsl:namespace-alias table (stylesheet URI -> result
// name) and its import precedences for the package el is written in.
func (c *compiler) nsAliasTables(el *xmltree.Node) (map[string]xmltree.Name, map[string]int) {
	if c.pkgs == nil {
		if c.nsAlias == nil {
			c.nsAlias = map[string]xmltree.Name{}
			c.nsAliasPrec = map[string]int{}
		}
		return c.nsAlias, c.nsAliasPrec
	}
	pk := c.pkgKey(el)
	if c.nsAliasPkg == nil {
		c.nsAliasPkg = map[string]map[string]xmltree.Name{}
		c.nsAliasPrecPkg = map[string]map[string]int{}
	}
	if c.nsAliasPkg[pk] == nil {
		c.nsAliasPkg[pk] = map[string]xmltree.Name{}
		c.nsAliasPrecPkg[pk] = map[string]int{}
	}
	return c.nsAliasPkg[pk], c.nsAliasPrecPkg[pk]
}

// aliasesFor is the alias table in force for a literal result element.
func (c *compiler) aliasesFor(el *xmltree.Node) map[string]xmltree.Name {
	a, _ := c.nsAliasTables(el)
	return a
}

// scopeCharMapRefs qualifies the use-character-maps names an xsl:output just
// added (those not yet qualified) with the package of the declaring element.
func (c *compiler) scopeCharMapRefs(o *Output, el *xmltree.Node) {
	if c.pkgs == nil {
		return
	}
	pk := c.pkgKey(el)
	for i, ref := range o.UseCharacterMaps {
		if _, name := splitScoped(ref); name == ref { // not qualified yet
			o.UseCharacterMaps[i] = scopedName(pk, ref)
		}
	}
}

// attrSetAt finds the attribute set a reference written at el means; key tells
// sets of one name apart.
func (ss *Stylesheet) attrSetAt(el *xmltree.Node, name string) (decls []attrSetDecl, key string, ok bool) {
	if key, ok = ss.refKey(el, "attribute-set", name); ok {
		decls, ok = ss.attrSets[key]
	}
	return decls, key, ok
}
