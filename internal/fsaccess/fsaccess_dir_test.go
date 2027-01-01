package fsaccess

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Open and ReadDir ask the same question as ReadFile.
func TestGuardOpenAndReadDir(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	for _, d := range []string{root, outside} {
		if err := os.WriteFile(filepath.Join(d, "a.xml"), []byte("<a/>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g := New("", " ", root) // empty entries allow nothing
	if len(g.roots.resolved()) != 1 {
		t.Fatalf("roots %q", g.roots.resolved())
	}
	if _, err := g.Open(filepath.Join(outside, "a.xml")); !errors.Is(err, ErrOutsideRoots) {
		t.Errorf("Open outside: %v", err)
	}
	if _, err := g.ReadDir(outside); !errors.Is(err, ErrOutsideRoots) {
		t.Errorf("ReadDir outside: %v", err)
	}
	f, err := g.Open(filepath.Join(root, "a.xml"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if b, _ := io.ReadAll(f); string(b) != "<a/>" {
		t.Errorf("Open inside: %q", b)
	}
	if es, err := g.ReadDir(root); err != nil || len(es) != 1 || es[0].Name() != "a.xml" {
		t.Errorf("ReadDir inside: %v %v", es, err)
	}
}

// Without a working directory a relative path names nothing: it is refused,
// and a relative root allows nothing.
func TestGuardWithoutWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a working directory cannot be removed")
	}
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o700); err != nil {
		t.Fatal(err)
	}
	all := New("/")
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Skip("the working directory cannot be removed:", err)
	}
	if _, err := filepath.Abs("a.xml"); err == nil {
		t.Skip("the system still names the removed directory")
	}
	if err := all.Check("a.xml"); !errors.Is(err, ErrOutsideRoots) {
		t.Errorf("Check: %v", err)
	}
	if g := New("."); len(g.roots.resolved()) != 0 {
		t.Errorf("roots %q", g.roots.resolved())
	}
}
