package xslt

import (
	"fmt"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// The parts of an error message that help to find the slip: the declared name that is
// nearest to the one written. Only called once there is an error.

// nearVar looks among the global variables and the local ones of o's declaration.
func (c *compiler) nearVar(o openName, ss *Stylesheet) string {
	top := topDecl(o.el)
	return xpath.DidYouMean(o.name.Local, func(yield func(string) bool) {
		for _, g := range ss.globals {
			if g.name.Space == o.uri && !yield(g.name.Local) {
				return
			}
		}
		for _, v := range c.memo.all {
			if v.top == top && v.uri == o.uri && !yield(v.local) {
				return
			}
		}
	})
}

// nearFunc looks among the stylesheet functions of o's namespace, for the same name with
// another number of parameters first.
func nearFunc(o openName, ss *Stylesheet) string {
	params := -1
	for _, fd := range ss.functions {
		if fd.name.Space == o.uri && fd.name.Local == o.name.Local && (params < 0 || len(fd.params) < params) {
			params = len(fd.params)
		}
	}
	if params >= 0 {
		return fmt.Sprintf(" (there is one with %d)", params)
	}
	return xpath.DidYouMean(o.name.Local, func(yield func(string) bool) {
		for _, fd := range ss.functions {
			if fd.name.Space == o.uri && !yield(fd.name.Local) {
				return
			}
		}
	})
}

// noStylesheet says why a module with the document element root is no stylesheet.
func noStylesheet(root *xmltree.Node) string {
	switch root.Local() {
	case "stylesheet", "transform", "package":
		return fmt.Sprintf("<%s> is in the namespace %q; that of XSLT is %q", tagName(root), root.Space(), NS)
	}
	return fmt.Sprintf("this is no stylesheet: its document element is <%s>, not xsl:stylesheet, and has no xsl:version attribute (needed by a simplified stylesheet)", tagName(root))
}

// nearTemplate looks among the named templates.
func nearTemplate(ss *Stylesheet, name string) string {
	return xpath.DidYouMean(name, func(yield func(string) bool) {
		for _, t := range ss.templates {
			if t.name != "" && !yield(t.name) {
				return
			}
		}
	})
}

// funcLabel is the name of fd as its declaration has it.
func funcLabel(fd *FuncDef) string {
	if fd.name.Prefix != "" {
		return fd.name.Prefix + ":" + fd.name.Local
	}
	if n, ok := fd.el.AttrLocal("name"); ok {
		return xmltree.TrimSpace(n)
	}
	return fd.name.Local
}

func modeLabel(mode string) string {
	if mode = showName(mode); mode != "" {
		return "the mode " + mode
	}
	return "the unnamed mode"
}
