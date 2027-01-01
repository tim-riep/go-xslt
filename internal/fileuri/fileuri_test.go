package fileuri

import (
	"path/filepath"
	"testing"
)

func TestFromPath(t *testing.T) {
	for _, c := range []struct {
		win        bool
		in, expect string
	}{
		{false, "/home/x/d", "file:///home/x/d"},
		{false, "/home/x/d/", "file:///home/x/d/"},
		{true, `C:\Users\x\d`, "file:///C:/Users/x/d"},
		{true, "C:/Users/x/", "file:///C:/Users/x/"},
		{true, `\\srv\share\d`, "file://srv/share/d"},
		{true, "/already/rooted", "file:///already/rooted"},
	} {
		if got := fromPath(c.in, c.win); got != c.expect {
			t.Errorf("fromPath(%q, win=%v) = %q, want %q", c.in, c.win, got, c.expect)
		}
	}
}

func TestToPath(t *testing.T) {
	for _, c := range []struct {
		win        bool
		in, expect string
	}{
		{false, "file:///home/x/d.xml", "/home/x/d.xml"},
		{false, "file:///home/x/a%20b.xml", "/home/x/a b.xml"},
		{true, "file:///C:/Users/x/d.xml", `C:\Users\x\d.xml`},
		{true, "file://C:/Users/x/d.xml", `C:\Users\x\d.xml`}, // the old, malformed form
		{true, "file://srv/share/d.xml", `\\srv\share\d.xml`},
		{true, "file://localhost/C:/d.xml", `C:\d.xml`},
	} {
		got, ok := toPath(c.in, c.win)
		if !ok || got != c.expect {
			t.Errorf("toPath(%q, win=%v) = %q,%v, want %q", c.in, c.win, got, ok, c.expect)
		}
	}
	if _, ok := toPath("http://x/y", false); ok {
		t.Error("an http URI is not a file path")
	}
}

func TestStripFile(t *testing.T) {
	for _, c := range []struct {
		win        bool
		in, expect string
	}{
		{false, "file:///home/x/d.xml", "/home/x/d.xml"},
		{false, "/plain/path", "/plain/path"},
		{false, "file:///a%20b", "/a%20b"}, // not decoded: the string came from a path
		{true, "file:///C:/Users/x/d.xml", `C:\Users\x\d.xml`},
		{true, "file://C:/Users/x/d.xml", `C:\Users\x\d.xml`},
		{true, "file://srv/share/d.xml", `\\srv\share\d.xml`},
		{true, `C:\already\a\path`, `C:\already\a\path`},
	} {
		if got := stripFile(c.in, c.win); got != c.expect {
			t.Errorf("stripFile(%q, win=%v) = %q, want %q", c.in, c.win, got, c.expect)
		}
	}
}

func TestRemote(t *testing.T) {
	for _, c := range []struct{ dir, ref, expect string }{
		{"/x", "http://h/a.xsl", "http://h/a.xsl"},
		{"http://h/a", "b.xsl", "http://h/a/b.xsl"},
		{"http://h/a", "../b.xsl", "http://h/b.xsl"},
		{"http://h/a", "../../../b.xsl", "http://h/b.xsl"},
		{"http://h/a", "/b.xsl", "http://h/b.xsl"},
		{"http://h/a", "//k/b.xsl", "http://k/b.xsl"},
		{"https://h", "b.xsl?x=/y/", "https://h/b.xsl?x=/y/"},
		{"http://h/a", "a b.xsl", "http://h/a/a%20b.xsl"},
		{"http://h/a", "a%20b.xsl", "http://h/a/a%20b.xsl"},
	} {
		if got := Join(c.dir, c.ref); got != c.expect {
			t.Errorf("Join(%q, %q) = %q, want %q", c.dir, c.ref, got, c.expect)
		}
	}
	if got := Join("http://h/a", "file:///etc/x"); IsRemote(got) {
		t.Errorf("a file URI became %q", got)
	}
	for in, expect := range map[string]string{
		"http://h/a/b.xsl": "http://h/a", "http://h/b.xsl": "http://h", "http://h": "http://h",
		"http://h/": "http://h", "http://h/a/b?c=/d/e": "http://h/a", "https://h/a/#/x": "https://h/a", "/x/y": "/x",
	} {
		if got := Dir(in); got != expect && in != "/x/y" {
			t.Errorf("Dir(%q) = %q, want %q", in, got, expect)
		}
	}
	if got := Clean("http://h//a/../b"); got != "http://h//a/../b" {
		t.Error(got)
	}
	if got, err := Abs("http://h/a"); got != "http://h/a" || err != nil {
		t.Error(got, err)
	}
}

// A file URI without a drive is absolute all the same: on Windows it is on the
// drive of the document, never below its directory.
func TestOnDriveOf(t *testing.T) {
	for _, c := range []struct{ p, volume, expect string }{
		{`\etc\passwd`, `C:`, `C:\etc\passwd`},
		{`\etc\passwd`, `\\srv\share`, `\\srv\share\etc\passwd`},
		{`a\b`, `C:`, ""},
		{"", `C:`, ""},
	} {
		if got, ok := onDriveOf(c.p, c.volume); got != c.expect || ok != (c.expect != "") {
			t.Errorf("onDriveOf(%q, %q) = %q, %v, want %q", c.p, c.volume, got, ok, c.expect)
		}
	}
	if got := Join("/x/y", "file:///etc/z"); filepath.ToSlash(got)[len(filepath.VolumeName(got)):] != "/etc/z" {
		t.Errorf("a file URI became %q", got)
	}
}
