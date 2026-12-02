package xslt

import (
	"sync"
	"sync/atomic"
	"weak"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The frames of eng.applyStack are read by one instruction, xsl:next-match /
// xsl:apply-imports (nextMatch.exec), and a stylesheet without either never
// reads one; a template rule applied by invokeRuleFast then pushes none.
// Whether a stylesheet has one is recorded when the instruction is compiled
// (its hooks in instr_applyimports.go call noteApplyStackUse), under the
// principal root the compiler records for every module it gathers, used
// packages included (compiler.principalRoot = Stylesheet.principalRoot). The
// key is weak, like featureRegistry's, so a discarded stylesheet is
// collected. An engine decides once per run (engine.applyStackMode) and
// pushes whenever it cannot tell: a stylesheet without a principal root, or
// one such instruction compiled under none.

// applyStackRegistry maps the principal root of every stylesheet that
// compiled an xsl:next-match or xsl:apply-imports to true.
var applyStackRegistry sync.Map // weak.Pointer[xmltree.Node] -> true

// applyStackUnattributed is set when such an instruction was compiled under
// no principal root; every engine then pushes.
var applyStackUnattributed atomic.Bool

// noteApplyStackUse records that the stylesheet whose principal root is
// root compiled an xsl:next-match or xsl:apply-imports.
func noteApplyStackUse(root *xmltree.Node) {
	if root == nil {
		applyStackUnattributed.Store(true)
		return
	}
	weakStore(&applyStackRegistry, root, true)
}

// The engine's applyStackMode: undecided, push the frame, or none needed.
const (
	applyStackUndecided uint8 = iota
	applyStackPush
	applyStackSkip
)

// pushRuleFrame reports whether a template rule's frame is to be pushed on
// eng.applyStack, deciding it on the first call of the run.
func (eng *engine) pushRuleFrame() bool {
	if eng.applyStackMode == applyStackUndecided {
		eng.applyStackMode = applyStackSkip
		root := eng.sheet.principalRoot
		if root == nil || applyStackUnattributed.Load() {
			eng.applyStackMode = applyStackPush
		} else if _, ok := applyStackRegistry.Load(weak.Make(root)); ok {
			eng.applyStackMode = applyStackPush
		}
	}
	return eng.applyStackMode == applyStackPush
}
