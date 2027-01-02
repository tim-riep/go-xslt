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
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/netfetch"
)

// ErrOutsideRoots reports a read the guard refuses.
var ErrOutsideRoots = errors.New("file access outside the allowed directories")

// Guard confines file reads to its root directories.
type Guard struct {
	roots *rootSet // nil: none
	all   bool     // every file: what a nil Guard says
	log   *Log     // told of every read, when set
	cat   Catalog  // says which file stands for a URI, when set

	net *netfetch.Fetcher // retrieves http and https URIs, when they may be read

	virtual      *virtual // what is read from, when it is not the system's files
	textEntities bool     // see WithTextEntities
	include      bool     // see WithXInclude
}

// rootSet are the directories of a Guard. Most runs read no file, so their symlinks are
// resolved (a system call for every part of a path) when the first one asks.
type rootSet struct {
	dirs  []string // absolute, cleaned
	plain bool     // there are no symlinks: of a virtual file system
	once  sync.Once
	real  []string // the same, symlinks resolved
}

func (r *rootSet) resolved() []string {
	if r == nil {
		return nil
	}
	r.once.Do(func() {
		r.real = make([]string, len(r.dirs))
		for i, d := range r.dirs {
			if r.plain {
				// (what fsys makes of a link is its affair)
			} else if real, err := filepath.EvalSymlinks(d); err == nil {
				d = real
			}
			r.real[i] = filepath.Clean(d)
		}
	})
	return r.real
}

// Catalog is a set of XML catalogs (internal/catalog).
type Catalog interface {
	URI(uri string) (path string, ok bool)
	External(public, system string) (path string, ok bool)
	Files() []string // what the entries lead to: it may be read
	Err() error      // what is wrong with the catalogs
}

// WithCatalog returns a Guard that allows what g does and the files c leads to.
func (g *Guard) WithCatalog(c Catalog) *Guard {
	if g == nil {
		return &Guard{all: true, cat: c}
	}
	files := New(c.Files()...).roots
	if files != nil {
		files.plain = g.Virtual()
	}
	n := *g
	n.roots = &rootSet{dirs: append(slices.Clip(g.roots.resolved()), files.resolved()...), plain: g.Virtual()}
	n.cat = c
	return &n
}

// WithNetwork returns a Guard that allows what g does and what f retrieves, if that is
// not nil: a path may be an http or https URI then.
func (g *Guard) WithNetwork(f *netfetch.Fetcher) *Guard {
	if f == nil {
		return g
	}
	if g == nil {
		return &Guard{all: true, net: f}
	}
	c := *g
	c.net = f
	return &c
}

// Fresh returns a Guard that allows what g does and has retrieved nothing from the
// network yet (netfetch.Fetcher.Fresh).
func (g *Guard) Fresh() *Guard {
	if g.Network() == nil {
		return g
	}
	return g.WithNetwork(g.net.Fresh())
}

// All returns a Guard that allows every file, as a nil one does.
func All() *Guard { return &Guard{all: true} }

// Network is what retrieves the URIs of the network, nil if they are not read.
func (g *Guard) Network() *netfetch.Fetcher {
	if g == nil {
		return nil
	}
	return g.net
}

// Unread reports whether path is on the network, where nothing may be read: Remote says
// why.
func (g *Guard) Unread(path string) bool { return fileuri.IsRemote(path) && g.Network() == nil }

// Resolve returns what is to be read for the reference ref written in a document of the
// directory dir (fileuri.Join), or the file a catalog has for it: for the reference as it
// is written, or for the URI on the network that it denotes.
func (g *Guard) Resolve(dir, ref string) string {
	path := fileuri.Join(dir, g.Locate(ref))
	if fileuri.IsRemote(path) {
		if loc := g.Locate(path); loc != path {
			return fileuri.Join("", loc)
		}
	}
	return path
}

// FindsURIs reports whether something can be read by its URI alone, without a directory:
// from the network, or because a catalog has it.
func (g *Guard) FindsURIs() bool { return g != nil && (g.net != nil || g.cat != nil) }

// NoFile reports whether the reference ref denotes nothing without a directory to look
// in: it is no URI.
func (g *Guard) NoFile(ref string) bool {
	loc := g.Locate(ref)
	return fileuri.Local(loc) == loc && !fileuri.IsRemote(loc)
}

// Locate returns the file URI of the file that a catalog has for the URI reference
// ref, and every other reference as it is. A fragment stays.
func (g *Guard) Locate(ref string) string {
	if g == nil || g.cat == nil {
		return ref
	}
	uri, frag, has := strings.Cut(strings.Trim(ref, " \t\r\n"), "#")
	p, ok := g.cat.URI(uri)
	if !ok {
		return ref
	}
	p = fileuri.EscapedFromPath(p)
	if has {
		p += "#" + frag
	}
	return p
}

// LocateExternal is Locate for the external identifier of a DTD or an entity.
func (g *Guard) LocateExternal(public, system string) string {
	if g == nil || g.cat == nil {
		return system
	}
	if p, ok := g.cat.External(public, system); ok {
		return fileuri.EscapedFromPath(p)
	}
	return system
}

// Remote is the error of a reference to the network where only files are read.
func (g *Guard) Remote() error {
	switch {
	case g == nil || g.cat == nil:
		return fileuri.ErrRemote
	case g.cat.Err() != nil:
		return fmt.Errorf("%w (%w)", fileuri.ErrRemote, g.cat.Err())
	}
	return fmt.Errorf("%w (no catalog has an entry for it)", fileuri.ErrRemote)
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
	c := *g
	c.log = l
	return &c
}

// Close ends the notes: what is read later is not in them.
func (l *Log) Close() {
	l.mu.Lock()
	l.done = true
	l.mu.Unlock()
}

func (l *Log) readFile(v *virtual, path string) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done {
		return v.readFile(path)
	}
	l.File(path)
	b, err := v.readFile(path)
	l.Read(b)
	return b, err
}

func (l *Log) other() {
	l.mu.Lock()
	l.Other = l.Other || !l.done
	l.mu.Unlock()
}

// Same reports whether g and h allow the same.
func (g *Guard) Same(h *Guard) bool {
	if !g.Network().Same(h.Network()) || g.system() != h.system() || g.TextEntities() != h.TextEntities() || g.Includes() != h.Includes() {
		return false
	}
	if g == nil || h == nil {
		return (g == nil || g.all && g.cat == nil) && (h == nil || h.all && h.cat == nil)
	}
	return g.all == h.all && g.cat == h.cat && (g.roots == h.roots || slices.Equal(g.roots.resolved(), h.roots.resolved()))
}

// New returns a Guard that allows reads under the given directories (and
// their subdirectories). Empty entries are ignored; with no usable directory
// at all, every read is refused.
func New(dirs ...string) *Guard {
	var roots rootSet
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		abs, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		roots.dirs = append(roots.dirs, abs)
	}
	if len(roots.dirs) == 0 {
		return &Guard{}
	}
	return &Guard{roots: &roots}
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
	real := filepath.Clean(abs)
	if g.virtual == nil {
		real = resolveExisting(real)
	}
	for _, r := range g.roots.resolved() {
		if within(real, r) {
			return nil
		}
	}
	return fmt.Errorf("%w: %s", ErrOutsideRoots, path)
}

// Allowed is Check as a boolean.
func (g *Guard) Allowed(path string) bool { return g.Check(path) == nil }

// clean is the path Check judges: behind a symlink, "link/.." is for the operating
// system the directory above the link's target, not the one the link is in.
func (g *Guard) clean(path string) string {
	if g == nil || g.all || path == "" {
		return path
	}
	return filepath.Clean(path)
}

// ReadFile is os.ReadFile behind Check.
func (g *Guard) ReadFile(path string) ([]byte, error) {
	if fileuri.IsRemote(path) {
		return g.fetch(path)
	}
	path = g.clean(path)
	if err := g.Check(path); err != nil {
		return nil, err
	}
	if g != nil && g.log != nil {
		return g.log.readFile(g.virtual, path)
	}
	return g.system().readFile(path)
}

// fetch is the resource at an http or https URI, as it was sent.
func (g *Guard) fetch(uri string) ([]byte, error) {
	if g.Network() == nil {
		return nil, g.Remote()
	}
	if g.log != nil {
		g.log.other()
	}
	r, err := g.net.Fetch(uri)
	if err != nil {
		return nil, err
	}
	return slices.Clone(r.Body), nil // (the fetcher keeps it, and ReadText's text is its bytes)
}

// ReadText is ReadFile giving the text, without a copy of it.
func (g *Guard) ReadText(path string) (string, error) {
	b, err := g.ReadFile(path)
	return unsafe.String(unsafe.SliceData(b), len(b)), err // (nobody else has b)
}

// Open is os.Open behind Check.
func (g *Guard) Open(path string) (io.ReadCloser, error) {
	path = g.clean(path)
	if err := g.Check(path); err != nil {
		return nil, err
	}
	if g != nil && g.log != nil {
		g.log.other()
	}
	return g.system().open(path)
}

// ReadDir is os.ReadDir behind Check.
func (g *Guard) ReadDir(path string) ([]fs.DirEntry, error) {
	path = g.clean(path)
	if err := g.Check(path); err != nil {
		return nil, err
	}
	if g != nil && g.log != nil {
		g.log.other()
	}
	return g.system().readDir(path)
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
