package xslt

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xpath"
)

// A local variable whose value cannot be worked out is an error for whoever reads
// it, not where it is declared (XSLT 3.0 §2.14: no error need be signalled for what
// is not needed): in
//
//	<xsl:variable name="n" select="xs:integer(@n)"/>
//	<xsl:if test="@n">…$n…</xsl:if>
//
// an element without @n is no error. Of a variable that nothing can refer to, a type
// error is one all the same: it says that the expression is wrong, whatever the data.

// failedVar is bound in place of the value such a variable would have.
type failedVar struct {
	err  error
	trys int // how many xsl:try were open where it is declared
}

// failLocal answers for the xsl:variable n, whose evaluation ended with err: nil if
// that waits for a reader.
func (eng *engine) failLocal(n *localVar, err error) error {
	if !ofValue(err) || eng.ofGlobal(err) {
		return err
	}
	if n.read.Load() == 0 {
		read := uint32(1)
		if localVarReferenced(n.def.el, n.def.name.Local) {
			read = 2
		}
		n.read.Store(read)
	}
	if n.read.Load() == 1 {
		if strings.Contains(err.Error(), "err:FO") {
			return nil
		}
		return err
	}
	eng.errAtElement(err, n.def.el)
	eng.bindLocal(n.def.key, &failedVar{err: err, trys: eng.patState().trys})
	return nil
}

// localValue is the value v of a local variable as a reader gets it.
func (eng *engine) localValue(v xpath.Object) (xpath.Object, bool) {
	if f, ok := v.(*failedVar); ok {
		return eng.readFailed(f)
	}
	return v, true
}

func (eng *engine) readFailed(f *failedVar) (xpath.Object, bool) {
	if eng.pendingErr == nil {
		eng.pendingErr = f.err
	}
	if ps := eng.patState(); f.trys < ps.trys {
		ps.failed = f
	}
	return nil, false
}

// ofOuter reports whether err is the one of a variable declared outside the xsl:try
// that contains trys others: that is not for it to catch (§8.3).
func (eng *engine) ofOuter(err error, trys int) bool {
	f := eng.patState().failed
	return f != nil && f.trys <= trys && wraps(err, f.err)
}
