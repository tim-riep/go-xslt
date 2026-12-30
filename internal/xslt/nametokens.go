package xslt

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// acceptRules holds the tokens of the xsl:accept children of one xsl:use-package,
// in document order: those that are a name by its local part, so that a component
// is held against those only that can be its name, and the wildcards.
type acceptRules struct {
	named map[string][]acceptToken
	wild  []acceptToken
}

type acceptToken struct {
	ac       *xmltree.Node
	tok, vis string
}

func acceptRulesOf(use *xmltree.Node) *acceptRules {
	r := &acceptRules{named: map[string][]acceptToken{}}
	for _, ac := range elementChildren(use) {
		if ac.Space() != NS || ac.Local() != "accept" {
			continue
		}
		vis := xmltree.TrimSpace(attrOr(ac, "visibility", ""))
		for _, tok := range xmltree.Fields(attrOr(ac, "names", "")) {
			t := acceptToken{ac, tok, vis}
			if isWildcardToken(tok) {
				r.wild = append(r.wild, t)
			} else {
				k := tokenLocal(tok)
				r.named[k] = append(r.named[k], t)
			}
		}
	}
	return r
}

// tokenLocal is the local part of a name written in @names, without the arity.
func tokenLocal(tok string) string {
	tok = tok[strings.LastIndexByte(tok, '}')+1:] // (the URI may have a "#")
	if i := strings.LastIndexByte(tok, '#'); i >= 0 {
		tok = tok[:i]
	}
	return xmltree.TrimSpace(tok[strings.LastIndexByte(tok, ':')+1:])
}

// local is the local part of c's name.
func (c *pkgComponent) local() string { return c.name[strings.LastIndexByte(c.name, '}')+1:] }

// byLocal files components by the local part of their name, in their order.
func byLocal(comps []pkgComponent) map[string][]*pkgComponent {
	m := make(map[string][]*pkgComponent, len(comps))
	for i := range comps {
		k := comps[i].local()
		m[k] = append(m[k], &comps[i])
	}
	return m
}
