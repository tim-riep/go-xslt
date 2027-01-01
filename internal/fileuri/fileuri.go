// Package fileuri converts between filesystem paths and "file:" URIs.
//
// POSIX paths already begin with "/", so "file://" + path is a valid URI; a
// Windows path does not ("C:\dir"), and the same concatenation yields
// "file://C:/dir", in which net/url reads "C:" as the HOST and loses the drive.
// Every place that builds or consumes a file URI goes through here instead.
// The rules are pure string functions parameterised by the platform, so both
// flavours are tested on any OS; the exported wrappers pick the running one.
package fileuri

import (
	"errors"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

const scheme = "file://"

// FromPath returns the "file:" URI of an absolute filesystem path.
func FromPath(p string) string { return fromPath(p, runtime.GOOS == "windows") }

// EscapedFromPath is FromPath with the characters escaped that mean something in a URI:
// what reads the URI again finds the file whatever its name is.
func EscapedFromPath(p string) string { return FromPath(uriMarks.Replace(p)) }

var uriMarks = strings.NewReplacer("%", "%25", "#", "%23", "?", "%3F")

// ToPath returns the filesystem path a "file:" URI denotes (percent-escapes
// decoded). ok is false when uri is not a parseable file URI with a path.
func ToPath(uri string) (path string, ok bool) { return toPath(uri, runtime.GOOS == "windows") }

// StripFile removes a leading "file://" from a URI that was built from a path,
// leaving an OS path — without decoding anything, so a path containing "%"
// survives. Anything that is not a file URI is returned unchanged.
func StripFile(uri string) string { return stripFile(uri, runtime.GOOS == "windows") }

// Local returns the path a "file:" URI denotes, in any of its forms (file:/d,
// file:///d, file://localhost/d); anything else, a path already, as it is.
func Local(ref string) string {
	if len(ref) < 5 || !strings.EqualFold(ref[:5], "file:") {
		return ref
	}
	if p, ok := ToPath(ref); ok {
		return p
	}
	return StripFile(ref) // (a path written behind "file://" without escaping it)
}

// Join returns the file that the URI reference ref, written in a document of the
// directory dir, denotes: an absolute path or file URI is taken for itself, and the
// escapes of a relative reference (a%20b.xsl) for what they stand for. An http or https
// URI is itself, and what a reference written in a document from the network denotes
// (dir is a URI then, see Dir) is on the network, too, but for a file URI.
func Join(dir, ref string) string {
	p := Local(ref)
	if IsRemote(ref) {
		return strings.Trim(ref, " \t\r\n")
	}
	if IsRemote(dir) && p == ref {
		return resolve(dir, ref)
	}
	if filepath.IsAbs(p) {
		return p
	}
	if runtime.GOOS == "windows" && p != ref {
		if q, ok := onDriveOf(p, filepath.VolumeName(dir)); ok {
			return q
		}
	}
	return filepath.Join(dir, Unescape(p))
}

// onDriveOf is the path p of a file URI that names no drive, file:///d on Windows: on
// the given volume, never below the directory, for the URI is absolute.
func onDriveOf(p, volume string) (string, bool) {
	if p == "" || p[0] != '/' && p[0] != '\\' {
		return "", false
	}
	if volume == "" {
		q, err := filepath.Abs(p)
		return q, err == nil
	}
	return volume + p, true
}

// resolve is the reference ref written in a document of the directory dir, a URI.
func resolve(dir, ref string) string {
	base, err := url.Parse(dir + "/")
	if err != nil {
		return dir + "/" + ref
	}
	u, err := base.Parse(ref)
	if err != nil {
		return dir + "/" + ref
	}
	return u.String()
}

// Dir is the directory of a file, or of a document at an http or https URI: what the
// references written in it are resolved against (Join).
func Dir(path string) string {
	if !IsRemote(path) {
		return filepath.Dir(path)
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	if i := strings.LastIndexByte(path, '/'); i > strings.Index(path, "://")+2 {
		return path[:i]
	}
	return path // (a host alone)
}

// HasScheme reports whether s begins with a URI scheme of two or more letters (a single
// one before the colon is a Windows drive).
func HasScheme(s string) bool {
	i := strings.IndexByte(s, ':')
	if i < 2 || !(s[0] >= 'A' && s[0] <= 'Z' || s[0] >= 'a' && s[0] <= 'z') {
		return false
	}
	for _, c := range s[:i] {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

// SourceDir is the directory a source document's own references (its DTD) are resolved
// against (XML 1.0 §4.2.2: relative to the document): that of its URI, a path or a file:,
// http: or https: URI. Another URI (urn:x:y) names no place, and base counts, as where
// there is none.
func SourceDir(uri, base string) string {
	if uri == "" {
		return base
	}
	if p := Local(uri); IsRemote(uri) || p != uri {
		return Dir(p)
	}
	if HasScheme(uri) {
		return base
	}
	return Dir(uri)
}

// Clean is filepath.Clean, and Abs filepath.Abs, for a file; a URI stays as it is.
func Clean(path string) string {
	if IsRemote(path) {
		return path
	}
	return filepath.Clean(path)
}

func Abs(path string) (string, error) {
	if IsRemote(path) {
		return path, nil
	}
	return filepath.Abs(path)
}

// Unescape decodes the escapes of a part of a URI, or returns it as it is where they
// are none.
func Unescape(s string) string {
	if strings.IndexByte(s, '%') >= 0 {
		if d, err := url.PathUnescape(s); err == nil {
			return d
		}
	}
	return s
}

// ErrRemote is the error of a reference to something on the network where only files
// are read: the modules of a stylesheet and the documents of a schema, unless the host
// allows network access.
var ErrRemote = errors.New("only files are read here, not http or https URIs; use a local copy or an XML catalog")

// IsRemote reports whether ref is an http or https URI.
func IsRemote(ref string) bool {
	ref = strings.TrimLeft(ref, " \t\r\n")
	return len(ref) > 7 && (strings.EqualFold(ref[:7], "http://") || strings.EqualFold(ref[:8], "https://"))
}

func fromPath(p string, windows bool) string {
	if !windows {
		return scheme + p
	}
	s := strings.ReplaceAll(p, `\`, "/")
	switch {
	case strings.HasPrefix(s, "//"): // UNC: \\host\share\d -> file://host/share/d
		return "file:" + s
	case strings.HasPrefix(s, "/"):
		return scheme + s
	}
	return scheme + "/" + s // drive path: C:/d -> file:///C:/d
}

func isDrive(s string) bool {
	return len(s) >= 2 && s[1] == ':' && (s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z')
}

func toPath(uri string, windows bool) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", false
	}
	if !windows {
		return u.Path, u.Path != ""
	}
	p := u.Path
	switch {
	case isDrive(u.Host) && len(u.Host) == 2:
		// The malformed "file://C:/d" older versions wrote: the drive is in the host.
		p = u.Host + p
	case u.Host != "" && u.Host != "localhost":
		return `\\` + u.Host + backslash(p), true // UNC
	case len(p) >= 3 && p[0] == '/' && isDrive(p[1:]):
		p = p[1:] // "/C:/d" -> "C:/d"
	}
	return backslash(p), p != ""
}

func backslash(p string) string { return strings.ReplaceAll(p, "/", `\`) }

func stripFile(uri string, windows bool) string {
	rest, ok := strings.CutPrefix(uri, scheme)
	if !ok {
		return uri
	}
	if !windows {
		return rest
	}
	switch {
	case len(rest) >= 3 && rest[0] == '/' && isDrive(rest[1:]):
		rest = rest[1:]
	case isDrive(rest):
	case strings.HasPrefix(rest, "/"):
	default:
		rest = "//" + rest // host/share/d
	}
	return strings.ReplaceAll(rest, "/", `\`)
}
