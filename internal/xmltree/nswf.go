package xmltree

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// What makes a document namespace-well-formed (Namespaces in XML 1.0, 3rd
// edition, and 1.1), and the one constraint of XML 1.0 on names the tokenizer,
// lax like encoding/xml, leaves to its reader. The XDM has no value for a
// document that breaks them (XDM 3.1 §5.1: names are expanded QNames), so both
// readers refuse it:
//
//   - every prefix is declared (§5, NSC: Prefix Declared), "a:", ":a" and "a:-b"
//     are no names (§4), and a processing instruction's target has no colon (§7);
//   - no tag has two attributes of one name (XML 1.0 §3.1, WFC: Unique Att
//     Spec), nor two whose prefixes stand for one namespace (NSC: Attributes
//     Unique, §6.3);
//   - the prefixes xml and xmlns and their namespaces keep to themselves (§3,
//     NSC: Reserved Prefixes and Namespace Names).
//
// Names are resolved once per name and namespace scope (nameTable), which is
// where an undeclared prefix is found, and two prefixes for one namespace; a
// name written twice is found by the number of the tag it was seen in last.
// Other tags pay next to nothing.
//
// Two cases are not reported (rmt-ns10-012, -043, -044 of the W3C XML suite):
// two attributes that share a namespace only once a declaration in the DTD has
// normalized the value of an xmlns attribute as an NMTOKEN, and a colon in the
// name of an entity or a notation.

const xmlnsNS = "http://www.w3.org/2000/xmlns/"

// checkColon refuses a name whose colon has nothing before or behind it: the
// tokenizer passes it on as a name without a prefix. (It refuses two colons.)
func (n *nameTable) checkColon(k *knownName) {
	if l := k.name.Local; strings.HasPrefix(l, ":") || strings.HasSuffix(l, ":") {
		n.bad = "the name " + k.raw + " is no qualified name"
	}
}

// noteDecl remembers that prefix was declared as uri, somewhere in the document.
func (n *nameTable) noteDecl(prefix, uri string) {
	if prefix == "" || n.uriMany {
		return // (an attribute without a prefix is in no namespace)
	}
	for i := range n.uris[:n.nURIs] {
		if d := &n.uris[i]; d.uri == uri {
			if d.prefix != prefix {
				d.twice, n.uriTwice = true, true
			}
			return
		}
	}
	if n.nURIs == len(n.uris) {
		n.uriMany, n.uriTwice = true, true
		return
	}
	if n.intern != nil {
		prefix, uri = strings.Clone(prefix), strings.Clone(uri)
	}
	n.uris[n.nURIs] = declaredURI{uri: uri, prefix: prefix}
	n.nURIs++
}

// mayHaveTwo is false if no scope of the document so far had two prefixes for
// uri. It is asked if uriTwice says that there was one for any.
func (n *nameTable) mayHaveTwo(uri string) bool {
	if n.uriMany {
		return true
	}
	for i := range n.uris[:n.nURIs] {
		if d := &n.uris[i]; d.uri == uri {
			return d.twice
		}
	}
	return false
}

// boundTwice reports whether another prefix stands for the namespace of prefix.
func boundTwice(frame map[string]string, prefix string) bool {
	uri := frame[prefix]
	for p, u := range frame {
		if u == uri && p != prefix && p != "" {
			return true
		}
	}
	return false
}

// checkTwin refuses k as the name of an attribute of the element numbered el
// if another one of it has the same name, written with another prefix.
func (n *nameTable) checkTwin(k *knownName, el int32) {
	name := xml.Name{Space: k.attr.Space, Local: k.attr.Local}
	if n.twins == nil {
		n.twins = map[xml.Name]int32{}
	}
	if n.twins[name] == el {
		n.bad = fmt.Sprintf("two attributes of one tag have the name {%s}%s", name.Space, name.Local)
	}
	n.twins[name] = el
}

// checkTwice notes whether k, the name of the start tag's next attribute, is
// that of one of the n before it (t.tagAttrs). It is asked from the third one
// on, and of the second if it is the first one's.
func (t *tokenizer) checkTwice(k *knownName, n int) {
	if n <= 2 {
		if t.tags++; t.tags == 0 { // (the numbers start again)
			for _, b := range t.names.slots {
				if b != nil {
					b.seen = 0
				}
			}
			t.tags = 1
		}
		for _, b := range t.tagAttrs[:n] {
			b.seen = t.tags
		}
	}
	if k.seen == t.tags && t.twice == nil {
		t.twice, t.attrNS = k, true
	}
	k.seen = t.tags
}

func twiceMsg(name string) string { return "attribute " + name + " appears twice in one tag" }

// checkDecl returns what is wrong with the declaration of prefix as uri behind
// decls, the ones before it in its tag ("" for nothing). xml10 says that a
// prefix cannot be undeclared.
func checkDecl(decls []*Node, prefix, uri string, xml10 bool) string {
	switch {
	case prefix == "xmlns":
		return "the prefix xmlns must not be declared"
	case prefix != "" && !startsName(prefix):
		return "the name " + declName(prefix) + " is no qualified name"
	case (prefix == "xml") != (uri == xmlNS):
		if prefix == "xml" {
			return "the prefix xml must not be bound to another namespace"
		}
		return declName(prefix) + " must not be bound to the namespace of the prefix xml"
	case uri == xmlnsNS:
		return declName(prefix) + " must not be bound to the namespace of the prefix xmlns"
	case xml10 && prefix != "" && uri == "":
		return fmt.Sprintf("namespace constraint No Prefix Undeclaring: xmlns:%s may not be empty in an XML 1.0 document", prefix)
	}
	for _, d := range decls {
		if d.Local() == prefix {
			return twiceMsg(declName(prefix))
		}
	}
	return ""
}

// declName is the name of the attribute that declares prefix.
func declName(prefix string) string {
	if prefix == "" {
		return "xmlns"
	}
	return "xmlns:" + prefix
}

// checkTarget returns what is wrong with a processing instruction's target.
func checkTarget(target string) string {
	if strings.IndexByte(target, ':') >= 0 {
		return "the processing instruction target " + target + " contains a colon"
	}
	return ""
}
