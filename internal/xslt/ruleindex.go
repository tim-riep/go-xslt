package xslt

import (
	"sync"
	"sync/atomic"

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
//
// An index belongs to the compiled stylesheet and never changes once made:
// what a run remembers of it is in its rulePicks.
type ruleIndex struct {
	any    *ruleList // for a node whose name no rule asks for
	byName map[ruleKey]*ruleList
	picked int // the number of lists picked from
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
	no    int               // its place among the lists picked from
}

// rulePicks is what one run has picked from a list.
type rulePicks struct {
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
		x.number(l)
	}
	x.number(x.any)
	return x
}

func (x *ruleIndex) number(l *ruleList) {
	if l.attr != "" {
		l.no = x.picked
		x.picked++
	}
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
	return l
}

// indexed returns the rules node may match, by the index.
func (mk *modeKinds) indexed(node *xmltree.Node) []*Template {
	x := mk.index
	l := x.any
	if node.Kind == xmltree.KindElement || node.Kind == xmltree.KindAttribute {
		if own := x.byName[ruleKey{node.Kind, node.Local()}]; own != nil {
			l = own
		}
	}
	if l.attr == "" || node.Kind != xmltree.KindElement {
		return l.all
	}
	if mk.picks == nil {
		mk.picks = make([]rulePicks, x.picked)
	}
	p := &mk.picks[l.no]
	for _, a := range node.Attrs {
		if a.Local() == l.attr && a.Space() == "" {
			if !a.Untyped() {
				return l.all
			}
			picked, ok := p.byVal[a.Value]
			if !ok {
				picked = l.pick(a.Value, true)
				// Values that do not come again are not worth keeping.
				if p.asked++; p.asked <= ruleValuesMax {
					if p.byVal == nil {
						p.byVal = map[string][]*Template{}
					}
					p.byVal[a.Value] = picked
				}
			}
			return picked
		}
	}
	if !p.made {
		p.none, p.made = l.pick("", false), true
	}
	return p.none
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

// modeRules is what matching rules in one mode needs to know of the compiled
// stylesheet: made once, by the first run that asks, and read by all (a
// service runs one stylesheet over many small documents, and gathering the
// rules and filing them anew was a twentieth of such a run). Nothing here is
// written after its sync.Once.
type modeRules struct {
	once  sync.Once
	rules []*Template    // in the stylesheet's order
	all   bool           // see modeKinds
	cands [8][]*Template // see modeKinds
	runs  atomic.Int32   // the runs that have asked
	filed sync.Once      // index is made
	index *ruleIndex
}

// modeRuleSet holds the modeRules of a stylesheet's modes.
type modeRuleSet struct {
	unnamed modeRules
	mu      sync.Mutex
	named   map[string]*modeRules
}

func (s *modeRuleSet) of(mode string) *modeRules {
	if mode == "" {
		return &s.unnamed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	mr := s.named[mode]
	if mr == nil {
		if s.named == nil {
			s.named = map[string]*modeRules{}
		}
		mr = new(modeRules)
		s.named[mode] = mr
	}
	return mr
}

// ruleIndex returns the index of the mode's rules, nil for few of them.
func (mr *modeRules) ruleIndex() *ruleIndex {
	if len(mr.rules) < ruleIndexMin || disableRuleIndex {
		return nil
	}
	mr.filed.Do(func() { mr.index = newRuleIndex(mr.rules) })
	return mr.index
}

// rulesFor returns the rules of mk's mode that node may match, in the
// stylesheet's order.
func (mk *modeKinds) rulesFor(node *xmltree.Node) []*Template {
	if mk.index != nil {
		return mk.indexed(node)
	}
	// The first run of a stylesheet, perhaps its only one, files the rules
	// when it has matched some nodes; the next ones use the index at once.
	if mk.calls++; mk.calls == ruleIndexCalls {
		mk.index = mk.shared.ruleIndex()
	}
	return mk.shared.rules
}
