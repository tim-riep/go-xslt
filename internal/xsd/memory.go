package xsd

import (
	"github.com/tim-riep/go-xslt/internal/slab"
	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// schemaMemory makes the components of one schema, which live as long as each
// other, in blocks.
type schemaMemory struct {
	particles    slab.Of[particle]
	groups       slab.Of[modelGroup]
	lists        slab.Of[*particle]
	elements     slab.Of[ElementDecl]
	attributes   slab.Of[AttributeDecl]
	uses         slab.Of[attrUse]
	complexTypes slab.Of[ComplexType]
}

func (m *schemaMemory) newParticle(v particle) *particle {
	p := m.particles.New()
	*p = v
	return p
}

func (m *schemaMemory) newElement(v ElementDecl) *ElementDecl {
	p := m.elements.New()
	*p = v
	return p
}

func (m *schemaMemory) newComplexType(v ComplexType) *ComplexType {
	p := m.complexTypes.New()
	*p = v
	return p
}

// schemaTrees parses the schema documents of one compile. Nothing of a compiled
// schema refers to a node of theirs (what needs the namespaces of one gets a copy,
// see nsScope), so their memory serves the next documents once the schema is
// there. After an error, which may be about a node, it is left to the collector.
type schemaTrees struct {
	used []*xmltree.ParseMemory
	uris *xmltree.URIs
}

func (t *schemaTrees) parse(text string) (*xmltree.Node, error) {
	m := xmltree.NewParseMemory()
	m.SetURIs(t.uris)
	t.used = append(t.used, m)
	doc, err := xmltree.ParseLenient11In(m, text)
	if err == nil {
		collapseAttrs(doc)
	}
	return doc, err
}

// collapseAttrs normalizes the attributes of the elements of XSD whose type in the
// schema for schema documents collapses white space, which are all but the ones
// that hold a value of the schema's own or an expression.
func collapseAttrs(n *xmltree.Node) {
	if n.Kind == xmltree.KindElement && n.Space() == xsNS {
		for _, a := range n.Attrs {
			if v := a.Value; v == "" || v[0] > ' ' && v[len(v)-1] > ' ' && a.Local() != "memberTypes" {
				continue
			}
			if a.Space() == "" {
				switch a.Local() {
				case "value", "default", "fixed", "test", "xpath":
				default:
					a.Value = applyWhiteSpace("collapse", a.Value)
				}
			}
		}
	}
	for _, ch := range n.Children {
		collapseAttrs(ch)
	}
}

func (t *schemaTrees) release() {
	for _, m := range t.used {
		m.Release()
	}
	t.used = nil
}
