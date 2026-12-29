// Package fsaccess decides which local files a run may read.
//
// A stylesheet, an XPath expression, a schema and a source document can all
// name files: xsl:import, document(), fn:unparsed-text, xs:import, a DOCTYPE's
// external subset. When those inputs are not trusted, an unrestricted reader
// would let them read anything the process can (keys, configuration, other
// users' data) and copy it into the output. A Guard confines every such read
// to a set of root directories.
//
// A nil *Guard allows everything. That is the behaviour of the internal
// packages when no guard is handed in (the conformance harnesses, the
// package tests); the public engine always hands one in, restricted to
// BaseDir unless the caller says otherwise.
package fsaccess

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unsafe"
)

// ErrOutsideRoots reports a read the guard refuses.
var ErrOutsideRoots = errors.New("file access outside the allowed directories")

// Guard confines file reads to its root directories.
type Guard struct {
	roots []string // absolute, cleaned, symlinks resolved
	all   bool     // every file: what a nil Guard says
	log   *Log     // told of every read, when set
}

// Log is what was read through a Guard made by Logged.
type Log struct {
	mu    sync.Mutex
	done  bool
	Other bool // a directory was listed, or a file read as a stream
	// File is called with the name of every file before it is read, whether it is
	// there or not; Read with what it holds.
	File func(path string)
	Read func(content []byte)
}

// Logged returns a Guard that allows what g does and notes in l what is read.
func (g *Guard) Logged(l *Log) *Guard {
	if g == nil {
		return &Guard{all: true, log: l}
	}
	return &Guard{roots: g.roots, all: g.all, log: l}
}

// Close ends the notes: what is read later is not in them.
func (l *Log) Close() {
	l.mu.Lock()
	l.done = true
	l.mu.Unlock()
}

func (l *Log) readFile(path string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done {
		return os.ReadFile(path)
	}
	l.File(path)
	b, err := os.ReadFile(path)
	l.Read(b)
	return b, err
}

func (l *Log) other() {
	l.mu.Lock()
	l.Other = l.Other || !l.done
	l.mu.Unlock()
}

// Same reports whether g and h allow the same files.
func (g *Guard) Same(h *Guard) bool {
	if g == nil || h == nil {
		return (g == nil || g.all) && (h == nil || h.all)
	}
	return g.all == h.all && slices.Equal(g.roots, h.roots)
}

// New returns a Guard that allows reads under the given directories (and
// their subdirectories). Empty entries are ignored; with no usable directory
// at all, every read is refused.
func New(dirs ...string) *Guard {
	g := &Guard{}
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		abs, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		if real, err := filepath.EvalSymlinks(abs); err == nil {
			abs = real
		}
		g.roots = append(g.roots, filepath.Clean(abs))
	}
	return g
}

// Check reports whether path may be read: nil when it may, an error wrapping
// ErrOutsideRoots when it may not. The path's symlinks are resolved first, so a
// link inside a root that points outside it is refused. A path that does not
// exist is judged by its nearest existing ancestor, so the caller gets its
// ordinary "not found" rather than a refusal for a missing file inside a root.
func (g *Guard) Check(path string) error {
	if g == nil || g.all {
		return nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrOutsideRoots, path)
	}
	real := resolveExisting(filepath.Clean(abs))
	for _, r := range g.roots {
		if within(real, r) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrOutsideRoots, path)
}

// Allowed is Check as a boolean.
func (g *Guard) Allowed(path string) bool { return g.Check(path) == nil }

// ReadFile is os.ReadFile behind Check.
func (g *Guard) ReadFile(path string) ([]byte, error) {
	if err := g.Check(path); err != nil {
		return nil, err
	}
	if g != nil && g.log != nil {
		return g.log.readFile(path)
	}
	return os.ReadFile(path)
}

// ReadText is ReadFile giving the text, without a copy of it.
func (g *Guard) ReadText(path string) (string, error) {
	b, err := g.ReadFile(path)
	return unsafe.String(unsafe.SliceData(b), len(b)), err // (nobody else has b)
}

// Open is os.Open behind Check.
func (g *Guard) Open(path string) (io.ReadCloser, error) {
	if err := g.Check(path); err != nil {
		return nil, err
	}
	if g != nil && g.log != nil {
		g.log.other()
	}
	return os.Open(path)
}

// ReadDir is os.ReadDir behind Check.
func (g *Guard) ReadDir(path string) ([]fs.DirEntry, error) {
	if err := g.Check(path); err != nil {
		return nil, err
	}
	if g != nil && g.log != nil {
		g.log.other()
	}
	return os.ReadDir(path)
}

// resolveExisting resolves the symlinks of the longest existing prefix of p and
// appends the rest unchanged.
func resolveExisting(p string) string {
	rest := ""
	cur := p
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			if rest == "" {
				return real
			}
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		if rest == "" {
			rest = filepath.Base(cur)
		} else {
			rest = filepath.Join(filepath.Base(cur), rest)
		}
		cur = parent
	}
}

func within(p, root string) bool {
	if p == root {
		return true
	}
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
