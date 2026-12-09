package xpath

import "testing"

// Lexical's class table must agree with the type predicates for every type
// value, the ones no type has included (lexOther).
func TestLexClassTableMatchesPredicates(t *testing.T) {
	for i := 0; i < 256; i++ {
		at := AtomType(int8(i))
		if lexClass[i] != lexClassOf(at) {
			t.Errorf("type %d: class %d, want %d", at, lexClass[i], lexClassOf(at))
		}
	}
	for _, c := range []struct {
		t    AtomType
		want uint8
	}{{XSstring, lexStr}, {XSuntypedAtomic, lexStr}, {XSanyURI, lexStr}, {XSncname, lexStr}, {XSboolean, lexBool},
		{XSinteger, lexInt}, {XSunsignedByte, lexInt}, {XSdecimal, lexDec}, {XSdouble, lexDbl}, {XSfloat, lexFlt},
		{XSqname, lexQName}, {XSnotation, lexQName}, {XShexBinary, lexHex}, {XSbase64Binary, lexB64},
		{XSdayTimeDuration, lexDur}, {XSgMonth, lexDT}, {XSdateTimeStamp, lexDT}, {XSanyAtomicType, lexOther}} {
		if lexClass[uint8(c.t)] != c.want {
			t.Errorf("%s: class %d, want %d", c.t, lexClass[uint8(c.t)], c.want)
		}
	}
}
