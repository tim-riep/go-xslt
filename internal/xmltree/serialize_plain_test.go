package xmltree

import (
	"bytes"
	"maps"
	"reflect"
	"strings"
	"testing"
)

// cloneSerializer copies a serializer's state so one start tag can be
// written two ways from the same point of a walk.
func cloneSerializer(s *serializer) *serializer {
	c := *s
	c.declared = maps.Clone(s.declared)
	c.prefixes = maps.Clone(s.prefixes)
	c.out = append([]byte(nil), s.out...)
	return &c
}

// shadowElement replays serializer.element for the xml method, writing every
// start tag with startTagPlain and startTag on two clones first and
// comparing them wherever the plain path accepts the element.
func shadowElement(t *testing.T, s *serializer, n *Node, depth int, accepted *int) {
	t.Helper()
	if s.plainText && n.extPtr == nil && depth > 0 && len(s.opts.SuppressIndentation) == 0 {
		p, g := cloneSerializer(s), cloneSerializer(s)
		var og elemOpen
		if qname, indent, ok := p.startTagPlain(n, depth); ok {
			*accepted++
			g.startTag(n, depth, &og)
			og.may = false // (startTagPlain returns it as part of indent)
			if !bytes.Equal(p.out, g.out) {
				t.Errorf("<%s> at depth %d: plain %q, general %q", n.Local(), depth, p.out, g.out)
			}
			// The plain path's two values are the general record's, whose
			// other fields the general path leaves zero for such an element.
			if op := (elemOpen{qname: qname, indent: indent}); !reflect.DeepEqual(op, og) {
				t.Errorf("<%s> at depth %d: plain open %+v, general %+v", n.Local(), depth, op, og)
			}
			if !maps.Equal(p.declared, g.declared) || !maps.Equal(p.prefixes, g.prefixes) ||
				p.defOK != g.defOK || p.defURI != g.defURI {
				t.Errorf("<%s> at depth %d: the plain path changed the namespace state", n.Local(), depth)
			}
		} else if qname != "" || indent || !bytes.Equal(p.out, s.out) {
			t.Errorf("<%s> at depth %d: declined but left a trace", n.Local(), depth)
		}
	}
	var o elemOpen
	s.startTag(n, depth, &o)
	if len(n.Children) == 0 {
		s.flushTagEmpty()
		s.undeclare(o.saves)
		return
	}
	s.flushTagOpen()
	may := o.may
	for _, c := range n.Children {
		s.child = childPos{parentMayIndent: may, prevInline: false}
		if c.Kind == KindElement {
			shadowElement(t, s, c, depth+1, accepted)
		} else {
			s.node(c, depth+1)
		}
	}
	s.closeTag(&o, depth)
}

// TestStartTagPlainMatchesGeneral checks that startTagPlain writes what
// startTag writes for every element it accepts, and declines cleanly.
func TestStartTagPlainMatchesGeneral(t *testing.T) {
	docs := []string{
		`<a><b x="1" y="&lt;&amp;&quot;"/><c>t<d/>u</c><e/></a>`,
		`<a xmlns="urn:d"><b x="1"/><c xmlns=""><d/><e xmlns="urn:d"><f/></e></c></a>`,
		`<p:a xmlns:p="urn:p" xmlns:q="urn:q"><p:b p:x="1" q:y="2"/><q:c><p:d/><q:e xmlns:p="urn:other"><p:f/></q:e></q:c></p:a>`,
		`<a xmlns="urn:d" xmlns:p="urn:d"><p:b/><c><p:d/><e/></c></a>`,
		`<a><b xml:space="preserve"> <c/> </b><d xml:lang="en"><e/></d></a>`,
		"<a>\n  <b>\n    <c>x</c>\n  </b>\n  <d>  </d>\n</a>",
		`<a><b><c><d><e><f/></e></d></c></b></a>`,
	}
	var accepted, declined int
	for _, src := range docs {
		doc, err := Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, indent := range []bool{false, true} {
			var sb strings.Builder
			s := newSerializer(&sb, SerializeOptions{Method: "xml", Indent: indent, OmitXMLDeclaration: true})
			before := accepted
			shadowElement(t, s, doc.Children[0], 0, &accepted)
			s.flush()
			want := Serialize(doc, SerializeOptions{Method: "xml", Indent: indent, OmitXMLDeclaration: true})
			if sb.String() != want {
				t.Errorf("shadow walk %q differs from Serialize %q", sb.String(), want)
			}
			if accepted == before {
				declined++
			}
		}
	}
	if accepted == 0 {
		t.Fatal("the plain path accepted no element")
	}
	if declined == len(docs)*2 {
		t.Fatal("the plain path never took part")
	}
}
