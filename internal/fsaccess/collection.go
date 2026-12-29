package fsaccess

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"strings"
)

// Collection is a directory read as a collection of documents: "dir?select=*.xml",
// the form other processors have, too.
type Collection struct {
	Files []string // in the order of their names, a directory's in its place
	// SkipBad: a file that is no document is left out (on-error=ignore or
	// warning); otherwise it is an error.
	SkipBad bool
}

// ErrCollectionQuery is the error of a query that says something not known here.
var ErrCollectionQuery = errors.New("not a collection")

// Collection lists the files of dir that query names: "select=" a pattern for the
// file name (default "*.xml") with "*", "?", "[…]" and alternatives "*.(xml|svg)",
// "recurse=yes" those of the directories below as well, "on-error=" what becomes
// of a file that cannot be read. Parameters are separated by ";" or "&".
func (g *Guard) Collection(dir, query string) (*Collection, error) {
	c := &Collection{}
	patterns, recurse := []string{"*.xml"}, false
	for _, kv := range strings.FieldsFunc(query, func(r rune) bool { return r == ';' || r == '&' }) {
		k, v, _ := strings.Cut(kv, "=")
		if d, err := url.PathUnescape(v); err == nil {
			v = d
		}
		yes := v == "yes" || v == "true" || v == "1"
		switch k {
		case "select":
			if patterns = alternatives(v); patterns == nil {
				return nil, fmt.Errorf("%w: the pattern %q has too many alternatives", ErrCollectionQuery, v)
			}
			for _, p := range patterns {
				if _, err := path.Match(p, ""); err != nil {
					return nil, fmt.Errorf("%w: the pattern %q: %v", ErrCollectionQuery, v, err)
				}
			}
		case "recurse":
			recurse = yes
		case "on-error":
			c.SkipBad = v == "ignore" || v == "warning"
		case "match", "metadata", "unparsed": // these change what the collection holds
			if k == "match" || yes {
				return nil, fmt.Errorf("%w: the parameter %q is not supported", ErrCollectionQuery, k)
			}
		}
	}
	var walk func(dir string, depth int) error
	walk = func(dir string, depth int) error {
		entries, err := g.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if recurse && depth < 200 {
					if err := walk(name, depth+1); err != nil {
						return err
					}
				}
				continue
			}
			for _, p := range patterns {
				if ok, _ := path.Match(p, e.Name()); ok {
					c.Files = append(c.Files, name)
					break
				}
			}
		}
		return nil
	}
	if err := walk(dir, 0); err != nil {
		return nil, err
	}
	return c, nil
}

var errNoFile = errors.New("no such file or directory")

const maxAlternatives = 1000

// alternatives writes a pattern with "(a|b)" as the patterns without, nil if there
// are too many.
func alternatives(p string) []string {
	open := strings.IndexByte(p, '(')
	if open < 0 {
		return []string{p}
	}
	end := strings.IndexByte(p[open:], ')')
	if end < 0 {
		return []string{p}
	}
	var out []string
	rests := alternatives(p[open+end+1:])
	for _, a := range strings.Split(p[open+1:open+end], "|") {
		for _, rest := range rests {
			out = append(out, p[:open]+a+rest)
		}
		if len(out) > maxAlternatives {
			return nil
		}
	}
	return out
}

// Reason is err without the name of the file, which the caller has already.
func Reason(err error) error {
	if errors.Is(err, ErrOutsideRoots) {
		return ErrOutsideRoots
	}
	if errors.Is(err, fs.ErrNotExist) {
		return errNoFile // (the system's words differ)
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
