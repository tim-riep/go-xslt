package xsd

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// callMemory is what a validation needs besides the instance: the copy of the
// Schema that belongs to the call, with its maps and stacks. A compiled Schema
// keeps those of finished calls (Schema.memory) for the next ones, together with
// what they found out about the Schema itself: the child models and the attribute
// uses of its types, which do not depend on any instance.
type callMemory struct {
	schema     Schema
	models     map[*ComplexType]*childModel
	attrs      map[*ComplexType]effAttrSet
	ids        idTable
	typeCache  map[*xmltree.Node]Type
	unassessed map[*xmltree.Node]bool
	defaults   map[*xmltree.Node][]defaultAttr
	decls      []*ElementDecl
	kids       []*xmltree.Node
}

// maxKeptEntries bounds the maps and stacks a callMemory keeps: emptying one costs
// time in proportion to the largest size it ever had.
const maxKeptEntries = 1024

// maxKeptModels bounds the types something is known about.
const maxKeptModels = 1 << 14

// takeMemory returns a callMemory whose schema is the copy of s for one call.
func (s *Schema) takeMemory() *callMemory {
	var m *callMemory
	if s.memory != nil {
		m, _ = s.memory.Get().(*callMemory)
	}
	if m == nil {
		m = &callMemory{models: map[*ComplexType]*childModel{}, attrs: map[*ComplexType]effAttrSet{}}
	}
	if m.typeCache == nil {
		m.typeCache = map[*xmltree.Node]Type{}
	}
	if m.unassessed == nil {
		m.unassessed = map[*xmltree.Node]bool{}
	}
	if m.defaults == nil {
		m.defaults = map[*xmltree.Node][]defaultAttr{}
	}
	if m.ids.bound == nil {
		m.ids.bound = map[string]idBinding{}
	}
	m.schema = *s
	l := &m.schema
	l.perCall = true
	l.childModels, l.typeCache, l.unassessed, l.nodeDefaults = m.models, m.typeCache, m.unassessed, m.defaults
	l.ids = &m.ids
	l.scratchBuf.effAttrs, l.scratchBuf.declStack, l.scratchBuf.kids = m.attrs, m.decls, m.kids
	return m
}

// giveMemory gives m back, holding nothing of the instance any more.
func (s *Schema) giveMemory(m *callMemory) {
	if s.memory == nil {
		return
	}
	sc := &m.schema.scratchBuf
	m.decls, m.kids = keptStack(sc.declStack), keptStack(sc.kids)
	m.schema = Schema{}
	if len(m.models) > maxKeptModels || len(m.attrs) > maxKeptModels {
		m.models, m.attrs = map[*ComplexType]*childModel{}, map[*ComplexType]effAttrSet{}
	}
	m.typeCache = keptMap(m.typeCache)
	m.unassessed = keptMap(m.unassessed)
	m.defaults = keptMap(m.defaults)
	m.ids = idTable{bound: keptMap(m.ids.bound)}
	s.memory.Put(m)
}

func keptMap[K comparable, V any](m map[K]V) map[K]V {
	if len(m) > maxKeptEntries {
		return nil
	}
	clear(m)
	return m
}

// keptStack empties a stack to its capacity: what was taken back is still there.
func keptStack[T any](s []T) []T {
	if cap(s) > maxKeptEntries {
		return nil
	}
	clear(s[:cap(s)])
	return s[:0]
}
