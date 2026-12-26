package xmltree

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
)

// The octets must be the same however the text is cut into writes, and decode
// to the text.
func TestOutputWriterOctets(t *testing.T) {
	texts := []string{"", "plain", "éüß", "a€–b", "\ufeffx😀y日"}
	for _, name := range []string{"", "utf-8", "UTF-16", "utf-16le", "UTF-16BE", "ISO-8859-1", "us-ascii", "windows-1252", "Shift_JIS", "x-none"} {
		for _, text := range texts {
			var whole bytes.Buffer
			w := NewOutputWriter(&whole, name, true)
			_, err := io.WriteString(w, text)
			if e2 := w.Close(); err == nil {
				err = e2
			}
			enc, _ := lookupOutEncoding(name)
			fits := true
			for _, r := range text {
				fits = fits && enc.fits(r)
			}
			if fits != (err == nil) || (err == nil) != (CheckOutputEncoding(text, name) == nil) {
				t.Errorf("%s %q: %v, fits %v", name, text, err, fits)
			}
			if err != nil {
				if !strings.Contains(err.Error(), "SERE0008") {
					t.Errorf("%s: %v", name, err)
				}
				continue
			}
			for size := 1; size <= 5; size++ {
				var parts bytes.Buffer
				w := NewOutputWriter(&parts, name, true)
				for i := 0; i < len(text); i += size {
					if _, err := io.WriteString(w, text[i:min(i+size, len(text))]); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.Close(); err != nil || !bytes.Equal(parts.Bytes(), whole.Bytes()) {
					t.Errorf("%s %q in pieces of %d: % x, want % x (%v)", name, text, size, parts.Bytes(), whole.Bytes(), err)
				}
			}
			got := whole.String()
			switch strings.ToUpper(name) {
			case "UTF-16":
				got, _ = unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().String(got)
				got = strings.TrimPrefix(got, "\ufeff")
			case "ISO-8859-1":
				got, _ = charmap.ISO8859_1.NewDecoder().String(got)
			case "", "UTF-8", "US-ASCII", "X-NONE":
				got = strings.TrimPrefix(got, "\ufeff")
			default:
				continue
			}
			if want := strings.TrimPrefix(text, "\ufeff"); got != want {
				t.Errorf("%s: %q, want %q", name, got, want)
			}
		}
	}
}

// The escapers against their definition: every character, alone and between
// others, and the pairs that are read together.
func TestEscapersMatchDefinition(t *testing.T) {
	xml := map[rune]string{'&': "&amp;", '<': "&lt;", '>': "&gt;", '\r': "&#13;", 0x7F: "&#127;", 0x2028: "&#8232;"}
	html := map[rune]string{'&': "&amp;", '>': "&gt;"}
	for r := rune(0x80); r <= 0x9F; r++ {
		xml[r] = "&#" + strconv.Itoa(int(r)) + ";"
		html[r] = xml[r]
	}
	with := func(m map[rune]string, more ...string) map[rune]string {
		out := map[rune]string{}
		for r, s := range m {
			out[r] = s
		}
		for _, p := range more {
			r, n := utf8.DecodeRuneInString(p)
			out[r] = p[n:]
		}
		return out
	}
	for _, e := range []struct {
		name string
		f    func(string) string
		refs map[rune]string
	}{
		{"text xml", escapeTextXML, xml},
		{"attribute xml", escapeAttrXML, with(xml, "\"&#34;", "\t&#9;", "\n&#10;")},
		{"text html", escapeTextHTML, with(html, "<&lt;", "\u00a0&nbsp;")},
		{"attribute html", escapeAttrHTML, with(html, "\"&#34;")},
	} {
		check := func(v string) {
			want := ""
			for i, r := range v {
				if ref, ok := e.refs[r]; ok && !(e.name == "attribute html" && strings.HasPrefix(v[i:], "&{")) {
					want += ref
				} else {
					want += string(r)
				}
			}
			if got := e.f(v); got != want {
				t.Fatalf("%s: %q gives %q, want %q", e.name, v, got, want)
			}
		}
		for r := rune(1); r < 0x3000; r++ {
			for _, f := range [][2]string{{"", ""}, {"a", "b"}, {"\u00e9", "\u2027"}, {"&", "{"}, {string(r), "\u00c2"}} {
				check(f[0] + string(r) + f[1])
			}
		}
		// A string cut within a character is written as it is.
		for _, v := range []string{"a\xc2", "a\xe2\x80", "\xc2<"} {
			if got := e.f(v); !strings.HasPrefix(got, strings.TrimSuffix(v, "<")) {
				t.Errorf("%s: %q gives %q", e.name, v, got)
			}
		}
	}
}
