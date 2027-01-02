package fsaccess

import (
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// virtual is a file system of the host's that stands in for the one of the system. Its
// root is the path "/"; a path of it is written like any other, so what resolves
// references, compares paths and makes file URIs of them need not know.
type virtual struct{ fsys fs.FS }

// WithFileSystem returns a Guard that allows what g does, and reads it from fsys: nothing
// is read from the file system of the operating system any more. Directories and paths
// are those Place gives.
func (g *Guard) WithFileSystem(fsys fs.FS) *Guard {
	if fsys == nil {
		return g
	}
	c := Guard{all: true}
	if g != nil {
		c = *g
	}
	c.virtual = &virtual{fsys}
	if c.roots != nil {
		c.roots = &rootSet{dirs: c.roots.dirs, plain: true}
	}
	return &c
}

// Place is the path of a file (or directory) of a virtual file system: absolute, from its
// root, whatever the working directory of the process is. Placing it again changes nothing.
func Place(p string) string {
	p = filepath.ToSlash(p[len(filepath.VolumeName(p)):])
	p = filepath.FromSlash(path.Clean("/" + p))
	if abs, err := filepath.Abs(p); err == nil { // (Windows: with a drive, as file URIs have)
		return abs
	}
	return p
}

// Virtual reports whether files are read from a file system of the host's. What such a
// file held before says nothing about what it holds now: it need not have a time of
// change, and another file system may have another file of the same name.
func (g *Guard) Virtual() bool { return g != nil && g.virtual != nil }

// name is the name an fs.FS has for the path p.
func (*virtual) name(p string) string {
	p = path.Clean("/" + filepath.ToSlash(p[len(filepath.VolumeName(p)):]))
	if p == "/" {
		return "."
	}
	return strings.TrimPrefix(p, "/")
}

// The reads of a Guard, of the operating system for a nil v.

func (v *virtual) readFile(p string) ([]byte, error) {
	if v == nil {
		return os.ReadFile(p)
	}
	b, err := fs.ReadFile(v.fsys, v.name(p))
	if err != nil {
		return nil, err
	}
	// The texts made of it must not change, whatever fsys does with its bytes.
	return append(make([]byte, 0, len(b)), b...), nil
}

func (v *virtual) open(p string) (io.ReadCloser, error) {
	if v == nil {
		return os.Open(p)
	}
	return v.fsys.Open(v.name(p))
}

func (v *virtual) readDir(p string) ([]fs.DirEntry, error) {
	if v == nil {
		return os.ReadDir(p)
	}
	return fs.ReadDir(v.fsys, v.name(p))
}

func (g *Guard) system() *virtual {
	if g == nil {
		return nil
	}
	return g.virtual
}

// ReadHost reads a file the host named itself, which needs no permission.
func (g *Guard) ReadHost(path string) ([]byte, error) { return g.system().readFile(path) }

// WithTextEntities returns a Guard under which the text given to fn:parse-xml may name
// files, its DTD and entities, as a document that was read may.
func (g *Guard) WithTextEntities() *Guard {
	c := Guard{all: true}
	if g != nil {
		c = *g
	}
	c.textEntities = true
	return &c
}

// TextEntities reports whether WithTextEntities made g.
func (g *Guard) TextEntities() bool { return g != nil && g.textEntities }

// WithXInclude returns a Guard under which the documents that are read have their
// xi:include elements replaced (xmltree.Include).
func (g *Guard) WithXInclude() *Guard {
	c := Guard{all: true}
	if g != nil {
		c = *g
	}
	c.include = true
	return &c
}

// Includes reports whether WithXInclude made g.
func (g *Guard) Includes() bool { return g != nil && g.include }
