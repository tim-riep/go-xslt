package xslt

import "github.com/tim-riep/go-xslt/internal/xpath"

// initialContext holds what enterInitial replaced, for leaveInitial.
type initialContext struct {
	scopes       []*scopeFrame
	tunnel       map[string]xpath.Object
	applyStack   []applyFrame
	regexGroups  [][]string
	mode         string
	groupOK      bool
	keyOK        bool
	inStreamable bool
}

// enterInitial gives the components of the dynamic context that XSLT adds
// their initial setting (XSLT 3.0 §5.3.4), in which global variables and
// parameters, keys and accumulators are evaluated: no current group, merge
// group or template rule, no captured substrings, no tunnel parameters, no
// output URI, the unnamed mode of their package. Their values are kept for the
// whole run, so they must not depend on what the run was doing when something
// first asked for them; the local variables of the asker are hidden for the
// same reason.
//
// leaveInitial takes it back, with no defer: a panic ends the run.
func (eng *engine) enterInitial(unnamed string) initialContext {
	st := initialContext{
		scopes: eng.scopes, tunnel: eng.tunnel, applyStack: eng.applyStack, regexGroups: eng.regexGroups,
		mode: eng.curMode, groupOK: eng.curGroupOK, keyOK: eng.curKeyOK, inStreamable: eng.inStreamable,
	}
	eng.scopes, eng.tunnel, eng.applyStack, eng.regexGroups = nil, nil, nil, nil
	eng.curMode, eng.curGroupOK, eng.curKeyOK, eng.inStreamable = unnamed, false, false, false
	eng.funcDepth++ // the current merge group is absent
	eng.tempOutputDepth++
	return st
}

func (eng *engine) leaveInitial(st initialContext) {
	eng.scopes, eng.tunnel, eng.applyStack, eng.regexGroups = st.scopes, st.tunnel, st.applyStack, st.regexGroups
	eng.curMode, eng.curGroupOK, eng.curKeyOK, eng.inStreamable = st.mode, st.groupOK, st.keyOK, st.inStreamable
	eng.funcDepth--
	eng.tempOutputDepth--
}
