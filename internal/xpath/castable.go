package xpath

import (
	"strconv"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// evalCastPlain is evalCast for an operand that is one plain node and a built-in atomic
// type, without the atom in between and, for castable, without the value or the error
// that nobody reads. known is false where evalCast has to go the general way.
func evalCastPlain(n *CastExpr, o *operand, ctx *Context) (v Object, known bool, err error) {
	if n.Type.List || n.Type.Item.SchemaType != nil || !o.isNodes || len(o.nodes) != 1 {
		return nil, false, nil
	}
	nd := o.nodes[0]
	if nd == nil || !nd.Untyped() {
		return nil, false, nil
	}
	target := n.Type.Item.Atom
	if target != XSstring && target != XSboolean && target != XSdecimal && target != XSdouble && target != XSfloat &&
		!isIntegerType(target) && !isDateTimeType(target) {
		return nil, false, nil
	}
	if err := checkBareTypes(n.Type, ctx); err != nil {
		return nil, true, err
	}
	s := nd.StringValue()
	if n.Castable {
		if yes, sure := castableLexical(s, target); sure {
			return yes, true, nil
		}
	}
	a, ok, err := castLexical(s, target)
	if !ok {
		return nil, false, nil
	}
	if n.Castable {
		return err == nil, true, nil
	}
	if err != nil {
		return nil, true, err
	}
	return a, true, nil
}

// castableLexical reports whether the cast of the untyped value s to target succeeds;
// sure is false where only the cast itself can tell.
func castableLexical(s string, target AtomType) (yes, sure bool) {
	switch {
	case target == XSstring:
		return true, true
	case target == XSboolean:
		switch xmltree.TrimSpace(s) {
		case "true", "false", "0", "1":
			return true, true
		}
		return false, true
	case target == XSdouble || target == XSfloat:
		_, ok := doubleOfLexical(s)
		return ok, true
	case target == XSdecimal || isIntegerType(target):
		s = xmltree.TrimSpace(s)
		digits, point := 0, target != XSdecimal
		for i := 0; i < len(s); i++ {
			switch c := s[i]; {
			case c >= '0' && c <= '9':
				digits++
			case c == '.' && !point:
				point = true
			case i > 0 || c != '+' && c != '-':
				return false, true
			}
		}
		switch {
		case digits == 0:
			return false, true
		case target == XSdecimal || digits > 18:
			return digits <= 18, digits <= 18 // (beyond, the limits have a say)
		case target == XSinteger:
			return true, true
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return int64InRange(n, target), err == nil
	case target == XSdate:
		if _, ok := matchDate(xmltree.TrimSpace(s)); !ok {
			return false, true
		}
	case target == XSdateTime || target == XSdateTimeStamp:
		if _, ok := matchDateTime(xmltree.TrimSpace(s)); !ok {
			return false, true
		}
	case target == XStime:
		if _, ok := matchTime(xmltree.TrimSpace(s)); !ok {
			return false, true
		}
	default:
		return false, false
	}
	_, tz, err := parseDateTimeValue(target, s)
	return err == nil && (tz || target != XSdateTimeStamp), true
}
