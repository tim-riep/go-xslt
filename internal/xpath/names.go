package xpath

import (
	"fmt"
	"strconv"
	"strings"
)

// NameUse is a name an expression uses that only its host can resolve: a
// reference to a variable the expression does not bind itself, a function
// called or referred to by name, or a prefix in a name test or of a type.
type NameUse struct {
	Kind          NameKind
	Prefix, Local string // as written; the prefix of a name with a URI is "Q{uri}"
	Arity         int
	Ref           *VarRef // the reference itself (UseVar)
}

// String is the name as written.
func (u NameUse) String() string {
	if u.Prefix == "" || strings.HasSuffix(u.Prefix, "}") {
		return u.Prefix + u.Local
	}
	return u.Prefix + ":" + u.Local
}

// NameKind says what a NameUse names.
type NameKind uint8

const (
	UseVar NameKind = iota
	UseFunc
	UsePrefix
	UseType     // an atomic type that is none of the built-in ones by its local name
	UseNodeType // the type of an element or attribute test, not written with xs: or Q{…}
)

// NameUses collects the names of the expressions parsed with it, so that a host
// can report the static errors XPath 3.1 §2.3.1 asks for (XPST0008, XPST0017,
// XPST0081) where an expression is written, whether or not it is ever evaluated.
type NameUses struct {
	List  []NameUse
	bound []varName // the variables bound around the expression being parsed
}

// Reset empties u for the next expression.
func (u *NameUses) Reset() { u.List, u.bound = u.List[:0], u.bound[:0] }

// useVar notes a variable reference. A variable bound under the same local name
// and any prefix counts as this one: whether the prefixes name one namespace is
// not known here.
func (p *parser) useVar(prefix, local string) *VarRef {
	v := &VarRef{Prefix: prefix, Local: local}
	if p.names == nil {
		return v
	}
	for _, b := range p.names.bound {
		if b.local == local && (b.prefix == prefix || b.prefix != "" && prefix != "") {
			return v
		}
	}
	p.names.List = append(p.names.List, NameUse{Kind: UseVar, Prefix: prefix, Local: local, Ref: v})
	return v
}

// The host may give a reference that the parser found to be free (NameUse.Ref)
// another name than the one written, where a variable of the same name could be
// taken for the one it means: Hidden names a local variable, Global a global one.

// Hidden returns the name of the n-th local variable called local.
func Hidden(local string, n int) string { return local + "\x01" + strconv.Itoa(n) }

// GlobalPrefix is the prefix of a variable in the namespace uri for which local
// variables are not looked at.
func GlobalPrefix(uri string) string { return globalPrefix + uri + "}" }

const globalPrefix = "Q{\x02"

// IsGlobal reports whether the uri read from a prefix is one of GlobalPrefix, and
// returns the namespace.
func IsGlobal(uri string) (string, bool) { return strings.CutPrefix(uri, "\x02") }

// Renamed reports whether a variable reference in p has another name than the one
// written: what is parsed again from a part of its text means something else.
func (p *Parsed) Renamed() bool {
	found := false
	strmWalk(p.root, func(e Expr) bool {
		if v, ok := e.(*VarRef); ok {
			found = found || strings.IndexByte(v.Local, 1) >= 0 || strings.HasPrefix(v.Prefix, globalPrefix)
		}
		return !found
	})
	return found
}

func (p *parser) useFunc(prefix, local string, arity int) {
	if p.names != nil {
		p.names.List = append(p.names.List, NameUse{Kind: UseFunc, Prefix: prefix, Local: local, Arity: arity})
	}
}

func (p *parser) useType(name string, kind NameKind) {
	if p.names != nil {
		prefix, local := splitVarName(name)
		p.names.List = append(p.names.List, NameUse{Kind: kind, Prefix: prefix, Local: local})
	}
}

// NodeTypeError is the static error for u, a UseNodeType whose namespace is uri
// (without a prefix the default one of elements), where no schema is in scope.
func NodeTypeError(u NameUse, uri string) error {
	if uri == nsXS && kindTestTypeKnown(u.Local) {
		return nil
	}
	return fmt.Errorf("err:XPST0008: there is no type %s", u)
}

func (p *parser) usePrefix(prefix string) {
	if p.names != nil && prefix != "" {
		p.names.List = append(p.names.List, NameUse{Kind: UsePrefix, Prefix: prefix})
	}
}

// bracedName returns the Q{uri} part of a name written with one.
func bracedName(name string) string { return name[:strings.IndexByte(name, '}')+1] }

// bind adds a variable bound from here on; unbind(n) takes away all but the
// first n.
func (p *parser) bind(prefix, local string) {
	if p.names != nil {
		p.names.bound = append(p.names.bound, varName{prefix, local})
	}
}

func (p *parser) boundVars() int {
	if p.names == nil {
		return 0
	}
	return len(p.names.bound)
}

func (p *parser) unbind(n int) {
	if p.names != nil {
		p.names.bound = p.names.bound[:n]
	}
}

// ParseNames is ParseSchemaAware that also adds the names src uses to u.
func ParseNames(src string, sn SchemaNameLookup, u *NameUses) (*Parsed, error) {
	return parseWithNames(src, sn, u)
}

// ParsePatternNames is ParsePatternSchemaAware that also adds the names src
// uses to u (some of them more than once).
func ParsePatternNames(src string, sn SchemaNameLookup, u *NameUses) (*Pattern, error) {
	return parsePatternNames(src, sn, u)
}

// StandardFunction reports whether the namespace uri is one of those of the
// standard functions (F&O 3.1 §1.2 and the constructor functions), and, if so,
// whether it has a function local, and one with arity arguments.
func StandardFunction(uri, local string, arity int) (standard, known, arityOK bool) {
	switch uri {
	case nsFn, nsMath, nsMap, nsArray, nsXS:
	default:
		return false, false, false
	}
	if sig := builtinSigOf(uri, local); sig != nil {
		return true, true, sig.hasArity(arity)
	}
	lo, hi, ok := stdArity(uri, local)
	return true, ok, ok && arity >= lo && arity <= hi
}

// FunctionNamespace returns the namespace a function's prefix stands for where
// the host does not bind it, for the conventional prefixes.
func FunctionNamespace(prefix string) (uri string, ok bool) { return nsForKnownPrefix(prefix) }
