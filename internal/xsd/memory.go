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
}

func (t *schemaTrees) parse(text string) (*xmltree.Node, error) {
	m := xmltree.NewParseMemory()
	t.used = append(t.used, m)
	return xmltree.ParseLenient11In(m, text)
}

func (t *schemaTrees) release() {
	for _, m := range t.used {
		m.Release()
	}
	t.used = nil
}
