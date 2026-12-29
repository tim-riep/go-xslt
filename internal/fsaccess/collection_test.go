package fsaccess

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollection(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"b.xml", "a.xml", "c.svg", "d.txt", "s/e.xml", "s/t/f.xml"} {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g := New(dir)
	for _, c := range []struct{ query, want string }{
		{"", "a.xml b.xml"},
		{"select=*", "a.xml b.xml c.svg d.txt"},
		{"select=*.(xml|svg)", "a.xml b.xml c.svg"},
		{"select=(a|c).(xml|svg)", "a.xml c.svg"},
		{"select=(a", ""},
		{"recurse=yes", "a.xml b.xml s/e.xml s/t/f.xml"},
		{"select=[ef].xml&recurse=yes", "s/e.xml s/t/f.xml"},
		{"recurse=no;select=%61.xml;other=1;metadata=no", "a.xml"},
		{"select=[", "error"},
		{"match=.*", "error"},
		{"metadata=yes", "error"},
		{"select=" + strings.Repeat("(a|b)", 40), "error"},
	} {
		got := ""
		col, err := g.Collection(dir, c.query)
		if err != nil {
			got = "error"
			if !errors.Is(err, ErrCollectionQuery) {
				t.Errorf("%s: %v", c.query, err)
			}
		} else {
			for _, f := range col.Files {
				r, _ := filepath.Rel(dir, f)
				got += " " + filepath.ToSlash(r)
			}
		}
		if strings.TrimSpace(got) != c.want {
			t.Errorf("%s: %q, want %q", c.query, got, c.want)
		}
	}
	for q, want := range map[string]bool{"": false, "on-error=fail": false, "on-error=ignore": true, "on-error=warning": true} {
		if col, err := g.Collection(dir, q); err != nil || col.SkipBad != want {
			t.Errorf("%s: %+v, %v", q, col, err)
		}
	}
	// Nothing outside the allowed directories is listed.
	if _, err := g.Collection(filepath.Dir(dir), "recurse=yes"); !errors.Is(err, ErrOutsideRoots) || Reason(err) != ErrOutsideRoots {
		t.Errorf("outside: %v", err)
	}
	if _, err := g.Collection(filepath.Join(dir, "none"), ""); err == nil || Reason(err) != errNoFile {
		t.Errorf("missing: %v", err)
	}
	if e := errors.New("x"); Reason(e) != e || Reason(&os.PathError{Op: "read", Path: "p", Err: e}) != e {
		t.Error("the reason of another error")
	}
}
