package xmltree

import (
	"bytes"
	"strings"
	"testing"
)

const xhtmlNS = "http://www.w3.org/1999/xhtml"

func ser(t *testing.T, src string, opts SerializeOptions) string {
	t.Helper()
	doc, err := Parse(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	opts.OmitXMLDeclaration = true
	out := Serialize(doc, opts)
	// The incremental serializer writes the same.
	var b bytes.Buffer
	if err := WriteTo(&b, doc, opts); err != nil || b.String() != out {
		t.Errorf("%s: WriteTo gives %q %v, Serialize %q", src, b.String(), err, out)
	}
	return out
}

// Serialization 3.1 §7.1.1.4 and §7.2: a boolean attribute whose value is its
// name is written as the name alone, on the elements that have it.
func TestHTMLBooleanAttributes(t *testing.T) {
	for attr, elems := range map[string]string{
		"hidden": "p div", "itemscope": "p",
		"autoplay": "audio video", "controls": "audio video", "loop": "audio video", "muted": "audio video",
		"autofocus": "button input select textarea", "formnovalidate": "button input", "async": "script",
		"novalidate": "form", "reversed": "ol", "default": "track", "scoped": "style", "sortable": "table",
		"typemustmatch": "object", "allowfullscreen": "iframe", "seamless": "iframe",
		"checked": "input", "selected": "option", "disabled": "button",
	} {
		for _, el := range strings.Fields(elems) {
			got := ser(t, "<"+el+" "+attr+"='"+strings.ToUpper(attr)+"' title='"+attr+"'/>", SerializeOptions{Method: "html"})
			if !strings.HasPrefix(got, "<"+el+" "+attr+` title="`+attr+`">`) {
				t.Errorf("%s on %s: %s", attr, el, got)
			}
		}
		if attr == "hidden" || attr == "itemscope" || attr == "checked" || attr == "selected" || attr == "disabled" {
			continue // on every element
		}
		if got := ser(t, "<p "+attr+"='"+attr+"'/>", SerializeOptions{Method: "html"}); got != "<p "+attr+`="`+attr+`"></p>` {
			t.Errorf("%s on p: %s", attr, got)
		}
	}
	if got := ser(t, "<input checked='yes'/>", SerializeOptions{Method: "html"}); got != `<input checked="yes">` {
		t.Errorf("another value: %s", got)
	}
}

// Serialization 3.1 §7.2 and appendix D (background beyond body, lowsrc and dynsrc
// are ours): the attributes whose value is a URI are
// escaped, by the html and the xhtml method, unless escape-uri-attributes is no.
func TestHTMLURIAttributes(t *testing.T) {
	for attr, elems := range map[string]string{
		"href": "a area link base", "src": "script input frame iframe img video audio embed source track", "cite": "blockquote del ins q",
		"action": "form", "background": "body td", "lowsrc": "img", "dynsrc": "img", "archive": "object", "for": "script", "icon": "command",
		"datasrc": "button div input object select span table textarea", "longdesc": "frame iframe img", "usemap": "img input object",
		"codebase": "object applet", "classid": "object", "data": "object", "profile": "head", "formaction": "button input",
		"poster": "video", "name": "a", "manifest": "html",
	} {
		for _, el := range strings.Fields(elems) {
			src := "<" + el + " " + attr + "='é &amp;~' title='é'/>"
			got := ser(t, src, SerializeOptions{Method: "html"})
			if want := "<" + el + " " + attr + `="%C3%A9 &amp;~" title="é">`; !strings.HasPrefix(got, want) {
				t.Errorf("html: %s, want %s", got, want)
			}
			if got := ser(t, src, SerializeOptions{Method: "html", NoEscapeURIAttributes: true}); !strings.Contains(got, attr+`="é &amp;~"`) {
				t.Errorf("escape-uri-attributes=no: %s", got)
			}
			if got := ser(t, strings.Replace(src, " ", " xmlns='"+xhtmlNS+"' ", 1), SerializeOptions{Method: "xhtml"}); !strings.Contains(got, attr+`="%C3%A9 &amp;~" title="é"`) {
				t.Errorf("xhtml: %s", got)
			}
		}
		if got := ser(t, "<p "+attr+"='é'/>", SerializeOptions{Method: "html"}); got != "<p "+attr+`="é"></p>` {
			t.Errorf("%s on p: %s", attr, got)
		}
	}
}
