// Package catalog reads XML catalogs (OASIS XML Catalogs 1.1): files that say which
// local file stands for a URI, a system or a public identifier.
//
// The catalogs a run uses are named by the host, never by a document (the processing
// instruction oasis-xml-catalog is not looked at): what they name may be read.
package catalog

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/xmltree"
)

const (
	ns    = "urn:oasis:names:tc:entity:xmlns:xml:catalog"
	xmlNS = "http://www.w3.org/XML/1998/namespace"
)

// maxFiles bounds how many files one catalog may refer to.
const maxFiles = 1000

// Set is some catalogs, asked one after the other. It never changes.
type Set struct {
	first  []*file
	files  []*file // all that were read
	stamps []stamp
	errs   []error
}

// file is one catalog: its entries by what they are about.
type file struct {
	path     string
	system   table
	uri      table
	public   []entry
	delegate []entry // delegatePublic
	next     []*file
	nextRefs []string // before they are read
}

// table holds the entries for URIs of one kind: of system identifiers or of others.
type table struct{ exact, rewrite, suffix, delegate []entry }

type entry struct {
	match, to string
	public    bool // prefer="public" where it is written
	at        *file
}

type stamp struct {
	path string
	size int64
	mod  time.Time
	ok   bool
}

func stampOf(p string) stamp {
	fi, err := os.Stat(p)
	if err != nil {
		return stamp{path: p}
	}
	return stamp{path: p, size: fi.Size(), mod: fi.ModTime(), ok: true}
}

// The sets read last, while their files are unchanged.
var (
	mu   sync.Mutex
	kept []*Set
)

const maxKept = 8

// Load reads the catalogs with the given names (paths or file URIs), and those they
// refer to. A catalog that cannot be read has no entries; Err tells of those named here.
func Load(names []string) *Set { return LoadFrom(names, nil) }

// LoadFrom is Load reading the catalogs as files the host named to g.
func LoadFrom(names []string, g *fsaccess.Guard) *Set {
	mu.Lock()
	defer mu.Unlock()
	paths := make([]string, 0, len(names))
	for _, n := range names {
		p := fileuri.Local(strings.TrimSpace(n))
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		paths = append(paths, p)
	}
	for i, s := range kept {
		if g.Virtual() {
			break // (what its files held before says nothing)
		}
		if len(s.first) == len(paths) && slices.EqualFunc(s.first, paths, func(f *file, p string) bool { return f.path == p }) {
			kept = slices.Delete(kept, i, i+1)
			if !s.fresh() {
				break
			}
			kept = append(kept, s)
			return s
		}
	}
	s := &Set{}
	known := map[string]*file{}
	var open func(p string, named bool) *file
	open = func(p string, named bool) *file {
		if f := known[p]; f != nil {
			return f
		}
		f := &file{path: p}
		if len(known) >= maxFiles {
			return f
		}
		known[p] = f
		s.files = append(s.files, f)
		if !g.Virtual() {
			s.stamps = append(s.stamps, stampOf(p))
		}
		if err := f.read(g); err != nil && named {
			s.errs = append(s.errs, fmt.Errorf("catalog %s: %w", p, err))
		}
		return f
	}
	for _, p := range paths {
		s.first = append(s.first, open(p, true))
	}
	for i := 0; i < len(s.files); i++ { // (grows; no recursion, whatever the files say)
		f := s.files[i]
		for _, r := range f.nextRefs {
			f.next = append(f.next, open(r, false))
		}
		for _, es := range [][]entry{f.system.delegate, f.uri.delegate, f.delegate} {
			for j := range es {
				es[j].at = open(es[j].to, false)
			}
		}
	}
	if g.Virtual() {
		return s
	}
	if len(kept) == maxKept {
		kept = slices.Delete(kept, 0, 1)
	}
	kept = append(kept, s)
	return s
}

func (s *Set) fresh() bool {
	for _, st := range s.stamps {
		if n := stampOf(st.path); n.ok != st.ok || n.size != st.size || !n.mod.Equal(st.mod) {
			return false
		}
	}
	return true
}

// Err is what was wrong with the catalogs Load was given, nil if they were read.
func (s *Set) Err() error { return errors.Join(s.errs...) }

func (f *file) read(g *fsaccess.Guard) error {
	b, err := g.ReadHost(f.path)
	if err != nil {
		return fsaccess.Reason(err)
	}
	doc, err := xmltree.ParseWithBase(string(b), "") // (its DOCTYPE is not followed)
	if err != nil {
		return err
	}
	root := xmltree.RootElement(doc)
	if root == nil || root.Local() != "catalog" || root.Space() != ns {
		return errors.New("it is not an XML catalog")
	}
	f.entries(root, filepath.Dir(f.path), true)
	return nil
}

func (f *file) entries(el *xmltree.Node, dir string, public bool) {
	if b, ok := el.Attr(xmlNS, "base"); ok {
		dir = baseDir(dir, b)
	}
	if p, ok := el.AttrLocal("prefer"); ok {
		public = p != "system"
	}
	for _, c := range el.Children {
		if c.Kind != xmltree.KindElement || c.Space() != ns {
			continue
		}
		cdir := dir
		if b, ok := c.Attr(xmlNS, "base"); ok {
			cdir = baseDir(dir, b)
		}
		add := func(to *[]entry, match, target string) {
			m, ok := c.AttrLocal(match)
			t, ok2 := c.AttrLocal(target)
			if !ok || !ok2 || fileuri.IsRemote(t) {
				return
			}
			file := fileuri.Join(cdir, t)
			if strings.HasSuffix(t, "/") {
				file += string(filepath.Separator)
			}
			if strings.HasPrefix(match, "public") {
				m = publicID(m)
			}
			*to = append(*to, entry{match: m, to: file, public: public})
		}
		switch c.Local() {
		case "group":
			if c.Parent == el && el.Local() == "catalog" { // (groups do not nest)
				f.entries(c, dir, public)
			}
		case "system":
			add(&f.system.exact, "systemId", "uri")
		case "rewriteSystem":
			add(&f.system.rewrite, "systemIdStartString", "rewritePrefix")
		case "systemSuffix":
			add(&f.system.suffix, "systemIdSuffix", "uri")
		case "delegateSystem":
			add(&f.system.delegate, "systemIdStartString", "catalog")
		case "uri":
			add(&f.uri.exact, "name", "uri")
		case "rewriteURI":
			add(&f.uri.rewrite, "uriStartString", "rewritePrefix")
		case "uriSuffix":
			add(&f.uri.suffix, "uriSuffix", "uri")
		case "delegateURI":
			add(&f.uri.delegate, "uriStartString", "catalog")
		case "public":
			add(&f.public, "publicId", "uri")
		case "delegatePublic":
			add(&f.delegate, "publicIdStartString", "catalog")
		case "nextCatalog":
			if t, ok := c.AttrLocal("catalog"); ok && !fileuri.IsRemote(t) {
				f.nextRefs = append(f.nextRefs, fileuri.Join(cdir, t))
			}
		}
	}
}

// baseDir is the directory that references are relative to under an xml:base.
func baseDir(dir, base string) string {
	if fileuri.IsRemote(base) {
		return dir
	}
	p := fileuri.Join(dir, base)
	if strings.HasSuffix(base, "/") {
		return p
	}
	return filepath.Dir(p)
}

// publicID is a public identifier with its white space normalized (§6.2).
func publicID(s string) string { return strings.Join(xmltree.Fields(s), " ") }

// Files are the files and directories the entries lead to.
func (s *Set) Files() []string {
	var out []string
	add := func(p string) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, f := range s.files {
		for _, t := range []*table{&f.system, &f.uri} {
			for _, e := range t.exact {
				add(e.to)
			}
			for _, e := range t.suffix {
				add(e.to)
			}
			for _, e := range t.rewrite {
				add(filepath.Dir(e.to)) // (of a name that ends in a separator, itself)
			}
		}
		for _, e := range f.public {
			add(e.to)
		}
	}
	return out
}

// URI is the file that stands for a URI: a stylesheet module, a schema document, a
// resource. What only entries for system identifiers name is found there.
func (s *Set) URI(uri string) (string, bool) {
	if p, ok := s.find(uri, func(f *file) *table { return &f.uri }, ""); ok {
		return p, true
	}
	return s.find(uri, func(f *file) *table { return &f.system }, "")
}

// External is the file that stands for an external identifier of a document type
// declaration or an entity.
func (s *Set) External(public, system string) (string, bool) {
	return s.find(system, func(f *file) *table { return &f.system }, publicID(public))
}

func (s *Set) find(id string, kind func(*file) *table, public string) (string, bool) {
	seen := map[*file]bool{}
	var in func(files []*file) (string, bool, bool)
	// The third result says that a catalog the question was delegated to has the
	// last word (§7.1.2).
	in = func(files []*file) (string, bool, bool) {
		for _, f := range files {
			if f == nil || seen[f] {
				continue
			}
			seen[f] = true
			t := kind(f)
			if id != "" {
				if p, ok := t.lookup(id); ok {
					return p, true, true
				}
				if d := delegates(t.delegate, id, true); len(d) > 0 {
					p, ok, _ := in(d)
					return p, ok, true
				}
			}
			if public != "" {
				for _, e := range f.public {
					if e.match == public && (id == "" || e.public) {
						return e.to, true, true
					}
				}
				if d := delegates(f.delegate, public, id == ""); len(d) > 0 {
					p, ok, _ := in(d)
					return p, ok, true
				}
			}
			if p, ok, last := in(f.next); last {
				return p, ok, true
			}
		}
		return "", false, false
	}
	p, ok, _ := in(s.first)
	return p, ok
}

func (t *table) lookup(id string) (string, bool) {
	for _, e := range t.exact {
		if e.match == id {
			return e.to, true
		}
	}
	best := -1
	for i, e := range t.rewrite {
		if strings.HasPrefix(id, e.match) && (best < 0 || len(e.match) > len(t.rewrite[best].match)) {
			best = i
		}
	}
	if best >= 0 {
		e := t.rewrite[best]
		rest := fileuri.Unescape(id[len(e.match):])
		return filepath.FromSlash(path.Clean(filepath.ToSlash(e.to) + rest)), true
	}
	for i, e := range t.suffix {
		if strings.HasSuffix(id, e.match) && (best < 0 || len(e.match) > len(t.suffix[best].match)) {
			best = i
		}
	}
	if best >= 0 {
		return t.suffix[best].to, true
	}
	return "", false
}

// delegates are the catalogs to ask about id, the longest matching start first.
func delegates(es []entry, id string, any bool) []*file {
	var m []entry
	for _, e := range es {
		if strings.HasPrefix(id, e.match) && (any || e.public) {
			m = append(m, e)
		}
	}
	slices.SortStableFunc(m, func(a, b entry) int { return len(b.match) - len(a.match) })
	out := make([]*file, len(m))
	for i, e := range m {
		out[i] = e.at
	}
	return out
}
