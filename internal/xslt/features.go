package xslt

import (
	"runtime"
	"sync"
	"sync/atomic"
	"weak"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// Features are the optional XSLT 3.0 capabilities (§26) a stylesheet is
// compiled with. They belong to the compiled Stylesheet, not to the process:
// two stylesheets compiled with different Features can run side by side.
type Features struct {
	// SchemaAware: xsl:import-schema, [xsl:]validation and [xsl:]type, typed
	// nodes, system-property('xsl:is-schema-aware') = "yes".
	SchemaAware bool
	// BackwardsCompatible: genuine XSLT 1.0 behaviour where [xsl:]version is
	// below 2.0 (§3.9.1), instead of XSLT 3.0 rules.
	BackwardsCompatible bool
	// StrictStreaming: a construct declared streamable that the analysis
	// cannot prove guaranteed-streamable is XTSE3430, instead of running
	// with the whole document in memory.
	StrictStreaming bool
	// StreamingClaim is what system-property('xsl:supports-streaming')
	// reports. Streamed execution itself is always available.
	StreamingClaim bool
}

// DefaultFeatures are the Features of a compile that is not given any: the
// process-wide settings of SetSchemaAware, SetBackwardsCompatible,
// SetEnforceStreamability and SetStreamingClaim. Those setters exist for
// hosts that configure the whole process at once (the conformance harness);
// everything else passes Features with the compile (CompileWith).
func DefaultFeatures() Features {
	return Features{
		SchemaAware:         schemaAware.Load(),
		BackwardsCompatible: bcCompatClaim.Load(),
		StrictStreaming:     strmEnforce.Load(),
		StreamingClaim:      strmClaim.Load(),
	}
}

// featureRegistry maps the document node of every stylesheet module to the
// Features it was compiled with, so code that only holds a stylesheet node
// (validateTree, typeAvailable, …) finds them. The key is a weak pointer and
// the entry is removed when the tree is collected: a long-running host that
// compiles stylesheet after stylesheet must not keep every one of them alive.
var featureRegistry sync.Map // weak.Pointer[xmltree.Node] -> *featEntry

// featEntry is a registered module's Features with the weak key it is
// filed under. The entries are immutable once stored, so the one that
// answered last may be shared through lastFeatures.
type featEntry struct {
	key weak.Pointer[xmltree.Node]
	f   Features
	// module is the file of a module that is not the stylesheet's first one.
	module string
}

// lastFeatures is the entry featuresAt found last: a stylesheet's elements
// are asked module by module, so nearly every call is for the root of the
// call before. The key is weak, like the registry's, so the cache pins no
// tree; a collected root's key answers nil and the entry is simply missed.
var lastFeatures atomic.Pointer[featEntry]

// registerFeatures records f for the stylesheet module whose tree contains n.
func registerFeatures(n *xmltree.Node, f Features) { registerModule(n, f, "") }

// registerModule is registerFeatures for the module read from the given file.
func registerModule(n *xmltree.Node, f Features, file string) {
	root := rootOfNode(n)
	if root == nil {
		return
	}
	k := weak.Make(root)
	weakStore(&featureRegistry, root, &featEntry{key: k, f: f, module: file})
	// A root registered again (the same features, in practice) must not be
	// answered from the entry it replaced.
	if e := lastFeatures.Load(); e != nil && e.key == k {
		lastFeatures.CompareAndSwap(e, nil)
	}
}

// featuresAt returns the Features of the stylesheet el was written in, or the
// process-wide defaults for a node of no compiled stylesheet.
func featuresAt(el *xmltree.Node) Features {
	root := rootOfNode(el)
	if root == nil {
		return DefaultFeatures()
	}
	// The registry's key is a weak pointer, and making one is a runtime
	// call with a lock (several hundred instructions, twice per template
	// at compile time): the entry found last is tried first by the root
	// it names.
	if e := lastFeatures.Load(); e != nil && e.key.Value() == root {
		return e.f
	}
	if v, ok := featureRegistry.Load(weak.Make(root)); ok {
		e := v.(*featEntry)
		lastFeatures.Store(e)
		return e.f
	}
	return DefaultFeatures()
}

// moduleOf returns the file of the module el is written in, "" for the first one of a
// stylesheet, whose place only the host knows.
func moduleOf(el *xmltree.Node) string {
	if el != nil {
		if v, ok := featureRegistry.Load(weak.Make(rootOfNode(el))); ok {
			return v.(*featEntry).module
		}
	}
	return ""
}

// weakStore stores v under a weak key for root in m and removes the entry
// once root is no longer reachable. v must not reference root, or the entry
// would keep it alive.
func weakStore(m *sync.Map, root *xmltree.Node, v any) {
	k := weak.Make(root)
	if _, loaded := m.Swap(k, v); !loaded {
		runtime.AddCleanup(root, func(k weak.Pointer[xmltree.Node]) { m.Delete(k) }, k)
	}
}
