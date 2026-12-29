package xmltree

import "testing"

// The html method below version 5 writes elements of the XHTML namespace as XML
// (Serialization 3.1 §7.1); a head among them has the meta element of §7.4.13
// whether it has children or not.
func TestContentTypeInXMLHead(t *testing.T) {
	const meta = `<meta http-equiv="Content-Type" content="text/html; charset=UTF-8"/>`
	opts := SerializeOptions{Method: "html", HTMLVersion: "4.01", IncludeContentType: true}
	for src, want := range map[string]string{
		"<head xmlns='" + xhtmlNS + "'/>":               `<head xmlns="` + xhtmlNS + `">` + meta + `</head>`,
		"<head xmlns='" + xhtmlNS + "'><title/></head>": `<head xmlns="` + xhtmlNS + `">` + meta + `<title/></head>`,
	} {
		if got := ser(t, src, opts); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

// The element belongs to the namespace of the head, so it needs its prefix where
// prefixes are kept.
func TestContentTypeUnderPrefix(t *testing.T) {
	const at = ` http-equiv="Content-Type" content="text/html; charset=UTF-8"`
	const src = "<h:html xmlns:h='" + xhtmlNS + "'><h:head><h:meta http-equiv='content-type' content='x'/><h:title/></h:head></h:html>"
	for _, c := range []struct{ method, version, want string }{
		{"xhtml", "4.01", `<h:html xmlns:h="` + xhtmlNS + `"><h:head><h:meta` + at + ` /><h:title></h:title></h:head></h:html>`},
		{"html", "4.01", `<h:html xmlns:h="` + xhtmlNS + `"><h:head><h:meta` + at + `/><h:title/></h:head></h:html>`},
		{"xhtml", "5", `<!DOCTYPE html><html xmlns="` + xhtmlNS + `"><head><meta` + at + ` /><title></title></head></html>`},
	} {
		if got := ser(t, src, SerializeOptions{Method: c.method, HTMLVersion: c.version, IncludeContentType: true}); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.method, c.version, got, c.want)
		}
	}
}
