package project

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tim-riep/go-xslt/engine"
)

// The tests keep a registry and a library of their own, not the user's.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "go-xslt-project")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, v := range []string{"HOME", "USERPROFILE", "AppData"} {
		os.Setenv(v, home)
	}
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

func dirs(refs []Ref) []string {
	var out []string
	for _, r := range refs {
		out = append(out, r.Dir)
	}
	return out
}

func TestRegistry(t *testing.T) {
	saveRegistry(nil)
	at := func(s int64) time.Time { return time.Unix(s, 0) }
	a, b, c := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "gone")
	saveRegistry([]Ref{{Dir: a, Name: "a", LastOpened: at(1)}, {Dir: c, LastOpened: at(3)}, {Dir: b, Name: "b", LastOpened: at(2)}})
	if got := dirs(List()); !slices.Equal(got, []string{b, a}) {
		t.Errorf("List = %v, want the newest first and none that is gone", got)
	}
	if got := dirs(loadRegistry()); !slices.Equal(got, []string{b, a}) {
		t.Errorf("the registry still holds a project that is gone: %v", got)
	}
	// Opening moves a project to the front, forgetting leaves the files alone.
	mustWrite(t, a, "x.xml", "<x/>")
	if _, err := Open(a); err != nil {
		t.Fatal(err)
	}
	if got := dirs(List()); !slices.Equal(got, []string{a, b}) {
		t.Errorf("after opening a: %v", got)
	}
	Forget(a)
	if got := dirs(List()); !slices.Equal(got, []string{b}) {
		t.Errorf("after forgetting a: %v", got)
	}
	if s, err := Read(a, "x.xml"); err != nil || s != "<x/>" {
		t.Errorf("forgetting a project touched its files: %q %v", s, err)
	}
}

// Without a place for the registry a project opens all the same.
func TestNoConfigDirectory(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the variables are Linux's")
	}
	dir := t.TempDir()
	blocked := filepath.Join(dir, "file")
	mustWrite(t, dir, "file", "")
	t.Setenv("XDG_CONFIG_HOME", blocked) // no directory can be made below a file
	if _, err := Open(dir); err != nil {
		t.Errorf("registry not writable: %v", err)
	}
	t.Setenv("HOME", "")
	if got, want := LibraryRoot(), filepath.Join(blocked, "go-xslt", "projects"); got != want {
		t.Errorf("no home: %s, want %s", got, want)
	}
	if _, err := CreateProject("p"); err == nil {
		t.Error("a project was made below a file")
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	if got := LibraryRoot(); got != "go-xslt-projects" {
		t.Errorf("no home, no configuration: %s", got)
	}
	saveRegistry([]Ref{{Dir: dir}})
	if got := List(); len(got) != 0 {
		t.Errorf("a registry without a place: %v", got)
	}
	if _, err := Open(dir); err != nil {
		t.Errorf("no registry: %v", err)
	}
}

func TestCreateProjectNames(t *testing.T) {
	for name, want := range map[string][2]string{
		"":         {"Untitled project", "Untitled project"},
		"a/../b:c": {"a/../b:c", "abc"},
		"../..":    {"../..", "project"},
	} {
		p, err := CreateProject(name)
		if err != nil {
			t.Fatal(err)
		}
		if p.Manifest.Name != want[0] || p.Dir != filepath.Join(LibraryRoot(), want[1]) {
			t.Errorf("%q: %q in %s", name, p.Manifest.Name, p.Dir)
		}
		run := p.Manifest.Runs[0]
		sheet, err1 := Read(p.Dir, run.Stylesheet)
		src, err2 := Read(p.Dir, run.Source)
		if r := engine.Transform(engine.Request{Stylesheet: sheet, Source: src}); err1 != nil || err2 != nil || len(r.Diagnostics) > 0 {
			t.Errorf("%q: the sample does not run: %v %v %v", name, err1, err2, r.Diagnostics)
		}
	}
	// A name the file system refuses is an error, not an endless search for a
	// free one.
	if _, err := CreateProject(strings.Repeat("x", 5000)); err == nil {
		t.Error("a project with a name of 5000 characters was made")
	}
}

// What a new file starts with is well-formed, and a stylesheet that runs.
func TestSkeletons(t *testing.T) {
	for ext, want := range map[string]bool{".xsl": true, ".xslt": true, ".xsd": true, ".xml": true, ".txt": false, ".bin": false} {
		s := Skeleton("new" + ext)
		if (s != "") != want {
			t.Errorf("%s: %q", ext, s)
		}
	}
	if r := engine.Transform(engine.Request{Stylesheet: Skeleton("n.xsl"), Source: Skeleton("n.xml")}); len(r.Diagnostics) > 0 || !strings.Contains(r.Output, "<root/>") {
		t.Errorf("the new stylesheet: %+v", r)
	}
	if r := engine.Validate(engine.ValidateRequest{Schemas: []string{Skeleton("n.xsd")}, Instance: Skeleton("n.xml")}); len(r.Diagnostics) > 0 && r.Diagnostics[0].Phase == "schema" {
		t.Errorf("the new schema: %+v", r)
	}
}

func TestManifestErrors(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Error("Open without a directory")
	}
	if err := Save("", Manifest{}); err == nil {
		t.Error("Save without a directory")
	}
	dir := t.TempDir()
	mustWrite(t, dir, "file", "")
	if _, err := Open(filepath.Join(dir, "file", "p")); err == nil {
		t.Error("Open below a file")
	}
	if err := Save(filepath.Join(dir, "file", "p"), Manifest{}); err == nil {
		t.Error("Save below a file")
	}
	// A broken manifest is reported, never replaced by an empty one.
	mustWrite(t, dir, ManifestName, "{")
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "parse manifest") {
		t.Errorf("a broken manifest: %v", err)
	}
	mustWrite(t, dir, ManifestName, `{"name":"n"}`)
	if p, err := Open(dir); err != nil || p.Manifest.Runs == nil || p.Manifest.Name != "n" {
		t.Errorf("a manifest without runs: %+v %v", p, err)
	}
	other := t.TempDir()
	mustMkdir(t, other, ManifestName)
	if _, err := Open(other); err == nil || !strings.Contains(err.Error(), "read manifest") {
		t.Errorf("a directory in place of the manifest: %v", err)
	}
	if err := Save(other, Manifest{}); err == nil {
		t.Error("a manifest was written over a directory")
	}
	// A broken old workspace is left alone; one without a name has the
	// directory's.
	old := t.TempDir()
	mustWrite(t, old, legacyManifestName, "{")
	if p, err := Open(old); err != nil || len(p.Manifest.Runs) != 0 {
		t.Errorf("a broken workspace: %v", err)
	}
	mustWrite(t, old, legacyManifestName, `{"main":{"source":"s.xml"}}`)
	if p, err := Open(old); err != nil || p.Manifest.Name != filepath.Base(old) || p.Manifest.Runs[0].Source != "s.xml" {
		t.Errorf("a workspace without a name: %+v %v", p, err)
	}
}

// Every operation refuses a path outside the project before it touches it.
func TestOperationsStayInside(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "in.xml", "x")
	for _, bad := range []string{"../out.xml", "/etc/passwd", `a\b`, "a\x00b", "", "."} {
		_, readErr := Read(root, bad)
		_, dupErr := Duplicate(root, bad)
		_, resErr := Resolve(root, bad)
		for op, err := range map[string]error{
			"Read": readErr, "Duplicate": dupErr, "Resolve": resErr,
			"Write": Write(root, bad, "x"), "CreateFile": CreateFile(root, bad, "x"), "CreateFolder": CreateFolder(root, bad),
			"Rename from": Rename(root, bad, "new"), "Rename to": Rename(root, "in.xml", bad), "Delete": Delete(root, bad),
		} {
			if err == nil {
				t.Errorf("%s(%q) was allowed", op, bad)
			}
			if bad != "" && bad != "." && !errors.Is(err, ErrEscapesRoot) {
				t.Errorf("%s(%q): %v", op, bad, err)
			}
		}
	}
	if full, err := Resolve(root, "in.xml"); err != nil || !strings.HasSuffix(full, "in.xml") {
		t.Errorf("Resolve: %s %v", full, err)
	}
	if _, err := Read(filepath.Join(root, "none"), "a"); err == nil {
		t.Error("a project that does not exist")
	}
}

func TestOperationsReportErrors(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "file", "x")
	mustWrite(t, root, "sub/a.xml", "a")
	_, readErr := Read(root, "none")
	_, dupErr := Duplicate(root, "none")
	_, scanNone := Scan(filepath.Join(root, "none"))
	_, scanFile := Scan(filepath.Join(root, "file"))
	for op, err := range map[string]error{
		"reading a file that is not there": readErr, "copying one": dupErr, "scanning a directory that is not there": scanNone, "scanning a file": scanFile,
		"writing below a file": Write(root, "file/x", ""), "creating below a file": CreateFile(root, "file/x", ""), "moving below a file": Rename(root, "sub", "file/x"),
		"creating a folder where a file is": CreateFolder(root, "file"), "moving what is not there": Rename(root, "none", "new"),
	} {
		if err == nil {
			t.Errorf("%s: no error", op)
		}
	}
	// In a folder, and when the first names are taken.
	for _, want := range []string{"sub/a copy.xml", "sub/a copy 2.xml", "sub/a copy 3.xml"} {
		if got, err := Duplicate(root, "sub/a.xml"); err != nil || got != want {
			t.Errorf("Duplicate = %q %v, want %q", got, err, want)
		}
	}
	if s, _ := Read(root, "sub/a copy 2.xml"); s != "a" {
		t.Errorf("the copy holds %q", s)
	}
}

// Files too large for the workbench are not listed.
func TestScanLeavesOutHugeFiles(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "small.xml", "")
	f, err := os.Create(filepath.Join(root, "huge.xml"))
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(maxScanFileSize + 1) // sparse
	f.Close()
	if err != nil {
		t.Skip(err)
	}
	tree, err := Scan(root)
	if err != nil || len(tree.Children) != 1 || tree.Children[0].Name != "small.xml" {
		t.Errorf("%+v %v", tree, err)
	}
}
