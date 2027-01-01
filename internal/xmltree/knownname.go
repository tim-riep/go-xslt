package xmltree

import "encoding/xml"

// knownName is a name the tokenizer has met: how it is written, its split, and
// the nodes' names it stood for. A document uses few names, and mostly one
// after the other in the same order, so each remembers which name came after it
// the last times (next, alt): the tokenizer compares the input with that one
// and, if it is there, neither reads the name byte by byte nor looks it up.
type knownName struct {
	raw  string   // as written; never a part of a stream reader's window
	name xml.Name // the split nsname gives

	next, alt *knownName

	// elem and attr are the names an element and an attribute written this way
	// have in the scopes numbered elemScope and attrScope (0: not known), all
	// the ones made so far in any scope.
	elem, attr           *Name
	elemScope, attrScope uint32
	all                  *sharedName

	// seen is the tag that had an attribute written so last
	// (tokenizer.checkTwice). With the flags it fills the last word: a slab of
	// 64 names ends below a size class of the allocator.
	seen  uint32
	isNS  bool // xmlns or xmlns:p: a declaration
	inXML bool // attr is in the namespace of the prefix xml
}

type sharedName struct {
	Name
	next *sharedName
}

type declaredURI struct {
	uri, prefix string
	twice       bool
}

// nameTable holds the known names of one document, and hands out the one Name
// (Node.NameRef) that the nodes of one name share.
type nameTable struct {
	slots []*knownName // open addressing, a power of two, at most half full
	count int
	last  *knownName // the name read last, whose next and alt are tried
	start knownName  // the "name" before the first one

	known  []knownName // unused rest of a slab
	shared []sharedName

	// bad says what is wrong with a name just resolved ("" for nothing), for the
	// reader to act upon. twins are the names of attributes that can be written
	// with more than one prefix, each with the element it was seen in last
	// (nswf.go).
	bad   string
	twins map[xml.Name]int32

	// uris are the namespaces declared so far, over all scopes, each with its
	// prefix or, once it had two, with twice set. uriMany: there were more, and
	// nothing is known of them. uriTwice: twice of any, or uriMany.
	uris     [8]declaredURI
	nURIs    int
	uriMany  bool
	uriTwice bool

	// intern, if set, gives the string a name may keep in place of a part of
	// the input: a stream reader's window must not be held on to.
	intern func(string) string

	// The namespace scopes made last. Many documents declare the same prefixes on
	// one element after the other (knownScope).
	scopes    [4]nsScope
	nextScope uint8
	again     bool // knownScope had an answer for this tag
	// misses counts the elements since its last answer: where hardly one
	// declares what another did, only one in four of them is remembered.
	misses uint32

	mem *ParseMemory // what the table is made of, if its names are not kept
}

// nameSlabSize is the size of the largest slab of names.
const nameSlabSize = 64

// maxKnownNames bounds the table: a document with more names than this starts
// a new one, now and then.
const maxKnownNames = 4096

// expect takes the name at t.pos if it is one of the two that came after the
// last one before. The name must end there: the byte behind it is none that a
// name goes on with (a non-ASCII byte may be).
func (t *tokenizer) expect() *knownName {
	last := t.names.last
	if last == nil {
		return nil
	}
	p := t.pos
	if k := last.next; k != nil {
		if e := p + len(k.raw); e < len(t.s) && nameClass[t.s[e]] == nameNot && t.s[p:e] == k.raw {
			t.pos = e
			t.names.last = k
			return k
		}
		if k = last.alt; k != nil {
			if e := p + len(k.raw); e < len(t.s) && nameClass[t.s[e]] == nameNot && t.s[p:e] == k.raw {
				last.next, last.alt = k, last.next
				t.pos = e
				t.names.last = k
				return k
			}
		}
	}
	return nil
}

// learn returns the known name for the one nsname just read, name (written
// t.rawName), and remembers that it came after the last one.
func (t *tokenizer) learn(name xml.Name) *knownName {
	n := &t.names
	// (Within a tag the table stays: its names are compared as knownNames.)
	k := n.find(t.rawName, name, len(t.attrs) == 0)
	last := n.last
	if last == nil {
		last = &n.start
	}
	last.next, last.alt = k, last.next
	n.last = k
	return k
}

func nameHash(raw string) uint {
	n := len(raw) // of a name: one byte at least
	h := uint(n) + uint(raw[0])*31 + uint(raw[n/2])*131 + uint(raw[n-1])*1031
	if n > 4 {
		h += uint(raw[n-2])*4099 + uint(raw[n-3])*8209
	}
	return h ^ h>>7
}

func (n *nameTable) find(raw string, name xml.Name, mayClear bool) *knownName {
	if 2*n.count >= len(n.slots) {
		n.grow(mayClear)
	}
	mask := uint(len(n.slots) - 1)
	i := nameHash(raw) & mask
	for ; n.slots[i] != nil; i = (i + 1) & mask {
		if n.slots[i].raw == raw {
			return n.slots[i]
		}
	}
	if len(n.known) == 0 {
		n.known = n.mem.knownSlab(min(max(n.count, 4), nameSlabSize))
	}
	k := &n.known[0]
	n.known = n.known[1:]
	k.raw, k.name = raw, name
	if n.intern != nil {
		k.raw = n.intern(raw)
		k.name.Local = n.intern(name.Local)
		if len(name.Local) == len(raw) {
			k.name.Local = k.raw
		}
		k.name.Space = n.intern(name.Space)
	}
	k.isNS = name.Space == "xmlns" || name.Space == "" && name.Local == "xmlns"
	n.slots[i] = k
	n.count++
	return k
}

func (n *nameTable) grow(mayClear bool) {
	old := n.slots
	if n.count >= maxKnownNames && mayClear {
		clear(old)
		n.count = 0
		clear(n.twins)
		return
	}
	n.slots = n.mem.slotTable(max(2*len(old), 16))
	mask := uint(len(n.slots) - 1)
	for _, k := range old {
		if k == nil {
			continue
		}
		i := nameHash(k.raw) & mask
		for n.slots[i] != nil {
			i = (i + 1) & mask
		}
		n.slots[i] = k
	}
}

// element returns the name of an element written k in the namespace scope
// frame, numbered scope, whose default namespace is def: a name without a
// prefix is in the default namespace. A prefix with no binding is an error
// (bad).
func (n *nameTable) element(k *knownName, frame map[string]string, def string, scope uint32) *Name {
	if k.elemScope != scope {
		if k.name.Space == "" {
			n.checkColon(k)
			k.elem = n.share(k, def, "")
		} else {
			k.elem = n.prefixed(k, frame)
		}
		k.elemScope = scope
	}
	return k.elem
}

// attribute returns the name of an attribute written k, of the element numbered
// el: one without a prefix is in no namespace.
func (n *nameTable) attribute(k *knownName, frame map[string]string, scope uint32, el int32) *Name {
	if k.attrScope != scope {
		if k.name.Space == "" {
			n.checkColon(k)
			k.attr = n.share(k, "", "")
		} else {
			k.attr = n.prefixed(k, frame)
			k.inXML = k.attr.Space == xmlNS
			if n.uriTwice && n.mayHaveTwo(k.attr.Space) && boundTwice(frame, k.name.Space) {
				n.checkTwin(k, el)
				k.attrScope = 0 // to be asked again for the next one
				return k.attr
			}
		}
		k.attrScope = scope
	}
	return k.attr
}

func (n *nameTable) prefixed(k *knownName, frame map[string]string) *Name {
	uri := frame[k.name.Space]
	if !startsName(k.name.Local) {
		n.bad = "the name " + k.raw + " is no qualified name"
	} else if uri == "" { // not declared, or undeclared as XML 1.1 allows
		n.bad = "namespace prefix " + k.name.Space + " is not declared (in the name " + k.raw + ")"
	}
	return n.share(k, uri, k.name.Space)
}

// share returns k's name in the namespace space. The one found is put first: a
// document that changes its default namespace changes it back.
func (n *nameTable) share(k *knownName, space, prefix string) *Name {
	if s := k.all; s != nil {
		if s.Space == space && s.Prefix == prefix {
			return &s.Name
		}
		for i := 0; s.next != nil; i++ {
			if f := s.next; f.Space == space && f.Prefix == prefix {
				s.next, f.next, k.all = f.next, k.all, f
				return &f.Name
			}
			if s = s.next; i == 16 {
				s.next = nil // a name in ever new namespaces is made again
			}
		}
	}
	if len(n.shared) == 0 {
		n.shared = n.mem.sharedSlab(min(max(n.count, 4), nameSlabSize))
	}
	s := &n.shared[0]
	n.shared = n.shared[1:]
	s.Name = Name{Local: k.name.Local, Space: space, Prefix: prefix}
	s.next, k.all = k.all, s
	return &s.Name
}

// An nsScope is the scope an element with the declarations decls has below one
// of the scope numbered parent. frame is never changed once it is here.
type nsScope struct {
	parent, scope uint32 // (0: none)
	def           string
	frame         map[string]string
	decls         []*Node
}

// knownScope returns the scope made before for the declarations of the tag just
// read, in this order, below the scope parent, nil if there is none.
func (t *tokenizer) knownScope(parent uint32) *nsScope {
	n, attrs := &t.names, t.attrs
	n.again = false
	n.misses++
	if t.twice != nil || n.misses&255 >= 64 {
		return nil
	}
next:
	for i := range n.scopes {
		s := &n.scopes[i]
		if s.parent != parent {
			continue
		}
		k := 0
		for j := range attrs {
			a := &attrs[j]
			local := ""
			if a.Name.Space == "xmlns" {
				local = a.Name.Local
			} else if a.Name.Space != "" || a.Name.Local != "xmlns" {
				continue
			}
			if k == len(s.decls) || s.decls[k].NameRef.Local != local || s.decls[k].Value != a.Value {
				continue next
			}
			k++
		}
		if k == len(s.decls) {
			n.again, n.misses = true, 0
			return s
		}
	}
	return nil
}

// noteScope files the scope of an element that declares decls, or has begun to:
// it is called for each of them.
func (n *nameTable) noteScope(parent uint32, decls []*Node, frame map[string]string, def string, scope uint32) {
	if n.misses&255 >= 64 {
		return
	}
	s := &n.scopes[n.nextScope&3]
	if s.scope != scope {
		n.nextScope++
		s = &n.scopes[n.nextScope&3]
	}
	s.parent, s.scope, s.def, s.frame, s.decls = parent, scope, def, frame, decls
}

// nodes makes the namespace nodes of one more element with the scope s, from the
// slabs of the document.
func (s *nsScope) nodes(slab *[]Node, ptrs *[]*Node) []*Node {
	n := len(s.decls)
	if len(*slab) < n {
		*slab = make([]Node, max(n, nodeSlabSize))
	}
	if len(*ptrs) < n {
		*ptrs = make([]*Node, max(n, ptrSlabSize))
	}
	nodes, out := (*slab)[:n], (*ptrs)[:n:n]
	*slab, *ptrs = (*slab)[n:], (*ptrs)[n:]
	for i := range nodes {
		d := s.decls[i]
		nodes[i].Kind, nodes[i].NameRef, nodes[i].Value = KindNamespace, d.NameRef, d.Value
		out[i] = &nodes[i]
	}
	return out
}
