package xslt

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// resolveModeName resolves one @mode token to its comparison key. A pseudo-
// mode token (#current/#default/#unnamed/#all) is never namespace-qualified
// and is returned unchanged; a genuine mode QName is expanded to Clark form
// so two different prefixes bound to the SAME namespace name the same mode
// (mode-0901: mode="foo:a" and mode="moo:a" must be one mode when foo and moo
// are both bound to the same URI — modes are compared as expanded names, not
// lexical text).
func resolveModeName(el *xmltree.Node, tok string) string {
	if strings.HasPrefix(tok, "#") {
		return tok
	}
	return clarkName(resolveQName(el, tok))
}

// defaultModeWalk returns the default mode in scope for el — XSLT 3.0's
// [xsl:]default-mode attribute. The attribute is written unprefixed
// (`default-mode`) on elements in the XSLT namespace and as `xsl:default-mode`
// on a literal result element (or any other non-XSLT element); it applies to
// the element it appears on AND to all of its descendants, so the innermost
// occurrence on the ancestor-or-self chain wins. The result is a mode name in
// Clark form; "" is the unnamed mode — which is also what "#unnamed",
// "#default" and "no default-mode attribute anywhere" all resolve to, so on a
// stylesheet that never uses the attribute this is exactly the pre-3.0
// behaviour.
//
// INVARIANT: every place that needs "the mode to use when no @mode was
// written" (xsl:template/@mode, xsl:apply-templates/@mode, and the default
// INITIAL mode taken from the principal module's root element) must go
// through this function rather than defaulting to "" directly.
func defaultModeWalk(el *xmltree.Node) string {
	for cur := el; cur != nil; cur = cur.Parent {
		if cur.Kind != xmltree.KindElement {
			continue
		}
		var v string
		var ok bool
		if cur.Space() == NS {
			v, ok = cur.AttrLocal("default-mode")
		} else {
			v, ok = cur.Attr(NS, "default-mode")
		}
		if !ok {
			continue
		}
		tok := xmltree.TrimSpace(v)
		if tok == "" || tok == "#unnamed" || tok == "#default" {
			return ""
		}
		return resolveModeName(cur, tok)
	}
	return ""
}

// ModeDef is a compiled xsl:mode declaration (or, after resolveModeDecls, the
// single EFFECTIVE declaration for a mode).
type ModeDef struct {
	name       string
	onNoMatch  string // deep-skip|shallow-skip|text-only-copy|shallow-copy|deep-copy|fail
	importPrec int    // module import precedence (conflict detection, XTSE0545)
	visibility string // public|private|final|abstract ("" = unspecified, i.e. private)
	el         *xmltree.Node
	// attrs holds every attribute this declaration actually SPECIFIED,
	// normalized (use-accumulators expanded to Clark names and sorted). An
	// attribute the declaration omits is simply absent from the map — this is
	// what makes the per-attribute import-precedence resolution in
	// resolveModeDecls possible.
	attrs map[string]string
}

// modeDeclAttrs are the xsl:mode attributes subject to per-attribute import
// precedence resolution and the XTSE0545 conflict check.
var modeDeclAttrs = []string{
	"streamable", "use-accumulators", "on-no-match", "on-multiple-match",
	"warning-on-no-match", "warning-on-multiple-match", "typed", "visibility",
}

func init() {
	declRegistry["mode"] = func(c *compiler, ss *Stylesheet, el *xmltree.Node) error {
		md := &ModeDef{onNoMatch: "text-only-copy", attrs: map[string]string{}, el: el}
		if n, ok := el.AttrLocal("name"); ok {
			md.name = resolveModeName(el, n)
		}
		for _, a := range modeDeclAttrs {
			v, ok := el.AttrLocal(a)
			if !ok {
				continue
			}
			if a == "use-accumulators" {
				c.accUsers = append(c.accUsers, el)
				// Accumulator names are compared as EXPANDED names, so two
				// declarations naming the same accumulators through different
				// prefixes agree, and two naming different namespaces do not
				// (mode-1514 vs mode-1515).
				toks := xmltree.Fields(v)
				exp := make([]string, 0, len(toks))
				for _, t := range toks {
					if strings.HasPrefix(t, "#") {
						exp = append(exp, t)
						continue
					}
					exp = append(exp, scopedName(c.pkgKey(el), clarkName(resolveQName(el, t))))
				}
				sort.Strings(exp)
				v = strings.Join(exp, " ")
			} else {
				v = xmltree.TrimSpace(v)
			}
			md.attrs[a] = v
		}
		md.name = c.modeKey(el, md.name)
		md.importPrec = c.importPrec
		ss.modeDecls[md.name] = append(ss.modeDecls[md.name], md)
		return nil
	}
}

// resolveModeDecls collapses every xsl:mode declaration collected during
// compilation into one effective ModeDef per mode name, populating ss.modes.
//
// Resolution is PER ATTRIBUTE and DEFERRED to the end of compilation, the same
// shape xsl:output uses: for each attribute the value comes from the
// declaration of highest import precedence that specifies it, and XTSE0545 is
// raised only when two declarations AT THAT precedence give different values.
// Doing it eagerly (comparing each new declaration against the previous one as
// it is compiled) reports a conflict that a later, higher-precedence
// declaration masks — mode-1513 and mode-1905 are exactly that case.
//
// INVARIANT: ss.modes is empty until this runs, so nothing that inspects
// ss.modes (modeDef, knownModeName, checkDeclaredModes) may run before it.
func resolveModeDecls(ss *Stylesheet) error {
	names := make([]string, 0, len(ss.modeDecls))
	for n := range ss.modeDecls {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		decls := ss.modeDecls[name]
		eff := &ModeDef{name: name, onNoMatch: "text-only-copy", attrs: map[string]string{}, el: decls[0].el}
		for _, d := range decls {
			if d.importPrec > eff.importPrec {
				eff.importPrec = d.importPrec
			}
		}
		for _, a := range modeDeclAttrs {
			// Pass 1: the highest import precedence at which ANY declaration
			// specifies this attribute. Pass 2: conflicts are only looked for
			// among the declarations at THAT precedence — a disagreement at a
			// lower precedence is masked, not an error (mode-1513/1905).
			best := -1
			for _, d := range decls {
				if _, ok := d.attrs[a]; ok && d.importPrec > best {
					best = d.importPrec
				}
			}
			if best < 0 {
				continue
			}
			var val string
			var at *xmltree.Node
			for _, d := range decls {
				v, ok := d.attrs[a]
				if !ok || d.importPrec != best {
					continue
				}
				if at == nil {
					val, at = v, d.el
				} else if v != val {
					return errAt(d.el, "err:XTSE0545: conflicting xsl:mode/@%s declarations for mode %q", a, showName(name))
				}
			}
			eff.attrs[a] = val
		}
		if v, ok := eff.attrs["on-no-match"]; ok {
			eff.onNoMatch = v
		}
		eff.visibility = eff.attrs["visibility"]
		ss.modes[name] = eff
	}
	return nil
}

// checkDeclaredModes implements XTSE3085: inside an xsl:package whose
// declared-modes attribute is (explicitly or by default) "yes", every mode
// referenced by an xsl:template/@mode or xsl:apply-templates/@mode — including
// the unnamed mode used implicitly (no @mode at all) or explicitly (#unnamed/
// #default) — must be declared by an xsl:mode declaration. The pseudo-modes
// #all and #current name no particular mode and are not checked.
func checkDeclaredModes(ss *Stylesheet, roots []*xmltree.Node) error {
	for _, r := range roots {
		if err := checkModeNames(r, func(name string) bool { return ss.modes[name] != nil }); err != nil {
			return err
		}
	}
	return nil
}

// checkModeNames is checkDeclaredModes for the module r, where known says
// whether a mode is declared.
func checkModeNames(r *xmltree.Node, known func(name string) bool) error {
	check := func(el *xmltree.Node, name string) error {
		if !known(name) {
			shown := name
			if shown == "" {
				shown = "#unnamed"
			}
			return errAt(el, "err:XTSE3085: mode %s is not declared by an xsl:mode declaration (declared-modes=yes)", shown)
		}
		return nil
	}
	var walk func(el *xmltree.Node) error
	walk = func(el *xmltree.Node) error {
		if el.Kind == xmltree.KindElement && isDataElement(el) {
			return nil
		}
		if el.Kind == xmltree.KindElement && el.Space() != NS {
			if m, ok := el.Attr(NS, "default-mode"); ok {
				if err := check(el, defaultModeName(el, m)); err != nil {
					return err
				}
			}
		} else if el.Kind == xmltree.KindElement {
			// @default-mode names a mode as well, used or not.
			if m, ok := el.AttrLocal("default-mode"); ok {
				if err := check(el, defaultModeName(el, m)); err != nil {
					return err
				}
			}
			isTemplateRule := el.Local() == "template"
			if isTemplateRule {
				if _, ok := el.AttrLocal("match"); !ok {
					isTemplateRule = false
				}
			}
			if isTemplateRule || el.Local() == "apply-templates" {
				if m, ok := el.AttrLocal("mode"); ok {
					for _, tok := range xmltree.Fields(m) {
						switch tok {
						case "#all", "#current":
							continue
						case "#unnamed":
							if err := check(el, ""); err != nil {
								return err
							}
						case "#default":
							if err := check(el, defaultModeWalk(el)); err != nil {
								return err
							}
						default:
							if err := check(el, resolveModeName(el, tok)); err != nil {
								return err
							}
						}
					}
				} else if err := check(el, defaultModeWalk(el)); err != nil {
					return err
				}
			}
		}
		for _, ch := range el.Children {
			if ch.Kind != xmltree.KindElement {
				continue
			}
			if err := walk(ch); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(r)
}

// defaultModeName is the mode a default-mode attribute of el names, "" the unnamed one.
func defaultModeName(el *xmltree.Node, m string) string {
	if m = xmltree.TrimSpace(m); m == "#unnamed" {
		return ""
	}
	return resolveModeName(el, m)
}

// knownModeName reports whether mode (already resolved to Clark form, or the
// empty string for #default) is a mode the stylesheet actually declares:
// named by an xsl:mode declaration, or the explicit @mode of some template.
// mode="#all" on a template does not itself declare any specific mode name
// (initial-mode-002, XTDE0045).
func (ss *Stylesheet) knownModeName(mode string) bool {
	if mode == "" {
		return true
	}
	if _, ok := ss.modes[mode]; ok {
		return true
	}
	for _, t := range ss.templates {
		if t.modeToks == nil {
			if t.mode == mode {
				return true
			}
			continue
		}
		for _, tok := range t.modeToks {
			if tok == mode {
				return true
			}
		}
	}
	return false
}

func (ss *Stylesheet) modeDef(mode string) *ModeDef {
	if m, ok := ss.modes[mode]; ok {
		return m
	}
	return &ModeDef{name: mode, onNoMatch: "text-only-copy"}
}

// modeTypedKind is the effective [xsl:]typed value of a mode, normalized:
// whitespace collapsed (match-227 writes typed=" yes "), the boolean synonyms
// folded onto "yes"/"no", and anything else — including the explicit
// "unspecified" — reported as "".
func modeTypedKind(md *ModeDef) string {
	if md == nil {
		return ""
	}
	typed, ok := md.attrs["typed"]
	if !ok {
		return "" // the switch's answer for an absent attribute, without the split
	}
	switch strings.Join(xmltree.Fields(typed), " ") {
	case "yes", "true", "1":
		return "yes"
	case "no", "false", "0":
		return "no"
	case "strict":
		return "strict"
	case "lax":
		return "lax"
	}
	return ""
}

// nodeIsTyped reports whether a node carries a real type annotation, i.e.
// anything other than xs:untyped / xs:untypedAtomic — the question both
// XTTE3100 and XTTE3110 turn on.
//
// Both halves of the annotation count. A validated element with COMPLEX
// content has no atomizable typed value and so leaves TypeAnno at 0, carrying
// its identity in SchemaType alone; an element a lax episode did not assess
// carries the xs:anyType sentinel there for the same reason. Reading only
// TypeAnno would call every one of those untyped.
func nodeIsTyped(n *xmltree.Node) bool {
	return n != nil && (n.TypeAnno() != 0 || n.SchemaType() != nil)
}

// applyTypedModeRewrites carries out the §6.6.3 provision that
// xsl:mode/@typed="strict"/"lax" attaches to the match patterns of every
// template rule applicable to such a mode, and raises XTSE3105 where strict
// finds no declaration.
//
// It runs LAST in the compile, after priorities and the streamability
// classification are settled, so that a rewrite cannot feed back into either
// (Pattern.TypedModeRewrite is careful not to change the test's kind for the
// same reason, but ordering makes it independent of that care).
//
// A template applicable to several modes is rewritten for each in turn. Two
// modes disagreeing about strictness over one shared pattern object would be
// ambiguous, but the rewrite is idempotent on names that DO resolve, so the
// ambiguity is confined to strict-vs-lax over an undeclared name — where
// strict's static error wins whichever order they are visited in.
func applyTypedModeRewrites(ss *Stylesheet) error {
	if !ss.feat.SchemaAware {
		return nil
	}
	for _, t := range ss.templates {
		if t.pattern == nil {
			continue
		}
		sn := schemaLookupFor(t.el)
		if sn == nil {
			continue
		}
		for name, md := range ss.modes {
			k := modeTypedKind(md)
			if (k != "strict" && k != "lax") || !t.matchesMode(name) {
				continue
			}
			if err := t.pattern.TypedModeRewrite(sn, k == "strict"); err != nil {
				return errAt(t.el, "%v", err)
			}
		}
	}
	return nil
}

// matchingTemplates returns all templates matching node in the given mode,
// best-first by (import precedence desc, priority desc, document order desc).
func (eng *engine) matchingTemplates(node *xmltree.Node, mode string) []*Template {
	// A mode whose rules all match by a node's kind alone is answered from
	// the memo of its kinds (modeKinds), built on the first call. The
	// memo's lookup is written out here (modeKinds is the same lookup for
	// the other readers): a mode answered by the walk pays no more than the
	// lookup, and one answered by the memo saves the call.
	p := eng.pat
	if p == nil {
		p = eng.patState()
	}
	mk := &p.unnamed
	if mode != "" {
		mk = p.namedKinds(mode)
	}
	if !mk.decided {
		mk.decide(eng, mode)
	}
	if mk.all {
		return mk.cands[xpath.MatchKind(node)]
	}
	rules := mk.rulesFor(node)
	if mk.index == nil && len(rules) < ruleIndexMin {
		// Too few for an index: those of another name are left out here, before
		// a context is made for the pattern of one.
		var buf [ruleIndexMin]*Template
		return eng.matchingTemplatesWalk(node, rulesNamed(buf[:0], rules, node.Local()), mk.shared.best)
	}
	return eng.matchingTemplatesWalk(node, rules, mk.shared.best)
}

// patState is the engine's per-run pattern-matching state (engine.pat): the
// minimal match Context of staticMatchCtx and the memo of matchingTemplates.
type patState struct {
	made   *xmltree.Node        // the tree bodyValue collected its value in, nil if in none (runTemplate)
	frag   *xmltree.Node        // a collector that has done its work, for the next (takeFrag)
	trys   int                  // the xsl:try whose content is being evaluated
	failed *failedVar           // the last one read within an xsl:try that does not contain its declaration
	iter   []*VarDef            // the parameters of the xsl:iterate being carried out
	next   *itrNext             // of an xsl:next-iteration that has been carried out, for the next one
	colls  map[string]collation // by the value of default-collation (defaultCollation)
	ctx    xpath.Context
	// unnamed is the memo of the unnamed mode, named those of the named
	// modes (see modeKinds).
	unnamed modeKinds
	named   map[string]*modeKinds
	// lastKinds is that of lastMode, the one asked for last.
	lastMode  string
	lastKinds *modeKinds
	// args is the argument stack of every context a pattern is matched in
	// (patArgs), nil until one is.
	args *xpath.ArgStack
	// pool holds the contexts patterns are matched in (takePattern).
	pool []*evalScratch
	// copied is copiedScope's memo (nothing to do with patterns: the
	// engine struct is full).
	copied copiedScopes
	// order is sortOrder's array.
	order []int
	// sorted is what an xsl:for-each sorted last.
	sorted      sortMemo
	orderAsPart bool // of sortOrder's last answer: see sortMemo.asPart
	// names holds the names xsl:element and xsl:attribute made (madeName).
	names    map[madeName]*xmltree.Name
	nameText []byte // madeName's array
	// tail is where a call in tail position leaves its arguments.
	tail tailState
	// ahead is what is known of the nodes the identity template comes to next.
	ahead copyAhead
	// lent is the tree whose elements the result may borrow, or 0 (lendSource).
	lent uint64
	// varKeys are the keys of variables in a namespace (varKey), by a hash of the name;
	// nil until there is one.
	varKeys *[varKeySlots]varKeyOf
	current struct { // the value of current() for node
		node *xmltree.Node
		set  xpath.Object
	}
	texts xmltree.TextArena // of the final result (appendLiteralText)
}

// patArgs is the run's argument stack for matching patterns: besides the
// scratch arrays it holds what the matcher remembers from one node to the
// next (xpath's sibling positions), which a context without a stack forgets.
func (eng *engine) patArgs() *xpath.ArgStack {
	st := eng.patState()
	if st.args == nil {
		st.args = xpath.NewArgStack()
		st.args.ShareTreeIDs(eng.treeIDs())
		st.args.ShareCallDepth(&eng.budget.calls)
	}
	return st.args
}

// modeKinds is matchingTemplates' answer for every kind of node in a mode
// whose template rules every one match by a node's kind alone
// (Template.ctxFree with Pattern.KindMask): the walk reads nothing of such
// a node but its kind, and the rules of a compiled stylesheet never change,
// so it is made once per stylesheet (modeRules), for a node of each kind
// (TestModeKindsMatchWalk), and a run keeps a copy. all is false for a mode
// with any other rule, which keeps the walk.
type modeKinds struct {
	decided bool
	all     bool
	cands   [8][]*Template // by xpath.MatchKind
	// shared holds the mode's rules and index files them, in the
	// stylesheet's first run once the mode has been asked for calls times
	// (rulesFor); picks is what the run has picked from its lists.
	shared *modeRules
	index  *ruleIndex
	picks  []rulePicks
	calls  int
}

// patState returns eng.pat, made on first use.
func (eng *engine) patState() *patState {
	if eng.pat == nil {
		eng.pat = new(patState)
	}
	return eng.pat
}

// namedKinds returns the memo slot of the named mode, made on first use.
func (p *patState) namedKinds(mode string) *modeKinds {
	if p.lastKinds != nil && p.lastMode == mode {
		return p.lastKinds
	}
	mk := p.named[mode]
	if mk == nil {
		if p.named == nil {
			p.named = map[string]*modeKinds{}
		}
		mk = new(modeKinds)
		p.named[mode] = mk
	}
	p.lastMode, p.lastKinds = mode, mk
	return mk
}

// modeKinds returns the memo of mode, or nil when its rules are walked.
func (eng *engine) modeKinds(mode string) *modeKinds {
	p := eng.patState()
	mk := &p.unnamed
	if mode != "" {
		mk = p.namedKinds(mode)
	}
	if !mk.decided {
		mk.decide(eng, mode)
	}
	if !mk.all {
		return nil
	}
	return mk
}

// decide fills mk for mode, from what the stylesheet has of it.
func (mk *modeKinds) decide(eng *engine, mode string) {
	mk.decided = true
	mr := eng.sheet.modeRules.of(mode)
	mr.once.Do(func() { mr.make(eng, mode) })
	mk.shared = mr
	if mk.all = mr.all; mk.all {
		mk.cands = mr.cands
	} else if mr.runs.Add(1) > 1 {
		mk.index = mr.ruleIndex()
	}
}

// make gathers the rules of mode and, when every one of them is kind-only, the
// walk's answer for a node of each kind. The lists are the walk's own, their
// capacity cut (a caller only reads them; an append would copy).
func (mr *modeRules) make(eng *engine, mode string) {
	// Only xsl:next-match and xsl:apply-imports go on to the other rules, and
	// only on-multiple-match="fail" asks whether there are any.
	mr.best = eng.sheet.NoNextMatch && eng.sheet.modeDef(mode).attrs["on-multiple-match"] != "fail"
	all := true
	for _, t := range eng.sheet.templates {
		if t.pattern == nil || !t.matchesMode(mode) {
			continue
		}
		mr.rules = append(mr.rules, t)
		if _, kindOnly := t.pattern.KindMask(); !t.ctxFree || !kindOnly {
			all = false
		}
	}
	mr.typed = modeTypedKind(eng.sheet.modes[mode])
	mr.copy = eng.makeCopyRules(mode, mr.rules)
	if !all {
		return
	}
	for k := range mr.cands {
		n := &xmltree.Node{Kind: xmltree.Kind(k)}
		if n.Kind == xpath.KindItem {
			n = itemText("", true)
		}
		c := eng.matchingTemplatesWalk(n, mr.rules, false)
		mr.cands[k] = c[:len(c):len(c)]
	}
	mr.all = true
}

// rulesNamed appends to dst the rules that a node of the local name may match.
func rulesNamed(dst, rules []*Template, local string) []*Template {
	for _, t := range rules {
		if t.lastName == "" || t.lastName == local {
			dst = append(dst, t)
		}
	}
	return dst
}

// matchingTemplatesWalk is matchingTemplates over the rules themselves; with best
// it returns no more than the first of the list.
func (eng *engine) matchingTemplatesWalk(node *xmltree.Node, rules []*Template, best bool) []*Template {
	// A pattern that reads no more of a context than its default element
	// namespace (Template.ctxFree) — node(), @*, text(), order, … — is
	// matched against the engine's one minimal Context (staticMatchCtx). The
	// first pattern that reads more hands the rest of the walk to
	// matchingTemplatesCtx, which checks out the evalEnv + Context pair such
	// patterns need; a call that meets only context-free patterns, the usual
	// one, so never touches the pool or the regex groups and sets up no
	// deferred restoration (which was a measurable share of every call).
	var cands []*Template
	var first *Template // the only match so far (cands stays nil until a second), or the best
	for i, t := range rules {
		if best && first != nil && !t.before(first) {
			continue // it need not be matched at all
		}
		if !t.ctxFree {
			return eng.matchingTemplatesCtx(node, rules[i:], best, first, cands)
		}
		// A pattern that reads only a node's kind (@*|node(), text(), *)
		// is answered from its kind mask; anything else is matched.
		if mask, kindOnly := t.pattern.KindMask(); kindOnly {
			if mask&(1<<xpath.MatchKind(node)) == 0 {
				continue
			}
		} else if ok, _ := t.pattern.Match(node, eng.staticMatchCtx(eng.templateDefaultNS(t))); !ok {
			continue
		}
		if first == nil || best {
			first = t
			continue
		}
		cands = another(cands, first, t)
	}
	return rankTemplates(first, cands)
}

// matchingTemplatesCtx is matchingTemplates from the template at index from
// on, the first whose pattern needs a context; first and cands are the
// matches so far.
func (eng *engine) matchingTemplatesCtx(node *xmltree.Node, rules []*Template, best bool, first *Template, cands []*Template) []*Template {
	sc := eng.takePattern()
	item := realItemOf(node)
	for _, t := range rules {
		if best && first != nil && !t.before(first) {
			continue
		}
		if t.ctxFree {
			if mask, kindOnly := t.pattern.KindMask(); kindOnly {
				if mask&(1<<xpath.MatchKind(node)) == 0 {
					continue
				}
			} else if ok, _ := t.pattern.Match(node, eng.staticMatchCtx(eng.templateDefaultNS(t))); !ok {
				continue
			}
			if first == nil || best {
				first = t
				continue
			}
			cands = another(cands, first, t)
			continue
		}
		ok, err := eng.matchPattern(&sc, t.pattern, node, item, t.el)
		if err != nil {
			if eng.circularPattern(err) {
				eng.givePattern(sc)
				return nil
			}
			continue
		}
		if !ok {
			continue
		}
		if first == nil || best {
			first = t
			continue
		}
		cands = another(cands, first, t)
	}
	eng.givePattern(sc)
	return rankTemplates(first, cands)
}

// another adds the match t to cands, which begin with first when there are two.
//
//go:noinline
func another(cands []*Template, first, t *Template) []*Template {
	if cands == nil {
		cands = append(make([]*Template, 0, 4), first)
	}
	return append(cands, t)
}

// circularPattern: an error in a pattern means "no match", a circularity does
// not (§5.5.4, last paragraph); it is kept for the caller to report.
func (eng *engine) circularPattern(err error) bool {
	if !strings.Contains(err.Error(), "XTDE0640") {
		return false
	}
	eng.pendingErr = err
	return true
}

// patternAnswer is what matching a pattern says of a node: with an error the
// node does not match, only a circularity is an error of the transformation
// (XSLT 3.0 §5.5.4), and so is a limit of this engine.
func patternAnswer(ok bool, err error) (bool, error) {
	if err == nil {
		return ok, nil
	}
	if msg := err.Error(); strings.Contains(msg, "XTDE0640") || strings.Contains(msg, "XPDY0130") ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false, err
	}
	return false, nil
}

// rankTemplates orders the matches of a matchingTemplates call best-first
// by (import precedence desc, priority desc, document order desc).
func rankTemplates(first *Template, cands []*Template) []*Template {
	if cands == nil {
		// Zero or one match: nothing to order (and no sort closure to
		// allocate). A single match is the template's own shared one-element
		// list when the compile set it up (Template.alone).
		if first == nil {
			return nil
		}
		if a := first.alone; len(a) == 1 && a[0] == first {
			return a[:1:1]
		}
		return []*Template{first}
	}
	slices.SortStableFunc(cands, func(a, b *Template) int {
		switch {
		case a.before(b):
			return -1
		case b.before(a):
			return 1
		}
		return 0
	})
	return cands
}

// takePattern lends a context for matching patterns that read more of it than
// staticMatchCtx has; givePattern takes it back. Each nested match (a predicate
// that applies templates) has one of its own.
func (eng *engine) takePattern() *evalScratch {
	st := eng.patState()
	if n := len(st.pool); n > 0 {
		sc := st.pool[n-1]
		st.pool = st.pool[:n-1]
		return sc
	}
	return eng.newEvalScratch(eng.patArgs(), true)
}

func (eng *engine) givePattern(sc *evalScratch) {
	if sc.captured() {
		return // a function item kept it
	}
	sc.ctx.Node, sc.ctx.CtxItem = nil, nil
	sc.env.current, sc.env.focusNode = nil, nil
	st := eng.patState()
	st.pool = append(st.pool, sc)
}

// matchPattern matches node, whose item is item, against the pattern p written on
// the stylesheet element el. A pattern has the static context an expression on that
// element has (setStaticContext: the default collation, the decimal formats, the
// static base URI, 1.0 behavior…); its focus is the node, there is no current
// output URI, and no captured substring (XSLT 3.0 §5.5.4, §5.3.4). A context a
// function item has kept is replaced.
func (eng *engine) matchPattern(sc **evalScratch, p *xpath.Pattern, node *xmltree.Node, item xpath.Item, el *xmltree.Node) (bool, error) {
	c := *sc
	if c.captured() {
		c = eng.newEvalScratch(eng.patArgs(), true)
		*sc = c
	}
	if c.el != el {
		if c.uniform && !c.scoped && c.el != nil && c.el.Parent == el.Parent && el.Parent != nil {
			// (The next rule of a module: as setStaticContext would find by
			// going up to the root.)
			if eng.sheet.hasXMLBase {
				c.ctx.BaseURI, c.ctx.BaseNode = "", el
			}
			c.el = el
		} else {
			eng.setStaticContext(c, el, evalOverride{})
		}
	}
	c.env.el, c.env.current, c.env.focusNode = el, node, nil
	ctx := &c.ctx
	ctx.Node, ctx.CtxItem = node, item
	ctx.ClearEvaluationState()
	groups := eng.regexGroups
	eng.regexGroups = nil
	eng.patternDepth++
	ok, err := p.Match(node, ctx)
	eng.patternDepth--
	if eng.pendingErr != nil && ofValue(eng.pendingErr) {
		eng.pendingErr = nil // of a global variable the pattern reads (§5.5.4)
	}
	eng.regexGroups = groups
	return ok, err
}

// staticMatchCtx returns the engine's minimal match Context, carrying only
// the default element namespace dns: all that a pattern for which
// xpath.Pattern.NeedsOnlyDefaultNS holds reads of a Context (and such a match
// neither writes to it nor keeps it, so the one value serves every match).
func (eng *engine) staticMatchCtx(dns string) *xpath.Context {
	p := eng.patState()
	p.ctx.DefaultElemNS = dns
	return &p.ctx
}

// builtinTemplate applies the built-in template rule for the mode's on-no-match.
// params/callerR are the with-params (and their evaluation context) supplied
// to the apply-templates/next-match/apply-imports instruction that fell
// through to this built-in rule: per XSLT §6.6, "If the built-in rule was
// invoked with parameters, those parameters are passed on in the implicit
// xsl:apply-templates instruction" — they are forwarded unevaluated to the
// rule's own recursive apply-templates over children, so a real template
// several built-in-rule hops down can still receive them (as-0601/0702/0703/
// 0901/1001/1101).
func (eng *engine) builtinTemplate(node *xmltree.Node, mode string, out *xmltree.Node, w *withParams) error {
	if w != nil {
		w.many = true
	}
	policy := eng.sheet.modeDef(mode).onNoMatch
	if item := node.RealItem(); item != nil && (policy == "" || policy == "text-only-copy" || policy == "shallow-skip") {
		// Of the items that are no nodes, these two process the members of an
		// array and do nothing for a function or map (§6.7.1, §6.7.5); the
		// others treat every item alike.
		switch item := item.(type) {
		case *xpath.Array:
			var items []xpath.Item
			for _, m := range item.Members() {
				items = append(items, xpath.Items(m)...)
			}
			return eng.applyToNodes(itemsAsNodes(items), mode, out, w)
		case *xpath.Function, *xpath.Map:
			return nil
		}
	}
	switch policy {
	case "deep-skip":
		// The DOCUMENT node is not skipped: the built-in rule for a document
		// node always processes its children, whatever the on-no-match policy
		// (W3C bug 30219/30220 — mode-1437a "deep skip should not skip
		// document node", next-match-034).
		if node.Kind == xmltree.KindDocument {
			return eng.applyToNodes(childrenOf(node), mode, out, w)
		}
		return nil
	case "fail":
		// XTDE0555 — spelled out so xsl:catch errors="err:XTDE0555" can select
		// it (mode-1425 catches exactly this error and recovers).
		return errAt(nil, "err:XTDE0555: no template rule matches %s, and on-no-match=\"fail\" is set for %s", xpath.DescribeValue(xpath.NodeSet{node}), modeLabel(mode))
	case "shallow-skip":
		if node.Kind == xmltree.KindElement || node.Kind == xmltree.KindDocument {
			// Attributes are also visited (a matching rule can transform them).
			if len(node.Attrs) > 0 {
				attrs := make(xpath.NodeSet, len(node.Attrs))
				copy(attrs, node.Attrs)
				if err := eng.applyToNodes(attrs, mode, out, w); err != nil {
					return err
				}
			}
			return eng.applyToNodes(childrenOf(node), mode, out, w)
		}
		return nil
	case "shallow-copy":
		return eng.shallowCopyAndRecurse(node, mode, out, w)
	case "deep-copy":
		if it := node.RealItem(); it != nil {
			return eng.emitSequenceValue(xpath.FromItems([]xpath.Item{it}), out)
		}
		return eng.emitNode(node, out, false, false)
	default: // text-only-copy (the classic XSLT built-ins)
		switch node.Kind {
		case xmltree.KindDocument, xmltree.KindElement:
			return eng.applyToNodes(childrenOf(node), mode, out, w)
		case xmltree.KindText, xmltree.KindAttribute:
			out.Append(eng.textNode(node.StringValue(), false))
		}
		return nil
	}
}

func (eng *engine) shallowCopyAndRecurse(node *xmltree.Node, mode string, out *xmltree.Node, w *withParams) error {
	if it := node.RealItem(); it != nil {
		return eng.emitSequenceValue(xpath.FromItems([]xpath.Item{it}), out) // as xsl:copy does
	}
	switch node.Kind {
	case xmltree.KindElement:
		// (Out of the run's slabs, with room for what the original has: copyNodeInstr.)
		el := eng.nodes.New()
		el.Kind, el.NameRef = xmltree.KindElement, node.NameRef
		el.Attrs, el.Children = eng.nodes.List(len(node.Attrs)), eng.nodes.List(len(node.Children))
		// The shallow copy is a COPY, so — exactly like xsl:copy, whose
		// semantics the built-in rule reproduces — it retains the original's
		// base-uri, but only when it is the raw, unwrapped result of an
		// @as-typed body (out.NoAtomicMerge); embedded as further complex
		// content it derives its base-uri from its new position instead
		// (base-uri-053's shallow-copy-elem2, which otherwise reported the
		// STYLESHEET's base URI).
		if out.NoAtomicMerge() {
			el.SetBase(retainedBase(el, node))
		}
		// The built-in shallow-copy rule IS an xsl:copy with
		// <xsl:apply-templates select="@*,node()"/> inside (XSLT 3.0 §6.7), so
		// the copy takes the original's namespace nodes exactly as xsl:copy
		// does (copy-namespaces="yes", the default). Without them each
		// constructed element had only the namespaces its own name and
		// attributes happened to need, and serialization re-declared a prefix
		// on every single element that used it instead of once where the
		// source declared it — correct-looking but a different infoset, and
		// several times the output size on a namespace-heavy document.
		eng.copyScope(el, node, out, true)
		out.Append(el)
		// The built-in shallow-copy rule applies templates to the attributes
		// as well as the children (a matching rule can transform them).
		if len(node.Attrs) > 0 {
			if err := eng.applyToNodes(node.Attrs[:len(node.Attrs):len(node.Attrs)], mode, el, w); err != nil {
				return err
			}
		}
		if err := eng.applyToNodes(childrenOf(node), mode, el, w); err != nil {
			return err
		}
		xmltree.FinishContent(el)
		return nil
	case xmltree.KindNamespace:
		// A copy of the node, as xsl:copy makes one.
		return eng.emitNode(node, out, false, false)
	case xmltree.KindDocument:
		if out.KeepDocItems() {
			// Same distinction xsl:copy draws for a document node: in a
			// discrete-sequence collector the copy must stay a real document
			// node (carrying the original's base-uri); as ordinary content it
			// flattens into its children, which is all a document node can do
			// there (base-uri-053's shallow-copy-doc2).
			d := &xmltree.Node{Kind: xmltree.KindDocument}
			d.SetBase(xpath.NodeBaseURI(node, ""))
			d.SetEphemeral(true)
			mergeUnparsed(d, node)
			if err := eng.applyToNodes(childrenOf(node), mode, d, w); err != nil {
				return err
			}
			if len(d.Attrs) > 0 || len(d.NSDecls()) > 0 {
				return errAt(nil, "err:XTDE0420: the content of a document node cannot contain an attribute or namespace node")
			}
			xmltree.FinishContent(d)
			out.Append(d)
			mergeUnparsed(out, node)
			return nil
		}
		// The content goes straight to out, where a sink may take it on its
		// way. It is a document's all the same: no attribute may be in it, and
		// an atomic value in it is not next to one outside (appendContent).
		attrs, ns := len(out.Attrs), len(out.NSDecls())
		apart(out)
		if err := eng.applyToNodes(childrenOf(node), mode, out, w); err != nil {
			return err
		}
		if len(out.Attrs) > attrs || len(out.NSDecls()) > ns {
			return errAt(nil, "err:XTDE0420: the content of a document node cannot contain an attribute or namespace node")
		}
		apart(out)
		return nil
	case xmltree.KindAttribute:
		if afterChild(out) {
			return errAt(nil, "err:XTDE0410: cannot copy an attribute after non-attribute content")
		}
		cp := eng.addAttr(out, node.NameRef, node.Value, 2)
		xmltree.CopyTypeInfo(cp, node)
	case xmltree.KindText, xmltree.KindComment, xmltree.KindPI:
		deepCopyNodes(node, out, &eng.nodes)
	}
	return nil
}

// apart keeps an atomic value at the end of out's content from being joined
// with one that follows: a zero-length text node stands between them until the
// content is finished.
func apart(out *xmltree.Node) {
	if n := len(out.Children); n > 0 && out.Children[n-1].Atomic() {
		out.Append(xmltree.NewText(""))
	}
}

// templateDefaultNS returns the template's xpath-default-namespace, walking
// only when the stylesheet declares one anywhere.
func (eng *engine) templateDefaultNS(t *Template) string {
	if !eng.sheet.hasXPathDefaultNS {
		return ""
	}
	return xpathDefaultNSWalk(t.el)
}

// matchesMode checks the template's @mode (a whitespace-separated list that
// may include #all/#default/#unnamed, pre-tokenized at compile time) against
// the mode of the current apply-templates.
func (t *Template) matchesMode(mode string) bool {
	if t.modeToks == nil {
		// Usually both unnamed: two empty strings are equal by their
		// lengths, without the memequal call the comparison makes.
		return len(t.mode) == len(mode) && (len(mode) == 0 || t.mode == mode)
	}
	for _, tok := range t.modeToks {
		switch tok {
		case "#all":
			if t.pkg == "" && !scopedMode(mode) {
				return true
			}
			if pk, _ := splitScoped(mode); pk == t.pkg {
				return true
			}
		case "#default", "#unnamed":
			if mode == "" {
				return true
			}
		default:
			if tok == mode {
				return true
			}
		}
	}
	return false
}

// resolveMode maps the #current/#default/#unnamed pseudo-modes to a real mode.
func (eng *engine) resolveMode(mode string) string {
	switch mode {
	case "#current":
		return eng.curMode
	case "#default", "#unnamed", "":
		return ""
	}
	return mode
}

// before reports whether t wins over u when both match a node (XSLT 3.0 §6.4).
func (t *Template) before(u *Template) bool {
	if t.importPrec != u.importPrec {
		return t.importPrec > u.importPrec
	}
	if t.priority != u.priority {
		return t.priority > u.priority
	}
	return t.order > u.order
}
