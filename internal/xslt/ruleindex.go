package xslt

import (
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// ruleIndex files the template rules of one mode by the kind and local name
// a node must have to match them, so that a node is matched against the
// rules for its name and those for any, not against every rule of the
// stylesheet: a document type's stylesheet has hundreds, one element each.
// Rules that ask for an attribute's value ([@type='a'], and DITA's
// *[contains(@class, ' topic/p ')]) are picked by that value as well.
//
// The lists keep the rules in the stylesheet's order and leave out only
// rules that cannot match: the walk over a list gives what the walk over all
// of them gives (TestRuleIndexMatchesWalk).
type ruleIndex struct {
	any    *ruleList // for a node whose name no rule asks for
	byName map[ruleKey]*ruleList
}

type ruleKey struct {
	kind  xmltree.Kind
	local string
}

// ruleList is a list of rules, picked from further by the value of attr, the
// attribute most of them ask for ("" for a list not picked from).
type ruleList struct {
	all   []*Template
	attr  string
	needs []*xpath.AttrNeed // per rule its need of attr, nil for none
	byVal map[string][]*Template
	none  []*Template // for an element without the attribute
	made  bool        // none was made
	asked int
}

const (
	ruleIndexMin   = 6    // rules of a mode from which it is indexed
	ruleIndexCalls = 32   // calls after which the index is made
	ruleNeedsMin   = 6    // rules asking for one attribute's value
	ruleValuesMax  = 1024 // values remembered per list
)

// disableRuleIndex keeps the walk over all rules; tests compare with it.
var disableRuleIndex bool

func newRuleIndex(rules []*Template) *ruleIndex {
	x := &ruleIndex{byName: map[ruleKey]*ruleList{}}
	type filed struct {
		keys []ruleKey
		any  bool
	}
	files := make([]filed, len(rules))
	var general []*Template
	for i, t := range rules {
		f := &files[i]
		f.any = !t.pattern.LastNames(func(k xmltree.Kind, local string) { f.keys = append(f.keys, ruleKey{k, local}) })
		if f.any {
			general = append(general, t)
			continue
		}
		for _, k := range f.keys {
			if x.byName[k] == nil {
				x.byName[k] = &ruleList{}
			}
		}
	}
	x.any = newRuleList(general)
	// Each name's list holds the general rules before its own ones in their
	// place: at counts how many of them it has.
	at := map[*ruleList]int{}
	seen := 0
	for i, t := range rules {
		if files[i].any {
			seen++
			continue
		}
		for _, k := range files[i].keys {
			l := x.byName[k]
			if n := len(l.all); n > 0 && l.all[n-1] == t {
				continue // two alternatives of one name
			}
			l.all = append(l.all, general[at[l]:seen]...)
			at[l] = seen
			l.all = append(l.all, t)
		}
	}
	for _, l := range x.byName {
		l.all = append(l.all, general[at[l]:]...)
		*l = *newRuleList(l.all)
	}
	return x
}

func newRuleList(rules []*Template) *ruleList {
	l := &ruleList{all: rules}
	if len(rules) < ruleNeedsMin {
		return l
	}
	needs := make([][]xpath.AttrNeed, len(rules))
	count := map[string]int{}
	for i, t := range rules {
		needs[i] = t.pattern.AttrNeeds(nil)
		for j := range needs[i] {
			count[needs[i][j].Name]++
		}
	}
	best := 0
	for name, n := range count {
		if n > best || n == best && name < l.attr {
			best, l.attr = n, name
		}
	}
	if best < ruleNeedsMin {
		l.attr = ""
		return l
	}
	l.needs = make([]*xpath.AttrNeed, len(rules))
	for i := range needs {
		for j := range needs[i] {
			if needs[i][j].Name == l.attr {
				l.needs[i] = &needs[i][j]
				break
			}
		}
	}
	l.byVal = map[string][]*Template{}
	return l
}

// rules returns the rules node may match.
func (x *ruleIndex) rules(node *xmltree.Node) []*Template {
	l := x.any
	if node.Kind == xmltree.KindElement || node.Kind == xmltree.KindAttribute {
		if own := x.byName[ruleKey{node.Kind, node.Name.Local}]; own != nil {
			l = own
		}
	}
	if l.attr == "" || node.Kind != xmltree.KindElement {
		return l.all
	}
	for _, a := range node.Attrs {
		if a.Name.Local == l.attr && a.Name.Space == "" {
			if !a.Untyped() {
				return l.all
			}
			picked, ok := l.byVal[a.Value]
			if !ok {
				picked = l.pick(a.Value, true)
				// Values that do not come again are not worth keeping.
				if l.asked++; l.asked <= ruleValuesMax {
					l.byVal[a.Value] = picked
				}
			}
			return picked
		}
	}
	if !l.made {
		l.none, l.made = l.pick("", false), true
	}
	return l.none
}

func (l *ruleList) pick(v string, has bool) []*Template {
	var out []*Template
	for i, t := range l.all {
		if n := l.needs[i]; n == nil || n.Met(v, has) {
			out = append(out, t)
		}
	}
	return out
}

// rulesFor returns the rules of mode that node may match, in the
// stylesheet's order.
func (mk *modeKinds) rulesFor(eng *engine, node *xmltree.Node, mode string) []*Template {
	if mk.index != nil {
		return mk.index.rules(node)
	}
	if mk.rules == nil {
		mk.rules = []*Template{}
		for _, t := range eng.sheet.templates {
			if t.pattern != nil && t.matchesMode(mode) {
				mk.rules = append(mk.rules, t)
			}
		}
	}
	if mk.calls++; mk.calls > ruleIndexCalls && len(mk.rules) >= ruleIndexMin && !disableRuleIndex {
		mk.index = newRuleIndex(mk.rules)
		return mk.index.rules(node)
	}
	return mk.rules
}
