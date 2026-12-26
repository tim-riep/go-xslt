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
