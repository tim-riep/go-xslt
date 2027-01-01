package xpath

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// mkey is the op:same-key canonical form of a map key: a category plus a
// value form, so that equal-value keys of compatible types collapse (all
// string-family keys; all numeric keys with 1 == 1.0 and NaN == NaN) while
// keys of different categories stay distinct (a QName "abc" is not the
// string "abc"; the number 1.5 is not the string "1.5"). It used to be one
// string with the category as a prefix, which cost a concatenation per map
// operation on a string key; a string key's form is now its own string.
type mkey struct {
	cat byte // 'n' numeric, 'b' boolean, 's' string family, 'q' QName, 'd' duration, 'x' the rest
	s   string
}

// mapKey produces the canonical form of an atomic map key.
func mapKey(it Item) mkey {
	// Numeric keys compare in the EXACT value space: op:same-key converts a
	// double/float to xs:decimal without loss, so xs:double("1.1") is not the
	// same key as xs:decimal("1.1") (same-key-007, map-put-023, map-remove-016)
	// while 1, 1.0 and 1e0 are one key. The canonical form is the reduced
	// rational (big.Rat.SetFloat64 is exact).
	num := func(f float64) mkey {
		switch {
		case math.IsNaN(f):
			return mkey{'n', "NaN"} // every NaN key is the same key
		case math.IsInf(f, 1):
			return mkey{'n', "INF"}
		case math.IsInf(f, -1):
			return mkey{'n', "-INF"}
		}
		return mkey{'n', new(big.Rat).SetFloat64(f).RatString()}
	}
	switch v := it.(type) {
	case *Atomic:
		switch {
		case isIntegerType(v.T):
			return mkey{'n', v.formatInt()}
		case v.T == XSdecimal:
			return mkey{'n', v.written().rat().RatString()}
		case v.IsNumeric():
			return num(v.Float())
		case v.T == XSboolean:
			if v.b {
				return mkey{'b', "1"}
			}
			return mkey{'b', "0"}
		case v.T == XSqname || v.T == XSnotation:
			return mkey{'q', "{" + v.qnv().Space + "}" + v.qnv().Local}
		case v.T == XSstring || v.T == XSanyURI || v.T == XSuntypedAtomic || isStringType(v.T):
			return mkey{'s', v.Lexical()}
		case isDurationType(v.T):
			// Durations are the same key by VALUE, across subtypes and lexical
			// forms (P1Y and P12M are one key; map-get-017).
			return mkey{'d', strconv.Itoa(v.durv().Months) + "/" + strconv.FormatFloat(v.durv().Secs, 'g', -1, 64)}
		case isDateTimeType(v.T):
			// Date/time keys are the same key when they are eq: the same
			// type family, the same timezone presence, and the same instant
			// (xs:time 17:00:00Z is xs:time 12:00:00-05:00 — same-key-027/028;
			// xs:dateTimeStamp is an xs:dateTime).
			t := v.T
			if t == XSdateTimeStamp {
				t = XSdateTime
			}
			if v.hasTZ {
				return mkey{'x', t.String() + ":Z:" + formatDateTime(t, v.tmv().UTC(), false)}
			}
			return mkey{'x', t.String() + "::" + formatDateTime(t, v.tmv(), false)}
		default:
			// binary: distinguish by type then lexical form.
			return mkey{'x', v.T.String() + ":" + v.Lexical()}
		}
	case float64:
		// A lookup key or number() result arrives as a bare Go float.
		return num(v)
	case bool:
		if v {
			return mkey{'b', "1"}
		}
		return mkey{'b', "0"}
	case string:
		return mkey{'s', v}
	default:
		return mkey{'s', itemString(it)}
	}
}

// KeyString renders a single item's canonical "eq"-equivalence-class string,
// used to index/look up xsl:key and key() values (XSLT 3.0 17.1.2). A node's
// own use-value is never atomized through here (its caller uses
// StringValue() directly, matching this function's plain-lexical default) —
// an untyped, string-like value must stay compatible with that raw form, so
// only two categories get a distinguishing tag instead of the plain lexical
// form:
//   - numeric values compare in the exact value space, not by spelling
//     (xs:double("10.0") and xs:double("10.00") are the same key), NaN is
//     never eq to anything — not even another NaN, so unlike mapKey's
//     op:same-key (which intentionally treats every NaN as one map key) each
//     NaN here gets a unique, never-matching key (key-070) — AND a number
//     must never collide with an unrelated same-spelled explicit string (a
//     use of string-length(.) indexing the number 4 must not be found by
//     key('k','4'), only by key('k',4) — key-081), so the numeric value gets
//     its own "n:" category tag.
//   - date/time values: eq compares by instant, not by the original lexical
//     timezone spelling (two equivalent offsets, e.g. -05:00 and its UTC
//     form, are eq) — key-069.
//
// Every value that is not a string starts with a NUL, which no string has.
func KeyString(it Item) string {
	// Every representation (a bare Go value, an *Atomic, or a text node that
	// stands for an atomic value, as in a loop over 97 to 105) goes through the
	// conversion of fn:data, which knows its type.
	a, err := toAtomic(it)
	if err != nil {
		return itemString(it)
	}
	if a.IsNumeric() {
		return numericKeyString(a)
	}
	if k, ok := otherBucketKey(a); ok {
		// Booleans, dates and times by their instant, durations, QNames by their
		// expanded name, binary values: what eq compares.
		return "\x00" + k
	}
	return a.Lexical()
}

// numericKeyString is KeyString of a number: its shortest decimal form, which
// a decimal and the double nearest to it share, as eq finds them equal (a map
// key, op:same-key, tells them apart). NaN is equal to nothing, so each one is
// a key of its own; zero has no sign.
func numericKeyString(a *Atomic) string {
	if a.T == XSdouble || a.T == XSfloat {
		if math.IsNaN(a.f) {
			return fmt.Sprintf("\x00nan:%p", new(byte))
		}
		if a.f == 0 {
			return "\x00n:0"
		}
	}
	return "\x00n:" + a.Lexical()
}

// KeyIsText reports whether a KeyString is that of a string, which a collation
// compares.
func KeyIsText(k string) bool { return k == "" || k[0] != 0 }

// CompositeKeyString is the one key string of the items of a composite xsl:key
// (XSLT 3.0 §20.2.2): equal for sequences that are deep-equal, in which NaN is
// equal to itself. canon is applied to the strings among them, for a collation.
func CompositeKeyString(items []Item, canon func(string) string) string {
	b := strconv.Itoa(len(items))
	for _, it := range items {
		s := KeyString(it)
		if strings.HasPrefix(s, "\x00nan:") {
			s = "\x00nan"
		} else if canon != nil && KeyIsText(s) {
			s = canon(s)
			b += ":s"
		}
		b += ":" + strconv.Itoa(len(s)) + ":" + s
	}
	return b
}

// Array is an XPath 3.1 array: a sequence of members, each an Object (sequence).
//
// Arrays made by Append share a backing array: appending to the newest one
// writes the slot after its members in place (an array never reads past its
// own length), so building an array one array:append at a time is linear,
// not quadratic. claim records how far the shared backing array has been
// handed out (see mapLog); nil means the members are the caller's slice of
// NewArray, which Append never writes into.
type Array struct {
	members []Object
	claim   *arrayLog // (arrayput.go: also the changes of an array:put)
}

// NewArray builds an array from members.
func NewArray(members []Object) *Array { return &Array{members: members} }

// newArray makes an array of n members for the caller to fill in before anybody sees it: a
// small one with them in one allocation (a size class of the allocator each).
func newArray(n int) *Array {
	switch n {
	case 1:
		b := new(struct {
			a Array
			m [1]Object
		})
		b.a.members = b.m[:]
		return &b.a
	case 2:
		b := new(struct {
			a Array
			m [2]Object
		})
		b.a.members = b.m[:]
		return &b.a
	case 3:
		b := new(struct {
			a Array
			m [3]Object
		})
		b.a.members = b.m[:]
		return &b.a
	case 4:
		b := new(struct {
			a Array
			m [4]Object
		})
		b.a.members = b.m[:]
		return &b.a
	}
	return &Array{members: make([]Object, n)}
}

// Size returns the number of members.
func (a *Array) Size() int { return len(a.members) }

// Get returns member i (1-based); empty sequence if out of range.
func (a *Array) Get(i int) Object {
	if i < 1 || i > len(a.members) {
		return emptySeq
	}
	if a.claim != nil && a.claim.over != nil {
		return a.changed(i - 1)
	}
	return a.members[i-1]
}

// Members returns the underlying members slice. Its capacity is its
// length, so appending to it never writes into a shared backing array.
func (a *Array) Members() []Object {
	if a.claim != nil && a.claim.over != nil {
		return a.flat()
	}
	return a.members[:len(a.members):len(a.members)]
}

// Append returns a new array: a's members followed by m.
func (a *Array) Append(m Object) *Array {
	n := len(a.members)
	members := a.members
	if a.over() != nil {
		if out := a.appended(m); out != nil {
			return out
		}
		members = a.flat()
	} else if c := a.claim; c != nil && cap(a.members) > n {
		c.mu.Lock()
		if c.n == n {
			c.n++
			ms := append(a.members, m) // within capacity: the slot no other array sees
			c.mu.Unlock()
			return &Array{members: ms, claim: c}
		}
		c.mu.Unlock()
	}
	if n < 4 {
		out := newArray(n + 1)
		copy(out.members, members)
		out.members[n] = m
		return out
	}
	ms := make([]Object, n+1, n+1+n/2+4)
	copy(ms, members)
	ms[n] = m
	return &Array{members: ms, claim: &arrayLog{mapLog: mapLog{n: n + 1}}}
}

// membersAreAtomic reports whether every member is exactly one atomic item
// of type at (or a type derived from it): array(xs:string) and the like,
// the member test of such an array type. An array built by Append shares
// its backing array and claim with the arrays it grew from, and a slot once
// written never changes, so the claim remembers how many leading members
// already passed this test for which type: the next test of a longer array
// of the same lineage checks only the new members. An accumulating
// array(T) parameter is checked on every xsl:iterate step, which made a
// run of n steps test n*n/2 members.
func (a *Array) membersAreAtomic(at AtomType, ctx *Context) bool {
	n := len(a.members)
	from := 0
	members, c := a.members, a.claim
	if a.over() != nil {
		members, c = a.flat(), nil
	}
	if c != nil {
		c.mu.Lock()
		if c.typedAtom == at {
			// A shorter array of the lineage is a prefix of the verified
			// members too.
			from = min(c.typedN, n)
		}
		c.mu.Unlock()
	}
	for i := from; i < n; i++ {
		if !memberIsAtomic(members[i], at, ctx) {
			return false
		}
	}
	if c != nil && n > 0 {
		c.mu.Lock()
		if c.typedAtom != at || c.typedN < n {
			c.typedAtom, c.typedN = at, n
		}
		c.mu.Unlock()
	}
	return true
}

// memberIsAtomic reports whether o is exactly one atomic item of type at.
func memberIsAtomic(o Object, at AtomType, ctx *Context) bool {
	var item Item
	switch v := o.(type) {
	case nil:
		return false
	case Sequence:
		if len(v) != 1 {
			return false
		}
		item = v[0]
	case NodeSet:
		if len(v) != 1 {
			return false
		}
		item = Items(v)[0]
	default:
		item = v
	}
	t, ok := itemAtomType(item)
	return ok && (at == XSanyAtomicType || atomDerivesFrom(t, at))
}

// Flatten replaces arrays in an item sequence by their members, recursively
// (XDM flattening, used by atomization and XSLT content construction).
func Flatten(items []Item) []Item {
	flat := true
	for _, it := range items {
		if _, ok := it.(*Array); ok {
			flat = false
			break
		}
	}
	if flat {
		return items
	}
	// A stack of its own: arrays may nest a million levels deep.
	out := make([]Item, 0, len(items))
	type level struct {
		items   []Item   // what is left of a member (or of the sequence)
		members []Object // and the members after it
	}
	stack := []level{{items: items}}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if len(top.items) == 0 {
			if len(top.members) == 0 {
				stack = stack[:len(stack)-1]
				continue
			}
			top.items, top.members = Items(top.members[0]), top.members[1:]
			continue
		}
		it := top.items[0]
		top.items = top.items[1:]
		if a, ok := it.(*Array); ok {
			if len(top.items) == 0 && len(top.members) == 0 {
				stack = stack[:len(stack)-1]
			}
			stack = append(stack, level{members: a.Members()})
			continue
		}
		out = append(out, it)
	}
	return out
}

// Function is a function item (inline function or a named-function reference).
type Function struct {
	Arity int
	Name  string // local name for named functions; "" for anonymous (inline/partial)
	NS    string // namespace URI of the function name ("" if anonymous)
	// Call invokes the function with the given argument values.
	Call func(args []Object) (Object, error)
	// Typed marks a function whose declared signature is known (an inline
	// function expression): Params[i] / Ret are the declared SequenceTypes, a
	// nil entry meaning item()*. Typed function tests then use the XPath 3.1
	// subtype-itemtype judgement instead of arity-only matching.
	Typed  bool
	Params []*SeqType
	Ret    *SeqType
	// readArgs: Call reads the argument slice during the call only, so a
	// caller may use one slice for many calls (callArgs).
	readArgs bool
	inline   filterer // the *inlineFunc of a function written as an expression
}

// A filterer is an *inlineFunc (an interface, since the built-in functions are in the table
// its evaluation looks into).
type filterer interface {
	filterOver(in Object) (Object, bool)
}

// callArgs gives a function called in a loop its argument slices: one for
// all calls when it only reads them (Function.readArgs), else one each.
type callArgs struct {
	fn  *Function
	buf []Object
}

func (c *callArgs) call(a Object) (Object, error) {
	if c.buf == nil || !c.fn.readArgs {
		c.buf = make([]Object, 1, 2)
	}
	b := c.buf[:1]
	b[0] = a
	return c.fn.Call(b)
}

func (c *callArgs) call2(a, b Object) (Object, error) {
	if c.buf == nil || !c.fn.readArgs {
		c.buf = make([]Object, 2)
	}
	s := c.buf[:2]
	s[0], s[1] = a, b
	return c.fn.Call(s)
}
