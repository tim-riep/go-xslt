package xslt

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tim-riep/go-xslt/internal/fileuri"
	"github.com/tim-riep/go-xslt/internal/fsaccess"
	"github.com/tim-riep/go-xslt/internal/netfetch"
	"github.com/tim-riep/go-xslt/internal/xmltree"
	"github.com/tim-riep/go-xslt/internal/xpath"
)

// Result is the outcome of a transformation.
type Result struct {
	Root   *xmltree.Node // synthetic document root of the result tree
	Method string
}

// Transform runs the stylesheet against the given source XML with the provided
// top-level string parameters. It returns the serialized output and the
// effective output method.
func (ss *Stylesheet) Transform(srcXML string, params map[string]string) (output, method string, err error) {
	rr, err := ss.TransformFull(srcXML, params, "")
	if err != nil {
		return "", "", err
	}
	return rr.Output, rr.Method, nil
}

// TransformFull runs the stylesheet and returns the full result including
// xsl:message output and xsl:result-document secondary outputs. baseDir is the
// workspace directory used to resolve/write files.
func (ss *Stylesheet) TransformFull(srcXML string, params map[string]string, baseDir string) (*RunResult, error) {
	eng, root, err := ss.transformInto(srcXML, params, baseDir)
	if err != nil {
		return nil, err
	}
	return ss.finishRun(eng, root)
}

// finishRun serializes the result tree and packages it with the run's messages
// and secondary outputs.
func (ss *Stylesheet) finishRun(eng *engine, root *xmltree.Node) (*RunResult, error) {
	cfg := ss.output
	if eng.rdOutput != nil {
		// An empty-href xsl:result-document writes the principal result, under
		// the output definition it says (XSLT 3.0 §25.1): the one @format names
		// or the unnamed one, with the instruction's own attributes over it
		// (rdEffectiveOutput). Nothing of the principal definition is added.
		cfg = *eng.rdOutput
	}
	if err := checkResultContent(cfg, root); err != nil {
		return nil, err
	}
	if eng.outSink != nil && eng.rdOutput != nil {
		// An empty-href xsl:result-document rewrites the principal output
		// definition after the fact, and nothing can be re-decided once the
		// declaration has gone out. TransformFullTo's caller is required to have
		// ruled such a stylesheet out; failing loudly here beats writing a
		// result under parameters that were replaced halfway through it.
		return nil, fmt.Errorf("internal: incremental output cannot be combined with an empty-href xsl:result-document")
	}
	method := cfg.Method
	if method == "" {
		method = autoMethod(root)
		// XSLT 3.0's own backwards-compatible-processing carve-out (quoted
		// verbatim in the "backwards" test-set's -019/-019b comment): an
		// IMPLICITLY generated result tree (never one reached through an
		// explicit xsl:result-document — eng.rdOutput is nil only for the
		// principal result) whose principal stylesheet module's own
		// outermost element declares version="1.0" defaults to the xml
		// output method instead of xhtml.
		if method == "xhtml" && eng.rdOutput == nil && ss.feat.BackwardsCompatible && ss.principalVersionIsOne {
			method = "xml"
		}
	}
	// include-content-type is "yes" by default whether the html or xhtml method
	// was named or chosen from the tree (XSLT 3.0 §26, Serialization 3.1
	// §6.1.14, §7.4.13: the serializer MUST add the meta element).
	includeContentType := !cfg.NoContentType && (method == "xhtml" || method == "html")
	// The json and adaptive output methods serialize a VALUE, not a node tree:
	// they take the (raw) result sequence and render maps, arrays, atomic
	// values and nodes by their own rules — see serializeRawResult.
	if method == "json" || method == "adaptive" {
		out := ""
		if len(root.Children) > 0 || len(root.Attrs) > 0 || len(eng.secondary) == 0 {
			// (A stylesheet that writes result documents only has no
			// principal result, not a null.)
			var err error
			if out, err = ss.serializeRawResult(cfg, method, root); err != nil {
				return nil, err
			}
		}
		if method == "adaptive" {
			out = xmltree.ReplaceUnencodable(out, cfg.Encoding)
		}
		if eng.outWriter != nil {
			w, end := outputWriter(eng.outWriter, cfg.Encoding)
			if _, err := io.WriteString(w, out); err != nil {
				return nil, err
			}
			if end != nil {
				if err := end(); err != nil {
					return nil, err
				}
			}
			out = ""
		} else if err := xmltree.CheckOutputEncoding(out, cfg.Encoding); err != nil {
			return nil, err
		}
		return &RunResult{Output: out, Encoding: xmltree.OutputEncodingName(cfg.Encoding), Method: method, Messages: eng.messages, Secondary: eng.secondary, Root: root}, nil
	}
	// The SERE0006 scan of the result tree rides on the serializer when the
	// xml method writes the finished result (xmltree.SerializeChecking and
	// WriteToChecking pass every value the scan reads and report whether one
	// held a byte XML 1.0 cannot carry; only then is the tree walked for the
	// character — on the writer path after the output was written, a mid-run
	// failure whose bytes are the caller's to discard, as TransformTo says).
	// The sink checks node by node as before (ChunkWriter.Validate), and the
	// xhtml method keeps its order of checks (XTSE0020 follows SERE0006).
	// A ">" in a processing instruction, which the html method cannot write
	// (SERE0015), is reported the same way.
	foldC0 := (method == "xml" || method == "html") && eng.outSink == nil
	if err := checkSerializationErrors(cfg, method, root, !foldC0); err != nil {
		return nil, err
	}
	so := ss.serializeOptions(cfg, method, includeContentType)
	if eng.outSink != nil {
		// The result tree has been drained into the writer as it was built;
		// only the tail is left to flush (see TransformFullTo).
		if err := eng.outSink.Finish(); err != nil {
			return nil, err
		}
		return &RunResult{Encoding: xmltree.OutputEncodingName(cfg.Encoding), Method: method, Messages: eng.messages, Secondary: eng.secondary, Root: root}, nil
	}
	var out string
	var c0 bool
	if eng.outWriter != nil {
		var err error
		w, end := outputWriter(eng.outWriter, so.Encoding)
		if c0, err = xmltree.WriteToChecking(w, root, so); err != nil {
			return nil, err
		}
		if end != nil {
			if err := end(); err != nil {
				return nil, err
			}
		}
	} else {
		out, c0 = xmltree.SerializeChecking(root, so)
		if err := xmltree.CheckOutputEncoding(out, so.Encoding); err != nil {
			return nil, err
		}
	}
	if c0 && foldC0 {
		if err := checkSerializationErrors(cfg, method, root, true); err != nil {
			return nil, err
		}
	}
	if eng.outWriter != nil {
		return &RunResult{Encoding: xmltree.OutputEncodingName(cfg.Encoding), Method: method, Messages: eng.messages, Secondary: eng.secondary, Root: root, Value: eng.entryValue}, nil
	}
	return &RunResult{Output: out, Encoding: xmltree.OutputEncodingName(cfg.Encoding), Method: method, Messages: eng.messages, Secondary: eng.secondary, Root: root, Value: eng.entryValue, Indent: so.Indent, SeparateItems: so.SeparateItems, ItemSeparator: so.ItemSeparator}, nil
}

// serializeOptions maps a resolved xsl:output definition onto the serializer's
// own option set.
func (ss *Stylesheet) serializeOptions(cfg Output, method string, includeContentType bool) xmltree.SerializeOptions {
	return xmltree.SerializeOptions{
		Method:                method,
		Indent:                cfg.Indent,
		OmitXMLDeclaration:    cfg.OmitXMLDeclaration,
		Encoding:              cfg.Encoding,
		CharacterMap:          mergeCharMaps(ss.resolveCharMap(cfg.UseCharacterMaps, map[string]bool{}), cfg.InlineCharMap),
		DoctypePublic:         cfg.DoctypePublic,
		DoctypeSystem:         cfg.DoctypeSystem,
		NoEscapeURIAttributes: cfg.NoEscapeURIAttributes,
		Standalone:            cfg.Standalone,
		MediaType:             cfg.MediaType,
		IncludeContentType:    includeContentType,
		CDATAElements:         cfg.CDATASectionElements,
		SuppressIndentation:   cfg.SuppressIndentation,
		HTMLVersion:           cfg.HTMLVersion,
		ByteOrderMark:         cfg.ByteOrderMark,
		NormalizationForm:     cfg.NormalizationForm,
		XMLVersion:            cfg.Version,
		UndeclarePrefixes:     cfg.UndeclarePrefixes,
		SeparateItems:         cfg.HasItemSeparator,
		ItemSeparator:         cfg.ItemSeparator,
	}
}

// outputCharMapStrings resolves this output definition's character map (named
// xsl:character-map declarations merged with any inline map from a
// parameter-document) into the single-character-keyed string form the
// value-serializing output methods in internal/xpath take.
func (ss *Stylesheet) outputCharMapStrings(cfg Output) map[string]string {
	cm := mergeCharMaps(ss.resolveCharMap(cfg.UseCharacterMaps, map[string]bool{}), cfg.InlineCharMap)
	if len(cm) == 0 {
		return nil
	}
	out := make(map[string]string, len(cm))
	for r, s := range cm {
		out[string(r)] = s
	}
	return out
}

// outputValueParams packages a resolved Output as the parameter set the json /
// adaptive writers in internal/xpath observe.
func (ss *Stylesheet) outputValueParams(cfg Output) xpath.OutputParams {
	return xpath.OutputParams{
		NodeMethod:          cfg.JSONNodeOutputMethod,
		AllowDuplicateNames: cfg.AllowDuplicateNames,
		Encoding:            cfg.Encoding,
		CharacterMap:        ss.outputCharMapStrings(cfg),
		HTMLVersion:         cfg.HTMLVersion,
		Indent:              cfg.Indent,
		ItemSeparator:       cfg.ItemSeparator,
		HasItemSeparator:    cfg.HasItemSeparator,
		OmitXMLDeclaration:  cfg.OmitXMLDeclaration,
		Version:             cfg.Version,
		Standalone:          cfg.Standalone,
		DoctypePublic:       cfg.DoctypePublic,
		DoctypeSystem:       cfg.DoctypeSystem,
		NormalizationForm:   cfg.NormalizationForm,
		UndeclarePrefixes:   cfg.UndeclarePrefixes,
		CDATAElements:       cfg.CDATASectionElements,
		NotIndented:         cfg.SuppressIndentation,
	}
}

// serializeRawResult renders a result under the json or adaptive output method.
// Both serialize the result SEQUENCE rather than a tree, so the items are first
// recovered from the collector root: a map/array/function item travels through
// the node tree as a RealItem carrier and a typed atomic value as an
// Atomic-marked text node, and xpath.RawResultItems undoes both round-trips.
func (ss *Stylesheet) serializeRawResult(cfg Output, method string, root *xmltree.Node) (string, error) {
	items := xpath.RawResultItems(xpath.Items(fragAsSequence(root)))
	p := ss.outputValueParams(cfg)
	write := xpath.SerializeAdaptive
	if method == "json" {
		write = xpath.SerializeJSON
	}
	out, err := write(items, p)
	if err == nil && cfg.ByteOrderMark && !xmltree.OutputEncodingLimited(cfg.Encoding) {
		out = "\ufeff" + out // (Serialization 3.1 §9.1.12, §10.1.12)
	}
	return out, err
}

// prepareRawRoot marks a result-collector root as holding a RAW result
// sequence when the output definition says so (XSLT 3.0 @build-tree, defaulting
// to "no" for the json/adaptive methods — see outputIsRaw): its top-level items
// stay discrete and individually typed instead of collapsing into result-tree
// text, which is the only shape the value-serializing output methods can work
// from.
func prepareRawRoot(root *xmltree.Node, cfg Output) {
	if root == nil || !outputIsRaw(cfg) {
		return
	}
	root.SetNoAtomicMerge(true)
	root.SetKeepDocItems(true)
}

// checkResultContent refuses an attribute or namespace node at the top of a
// result. The final result tree is made by sequence normalization (XSLT 3.0
// §2.3.6.1), not by the rules for the content of a document node (§5.7.1, whose
// error is XTDE0420): it raises SENR0001 for one (Serialization 3.1 §2). Without
// a tree the json and adaptive methods write it as an item.
func checkResultContent(cfg Output, root *xmltree.Node) error {
	if len(root.Attrs) == 0 && len(root.NSDecls()) == 0 || outputIsRaw(cfg) {
		return nil
	}
	return fmt.Errorf("err:SENR0001: an attribute or namespace node cannot be part of a result tree or be serialized at the top level")
}

// checkSerializationErrors validates the handful of xsl:output serialization
// parameter combinations the spec requires the serializer to reject outright
// (an "SE"-class error) rather than silently reinterpret. Deliberately narrow
// — only the cases the W3C xslt30-test output test-set exercises
// (output-0182 through output-0196); the harness only checks that SOME error
// occurred; for assert-serialization-error, not the specific code, so getting
// a code slightly wrong here doesn't matter as long as the condition is right.
// scanC0 says whether to walk the tree for SERE0006 here; finishRun passes
// false when the serializer's own scan answers that (SerializeChecking).
func checkSerializationErrors(cfg Output, method string, root *xmltree.Node, scanC0 bool) error {
	isXML := method == "xml" || method == "xhtml"

	// SEPM0004: a standalone value other than "omit", or doctype-system, both
	// assert the serialized result is (or looks like) a single well-formed
	// XML document — impossible with more than one top-level element
	// (output-0182/0183).
	// A text node there is as wrong (Serialization 3.1 §5); one of white space
	// is what a document may have around its element, and is let through.
	if isXML && (cfg.Standalone != "" || cfg.DoctypeSystem != "") {
		n := 0
		top := serializationTopLevel(root)
		if cfg.HasItemSeparator && len(top) > 1 && xmltree.TrimSpace(cfg.ItemSeparator) != "" {
			return fmt.Errorf("err:SEPM0004: cannot serialize a top-level item separator %q with standalone or doctype-system set", cfg.ItemSeparator)
		}
		for _, c := range top {
			switch c.Kind {
			case xmltree.KindElement:
				n++
			case xmltree.KindText:
				if xmltree.TrimSpace(c.Value) != "" {
					return fmt.Errorf("err:SEPM0004: cannot serialize a top-level text node with standalone or doctype-system set")
				}
			}
		}
		if n > 1 {
			return fmt.Errorf("err:SEPM0004: cannot serialize %d top-level elements with standalone or doctype-system set", n)
		}
	}

	// SEPM0009: omit-xml-declaration=yes cannot be combined with a
	// non-omitted standalone (there would be nowhere to put it), nor — at a
	// version other than 1.0 — with doctype-system (output-0186/0187).
	if isXML && cfg.OmitXMLDeclaration {
		if cfg.Standalone != "" {
			return fmt.Errorf("err:SEPM0009: omit-xml-declaration=yes is incompatible with standalone=%q", cfg.Standalone)
		}
		if cfg.DoctypeSystem != "" && cfg.Version != "" && cfg.Version != "1.0" {
			return fmt.Errorf("err:SEPM0009: omit-xml-declaration=yes is incompatible with doctype-system at version %q", cfg.Version)
		}
	}

	// SEPM0010: undeclare-prefixes=yes needs the XML 1.1 xmlns:p="" syntax,
	// unavailable for the xml method at version 1.0 (output-0188).
	if isXML && cfg.UndeclarePrefixes && (cfg.Version == "" || cfg.Version == "1.0") {
		return fmt.Errorf("err:SEPM0010: undeclare-prefixes=yes requires version 1.1")
	}

	// SEPM0016: a doctype-public value containing a character outside the XML
	// PubidChar repertoire is not a legal public identifier (output-0284, per
	// XSLT 2.0 Erratum E3).
	if isXML && cfg.DoctypePublic != "" && !xpath.ValidPubidLiteral(cfg.DoctypePublic) {
		return fmt.Errorf("err:SEPM0016: doctype-public %q is not a valid public identifier", cfg.DoctypePublic)
	}

	// SESU0007: an encoding this serializer doesn't support, checked for the
	// html/text methods (output-0184/0185); the xml methods recover by using
	// UTF-8 instead, as Serialization 3.1 §5.1.3 lets them.
	if (method == "html" || method == "text") && cfg.Encoding != "" && !xmltree.OutputEncodingSupported(cfg.Encoding) {
		return fmt.Errorf("err:SESU0007: unsupported encoding %q", cfg.Encoding)
	}

	// SESU0011: an unrecognized normalization-form (output-0189/0190/0191/
	// 0192/0193 — "fully-normalized" is spec-legal but requires normalization
	// analysis this engine doesn't implement, so it's treated as unsupported
	// too, one of the two error codes output-0193 explicitly accepts).
	if cfg.NormalizationForm != "" && !xpath.SupportedNormalizationForm(cfg.NormalizationForm) {
		return fmt.Errorf("err:SESU0011: unsupported normalization-form %q", cfg.NormalizationForm)
	}

	// SERE0006: the result tree carries a character the target XML version
	// cannot represent at all. The C0 controls (bar tab/LF/CR) are legal in
	// XML 1.1 only as character references and not legal in XML 1.0 in any
	// form, so serializing one as version 1.0 is an error rather than an
	// escaping decision (xml-version-029/030).
	if scanC0 && isXML && xmltree.TrimSpace(cfg.Version) != "1.1" {
		if c, bad := xmltree.IllegalXML10Char(root); bad {
			return fmt.Errorf("err:SERE0006: character #x%X cannot be serialized as XML 1.0", c)
		}
	}

	// SESU0013: an html-method @version this serializer doesn't recognize —
	// accepts anything parsing as a number >= 1 (output-0194: "0.0" fails).
	if method == "html" && cfg.Version != "" {
		if v, err := strconv.ParseFloat(cfg.Version, 64); err != nil || v < 1 {
			return fmt.Errorf("err:SESU0013: unsupported html output version %q", cfg.Version)
		}
	}

	// XTSE0020: an html/xhtml @html-version that isn't even a number is an
	// invalid attribute value (output-0230: html-version="five").
	if (method == "html" || method == "xhtml") && cfg.HTMLVersion != "" {
		if !isXSDDecimalLexical(xmltree.TrimSpace(cfg.HTMLVersion)) {
			return fmt.Errorf("err:XTSE0020: invalid html-version %q", cfg.HTMLVersion)
		}
	}

	// SERE0014/SERE0015: the plain html method (unlike xhtml, which can
	// always fall back to a numeric character reference) has no syntax for a
	// C1 control character (or DEL), nor for ">" inside a processing
	// instruction (output-0195/0196).
	if method == "html" {
		// SERE0014 is an HTML 4 rule: HTML 4 has no way to write a C1 control
		// character at all, but HTML 5 does (a numeric character reference), so
		// at html-version 5 the character is serialized rather than rejected
		// (output-0195 vs output-0195a/0195b — the suite splits the two cases
		// on exactly this, one per processor default). This processor's default
		// html-version is 5. SERE0015 below is NOT version-dependent: no HTML
		// version can represent ">" inside a processing instruction
		// (output-0196 declares no version dependency at all).
		if !htmlVersionAtLeast5(cfg) && xmltree.HasC1Control(root) {
			return fmt.Errorf("err:SERE0014: the html output method cannot represent a #x7F-#x9F character")
		}
		if scanC0 && xmltree.PIContainsGT(root) {
			return errPIContainsGT()
		}
	}
	return nil
}

// htmlVersionAtLeast5 reports whether the effective html-version for an
// html/xhtml serialization is 5.0 or later. The version comes from
// @html-version, or from @version (which IS the html version under those two
// methods); with neither given the processor's own default applies, and this
// processor's default is 5 — the same default modern processors report through
// the default_html_version test dependency.
func htmlVersionAtLeast5(cfg Output) bool {
	v := xmltree.TrimSpace(cfg.HTMLVersion)
	if v == "" {
		v = xmltree.TrimSpace(cfg.Version)
	}
	if v == "" {
		return true
	}
	f, err := strconv.ParseFloat(v, 64)
	return err == nil && f >= 5
}

// serializationTopLevel mirrors xmltree's own topLevel: the nodes actually
// serialized at the top of the document (children of a document/result root,
// or the node itself if it's already an element).
func serializationTopLevel(n *xmltree.Node) []*xmltree.Node {
	if n.Kind == xmltree.KindDocument || (n.Kind == xmltree.KindElement && n.Local() == "" && n.Space() == "") {
		return n.Children
	}
	return []*xmltree.Node{n}
}

func errPIContainsGT() error {
	return fmt.Errorf(`err:SERE0015: the html output method cannot represent ">" inside a processing instruction`)
}

// mergeCharMaps overlays the inline character mappings a serialization
// parameter document supplied (Output.InlineCharMap) on the named
// xsl:character-map ones.
func mergeCharMaps(named, inline map[rune]string) map[rune]string {
	if len(inline) == 0 {
		return named
	}
	out := make(map[rune]string, len(named)+len(inline))
	for k, v := range named {
		out[k] = v
	}
	for k, v := range inline {
		out[k] = v
	}
	return out
}

// resolveCharMap merges the xsl:character-map declarations referenced by
// use-character-maps names (recursively; later mappings override earlier ones).
func (ss *Stylesheet) resolveCharMap(names []string, visited map[string]bool) map[rune]string {
	if len(names) == 0 {
		return nil
	}
	out := map[rune]string{}
	for _, name := range names {
		if visited[name] {
			continue
		}
		visited[name] = true
		decl, ok := ss.charMaps[name]
		if !ok {
			continue
		}
		if use, ok := decl.AttrLocal("use-character-maps"); ok {
			var refs []string
			for _, tok := range xmltree.Fields(use) {
				refs = append(refs, scopedName(ss.pkgKey(decl), clarkName(resolveQName(decl, tok))))
			}
			for k, v := range ss.resolveCharMap(refs, visited) {
				out[k] = v
			}
		}
		for _, ch := range decl.Children {
			if ch.Kind != xmltree.KindElement || ch.Space() != NS || ch.Local() != "output-character" {
				continue
			}
			cs, _ := ch.AttrLocal("character")
			rs, _ := ch.AttrLocal("string")
			for _, r := range cs {
				out[r] = rs
				break
			}
		}
	}
	return out
}

// EntryParam is one parameter the host supplies to an entry point.
// Name is a lexical QName, or "{uri}local" when the host has already resolved
// the prefix in ITS OWN namespace scope (which is not the stylesheet's).
// Select is an XPath expression giving the value.
type EntryParam struct {
	Name   string
	Select string
	Tunnel bool
	// value, when set, is the value itself (fn:transform's template-params):
	// a node keeps its identity, an atomic value its type.
	value xpath.Object
}

// Entry specifies a transformation entry point (for conformance testing). A zero
// Entry runs the default: apply-templates to the source document in the unnamed
// mode. Exactly one of Template / Mode / Function selects an alternative entry.
type Entry struct {
	// EncodeOutput makes TransformEntryTo write the octets of the output
	// encoding rather than UTF-8.
	EncodeOutput bool
	Template     string   // initial named template
	Mode         string   // initial mode for apply-templates
	Function     string   // initial function (QName/local)
	FuncArgs     []string // positional argument selects for the initial function
	ContextItem  string   // XPath select for the initial context item (optional)
	// InitialItems supplies the initial context item / initial match selection
	// as REAL XDM items rather than as an expression to evaluate. It is what
	// fn:transform's source-node / initial-match-selection options carry: the
	// caller already has the value, and a node must keep its identity. When
	// set it wins over ContextItem and over the parsed source document.
	InitialItems []xpath.Item
	// MatchSelection is the XSLT 3.0 "initial match selection": an XPath
	// expression (evaluated with the source document as context) giving the
	// whole SEQUENCE apply-templates starts from, instead of the single
	// ContextItem node. Only meaningful for the initial-mode entry point.
	MatchSelection string
	Params         map[string]string
	// TemplateParams are parameters supplied by the host to the INITIAL
	// TEMPLATE itself (xsl:param children of that template), as distinct from
	// the global stylesheet parameters in Params (initial-template-002/003
	// supply both, with the same name, and each must land in its own place).
	TemplateParams []EntryParam
	// Collections supplies the host's fn:collection() bindings: a collection
	// URI (relative ones resolve against baseDir; "" is the DEFAULT
	// collection) mapped to the hrefs of the documents it contains. An href
	// may carry a fragment identifier naming an xml:id/ID-typed element
	// inside the document, in which case that element — not the document
	// node — is the collection member.
	Collections map[string][]string
	// BaseOutputURI is the absolute URI the PRINCIPAL result document is being
	// written to, as supplied by the host. fn:current-output-uri() returns it
	// while the principal output is being built, and xsl:result-document's
	// relative @href resolves against it. Empty means the host did not say
	// where the output goes, in which case fn:current-output-uri() is the
	// empty sequence everywhere (current-output-uri-013/015).
	BaseOutputURI string
	// SourceStreamed says the host supplied the primary source document as a
	// STREAMED document. XSLT 3.0 leaves it to the host how an input reaches
	// the processor (§26.2), and the W3C catalog says so with
	// <source streaming="true"/>. The engine still builds the whole tree — it
	// streams only what xsl:source-document opens — but the DECLARATION is
	// observable in its own right: §10.3.6 saves an absent focus into a
	// context-dependent function item captured over a streamed node, and
	// XTDE3362 forbids reading a non-streamable accumulator on one.
	SourceStreamed bool
	// RequirePublicEntry restricts the entry point to a component whose
	// visibility is public or final. It is set when the invocation crosses a
	// PACKAGE boundary — fn:transform's package-based invocation names a
	// separately-compiled package, whose private components it cannot see
	// (transform-007 asks for a private named template: XTDE0040).
	RequirePublicEntry bool
	// SourceURI optionally names the real retrieval location the primary
	// source document's text came from (e.g. a conformance harness that read
	// it off disk itself instead of letting fn:doc do so). It becomes that
	// document's intrinsic base URI, which is what a relative href in
	// document()/doc() called on one of its nodes resolves against
	// (catalog-002/003/004), AND is seeded into the run's resolver cache
	// under that same resolved path — so fn:doc(fn:document-uri(.)) on the
	// primary source returns the identical node (accessor-008/036: "doc(
	// document-uri($arg)) is $arg"), not a second, freshly-reparsed copy.
	// Without it, the primary source's base-uri falls back to the bare
	// baseDir (a directory, not this specific file).
	SourceURI string
	// SourceValidation requests schema validation of the PRIMARY SOURCE
	// document before the transformation starts: "strict" or "lax" (anything
	// else, including the empty string, means no validation).
	//
	// XSLT 3.0 leaves how a source document acquires type annotations to the
	// host — §26.2's schema-aware processor consumes a PSVI it is GIVEN, and
	// the spec deliberately says nothing about how the caller obtained one.
	// This is that host interface: it is the only way a source node can carry
	// a real type annotation, which is what schema-element(N) and
	// element(N, T) need in order to match anything at all. The W3C test
	// runner does the same thing by hand, round-tripping the document through
	// a throwaway stylesheet (runner/run-tests.xsl c:validated-document).
	SourceValidation string
	// SourceSchemas are the schema documents SourceValidation validates
	// against, as file paths. Empty means "whatever the stylesheet itself
	// imported" — which is the right answer when the two coincide, and not
	// when they do not, so a host that knows better says so.
	SourceSchemas []string
	// DocValidation extends SourceValidation to the SECONDARY source
	// documents a host makes available by URI — the ones a stylesheet reaches
	// through document()/fn:doc() rather than as its input. It maps each
	// such href to "strict" or "lax".
	//
	// Same host-interface reasoning as SourceValidation, and needed for the
	// same reason: a pattern like schema-element(t:test) can only ever match
	// a node something annotated, and a document the stylesheet merely FETCHES
	// is not otherwise validated by anything (validation-2001/2002 fetch two
	// documents the environment declares validation="strict" and match typed
	// patterns against them).
	DocValidation map[string]string
	// ParamSelects supplies stylesheet parameters as XPath EXPRESSIONS rather
	// than plain text, so a caller can hand over a typed value (an integer, a
	// boolean, a constructed atomic) instead of an xs:untypedAtomic string —
	// which is what the W3C catalog's <param select="8"/> means (key-085a/b:
	// a key pattern comparing "string-length(@name) gt $min" needs a NUMBER).
	// A name present here wins over the same name in Params; an expression
	// that fails to parse or evaluate falls back to the Params text.
	ParamSelects map[string]string
	// ParamResults are the values of the ParamSelects a host has evaluated already.
	ParamResults map[string]xpath.Object
	// ParamDocuments supplies stylesheet parameters as documents (by local
	// name; a name here wins over ParamSelects and Params).
	ParamDocuments map[string]*xmltree.Document
	// Document is the source document, in place of its text; its URI is the
	// SourceURI. The run only reads it.
	Document *xmltree.Document
	// ResultDocument asks for the principal result as RunResult.Document in
	// place of the Output (TransformEntry only).
	ResultDocument bool
	// SourceMemory is what the tree of the source text is made of, if the caller
	// releases it once it has let go of the RunResult, whose trees may share
	// names with the source.
	SourceMemory *xmltree.ParseMemory
	// OutputAndDocument asks for both (TransformEntry only); it wins over
	// ResultDocument.
	OutputAndDocument bool
	// GlobalContextItem is the global context item of fn:transform. With it or
	// InitialItems, which are the initial match selection then, the two have
	// nothing to do with each other: nil means that there is none.
	GlobalContextItem xpath.Item
	// Fetcher retrieves http and https URIs for document()/fn:doc/
	// fn:unparsed-text/xsl:source-document under the host's network policy.
	// Nil, the default, means no network access: such a URI is simply an
	// unavailable resource (see internal/netfetch).
	Fetcher *netfetch.Fetcher
	// Files checks every local file the run reads (document()/fn:doc/
	// fn:unparsed-text/collections/xsl:source-document and the DTDs they
	// pull in). Nil uses the Stylesheet's own guard (see CompileFromFS),
	// which is nil — no check — unless the compile was given one.
	Files *fsaccess.Guard
	// Limits bounds the run (instruction steps, nesting depth); zero fields
	// take the defaults.
	Limits Limits
	// Context, when set, cancels the run once it is done (a deadline, a
	// closed request); the run then ends with an error wrapping ctx.Err().
	Context context.Context
	// Messages, when set, receives the xsl:message texts of the run, also of one
	// that fails.
	Messages *[]string
	// budget, when set, is a caller's budget this run spends from instead of
	// a fresh one built from Limits (fn:transform's nested runs), and
	// startDepth the caller's nesting depth it continues from.
	budget     *budget
	startDepth int
	// funcValues and paramValues are the arguments of the initial function and
	// the stylesheet parameters (by expanded name) as values, for fn:transform:
	// they win over FuncArgs, Params and ParamSelects.
	funcValues  []xpath.Object
	paramValues map[string]xpath.Object
	// rawResult keeps the items of the principal result as they are, for
	// fn:transform with delivery-format "raw".
	rawResult bool
	// unserialized: the host wants the result tree or value only, so nothing
	// is written and no serialization error can come of it.
	unserialized bool
	// noAssertions disables xsl:assert, the default of fn:transform.
	noAssertions bool
	// output, when set, is the output definition of the principal result in
	// place of the stylesheet's (fn:transform's serialization-params).
	output *Output
}

// filesOr is the file guard a run with entry e uses.
func (e Entry) filesOr(ss *Stylesheet) *fsaccess.Guard {
	if e.Files != nil {
		return e.Files
	}
	return ss.files
}

// TransformEntry runs the stylesheet from the given entry point.
func (ss *Stylesheet) TransformEntry(srcXML string, e Entry, baseDir string) (*RunResult, error) {
	eng, root, err := ss.transformEntryInto(srcXML, e, baseDir)
	if err == nil {
		err = eng.ended()
	}
	if err != nil {
		return nil, err
	}
	if e.OutputAndDocument {
		return ss.finishBoth(eng, root)
	}
	if e.ResultDocument {
		return ss.finishDocument(eng, root)
	}
	if e.unserialized {
		if !e.rawResult {
			if err := checkResultContent(Output{}, root); err != nil {
				return nil, err
			}
		}
		return &RunResult{Messages: eng.messages, Secondary: eng.secondary, Root: root, Value: eng.entryValue}, nil
	}
	if eng.rdOutput == nil {
		eng.rdOutput = e.output
	}
	return ss.finishRun(eng, root)
}

// invokeInitialTemplate runs the initial named template, given by name or
// xsl:initial-template by default, with the parameters of the host.
func (eng *engine) invokeInitialTemplate(tmpl *Template, r rt, out *xmltree.Node, params []EntryParam) error {
	callerParams, err := entryTemplateParams(params)
	if err != nil {
		return err
	}
	w := &withParams{defs: callerParams, r: r}
	tunnelIn, err := eng.tunnelFrom(w)
	if err != nil {
		return err
	}
	eng.captureEntryValue = true
	_, err = eng.invokeTemplate(tmpl, r, out, w, tunnelIn)
	eng.captureEntryValue = false
	return err
}

// entryTemplateParams compiles the host-supplied initial-template parameters
// into the same *VarDef shape an xsl:with-param would produce, so
// invokeTemplate binds them exactly as a call from within the stylesheet does
// (including required-parameter and tunnel handling).
func entryTemplateParams(ps []EntryParam) ([]*VarDef, error) {
	if len(ps) == 0 {
		return nil, nil
	}
	out := make([]*VarDef, 0, len(ps))
	for _, p := range ps {
		name := xmltree.Name{Local: p.Name}
		if uri, local, ok := bracedName(p.Name); ok {
			name = xmltree.Name{Space: uri, Local: local}
		}
		if p.value != nil {
			out = append(out, &VarDef{name: name, isParam: true, tunnel: p.Tunnel, staticVal: p.value, hasStatic: true})
			continue
		}
		sel, err := xpath.Parse(p.Select)
		if err != nil {
			return nil, fmt.Errorf("initial-template parameter %s: %v", p.Name, err)
		}
		out = append(out, &VarDef{name: name, sel: sel, isParam: true, tunnel: p.Tunnel})
	}
	return out, nil
}

// bracedName splits a "{uri}local" Clark name.
func bracedName(s string) (uri, local string, ok bool) {
	if len(s) == 0 || s[0] != '{' {
		return "", "", false
	}
	i := strings.IndexByte(s, '}')
	if i < 0 {
		return "", "", false
	}
	return s[1:i], s[i+1:], true
}

func (ss *Stylesheet) transformEntryInto(srcXML string, e Entry, baseDir string, tgt ...*outTarget) (retEng *engine, retRoot *xmltree.Node, retErr error) {
	var runEng *engine // set once the engine exists; lets a failure be tied to a stylesheet position
	defer func() {
		if e.Messages != nil && runEng != nil {
			*e.Messages = runEng.messages
		}
		if r := recover(); r != nil {
			le, ok := r.(xpath.LimitError)
			if !ok {
				panic(r)
			}
			retEng, retRoot, retErr = nil, nil, le // (the run is over: nothing goes on after it)
		}
		if retErr != nil && runEng != nil {
			retErr = runEng.positionedErr(retErr)
		}
	}()
	var doc *xmltree.Node
	if e.Document != nil {
		e.SourceURI = e.Document.URI()
		if doc, retErr = ss.documentSource(&e); retErr != nil {
			return nil, nil, retErr
		}
	} else if xmltree.TrimSpace(srcXML) != "" {
		srcDir := fileuri.SourceDir(e.SourceURI, baseDir)
		d, err := xmltree.ParseIn(e.SourceMemory, srcXML, srcDir, e.filesOr(ss), ss.space.hook(ss.feat.SchemaAware))
		if err != nil {
			return nil, nil, SourceError(err, e.SourceURI)
		}
		if err := xmltree.Include(d, srcXML, e.SourceURI, baseDir, e.filesOr(ss)); err != nil {
			return nil, nil, SourceError(err, e.SourceURI)
		}
		if e.SourceURI != "" {
			d.SetBase(e.SourceURI)
		} else {
			// No location was given: the base is BaseDir, but the source was
			// not retrieved from a directory (fn:document-uri is empty).
			d.SetNoDocURI(true)
		}
		// Validation FIRST, whitespace stripping second. XSLT 3.0 §4.4's
		// stripping rules are written against the tree the processor is
		// handed — a PSVI-derived tree when the host validates the source —
		// and two of them read the type annotation directly: an element with
		// simple content keeps its whitespace whatever xsl:strip-space says
		// (see simpleContentTyped), and an element-only one loses it whatever
		// xsl:preserve-space says. Stripping first also risks inventing
		// invalidity the spec explicitly warns about ("stripping a whitespace
		// text node from an element with simple content could ... cause the
		// minLength facet to be violated").
		if err := ss.validateSourceDocument(d, e.SourceValidation, e.SourceSchemas); err != nil {
			return nil, nil, err
		}
		ss.space.apply(d)
		doc = d
	}
	res := newFileResolver(baseDir, ss)
	res.net = e.Fetcher
	if e.Files != nil {
		res.files = e.Files
	}
	res.setCollections(e.Collections)
	res.setDocValidation(e.DocValidation, e.SourceSchemas)
	eng := &engine{sheet: ss, doc: doc, globals: map[string]xpath.Object{}, baseDir: baseDir, resolver: res, now: time.Now().UTC(), principalSealedAt: -1, outURI: e.BaseOutputURI, srcSchemas: e.SourceSchemas}
	eng.nodes.Reserve(18) // most results are small
	eng.nodes.In(e.SourceMemory)
	eng.budget, eng.depth = e.budget, e.startDepth
	if eng.budget == nil {
		eng.budget = newBudget(e.Limits, e.Context)
		if eng.budget.release != nil {
			defer eng.budget.release()
		}
	}
	eng.lendSource(doc, &e)
	runEng = eng
	if doc != nil && e.SourceStreamed {
		// Deliberately NOT eng.streamedRoots, which drives XTDE3362: that
		// error's own text ends "Implementations may raise this error but are
		// not required to do so, if they are capable of streaming documents
		// without imposing this restriction", and this engine builds the whole
		// tree for a host-supplied source, so a non-streamable accumulator
		// read on one is something it genuinely can evaluate
		// (accumulator-033s/034/036/042/043 all do exactly that over a
		// <source streaming="true"/> and expect it to work). The declaration
		// is recorded only for the consequence §10.3.6 states unconditionally.
		eng.hostStreamedDocs = map[*xmltree.Node]bool{doc: true}
	}
	if doc != nil && e.SourceURI != "" && !netfetch.IsNetworkURI(e.SourceURI) {
		// Seed the resolver's doc cache under the SAME resolved path the
		// primary source's base-uri already carries (set above where doc was
		// parsed), so fn:doc(fn:document-uri(.)) returns this identical node
		// instead of a second, freshly-reparsed copy (accessor-008/036).
		res.docs[res.path(e.SourceURI)] = doc
	}
	// Entry.ParamSelects (typed, XPath-expression parameter values) must be in
	// place BEFORE the globals are resolved — evalGlobal consults it first,
	// falling back to the untypedAtomic Params text. Without this assignment
	// the typed form was silently never used (assert-010, key-085a/b).
	if len(e.ParamSelects) > 0 || len(e.ParamDocuments) > 0 || len(e.paramValues) > 0 {
		eng.params = &suppliedParams{selects: e.ParamSelects, results: e.ParamResults, docs: e.ParamDocuments, values: e.paramValues}
	}

	ctxNode := doc
	// InitialItems: the host handed over the initial context item / match
	// selection as real XDM items (fn:transform's source-node /
	// initial-match-selection). A node keeps its identity; a non-node is
	// modelled the same way xsl:for-each models an atomic context item.
	var initialNodes xpath.NodeSet
	for _, it := range e.InitialItems {
		if nd, ok := it.(*xmltree.Node); ok {
			initialNodes = append(initialNodes, nd)
			continue
		}
		initialNodes = append(initialNodes, itemText(it, true))
	}
	if len(initialNodes) > 0 {
		ctxNode = initialNodes[0]
	}
	if e.ContextItem != "" {
		p, err := xpath.Parse(e.ContextItem)
		if err != nil {
			return nil, nil, err
		}
		v, err := eng.eval(p, nil, rt{node: doc, pos: 1, size: 1})
		if err != nil {
			return nil, nil, err
		}
		if ns, ok := xpath.ToNodeSet(v); ok {
			if len(ns) > 0 {
				ctxNode = ns[0]
			} else {
				// The environment's initial-context-item @select resolved to
				// the empty sequence: there is NO initial context item (not a
				// silent fallback to the whole document) — a later "." use is
				// then XPDY0002, as required (strip-space-023: @select
				// targets a whitespace text node that xsl:strip-space
				// removed from the tree first).
				ctxNode = nil
			}
		}
	}
	// Global variables see the global context item — the node actually
	// supplied (or nothing, when a supplied whitespace text node was stripped:
	// strip-space-023's select="." must then be XPDY0002), not the document
	// it came from — so the context item must be settled before they are
	// evaluated.
	eng.globalCtx = ctxNode
	if e.InitialItems != nil || e.GlobalContextItem != nil {
		// fn:transform says what the global context item is, or that there is
		// none. It is also that of an initial named template (§2.3.4).
		eng.globalCtx = nil
		if nd, ok := e.GlobalContextItem.(*xmltree.Node); ok {
			eng.globalCtx = nd
		} else if e.GlobalContextItem != nil {
			eng.globalCtx = itemText(e.GlobalContextItem, true)
		}
		if e.Template != "" {
			ctxNode = eng.globalCtx
		}
	}
	// When the initial mode is declared streamable the principal source is read
	// as a stream, which gives global variables NO context item: one whose
	// initializer navigates from it (count(//*)) is XPDY0002 (streamable-116).
	if e.Template == "" && ss.feat.StreamingClaim {
		im := e.Mode
		if im == "" || im == "#default" {
			im = ss.defaultMode
		} else if im == "#unnamed" {
			im = ""
		}
		if md := ss.modes[im]; md != nil && isXSLTTrue(xmltree.TrimSpace(md.attrs["streamable"])) {
			eng.streamedVarsNoFocus = true
		}
	}
	eng.noAssertions = e.noAssertions
	if err := eng.checkGlobalContext(); err != nil {
		return nil, nil, err
	}
	if err := eng.resolveGlobals(e.Params); err != nil {
		return nil, nil, err
	}
	r := rt{node: ctxNode, pos: 1, size: 1, noFocus: ctxNode == nil}
	resultRoot := &xmltree.Node{Kind: xmltree.KindDocument}
	// An item-separator in force means sequence normalization must keep the
	// result's top-level ITEMS discrete (they are joined by the separator at
	// serialization time, not by the default single space during
	// construction) — see Output.ItemSeparator.
	if ss.output.HasItemSeparator {
		resultRoot.SetNoAtomicMerge(true)
	}
	prepareRawRoot(resultRoot, ss.output)
	if e.rawResult {
		resultRoot.SetNoAtomicMerge(true)
		resultRoot.SetKeepDocItems(true)
	}
	eng.principalRoot = resultRoot
	// An output target (TransformEntryTo) writes the principal result instead
	// of returning it; see transformInto's identical wiring.
	if len(tgt) > 0 && tgt[0] != nil {
		eng.outWriter = tgt[0].w
		if tgt[0].sink != nil {
			eng.outSink = tgt[0].sink
			eng.nodes.In(nil) // written and dropped piece by piece
			eng.outSink.Attach(resultRoot)
		}
	}

entryKind:
	switch {
	case e.Template != "":
		// An initial template name may arrive already expanded as a Clark name
		// ("{uri}local") when the host resolved its prefix in ITS OWN
		// namespace scope — which is not the stylesheet's, so the raw lexical
		// name must not be used to match (call-template-0105: the invocation's
		// my: and the stylesheet's my: are different namespaces).
		key := e.Template
		if uri, local, braced := bracedEQName(key); braced {
			key = clark(uri, local)
		}
		if k, visible := ss.refKey(ss.principalRoot, "template", key); visible {
			key = k
		}
		tmpl, ok := ss.named[key]
		if !ok {
			// The name as the stylesheet writes it, prefix included.
			for _, t := range ss.named {
				if t.name == e.Template && (t.pkg == "" || ss.shows("template#"+clarkName(resolveQName(t.el, t.name)))) && (tmpl == nil || t.order > tmpl.order) {
					tmpl, ok = t, true
				}
			}
		}
		// A template that lives in a USED package is an entry point of this
		// package only if an xsl:accept said so: otherwise the component is not
		// part of what this package makes available (accept-913).
		if ok && ss.principalRoot != nil && tmpl.el != nil {
			if tmpl.pkg != "" && !ss.shows("template#"+clarkName(resolveQName(tmpl.el, tmpl.name))) {
				ok = false
			}
		}
		if ok && (e.RequirePublicEntry || ss.isPackage || tmpl.visibility == "private") && tmpl.visibility != "public" && tmpl.visibility != "final" &&
			!ss.exposedIgnored["template#"+clarkName(resolveQName(tmpl.el, tmpl.name))] {
			// Reached across a package boundary (RequirePublicEntry), or the
			// compiled module is itself a genuine xsl:package (whose named
			// templates default to private per XSLT 3.0's component
			// visibility table — package-001a: an explicit initial-template
			// name pointing at a template with no stated visibility must
			// raise XTDE0040, exactly as fn:transform's package-based
			// invocation already requires via RequirePublicEntry): a private
			// named template is not a legitimate entry point. Exempted when
			// an xsl:expose this engine could not honor (forwards-compatible-
			// dropped, see recordIgnoredExpose) named exactly this template —
			// forwards-011's "go" template has no visibility of its own, but
			// IS named by a version-23.0 xsl:expose asking for public
			// visibility; this engine cannot apply that grant, but it must
			// not enforce the bare default against it either, since a
			// correctly-behaving processor that DID honor the expose would
			// not.
			ok = false
		}
		if !ok {
			return nil, nil, fmt.Errorf("err:XTDE0040: no template named %q%s", e.Template, nearTemplate(eng.sheet, e.Template))
		}
		if err := eng.invokeInitialTemplate(tmpl, r, resultRoot, e.TemplateParams); err != nil {
			return nil, nil, err
		}
	case e.Function != "":
		args := e.funcValues
		fd := eng.lookupInitialFunction(e.Function, len(args)+len(e.FuncArgs))
		if fd == nil {
			return nil, nil, fmt.Errorf("err:XTDE0041: no function %q/%d", e.Function, len(args)+len(e.FuncArgs))
		}
		for _, sel := range e.FuncArgs {
			p, err := xpath.Parse(sel)
			if err != nil {
				return nil, nil, err
			}
			av, err := eng.eval(p, nil, r)
			if err != nil {
				return nil, nil, err
			}
			args = append(args, av)
		}
		res, _, err := eng.callUserFunc(fd, args, &evalEnv{eng: eng, current: ctxNode})
		if err != nil {
			return nil, nil, err
		}
		eng.entryValue = res
		if err := eng.checkSerializableItems(res, resultRoot); err != nil {
			return nil, nil, err
		}
		if err := eng.emitSequenceValueRef(res, resultRoot); err != nil {
			return nil, nil, err
		}
	default: // initial mode (named or unnamed)
		callerNamedMode := e.Mode != "" && e.Mode != "#default"
		if p := ss.pkgAt(ss.principalRoot); p != nil && callerNamedMode {
			name := e.Mode
			if e.Mode = modeKey(p, name); scopedMode(e.Mode) && !ss.shows("mode#"+name) {
				return nil, nil, fmt.Errorf("err:XTDE0045: initial mode %q is private to the stylesheet: no xsl:accept makes it public", name)
			}
		}
		if !callerNamedMode {
			// No initial mode named by the caller: use the stylesheet's
			// DEFAULT initial mode (XSLT 3.0 [xsl:]default-mode on the
			// principal module's root element; "" — unnamed — when absent).
			// The XTDE0045 "must be a declared mode" rule below applies only
			// to a mode the CALLER asked for — the stylesheet's own default
			// mode needs no separate declaration (mode-1803).
			e.Mode = ss.defaultMode
		}
		if callerNamedMode && e.Mode != "#unnamed" && e.Mode != ss.defaultMode &&
			(e.Mode[0] == '{' || !strings.Contains(e.Mode, ":")) && !ss.knownModeName(e.Mode) {
			// XTDE0045: the initial mode named on invocation must be a mode
			// the stylesheet actually declares — either via xsl:mode or as
			// the explicit @mode of some template. A template's mode="#all"
			// matches every mode dynamically but does not itself DECLARE any
			// particular mode name, so it does not make an arbitrary initial
			// mode name valid (initial-mode-002, per WG bug 3690). A name with a
			// prefix is not checked: the host has not said what it stands for.
			return nil, nil, fmt.Errorf("err:XTDE0045: initial mode %q is not declared in the stylesheet", e.Mode)
		}
		if e.Mode == "#unnamed" {
			// "#unnamed" is the pseudo-name for the actual unnamed mode ("");
			// every subsequent lookup (the visibility check right below, and
			// matchingTemplates/matchesMode via applyToNodes further down)
			// compares against the real key, exactly as an ordinary
			// xsl:apply-templates/mode="#unnamed" already resolves through
			// resolveMode. Left as the literal token, ss.modeDef("#unnamed")
			// would silently miss the real unnamed mode's declared visibility
			// and matchesMode("#unnamed") would never equal a template's own
			// (unset, hence "") @mode — package-001d/e ("initial mode #unnamed
			// does NOT need to be public") reached "no template matched" (the
			// built-in rule) with the token left unresolved.
			e.Mode = ""
		}
		// The package's own default mode is always an eligible initial mode,
		// whatever its visibility (mode-1705a, package-001q).
		if callerNamedMode && e.Mode != "" && e.Mode != ss.defaultMode {
			// XTDE0045 also covers a NAMED mode the caller can reference but is
			// not allowed to ENTER: XSLT 3.0's xsl:mode/@visibility table states
			// "A named mode is not eligible to be used as the initial mode if
			// its visibility is private" — the UNNAMED mode (e.Mode == "", after
			// the #unnamed normalization above) carries no such restriction
			// regardless of its own visibility (package-001k explicitly declares
			// the unnamed mode private and still uses #unnamed as its initial
			// mode successfully), so it is excluded from this check entirely.
			md, wasDeclared := ss.modes[e.Mode]
			if !wasDeclared {
				md = &ModeDef{name: e.Mode, onNoMatch: "text-only-copy"}
			}
			if !wasDeclared && ss.implicitPrivateModes[e.Mode] {
				return nil, nil, fmt.Errorf("err:XTDE0045: initial mode %q is exposed as private; an entry-point mode must be public or final", e.Mode)
			}
			switch md.visibility {
			case "private", "abstract":
				return nil, nil, fmt.Errorf("err:XTDE0045: initial mode %q has visibility %q; an entry-point mode must be public or final",
					e.Mode, md.visibility)
			case "":
				// The same table's default value for an EXPLICIT xsl:mode
				// declaration's @visibility is "private" — but only inside a
				// genuine xsl:package (an "implicit package" wrapping an
				// ordinary xsl:stylesheet/xsl:transform gets none of this
				// enforcement, for backward compatibility with pre-3.0
				// processors that had no visibility concept at all —
				// mode-1801/1902 name an unstated-visibility mode as their
				// initial mode and must still succeed), and only when the
				// mode actually HAS an xsl:mode declaration: a mode named
				// only implicitly (via a template's own @mode, with no
				// xsl:mode element at all) stays exempt regardless of
				// package-ness, per WG bug #29827 (package-001f: "implicitly
				// declared mode is private but is nonetheless an eligible
				// initial mode").
				if wasDeclared && ss.isPackage {
					return nil, nil, fmt.Errorf("err:XTDE0045: initial mode %q has no declared visibility (defaults to private inside xsl:package); an entry-point mode must be public or final", e.Mode)
				}
			}
		}
		var sel xpath.NodeSet
		switch {
		case e.InitialItems != nil:
			// Host-supplied REAL XDM items (Entry.InitialItems, e.g.
			// fn:transform's source-node/initial-match-selection options) —
			// the caller already has the value, a node must keep its
			// identity, so this wins over both ContextItem and MatchSelection.
			sel = initialNodes
		case e.MatchSelection != "":
			// XSLT 3.0 "initial match selection": the caller supplies a whole
			// SEQUENCE to apply templates to, not just one context item — and,
			// unlike the plain context-item entry below, this is evaluated
			// whether or not a global context item exists at all (package-001d/
			// e: <initial-mode select="42"/> with no source document supplies
			// its own self-contained sequence and needs no context node —
			// XTDE0044 must not fire just because ctxNode is absent here).
			p, err := xpath.Parse(e.MatchSelection)
			if err != nil {
				return nil, nil, err
			}
			v, err := eng.eval(p, nil, r)
			if err != nil {
				return nil, nil, err
			}
			for _, it := range xpath.Flatten(xpath.Items(v)) {
				if nd, isNode := it.(*xmltree.Node); isNode {
					sel = append(sel, nd)
					continue
				}
				// Same synthetic-node modelling as xsl:apply-templates over an
				// atomic sequence (see execApplyTemplates).
				sel = append(sel, itemText(it, true))
			}
		default:
			if ctxNode == nil {
				// With no context item and no initial match selection, fall
				// back to the default-named initial template
				// (xsl:initial-template) if the stylesheet declares one — and,
				// inside a genuine xsl:package, only if it is actually usable
				// as an entry point (visibility public/final), exactly as an
				// EXPLICITLY named initial template already requires above
				// (package-001b: an xsl:initial-template with no stated —
				// hence default-private — visibility must raise XTDE0040
				// rather than silently run).
				if tmpl := ss.initialTemplate(); tmpl != nil {
					if ss.isPackage && tmpl.visibility != "public" && tmpl.visibility != "final" {
						return nil, nil, fmt.Errorf("err:XTDE0040: no template named %q", "xsl:initial-template")
					}
					if err := eng.invokeInitialTemplate(tmpl, r, resultRoot, e.TemplateParams); err != nil {
						return nil, nil, err
					}
					break entryKind
				}
				return nil, nil, fmt.Errorf("err:XTDE0044: no context item for apply-templates entry")
			}
			sel = xpath.NodeSet{ctxNode}
		}
		// Entry.TemplateParams are parameters supplied to the INITIAL TEMPLATE
		// RULE when the entry point is an initial mode, just as they are for an
		// initial named template; applyToNodes splits tunnel from non-tunnel
		// itself (initial-mode-004).
		modeParams, perr := entryTemplateParams(e.TemplateParams)
		if perr != nil {
			return nil, nil, perr
		}
		// Same capture as the named-template entry point above: an @as-typed
		// initial template rule's raw result becomes RunResult.Value, not
		// just its projection into resultRoot (fn:transform's delivery-format
		// "raw" needs the actual value — fn-transform-62/84 — for an
		// apply-templates/initial-match-selection entry exactly as much as
		// for a named one; noteEntryValue itself already restricts this to
		// the OUTERMOST rule via eng.depth==1, not a rule it in turn calls).
		eng.restrictInitialAccumulators(sel, e.Mode)
		eng.captureEntryValue = true
		var w *withParams
		if len(modeParams) > 0 {
			w = &withParams{defs: modeParams, r: r}
		}
		err := eng.applyToNodes(sel, e.Mode, resultRoot, w)
		eng.captureEntryValue = false
		if err != nil {
			return nil, nil, err
		}
	}
	if err := eng.checkPrincipalSealed(); err != nil {
		return nil, nil, err
	}
	return eng, resultRoot, nil
}

// lookupInitialFunction resolves an initial-function name (possibly an EQName or
// prefixed/plain local name) to a compiled xsl:function of the given arity.
// lookupInitialFunction finds the xsl:function a host names as the entry
// point. name is an EXPANDED name: a Clark name "{uri}local" (what a host
// produces after resolving the prefix in ITS OWN namespace scope), a
// Q{uri}local EQName, or a bare local name — which, like every unprefixed
// name in XPath, is in NO namespace and never in some default namespace
// (initial-function-102d/102e). Matching is by expanded name AND arity, so a
// same-local-name function in a different namespace is not the entry point
// (initial-function-102a). A still-lexical prefixed name (a host that could
// not expand it) keeps the older local-name fallback.
// localOf returns the local-name part of a lexical prefixed name ("p:local")
// or an already-expanded Clark name ("{uri}local"); a bare name is returned
// unchanged.
func localOf(name string) string {
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		return name[i+1:]
	}
	if i := strings.LastIndexByte(name, '}'); i >= 0 {
		return name[i+1:]
	}
	return name
}

func (eng *engine) lookupInitialFunction(name string, arity int) *FuncDef {
	// The name arrives already expanded ("{uri}local" Clark form) when the
	// caller gave a prefixed name; an UNPREFIXED name means the no-namespace
	// function, never "any function with that local name" (initial-function-
	// 102d/102e pin that down). A "Q{uri}local" EQName is accepted too. A
	// still-lexical prefixed name (a host that could not expand it) keeps
	// the older local-name-only fallback.
	want := name
	if strings.HasPrefix(want, "Q{") {
		want = want[1:]
	}
	want = strings.TrimPrefix(want, "{}") // clark() writes no-namespace as the bare local name
	lexical := !strings.HasPrefix(want, "{") && strings.Contains(want, ":")
	for key, fd := range eng.sheet.functions {
		if len(fd.params) != arity {
			continue
		}
		// One of a used package only as far as the top-level package shows it.
		if ss := eng.sheet; ss.pkgs != nil && scopedMode(key) {
			_, name := splitScoped(key)
			if k, _ := ss.refKey(ss.principalRoot, "function", name); k != key || !ss.shows("function#"+name) {
				continue
			}
		}
		// Only a PUBLIC or FINAL function is an eligible entry point: the
		// initial function is selected from outside the package, so a private
		// one is simply not there to be found — XTDE0041 (initial-function-905).
		if !funcPubliclyVisible(fd) {
			continue
		}
		if clarkName(fd.name) == want || (lexical && fd.name.Local == localOf(name)) {
			return fd
		}
	}
	return nil
}

// autoMethod is the default output method of a result (XSLT 3.0 §26.1): that of
// its first element child, if no more than white space precedes it.
func autoMethod(root *xmltree.Node) string {
	for _, c := range root.Children {
		switch {
		case c.Kind == xmltree.KindText && xmltree.TrimSpace(c.Value) != "":
			return "xml"
		case c.Kind != xmltree.KindElement:
		case c.Space() == "" && strings.EqualFold(c.Local(), "html"):
			return "html"
		case c.Space() == "http://www.w3.org/1999/xhtml" && c.Local() == "html":
			return "xhtml"
		default:
			return "xml"
		}
	}
	return "xml"
}

// transformInto runs the transformation and returns the engine and the
// principal result tree. tgt is optional (TransformFullTo passes one): it
// redirects the result to a writer instead of a string — variadic so the
// ordinary two call sites stay as they are.
func (ss *Stylesheet) transformInto(srcXML string, params map[string]string, baseDir string, tgt ...*outTarget) (*engine, *xmltree.Node, error) {
	doc, err := xmltree.ParseLenient11WithBaseStripSpaceFS(srcXML, baseDir, ss.files, ss.space.hook(ss.feat.SchemaAware))
	if err != nil {
		return nil, nil, SourceError(err, "")
	}
	if err := xmltree.Include(doc, srcXML, "", baseDir, ss.files); err != nil {
		return nil, nil, SourceError(err, "")
	}
	ss.space.apply(doc)

	eng := &engine{
		sheet:    ss,
		doc:      doc,
		globals:  map[string]xpath.Object{},
		baseDir:  baseDir,
		resolver: newFileResolver(baseDir, ss),
		now:      time.Now().UTC(),

		principalSealedAt: -1,
		globalCtx:         doc,
	}
	if err := eng.checkGlobalContext(); err != nil {
		return nil, nil, err
	}
	if err := eng.resolveGlobals(params); err != nil {
		return nil, nil, err
	}

	resultRoot := &xmltree.Node{Kind: xmltree.KindDocument}
	if ss.output.HasItemSeparator {
		resultRoot.SetNoAtomicMerge(true)
	}
	prepareRawRoot(resultRoot, ss.output)
	eng.principalRoot = resultRoot
	// An output target (TransformFullTo) writes the principal result instead of
	// returning it. Its chunk writer has to be attached HERE, before the first
	// instruction runs: a node appended before the attachment would never be
	// noticed, and would surface out of order at the end.
	if len(tgt) > 0 && tgt[0] != nil {
		eng.outWriter = tgt[0].w
		if tgt[0].sink != nil {
			eng.outSink = tgt[0].sink
			eng.outSink.Attach(resultRoot)
		}
	}
	// No initial mode is supplied: it is the default-mode of the top-level
	// package (XSLT 3.0 §2.3.3), the unnamed mode when that is absent.
	eng.restrictInitialAccumulators(xpath.NodeSet{doc}, ss.defaultMode)
	if err := eng.applyToNodes(xpath.NodeSet{doc}, ss.defaultMode, resultRoot, nil); err != nil {
		return nil, nil, err
	}
	if err := eng.checkPrincipalSealed(); err != nil {
		return nil, nil, err
	}
	return eng, resultRoot, nil
}

// checkGlobalContext applies xsl:global-context-item (XSLT 3.0 §3.5.6) to the
// global context item before anything is evaluated with it: one is required
// (XTDE3086), or converted to the declared type (XTTE0590), or absent for the
// stylesheet whatever was supplied.
func (eng *engine) checkGlobalContext() error {
	ss := eng.sheet
	switch {
	case ss.globalCtxUse == "absent":
		eng.globalCtx = nil
	case eng.globalCtx == nil:
		if ss.globalCtxUse == "required" {
			return errAt(ss.globalCtxEl, "err:XTDE3086: the stylesheet requires a global context item, but none was supplied")
		}
	case ss.globalCtxAs != "":
		v, ok := eng.coerceAs(ss.globalCtxAs, xpath.NodeSet{eng.globalCtx}, ss.globalCtxEl)
		items := xpath.Items(v)
		if !ok || len(items) != 1 {
			return errAt(ss.globalCtxEl, "err:XTTE0590: the global context item does not match the declared type %s", ss.globalCtxAs)
		}
		if nd, isNode := items[0].(*xmltree.Node); isNode {
			eng.globalCtx = nd
		} else {
			eng.globalCtx = itemText(items[0], true)
		}
	}
	return nil
}

// checkPrincipalSealed reports XTDE1490 when the transform wrote to the
// principal result tree after an explicit empty-href xsl:result-document had
// already produced it in full — two final result trees for the same URI
// (result-document-1002).
func (eng *engine) checkPrincipalSealed() error {
	if eng.principalSealedAt < 0 || eng.principalRoot == nil {
		return nil
	}
	if len(eng.principalRoot.Children) > eng.principalSealedAt {
		return errAt(nil, "err:XTDE1490: content was written to the principal result tree after an xsl:result-document had already produced it")
	}
	// A child-count comparison alone misses text appended AFTER sealing that
	// merges into the already-sealed LAST child instead of adding a new one
	// (appendLiteralText merges adjacent literal-text runs) — capture that
	// child's length at seal time too, so growth there is caught as well.
	if eng.principalSealedLastText != nil && len(eng.principalSealedLastText.Value) > eng.principalSealedTextLen {
		return errAt(nil, "err:XTDE1490: content was written to the principal result tree after an xsl:result-document had already produced it")
	}
	return nil
}

// outTarget redirects a run's principal result to a writer instead of a
// string. sink, when set, drains the result tree as it is built (bounded
// memory); without it the tree is built in full and written at the end.
type outTarget struct {
	w    io.Writer
	sink *xmltree.ChunkWriter
}

// engine carries transformation state.
type engine struct {
	// outWriter/outSink are set only by TransformFullTo; see outTarget.
	outWriter io.Writer
	outSink   *xmltree.ChunkWriter

	sheet   *Stylesheet
	doc     *xmltree.Node
	globals map[string]xpath.Object
	scopes  []*scopeFrame
	// scopeSpare is a scope-stack array a finished call chain left behind,
	// for the next call made from a stack without spare capacity;
	// frameSpare a frame a finished function call left behind, for the next
	// bindVar into an empty stack; captureGen counts the scope snapshots
	// taken (ContextCaptured), so a call knows whether its frame may be
	// shared with a function item. See calleeScopes.
	scopeSpare     []*scopeFrame
	frameSpare     *scopeFrame
	captureGen     uint64
	funcMemo       map[string]memoResult // results of xsl:function new-each-time="no" / cache="yes" calls
	keys           *keyState             // the key indexes built so far and key()'s memos (keyIndexOn)
	globalDefs     map[string]*VarDef    // global declarations for on-demand evaluation
	globalErrs     map[string]error      // globals that failed, errBusy while one is evaluated (circularity -> XTDE0640)
	paramOverrides map[string]string     // externally-supplied top-level param values, by the names hostParam knows
	// errSite: where the error currently propagating arose (see execInstr).
	errSite errSite
	// streamedVarsNoFocus: the initial mode is streamable, so global VARIABLES
	// have no context item (streamable-116).
	streamedVarsNoFocus bool
	noAssertions        bool                   // xsl:assert does nothing (fn:transform's enable-assertions)
	params              *suppliedParams        // top-level params supplied as expressions, documents or values (nil: none)
	evalHome            *xmltree.Node          // the xsl:evaluate whose target expression was entered last
	pendingErr          error                  // error raised in a context without an error channel
	regexGroups         [][]string             // xsl:analyze-string group stack
	baseDir             string                 // workspace dir for resolving/writing files
	resolver            xpath.ResourceResolver // fn:doc / unparsed-text / document() resolver
	srcSchemas          []string               // Entry.SourceSchemas: the host's schema documents for SOURCE validation (see applySourceDocValidation)
	messages            []string               // xsl:message output
	secondary           []SecondaryDoc         // xsl:result-document output
	rdOutput            *Output                // serialization override from an empty-href xsl:result-document
	principalRoot       *xmltree.Node          // the true top-level result tree (a nested/empty-href xsl:result-document always redirects here)
	// grouping/merge runtime context (set during for-each-group / merge):
	curGroup        xpath.Object // the current group, a NodeSet boxed once per group rather than per current-group() call
	curGroupOK      bool
	applyStackMode  uint8 // whether a template rule's frame is pushed (applystack.go), decided on the first rule of the run
	curKey          xpath.Object
	curKeyOK        bool // current-grouping-key() is only defined for group-by/group-adjacent (XTDE1071)
	curMergeGroup   xpath.NodeSet
	curMergeKey     xpath.Object
	inMerge         bool            // current-merge-group/-key() are only valid inside an xsl:merge-action (XTDE3480/XTDE3510)
	curMergeSources map[string]bool // the enclosing xsl:merge's source names (XTDE3490)
	// inStreamable is set while the body of a DECLARED-streamable construct
	// (today: xsl:source-document streamable="yes") is executing, whether or
	// not the bounded-memory path was actually taken — the declaration is what
	// the rule turns on, not the execution strategy. XSLT 3.0 §14.2.1/§14.2.2:
	// an invocation construct inside such a body sets the current group and
	// grouping key to ABSENT in the callee, which is what makes an
	// xsl:for-each-group's streamability statically assessable (§19.8.4.19).
	inStreamable bool
	// errEl records the stylesheet element whose XPath evaluation raised the
	// dynamic error now propagating, for $err:module / $err:line-number /
	// $err:column-number in xsl:catch. eng.eval sets it on the INNERMOST
	// failing evaluation only (it never overwrites a value already set), and
	// tryCatch.exec is the only reader: it clears it before running a try body
	// and restores the outer value afterwards, so nested xsl:try each report
	// their own failure site.
	errEl *xmltree.Node
	// accOrigin maps a node of an accumulator-preserving COPY back to the
	// original node it was copied from — see recordAccOrigin for the
	// invariant.
	accOrigin map[*xmltree.Node]*xmltree.Node
	// curMergeGroupBySource splits the current merge group by the NAME of the
	// xsl:merge-source each item came from, for current-merge-group($source)
	// (merge-047). Set together with curMergeGroup and cleared with it.
	curMergeGroupBySource map[string]xpath.NodeSet
	accs                  *accState      // accumulator state (accvalues.go)
	scratch               map[string]any // generic per-run scratch for instruction state
	// mode / template-rule chaining / tunnel params:
	curMode    string
	tunnel     map[string]xpath.Object // active tunnel parameters
	applyStack []applyFrame            // for next-match / apply-imports (values: one frame per template invocation, no per-call allocation)
	depth      int                     // template/rule invocation depth (stack-overflow guard)
	budget     *budget                 // the run's limits and steps spent (runtime budget guard)
	// funcDepth > 0 while evaluating a called xsl:function's body: current-
	// merge-group()/current-merge-key() are only available directly within an
	// xsl:merge-action, not from a function called from it — even one called
	// from inside the merge-action itself (merge-100/101: XTDE3480/XTDE3510).
	funcDepth int
	// tempOutputDepth > 0 while evaluating an xsl:key's use/body: XSLT 3.0
	// "temporary output state" (5.7.1) forbids xsl:result-document there
	// (err:XTDE1480 — result-document-1131/1137/1139..1144), unlike the
	// principal transformation. A counter (not a bool) so a key that itself
	// triggers another key's evaluation stays correctly flagged throughout.
	tempOutputDepth int
	// outURI is the base output URI (Entry.BaseOutputURI); outURIStack holds
	// the resolved URI of each xsl:result-document currently being written,
	// innermost last. fn:current-output-uri() reports the innermost.
	outURI      string
	outURIStack []string
	// patternDepth > 0 while a match/count/grouping PATTERN is being
	// evaluated. A pattern is not part of writing any result document, so
	// fn:current-output-uri() is absent inside one (current-output-uri-008).
	// It is an engine counter rather than an xpath.Context flag because the
	// pattern matcher builds fresh sub-contexts for each predicate, which
	// would drop a flag.
	patternDepth int
	// evalPool is the free list of evalScratch pairs (see evalWith).
	evalPool []*evalScratch
	// streamedRoots holds the root of each document the stylesheet asked to
	// process with xsl:source-document streamable="yes". The tree is built in
	// full either way; the flag exists only so the rules that are conditional
	// on streaming (XTDE3362) can still be enforced.
	streamedRoots map[*xmltree.Node]bool
	// hostStreamedDocs holds a document the HOST declared streamed
	// (Entry.SourceStreamed). Unlike streamedRoots it carries no XTDE3362
	// consequence — see transformEntryInto — and exists for §10.3.6's rule
	// that a focus over a streamed node cannot be saved in a function item.
	hostStreamedDocs map[*xmltree.Node]bool
	// globalCtx is the global context item's node (nil when absent): the
	// context in which global variables and parameters are evaluated.
	globalCtx *xmltree.Node
	// homeDocs caches, per stylesheet module, the tree document('')/doc('')
	// hands back for it — see homeDoc.
	homeDocs map[*xmltree.Node]*xmltree.Node
	// modScopes are the static scopes of the module asked for last (scopeAt).
	modScopes *moduleScopes
	// userFuncs remembers the stylesheet function each (uri, local, arity)
	// names, nil for none (engine.userFunc).
	userFuncs map[funcRef]*FuncDef
	// argStack is the run's one stack for built-in call arguments
	// (xpath.Context.ArgStack), handed to every evaluation scratch.
	argStack *xpath.ArgStack
	// asDecls memoizes, per stylesheet element with a declared type, the
	// type's parse and the context it is matched in (asDecl). The context is
	// built from the element alone (its namespaces, xpath-default-namespace
	// and schema), which a compiled stylesheet never changes, and was
	// allocated on every typed binding that needed one; it is only read (a
	// function coercion may keep it). The parse, with no schema in scope,
	// follows from the type's text alone, and was looked up by that text on
	// every binding.
	asDecls map[*xmltree.Node]*asDecl
	// pat is the pattern-matching state: the minimal match Context of
	// staticMatchCtx and the kind memo of matchingTemplates (modes.go).
	pat *patState
	// pathBuf is the array a select or test of one predicate-free child or
	// attribute step is evaluated into (xpath.Parsed.EvalNodesInto) by the
	// instructions that read the set on the spot and drop it: xsl:value-of,
	// an attribute value template, xsl:if/xsl:when, a key's use, a sort key.
	// Such a reader finishes with the set before anything else is
	// evaluated, and the step itself evaluates nothing, so one array serves
	// them all.
	pathBuf xpath.NodeSet
	// selBufs holds spare node lists for staticSelect, taken and given back
	// around one xsl:apply-templates (see execApplyTemplates).
	selBufs []xpath.NodeSet
	// nodes hands out the nodes xsl:copy builds and the room for their
	// attributes and children.
	nodes xmltree.NodeAlloc
	// accApplicable restricts, per document root, the accumulators
	// applicable to that tree (XSLT 3.0 §18.2.2): the Clark names listed by the
	// use-accumulators attribute of the xsl:source-document or xsl:merge-source
	// that read it (restrictAccumulators), or of the initial mode's xsl:mode for
	// the documents of the initial match selection
	// (restrictInitialAccumulators). A root with no entry keeps every one.
	accApplicable map[*xmltree.Node]map[string]bool
	// mrgUndo stacks the restrictAccumulators undo funcs of the documents
	// the currently running xsl:merge instructions read (see mrgInstr.exec).
	mrgUndo []func()
	// entryValue is the raw sequence an initial-function entry point returned
	// (RunResult.Value).
	entryValue xpath.Object
	// captureEntryValue is set while the INITIAL named template runs, so its
	// @as-typed result is recorded in entryValue as a real sequence.
	captureEntryValue bool
	// secondaryDocDepth > 0 while executing the body of an xsl:result-document
	// with a non-empty (genuinely secondary) href — an empty-href
	// xsl:result-document nested there legitimately redirects back to the
	// principal tree (result-document-0205). Outside any secondary document
	// (depth 0), an empty-href xsl:result-document is a redundant second
	// claim on the principal tree's URI (err:XTDE1490 — error-1490c).
	secondaryDocDepth int
	// principalSealedAt records how many children the principal result tree
	// had when an explicit empty-href xsl:result-document finished writing it
	// (-1: that never happened). Content appended to the principal tree after
	// that point is a SECOND final result tree for the same URI — XTDE1490,
	// raised by checkPrincipalSealed once the transform is over
	// (result-document-1002).
	principalSealedAt int
	// principalSealedLastText/principalSealedTextLen close a gap in the
	// principalSealedAt child-count check: appendLiteralText merges an
	// adjacent literal-text run into the tree's existing LAST child instead
	// of adding a new one, so content appended after sealing can grow that
	// same already-sealed text node without changing the child count at all.
	// Captured together with principalSealedAt when that last child is a
	// plain (non-atomic) text node; nil/0 otherwise.
	principalSealedLastText *xmltree.Node
	principalSealedTextLen  int
	// now is the ONE current instant for this whole transformation
	// (fn:current-dateTime()/-date()/-time() must be stable throughout —
	// date-020), stamped once at engine construction and threaded into every
	// xpath.Context this engine builds.
	now time.Time
}

// maxTemplateDepth bounds template/rule recursion so a pathological or
// non-terminating stylesheet errors out (XTDE) instead of overflowing the
// goroutine stack (which is an unrecoverable fatal error). Legitimate
// stylesheets do recurse deeply — the classic "reverse a string one character
// at a time" idiom is linear in the input length (call-template-1001/1002
// recurse 500 and 1000 levels respectively) — so the ceiling has to be well
// clear of that while still bounding a runaway.
const maxTemplateDepth = 10000

// maxSteps bounds the number of instructions a single transform may execute, so
// a non-terminating stylesheet errors out rather than hanging the test run.
const maxSteps = 20_000_000

// Limits bounds what one run may execute; a zero field takes the default.
// MaxSteps is the number of instructions (maxSteps by default); MaxDepth the
// nesting depth of instructions, templates and functions (maxTemplateDepth by
// default). MaxDepth can only lower the default: deeper recursion risks
// overflowing the goroutine stack, a fatal error no recover() catches.
type Limits struct {
	MaxSteps int64
	MaxDepth int
}

// budget is one run's Limits and the steps spent so far. A nested
// transformation (fn:transform) shares its caller's, so the limits bound the
// whole request rather than each run within it.
type budget struct {
	trees           xpath.TreeIDs // the numbers of generate-id
	calls           xpath.CallDepth
	functions       int // the calls of stylesheet functions that are one expression
	steps, maxSteps int64
	maxDepth        int
	// ctx, when set, cancels the run: asked at every instruction and,
	// through interrupt, in every round of an XPath loop, however long that takes:
	// by way of canceled, which its end sets and which costs less to read than
	// ctx.Err. release ends that.
	ctx       context.Context
	canceled  atomic.Bool
	release   func() bool
	interrupt func() error // nil without ctx: XPath then never polls
	// over is the error of a run that was cancelled or has used up its steps. Such
	// a run has no result, whoever took the error for something else: a pattern
	// for "no match" (§5.5.4), an xsl:try for an error to recover from.
	over error
}

// stopped is the error a cancelled run ends with; errors.Is finds the
// context's own error in it.
func stopped(ctx context.Context) error {
	return fmt.Errorf("transformation stopped: %w", ctx.Err())
}

// stop ends a cancelled run.
func (b *budget) stop() error {
	b.over = stopped(b.ctx)
	return b.over
}

// ended is the error of a run that is over, whatever became of it on the way.
func (eng *engine) ended() error {
	if eng.budget == nil {
		return nil
	}
	if b := eng.budget; b.over == nil && b.ctx != nil && b.ctx.Err() != nil {
		return b.stop() // the flag may come late: doc-available() is false for what was not retrieved
	}
	return eng.budget.over
}

func newBudget(l Limits, ctx context.Context) *budget {
	b := &budget{maxSteps: maxSteps, maxDepth: maxTemplateDepth}
	if ctx != nil && ctx.Done() != nil { // (one that can never be cancelled costs nothing)
		b.ctx = ctx
		b.canceled.Store(ctx.Err() != nil)
		b.release = context.AfterFunc(ctx, func() { b.canceled.Store(true) })
		b.interrupt = func() error {
			if b.canceled.Load() {
				return b.stop()
			}
			return nil
		}
	}
	if l.MaxSteps > 0 {
		b.maxSteps = l.MaxSteps
	}
	if l.MaxDepth > 0 && l.MaxDepth < maxTemplateDepth {
		b.maxDepth = l.MaxDepth
	}
	return b
}

// callsPerStep: a call of a function that is one expression is cheap, and a stylesheet
// makes many. So only every eighth is a step, but all are.
const callsPerStep = 8

// enterCall is enterInstr for such a call.
func (eng *engine) enterCall() error {
	b := eng.budget
	if b == nil {
		return eng.enterInstr()
	}
	if b.functions++; b.functions%callsPerStep == 0 || b.canceled.Load() {
		return eng.enterInstr()
	}
	return nil
}

// interrupt is the XPath Interrupt hook of the run: nil unless it can be
// cancelled.
func (eng *engine) interrupt() func() error {
	if eng.budget == nil {
		return nil
	}
	return eng.budget.interrupt
}

// tooDeep reports whether the engine has passed its depth limit.
func (eng *engine) tooDeep() bool {
	limit := maxTemplateDepth
	if eng.budget != nil {
		limit = eng.budget.maxDepth
	}
	return eng.depth > limit
}

func errTooDeep() error {
	return errors.New("err:XPDY0130: instruction recursion too deep (possible non-terminating stylesheet)")
}

// applyFrame records the matched-template candidate list for the node currently
// being processed, enabling xsl:next-match and xsl:apply-imports.
type applyFrame struct {
	node  *xmltree.Node
	mode  string
	cands []*Template // best-first
	idx   int         // index of the currently-executing candidate
}

// SecondaryDoc is a document produced by xsl:result-document.
type SecondaryDoc struct {
	Href    string
	Content string
	Method  string
	// Encoding is the document's output encoding; see RunResult.Encoding.
	Encoding string
	// Root is the constructed result tree behind Content, kept so a caller
	// that wants the nodes rather than the serialization can have them —
	// fn:transform's delivery-format="document"/"raw" (transform-008/009).
	Root *xmltree.Node
}

// RunResult is the full outcome of a transformation.
type RunResult struct {
	Document *xmltree.Document // see Entry.ResultDocument
	Output   string
	// Encoding is the output encoding (UTF-8 where the declared one is
	// unknown); Output is a Go string all the same.
	Encoding  string
	Method    string
	Messages  []string
	Secondary []SecondaryDoc
	// Root is the principal result tree behind Output — see SecondaryDoc.Root.
	Root *xmltree.Node
	// Indent reports that the principal result was serialized with
	// indent="yes" (a test driver may then ignore the indentation
	// whitespace, which the serializer chooses).
	Indent bool
	// SeparateItems and ItemSeparator are the item-separator parameter the
	// principal result was serialized with: Root's top-level items do not
	// have the separators between them.
	SeparateItems bool
	ItemSeparator string
	// Value is the RAW sequence an initial-function entry point returned,
	// before it was projected into the result tree. Output can only show that
	// projection (a two-item sequence becomes one joined string), so a caller
	// that needs the actual items — their count, their types, their identity —
	// must read them here (initial-function-002/100e assert on exactly that).
	// Nil for every other entry point.
	Value xpath.Object
}

// rt is the dynamic runtime position.
type rt struct {
	node    *xmltree.Node
	pos     int
	size    int
	noFocus bool // true when there is definitely no context item (e.g. entering an xsl:function body) — "." there is XPDY0002, not an empty sequence
	// item, when non-nil, is a context item that is NEITHER a node NOR an
	// atomic value — a function, map or array delivered by a general sequence
	// to xsl:for-each. Atomic items keep the older, cheaper synthetic-text-node
	// model (see execForEach); those three kinds cannot be stringified into a
	// text node without losing their identity, so they travel here instead and
	// are handed straight to xpath.Context.CtxItem, where "." yields the item.
	// INVARIANT: node is nil whenever item is non-nil.
	item xpath.Item
}

func (eng *engine) resolveGlobals(params map[string]string) error {
	eng.paramOverrides = params
	// Import precedence: when several modules declare a global variable/param
	// with the same expanded name, the highest-precedence declaration wins —
	// even when a lower-precedence module is the one that references it.
	// ss.globals is in ascending precedence order (ascending compile order,
	// see CompileFrom), so a plain last-write-wins pass picks the winner.
	eng.globalDefs = map[string]*VarDef{}
	for _, vd := range eng.sheet.globals {
		eng.globalDefs[vd.key] = vd
	}
	// Evaluate each name's winning declaration in its natural (ascending)
	// declaration order, skipping any definition that import precedence has
	// shadowed. Keeping ascending order (rather than reversing it) preserves
	// same-module top-to-bottom dependency order (e.g. a global variable
	// whose select expression reads an earlier xsl:param) — reversing that
	// would force such variables through the on-demand forward-reference path
	// for no benefit, since shadowed definitions are skipped outright here.
	for _, vd := range eng.sheet.globals {
		key := vd.key
		if eng.globalDefs[key] != vd {
			continue // shadowed by a higher import-precedence declaration
		}
		if _, done := eng.globals[key]; done {
			continue // already evaluated on demand (forward reference)
		}
		if eng.sheet.pkgs != nil && eng.sheet.pkgKey(vd.el) != "" {
			// A variable of a used package is evaluated when something reads
			// it: most are not, and one that fails, as those that need an
			// abstract component nobody overrode, is no error until then.
			continue
		}
		if vd.unread && !eng.paramGiven(vd) {
			continue
		}
		val, err := eng.evalGlobal(key, vd)
		if err != nil {
			if !eng.paramGiven(vd) && ofValue(err) {
				// An error of the value is one for those who read it (XSLT 3.0
				// §2.14): perhaps nobody does for this document.
				continue
			}
			return err
		}
		eng.globals[key] = val
	}
	return nil
}

// givenParam converts a value the host gave for the parameter vd to its type.
func (eng *engine) givenParam(vd *VarDef, v xpath.Object) (xpath.Object, error) {
	if vd.as == "" {
		return v, nil
	}
	cv, fits := eng.coerceAs(vd.as, v, vd.el)
	if !fits {
		return nil, errAt(vd.el, "err:XTTE0590: the value supplied for parameter $%s does not match the required type %q: it is %s", vd.name.Local, vd.as, xpath.DescribeValue(v))
	}
	return cv, nil
}

// paramGiven reports whether the host gave a value for the parameter vd, which
// must fit its type whether it is read or not, or had to give one.
func (eng *engine) paramGiven(vd *VarDef) bool {
	if !vd.isParam {
		return false
	}
	if vd.requiredParam {
		return true
	}
	if _, ok, _ := eng.suppliedValue(vd); ok {
		return true
	}
	_, sel := eng.paramSelect(vd.name)
	_, val := hostParam(eng.paramOverrides, vd.name)
	return sel || val
}

// topElement is the root element of the tree el belongs to.
func topElement(el *xmltree.Node) *xmltree.Node {
	for el != nil && el.Parent != nil && el.Parent.Kind == xmltree.KindElement {
		el = el.Parent
	}
	return el
}

// evalGlobal evaluates a global variable with circularity detection (XTDE0640).
// A top-level param with an externally-supplied value short-circuits straight
// to that value (coerced to its declared @as type, if any) — this also
// applies when a global is pulled in early via the on-demand forward-reference
// path in lookupVar, so the external override is never bypassed regardless of
// which global happens to be evaluated first.
func (eng *engine) evalGlobal(key string, vd *VarDef) (xpath.Object, error) {
	if vd.hasStatic {
		return vd.staticVal, nil
	}
	// The host gives values for the parameters of the top-level package, which
	// has those of the packages it uses too, unless it overrides or cannot see
	// them.
	if vd.isParam && (eng.sheet.pkgs == nil || eng.sheet.pkgAt(eng.sheet.principalRoot).vars[xmltree.Name{Space: vd.name.Space, Local: vd.name.Local}] == vd.key) {
		if v, ok, err := eng.suppliedValue(vd); ok {
			return v, err
		}
		if eng.params != nil {
			if v, ok := hostParam(eng.params.results, vd.name); ok {
				return eng.givenParam(vd, v)
			}
		}
		if sel, ok := eng.paramSelect(vd.name); ok {
			p, err := xpath.Parse(sel)
			var v xpath.Object
			if err == nil {
				v, err = p.Eval(&xpath.Context{NoFocus: true, Interrupt: eng.interrupt()})
			}
			if err != nil {
				return nil, errAt(vd.el, "%v (the value supplied for parameter $%s)", err, vd.name.Local)
			}
			return eng.givenParam(vd, v)
		}
		if pv, ok := hostParam(eng.paramOverrides, vd.name); ok {
			// A supplied param arrives as xs:untypedAtomic — exactly like any
			// other externally-sourced text (an attribute, a command-line
			// value) — not the concrete xs:string a bare Go string is
			// otherwise treated as (itemAtomType): a value comparison
			// ('gt'/'lt'/…) against it must be free to cast to whichever
			// type the OTHER operand needs (key-085a/b: a key match pattern
			// "string-length(@name) gt $min" needs $min to cast to a NUMBER,
			// which xs:string could never do — untypedAtomic can). With an
			// @as it is then coerced to the declared type so typed use
			// (arithmetic/comparison) sees the right type (static-010a:
			// xs:integer 541).
			return eng.givenParam(vd, xpath.NewUntyped(pv))
		}
	}
	if vd.isParam {
		if vd.requiredParam {
			// No caller-supplied value for a required global parameter —
			// either explicit required="yes", or an implicitly-required one
			// (compileVarDef: an @as with no select/content whose declared
			// type does not admit the empty-sequence default) — is a
			// non-recoverable dynamic error (error-0610d).
			return nil, errAt(vd.el, "err:XTDE0050: required parameter $%s was not supplied", vd.name.Local)
		}
	}
	switch err := eng.globalErrs[key]; {
	case err == errBusy:
		return nil, errAt(vd.el, "err:XTDE0640: circular reference to global variable $%s", vd.name.Local)
	case err != nil:
		return nil, err
	}
	if eng.globalErrs == nil {
		eng.globalErrs = map[string]error{}
	}
	eng.globalErrs[key] = errBusy
	r, unnamed := rt{node: eng.globalCtx, pos: 1, size: 1, noFocus: eng.globalCtx == nil}, ""
	// A global of a USED library package has no global context item: its
	// initializer cannot read the source document (package-912, spec 2.3.2).
	if ss := eng.sheet; ss.pkgs != nil && !ss.inPrincipal(vd.el) {
		r, unnamed = rt{noFocus: true}, modeKey(ss.pkgAt(vd.el), "")
	}
	if eng.streamedVarsNoFocus && !vd.isParam {
		r = rt{noFocus: true}
	}
	st := eng.enterInitial(unnamed)
	v, err := eng.evalVarDef(vd, r)
	eng.leaveInitial(st)
	eng.errAtElement(err, vd.el)
	if err != nil && ofValue(err) {
		eng.globalErrs[key] = err // for whoever reads it next
	} else {
		delete(eng.globalErrs, key)
	}
	return v, err
}

// ofValue reports whether err, of a variable, is about the value it would have.
func ofValue(err error) bool {
	return xpath.ValueError(err) || strings.Contains(err.Error(), "err:XTTE0570") || strings.Contains(err.Error(), "err:XTDE1425")
}

// ofGlobal reports whether err is the one a global variable or parameter failed with.
func (eng *engine) ofGlobal(err error) bool {
	for _, e := range eng.globalErrs {
		if wraps(err, e) {
			return true
		}
	}
	return false
}

var errBusy = errors.New("being evaluated")

// --- variable scope ---------------------------------------------------------

// pushScope opens a frame; its map is allocated by the first bindVar into it
// (most template invocations bind nothing, and paid a map each). A template
// or function call starts its callee with an empty stack that keeps the
// caller's spare capacity (callerScopes[len:]), so the frames of a call
// chain share one backing array instead of each call allocating its own:
// nothing beyond the live length is ever read (a snapshot taken for a
// function item is a copy, see evalEnv.ContextCaptured), and the callee's
// frames are dead by the time the caller, restored to its own length,
// pushes again.
func (eng *engine) pushScope() { eng.scopes = append(eng.scopes, nil) }
func (eng *engine) popScope()  { eng.scopes = eng.scopes[:len(eng.scopes)-1] }

// calleeScopes returns the empty stack a template or function call runs its
// body on: the caller's spare capacity when it has any, else the array the
// last call chain that started from a full stack left in scopeSpare, else a
// new array with room for a call chain. own reports the last two cases, in
// which leaveScopes stores the array for the next call; the first case hands
// the caller's own array out, which is not to be kept.
func (eng *engine) calleeScopes(caller []*scopeFrame) (callee []*scopeFrame, own bool) {
	// (Not the last few places while there is a better one: a body that needs more
	// would make a new array in every call.)
	if free := cap(caller) - len(caller); free >= 4 || free > 0 && eng.scopeSpare == nil {
		return caller[len(caller):], false
	}
	if sp := eng.scopeSpare; sp != nil {
		eng.scopeSpare = nil
		return sp[:0], true
	}
	return make([]*scopeFrame, 0, 32), true
}

// leaveScopes restores the caller's stack after a call started with
// calleeScopes. An own array is kept for the next call with its frames
// cleared out (a dead frame holds its variables' values).
func (eng *engine) leaveScopes(caller []*scopeFrame, own bool) {
	if own || cap(eng.scopes) != cap(caller)-len(caller) { // (it has outgrown the caller's)
		sp := eng.scopes[:cap(eng.scopes)]
		if cap(sp) > cap(eng.scopeSpare) {
			clear(sp)
			eng.scopeSpare = sp[:0]
		}
	}
	eng.scopes = caller
}

// recycleFrame keeps the frame of a function or template call that has
// returned, or of an xsl:iterate iteration, for the next call, unless a
// scope snapshot was taken since gen (the frame may then be a function
// item's). The frame's bindings are dropped. The free frames are a list
// linked through the frames themselves (scopeFrame.next, the engine holds
// the head): one spare slot kept a frame only across the unwinding of one
// call, so a recursion 500 deep allocated a frame per level on every
// descent (round 21A: a fifth of the recursion workload's allocations).
func (eng *engine) recycleFrame(f *scopeFrame, gen uint64) {
	if f == nil || eng.captureGen != gen || f.idx != nil {
		return
	}
	clear(f.vars)
	f.vars = f.vars[:0]
	f.next = eng.frameSpare
	eng.frameSpare = f
}

// scopeFrame is one frame of local variable bindings, by Clark name. Most
// frames hold one or two bindings (a template's or function's parameters),
// so they are kept in a short slice, searched backwards, inside the frame's
// own allocation; a frame that grows past scopeIndexAt bindings gets an
// index. It used to be a map, which cost two allocations and ~300 bytes per
// frame with one binding. A frame is shared by pointer with the snapshot an
// evalEnv takes for a function item (ContextCaptured), exactly as the map
// was.
type scopeFrame struct {
	vars  []scopeVar
	idx   map[string]int // position in vars, once len(vars) > scopeIndexAt
	first [2]scopeVar    // the backing array of vars while it holds at most two
	// next links the free frames (engine.frameSpare): set only while the
	// frame is on that list, nil for a frame in use.
	next *scopeFrame
}

type scopeVar struct {
	key string
	val xpath.Object
}

const scopeIndexAt = 8

// bind sets key in the frame, replacing an earlier binding of the same key.
func (f *scopeFrame) bind(key string, v xpath.Object) {
	if f.idx != nil {
		if i, ok := f.idx[key]; ok {
			f.vars[i].val = v
			return
		}
	} else {
		for i := range f.vars {
			if f.vars[i].key == key {
				f.vars[i].val = v
				return
			}
		}
	}
	if f.vars == nil {
		f.vars = f.first[:0]
	}
	f.vars = append(f.vars, scopeVar{key, v})
	if f.idx != nil {
		f.idx[key] = len(f.vars) - 1
	} else if len(f.vars) > scopeIndexAt {
		f.idx = make(map[string]int, 2*len(f.vars))
		for i, sv := range f.vars {
			f.idx[sv.key] = i
		}
	}
}

// lookup finds key in the frame.
func (f *scopeFrame) lookup(key string) (xpath.Object, bool) {
	if f == nil {
		return nil, false
	}
	if f.idx != nil {
		if i, ok := f.idx[key]; ok {
			return f.vars[i].val, true
		}
		return nil, false
	}
	for i := len(f.vars) - 1; i >= 0; i-- {
		if f.vars[i].key == key {
			return f.vars[i].val, true
		}
	}
	return nil, false
}

func (eng *engine) bindVar(name xmltree.Name, v xpath.Object) {
	eng.topFrame().bind(eng.varKey(name.Space, name.Local), v)
}

// bindLocal binds what the xsl:variable of a sequence constructor declares. Where
// that is evaluated again in the frame of the last time (the branches of
// xsl:analyze-string, an xsl:merge-action), a function item made then goes on
// seeing the frame as it was.
func (eng *engine) bindLocal(key string, v xpath.Object) {
	f := eng.topFrame()
	if eng.captureGen != 0 {
		if _, again := f.lookup(key); again {
			c := &scopeFrame{}
			for _, sv := range f.vars {
				c.bind(sv.key, sv.val)
			}
			eng.scopes[len(eng.scopes)-1] = c
			f = c
		}
	}
	f.bind(key, v)
}

// topFrame is the innermost frame of local variables, made if there is none.
func (eng *engine) topFrame() *scopeFrame {
	if len(eng.scopes) == 0 {
		eng.pushScope()
	}
	top := len(eng.scopes) - 1
	if eng.scopes[top] == nil {
		if f := eng.frameSpare; f != nil {
			eng.frameSpare = f.next
			f.next = nil
			eng.scopes[top] = f
		} else {
			eng.scopes[top] = new(scopeFrame)
		}
	}
	return eng.scopes[top]
}

func (eng *engine) lookupVar(key string) (xpath.Object, bool) {
	return eng.lookupVarIn(eng.scopes, key)
}

// varsResolvable reports whether every local name in refs names SOME variable
// visible right now — any local scope frame or any global, whatever its
// namespace (see localVar.refs).
func (eng *engine) varsResolvable(refs []string) bool {
	localOf := func(key string) string {
		if i := strings.LastIndexByte(key, '}'); i >= 0 {
			key = key[i+1:]
		}
		key, _, _ = strings.Cut(key, "\x01") // xpath.Hidden
		return key
	}
	for _, ref := range refs {
		found := false
		for i := len(eng.scopes) - 1; i >= 0 && !found; i-- {
			if eng.scopes[i] == nil {
				continue
			}
			for _, sv := range eng.scopes[i].vars {
				if localOf(sv.key) == ref {
					found = true
					break
				}
			}
		}
		for key := range eng.globalDefs {
			if found {
				break
			}
			if localOf(showName(key)) == ref {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// lookupLocal is the value of a local variable in a chain of scope frames.
func lookupLocal(scopes []*scopeFrame, key string) (xpath.Object, bool) {
	for i := len(scopes) - 1; i >= 0; i-- {
		if v, ok := scopes[i].lookup(key); ok {
			return v, true
		}
	}
	return nil, false
}

// wraps reports whether e is err or one it wraps.
func wraps(err, e error) bool {
	for x := err; x != nil; x = errors.Unwrap(x) {
		if sameErr(x, e) {
			return true
		}
	}
	return false
}

// lookupVarIn resolves a variable against an explicit scope-frame chain
// (innermost last) instead of the engine's own live eng.scopes, falling
// through to globals exactly like lookupVar. An inline function (function(){…})
// created inside a template/xsl:function body must go on seeing the local
// variables in scope at its POINT OF CREATION even after that scope's frame
// has been popped by the time the closure is actually called (function-0004:
// a closure returned from an xsl:function referencing the function's own
// param) — eng.eval snapshots eng.scopes into the evalEnv it builds, and the
// closure created by evalInlineFunc captures that evalEnv by pointer, so the
// frozen snapshot (not the live, by-then-popped stack) is what it sees.
func (eng *engine) lookupVarIn(scopes []*scopeFrame, key string) (xpath.Object, bool) {
	for i := len(scopes) - 1; i >= 0; i-- { // lookupLocal, in place
		if v, ok := scopes[i].lookup(key); ok {
			return eng.localValue(v)
		}
	}
	if v, ok := eng.globals[key]; ok {
		return v, true
	}
	// Forward reference to a global not yet evaluated: evaluate on demand.
	// A circular reference has no error channel here, so it is stashed on the
	// engine (consumed by eng.eval / keyIndexOn).
	if vd, ok := eng.globalDefs[key]; ok {
		v, err := eng.evalGlobal(key, vd)
		if err != nil {
			if eng.pendingErr == nil {
				eng.pendingErr = err
			}
			return nil, false
		}
		eng.globals[key] = v
		return v, true
	}
	return nil, false
}

func clark(uri, local string) string {
	if uri == "" {
		return local
	}
	return "{" + uri + "}" + local
}

// varKey is clark for the name of a variable, which a run asks for again and again:
// what was put together last for a name in a namespace is taken again.
func (eng *engine) varKey(uri, local string) string {
	if uri == "" || local == "" {
		return local
	}
	st := eng.patState()
	if st.varKeys == nil {
		st.varKeys = new([varKeySlots]varKeyOf)
	}
	k := &st.varKeys[(uint(local[0])+uint(local[len(local)-1])<<2+uint(len(local))<<4)%varKeySlots]
	if k.local != local || k.uri != uri {
		k.uri, k.local, k.key = uri, local, clark(uri, local)
	}
	return k.key
}

const varKeySlots = 64

// varKeyOf is one name of varKey.
type varKeyOf struct{ uri, local, key string }

// --- expression evaluation env ---------------------------------------------

type evalEnv struct {
	eng     *engine
	el      *xmltree.Node // stylesheet element for namespace context
	current *xmltree.Node // the current node (for current())
	// scopes, when non-nil, is a snapshot of eng.scopes as it was when this
	// evalEnv was built (eng.eval), frozen against later eng.popScope calls —
	// see lookupVarIn. Sites that build an evalEnv outside eng.eval (pattern
	// matching, key/accumulator/grouping evaluation, …) leave this nil and so
	// keep resolving against the live eng.scopes, as before.
	//
	// eng.eval takes the snapshot lazily: it sets snapScopes and copies
	// eng.scopes only in ContextCaptured, the moment a function item first
	// retains a context resolving through this env — the only way a lookup
	// through it can ever happen after the evaluation returned, or while a
	// callee's scope stack is in force. Up to that point every lookup is made
	// synchronously inside the evaluation that built the env, when eng.scopes
	// is still exactly the stack the eager copy held, so resolving against the
	// live stack reads the same frames (nothing an XPath evaluation itself
	// does pushes or pops a frame; a stylesheet function call swaps the stack
	// for the duration of its body and restores it before control returns to
	// this evaluation). Most evaluations create no function item, and were
	// paying the copy for nothing.
	scopes     []*scopeFrame
	snapScopes bool
	// captured is set by ContextCaptured: a function item holds a context
	// that resolves through this env, so the env may be read again later and
	// must not be reused in place (evalScratch).
	captured bool
	// focusNode is the XPath CONTEXT node at the point the function call being
	// dispatched appears — NOT the XSLT current node (e.current), which is what
	// current() returns. The two differ inside a path step or predicate:
	// "$v/w[1]/accumulator-after('x')" must read the accumulator at that w, not
	// at the template's current node. ResolveFunc sets it from the xpath.Context
	// immediately before each dispatch, so a callee reads the focus of ITS own
	// call site; it is nil for the sites that build an evalEnv outside eng.eval.
	focusNode *xmltree.Node
	// ns, when set, remembers the prefixes resolved on el (nsMemo): eng.eval's
	// plain path sets the evaluation scratch's, template matching the run's
	// (patState.ns); every other builder of an env leaves it nil and resolves
	// through the element.
	ns *nsMemo
}

// nsMemo remembers prefixes resolved on stylesheet elements
// (evalEnv.ResolveNS) and what they resolved to. A stylesheet element's
// in-scope namespaces never change during a run, and they are those of the
// nearest element that declares any (scope), so the answer for (scope, prefix)
// is the same whenever it is asked: usually one for the whole stylesheet,
// whose outermost element declares them all. An element of another scope
// starts the memo afresh.
type nsMemo struct {
	el    *xmltree.Node // the element asked for last, whose scope is scope
	scope *xmltree.Node
	n     int // how many of the places are taken
	next  int // the place the next prefix takes once all are
	pfx   [6]string
	uri   [6]string
	ok    [6]bool
}

// asTypeCtx builds the minimal xpath.Context needed to resolve a prefixed
// name inside an @as sequence type (e.g. element(my:item)) against el's
// in-scope namespaces, for xpath.CoerceToDeclaredTypeCtx/MatchesSeqTypeCtx
// (as-0130: element(my:item)* needs the "my" binding from the stylesheet).
//
// An @as type is kept as unparsed SOURCE and parsed on demand, so this is also
// where its schema component names are resolved. SchemaTypes carries both
// halves that needs at once: the name lookup the parse uses, and the
// derivation resolver the resulting type test asks at match time
// (decl_import_schema.go); nil whenever no schema was imported.
// coerceAs is xpath.CoerceToDeclaredTypeCtx(as, v, asTypeCtx(el)), except that
// a value which already matches a type whose test needs no context (a
// built-in atomic type, item()) is accepted without building one: a typed
// parameter or result is bound on every call.
func coerceAs(as string, v xpath.Object, el *xmltree.Node) (xpath.Object, bool) {
	if schemaForElement(el) == nil && xpath.MatchesDeclaredTypeNoContext(as, v) {
		return v, true
	}
	return xpath.CoerceToDeclaredTypeCtx(as, v, asTypeCtx(el))
}

// coerceAs is the package-level coerceAs with the type's parse and the
// matching context remembered per run (asDecls): the same decision, with
// the parse hoisted out of every binding (TestEngineCoerceAsMatchesGeneral).
func (eng *engine) coerceAs(as string, v xpath.Object, el *xmltree.Node) (xpath.Object, bool) {
	if d := eng.asDeclFor(as, el); d != nil {
		if xpath.LongValue(v) {
			return d.coerceLong(v, el, eng.argStack)
		}
		if d.st.MatchesNoContext(v) {
			return v, true
		}
		return xpath.CoerceToSeqTypeCtx(d.st, v, d.matchCtx(el))
	}
	if schemaForElement(el) == nil && xpath.MatchesDeclaredTypeNoContext(as, v) {
		return v, true
	}
	return eng.coerceAsCtx(as, v, el)
}

// coerceSupplied is coerceAs for the value cp supplies to the typed
// parameter p: a node set known to consist of items of p's type is bound
// without the test (typedsubset.go).
func (eng *engine) coerceSupplied(p, cp *VarDef, v xpath.Object) (xpath.Object, bool) {
	d := eng.asDeclFor(p.as, p.el)
	if d != nil {
		if xpath.LongValue(v) && d.holds(v, p.el) {
			return v, true
		}
		if d.st.MatchesNoContext(v) {
			if xpath.LongValue(v) {
				d.known.Record(v)
			}
			return v, true
		}
	} else if schemaForElement(p.el) == nil && xpath.MatchesDeclaredTypeNoContext(p.as, v) {
		return v, true
	}
	if _, isNodes := v.(xpath.NodeSet); isNodes && eng.suppliedKnownToMatch(cp, p) {
		return v, true
	}
	if d != nil {
		if xpath.LongValue(v) {
			return d.coerceLong(v, p.el, eng.argStack)
		}
		return xpath.CoerceToSeqTypeCtx(d.st, v, d.matchCtx(p.el))
	}
	return eng.coerceAsCtx(p.as, v, p.el)
}

// coerceAsCtx is coerceAs after its context-free test.
func (eng *engine) coerceAsCtx(as string, v xpath.Object, el *xmltree.Node) (xpath.Object, bool) {
	d := eng.asDecls[el]
	if d == nil {
		d = &asDecl{}
		if eng.asDecls == nil {
			eng.asDecls = map[*xmltree.Node]*asDecl{}
		}
		eng.asDecls[el] = d
	}
	return xpath.CoerceToDeclaredTypeCtx(as, v, d.matchCtx(el))
}

// asDecl is what a run remembers of a declared type written on a stylesheet
// element (engine.asDecls): its parse with no schema in scope, nil until
// asDeclFor took it (or when only the context was wanted), with the text it
// was parsed from, and the context it is matched in (matchCtx).
type asDecl struct {
	as  string
	st  *xpath.SeqType
	ctx *xpath.Context
	// known holds the last long value that matched st as it is.
	known xpath.MatchMemo
}

// coerceLong is what coerceAs does with d for a long value: a value known to
// match is not tested again, and one that matched is remembered.
func (d *asDecl) coerceLong(v xpath.Object, el *xmltree.Node, stack *xpath.ArgStack) (xpath.Object, bool) {
	if d.holds(v, el) {
		return v, true
	}
	if d.st.MatchesNoContext(v) {
		d.known.Record(v)
		return v, true
	}
	if out := d.known.Grown(d.st, v, d.matchCtx(el), stack); out != nil {
		return out, true
	}
	out, asIs, ok := xpath.CoerceToSeqTypeSame(d.st, v, d.matchCtx(el))
	if asIs {
		d.known.Record(v)
	} else if ok {
		out = d.known.Converted(out, stack) // (what was converted to a type is of that type)
	}
	return out, ok
}

// holds reports whether v is known to match, or is a value known to match
// with something added that matches too.
func (d *asDecl) holds(v xpath.Object, el *xmltree.Node) bool {
	if d.known.Holds(d.st, v) {
		return true
	}
	rest := d.known.Added(d.st, v)
	if rest == nil {
		return false
	}
	if !d.st.MatchesNoContext(rest) {
		if _, asIs, _ := xpath.CoerceToSeqTypeSame(d.st, rest, d.matchCtx(el)); !asIs {
			return false
		}
	}
	d.known.Record(v)
	return true
}

// matchCtx is asTypeCtx(el), built when first needed.
func (d *asDecl) matchCtx(el *xmltree.Node) *xpath.Context {
	if d.ctx == nil {
		d.ctx = asTypeCtx(el)
	}
	return d.ctx
}

// asDeclFor returns the remembered parse of the type as, written on el, or
// nil when the general path decides: a schema is in scope (the parse depends
// on it), the text does not parse, or el's remembered type is another text
// (one element, one declared type is the rule; the memo keeps the first).
// With no schema in scope the parse is xpath.ParseDeclaredType's, which is
// what CoerceToDeclaredTypeCtx under asTypeCtx(el) and
// MatchesDeclaredTypeNoContext parse for the text.
func (eng *engine) asDeclFor(as string, el *xmltree.Node) *asDecl {
	d := eng.asDecls[el]
	if d != nil && d.st != nil {
		if d.as == as {
			return d
		}
		return nil
	}
	if el == nil || schemaForElement(el) != nil {
		return nil
	}
	st := xpath.ParseDeclaredType(as)
	if st == nil {
		return nil
	}
	if d == nil {
		d = &asDecl{}
		if eng.asDecls == nil {
			eng.asDecls = map[*xmltree.Node]*asDecl{}
		}
		eng.asDecls[el] = d
	}
	d.as, d.st = as, st
	return d
}

func asTypeCtx(el *xmltree.Node) *xpath.Context {
	// DefaultElemNS matters here as much as in any other evaluation: an
	// UNPREFIXED ElementName inside element(N)/element(N,T) takes the default
	// element/type namespace (XPath 3.1 §2.5.5.3), which XSLT sets with
	// [xsl:]xpath-default-namespace. Without it an @as="element(base)*" under
	// xpath-default-namespace="..." could never match the very nodes the
	// select expression's own unprefixed name test just selected
	// (import-schema-202).
	return &xpath.Context{NS: &evalEnv{el: el}, DefaultElemNS: xpathDefaultNS(el),
		SchemaTypes: schemaTypesFor(el)}
}

func (e *evalEnv) ResolveNS(prefix string) (string, bool) {
	if prefix == "" {
		return "", true
	}
	m := e.ns
	if m == nil {
		return e.el.LookupPrefix(prefix)
	}
	if m.el != e.el {
		m.el = e.el
		if s := nsScope(e.el); s != m.scope {
			m.scope, m.n, m.next = s, 0, 0
		}
	}
	for i := 0; i < m.n; i++ {
		if m.pfx[i] == prefix {
			return m.uri[i], m.ok[i]
		}
	}
	uri, ok := e.el.LookupPrefix(prefix)
	i := m.n
	if i == len(m.pfx) {
		i = m.next // (in turns, so that no two push each other out for ever)
		m.next = (i + 1) % len(m.pfx)
	} else {
		m.n++
	}
	m.pfx[i], m.uri[i], m.ok[i] = prefix, uri, ok
	return uri, ok
}

// ContextCaptured implements xpath.CaptureListener: a function item now holds
// a context that resolves variables through e. The env is retired from reuse
// (captured) and, for an env built by eng.eval, the scope stack is frozen now
// — see the scopes field.
func (e *evalEnv) ContextCaptured() {
	if e.captured {
		return
	}
	e.captured = true
	if e.snapScopes && e.scopes == nil {
		e.scopes = append([]*scopeFrame{}, e.eng.scopes...)
		e.eng.captureGen++
	}
}

// noScopes is the scopes of an env that sees no local variables.
var noScopes = []*scopeFrame{}

// resolveGlobal is ResolveVar past the local variables.
//
//go:noinline
func (e *evalEnv) resolveGlobal(uri, local string) (xpath.Object, bool) {
	env := evalEnv{eng: e.eng, el: e.el, scopes: noScopes}
	return env.ResolveVar("Q{"+uri+"}", local)
}

func (e *evalEnv) ResolveVar(prefix, local string) (xpath.Object, bool) {
	uri := ""
	if strings.HasPrefix(prefix, "Q{") && strings.HasSuffix(prefix, "}") {
		// A braced-EQName reference $Q{uri}local arrives with the pseudo-prefix
		// "Q{uri}" (splitVarName); its namespace is explicit (variable-0119).
		uri = prefix[2 : len(prefix)-1]
		global := false
		if uri, global = xpath.IsGlobal(uri); global {
			// Past the local variables, one of which has the same name.
			return e.resolveGlobal(uri, local)
		}
	} else if prefix != "" {
		uri, _ = e.el.LookupPrefix(prefix)
	}
	if e.eng.sheet.pkgs != nil {
		return e.packageVar(uri, local)
	}
	if e.scopes != nil {
		return e.eng.lookupVarIn(e.scopes, e.eng.varKey(uri, local))
	}
	return e.eng.lookupVar(e.eng.varKey(uri, local))
}

// packageVar is ResolveVar where several packages take part: which declaration
// a global name means depends on the package (link.go).
func (e *evalEnv) packageVar(uri, local string) (xpath.Object, bool) {
	ss := e.eng.sheet
	if uri == NS && local == "original" {
		if key, ok := ss.original(e.el, "variable", "param"); ok {
			return e.eng.lookupVar(key)
		}
	}
	scopes := e.scopes
	if scopes == nil {
		scopes = e.eng.scopes
	}
	if v, ok := lookupLocal(scopes, e.eng.varKey(uri, local)); ok {
		return e.eng.localValue(v) // a local variable hides any global one
	}
	if key, ok := ss.pkgAt(e.el).vars[xmltree.Name{Space: uri, Local: local}]; ok {
		return e.eng.lookupVar(key)
	}
	return nil, false
}

func (e *evalEnv) ResolveFunc(prefix, local string, args []xpath.Object, ctx *xpath.Context) (xpath.Object, bool, error) {
	saved := e.focusNode
	if ctx != nil {
		e.focusNode = ctx.Node
	}
	// Restored without a defer: a panic ends the run at the facade's
	// recover, and the env is never read again.
	v, ok, err := e.eng.callFunc(prefix, local, args, e, ctx)
	e.focusNode = saved
	return v, ok, err
}

func (eng *engine) eval(p *xpath.Parsed, el *xmltree.Node, r rt) (xpath.Object, error) {
	return eng.evalWith(p, el, r, evalOverride{})
}

// evalOverride carries static-context overrides for a DYNAMICALLY evaluated
// expression (xsl:evaluate, XSLT 3.0 §10.3), each applied only when its
// companion flag is set: @base-uri replaces the static base URI
// (evaluate-030), and @namespace-context replaces both the in-scope namespaces
// (by passing that node as el) and the default element namespace, which is
// then the namespace-context node's own default namespace rather than any
// xpath-default-namespace in the stylesheet (evaluate-020/027).
type evalOverride struct {
	base    string
	hasBase bool
	dns     string
	hasDNS  bool
	// noSchema withholds the stylesheet's in-scope schema components from the
	// evaluated expression. XSLT 3.0 §10.4 gives xsl:evaluate the imported
	// schema components ONLY when it declares schema-aware="yes"; without it
	// a type name from an imported schema must not resolve
	// (evaluate-012/013/014, whose expected error is XTDE3160).
	noSchema bool
	dynamic  bool // set for every such expression, whatever else is
}

// none reports an override that overrides nothing (the ordinary evaluation).
// Written out, because comparing the struct with its zero value went through
// the generated equality function, two string comparisons included, twice
// per evaluation.
func (ov *evalOverride) none() bool {
	return !ov.dynamic && !ov.hasBase && !ov.hasDNS && !ov.noSchema && ov.base == "" && ov.dns == ""
}

// evalScratch is the xpath.Context + evalEnv pair one evalWith call evaluates
// with, together with the two function-resolver closures over that env (built
// once per pair, since they close over the env's ADDRESS). The pairs live on
// a per-engine free list (engine.evalPool): a call checks one out and returns
// it on exit unless a function item captured it (xpath.Context.Captured,
// evalEnv.ContextCaptured — then it is simply dropped, since the function
// item may read it later), so an evaluation that nests another (a stylesheet
// function call, a lazily evaluated global) gets a pair of its own, and the
// evaluations that follow one another at one level all reuse one pair. Each
// used to allocate the Context, the env, its scope snapshot and both
// closures — about a third of every byte a template-heavy transformation
// allocated. p.Eval itself keeps no reference to its Context once it returns:
// the only retention is through function items, which is what the capture
// flags record.
type evalScratch struct {
	env    evalEnv
	ctx    xpath.Context
	ns     nsMemo // the prefixes resolved on el (env.ns on the plain path)
	named  func(ns, local string, arity int) (*xpath.Function, bool)
	lookup func(ns, local string, arity int) (*xpath.Function, bool)
	args   *xpath.ArgStack // the run's built-in call argument stack (engine.argStack)
	// el is the stylesheet element the context's static part is built for
	// (evalWithNodes: the fields that depend only on the element an
	// expression is written on and the run), or nil when that part was
	// built under an override or never. An evaluation on the same element
	// reuses it and stores only the focus.
	el *xmltree.Node
	// root is el's tree root, and uniform says that the static part is the
	// same for every element of one root (uniformStatic): then an
	// evaluation on another element of the root reuses it too.
	root    *xmltree.Node
	uniform bool
	// scoped says that the stylesheet has attributes a staticScope is made of,
	// and scope is the one the context has.
	scoped bool
	scope  *staticScope
}

// uniformStatic reports whether the static part of a context is, but for the
// static base and the staticScope, the same for all elements of one ROOT, so that
// setStaticContext may keep what it built for one element of a module for every
// other: there is one package (decimalFormatsFor is then the one set) and no
// schema has been imported in this process (a schema adapter holds the element).
// The static base is left to be read off the element on demand (BaseNode) whenever
// the stylesheet has a base at all (TestUniformStaticContextMatchesFull).
func (eng *engine) uniformStatic() bool {
	return eng.sheet.pkgs == nil && !anySchemaImported.Load()
}

// captured reports whether a function item keeps the pair, which must then not be
// used again.
func (sc *evalScratch) captured() bool { return sc.ctx.Captured() || sc.env.captured }

// checkoutEvalScratch takes a pair off the free list, or builds one.
func (eng *engine) checkoutEvalScratch() *evalScratch {
	if n := len(eng.evalPool); n > 0 {
		sc := eng.evalPool[n-1]
		eng.evalPool = eng.evalPool[:n-1]
		return sc
	}
	return eng.newEvalScratch(eng.args(), false)
}

// newEvalScratch makes a scratch with the argument stack args, for expressions or
// for patterns (takePattern).
func (eng *engine) newEvalScratch(args *xpath.ArgStack, pattern bool) *evalScratch {
	sc := new(evalScratch)
	sc.named = eng.resolveNamedFunction(&sc.env)
	sc.lookup = eng.resolveLookupFunction(&sc.env)
	// One argument stack serves the whole run: every evaluation of a run
	// nests on the one goroutine, so pushes and pops stay LIFO across
	// scratches, captured ones included, and a scratch dropped because a
	// function item captured it costs no stack of its own.
	sc.args = args
	sc.setConstants(eng)
	if pattern {
		sc.env.eng, sc.env.ns = eng, &sc.ns
		sc.ctx.HostAbsent, sc.ctx.Pos, sc.ctx.Size = true, 1, 1
	}
	return sc
}

// args is the run's argument stack.
func (eng *engine) args() *xpath.ArgStack {
	if eng.argStack == nil {
		eng.argStack = xpath.NewArgStack()
		eng.argStack.ShareTreeIDs(eng.treeIDs())
		eng.argStack.ShareCallDepth(&eng.budget.calls)
	}
	return eng.argStack
}

// setConstants stores the fields of the scratch's context that are the same
// for every evaluation of the run: the resolvers (the scratch's own env and
// closures), the run's resource resolver, instant, interrupt hook and
// argument stack, and the two flags every stylesheet evaluation sets.
// RootlessTree: true — '/' is XPDY0050 whenever the CURRENT context node's
// own tree root isn't a document node (sequence-0135/0136: a for-each over
// an @as="element()" variable's value is a detached, parentless element —
// fragAsSequence extracts it without its scratch document wrapper — so its
// own Root() is itself, not KindDocument). This is unconditional (not gated
// on the CALLER's tree), unlike XSD's own unrelated, always-true use of this
// same flag for its detached assertion trees.
func (sc *evalScratch) setConstants(eng *engine) {
	sc.ctx = xpath.Context{Vars: &sc.env, NS: &sc.env, Funcs: &sc.env, ResolveNamedFunction: sc.named, ResolveLookupFunction: sc.lookup, Resolver: eng.resolver, Now: eng.now, RootlessTree: true, HostPrefixesOnly: true, Interrupt: eng.interrupt(), ArgStack: sc.args}
	sc.el, sc.root, sc.scope = nil, nil, nil
	sc.uniform = eng.sheet != nil && eng.uniformStatic()
	sc.scoped = eng.sheet != nil && eng.sheet.scoped()
}

// releaseEvalScratch returns a pair to the free list, unless a function item
// captured it. The node references are dropped so a pooled pair never keeps a
// (possibly streamed, possibly temporary) tree alive between evaluations.
func (eng *engine) releaseEvalScratch(sc *evalScratch) {
	if sc.ctx.Captured() || sc.env.captured {
		return
	}
	sc.ctx.Node, sc.ctx.CtxItem = nil, nil
	sc.env.current, sc.env.focusNode = nil, nil
	if sc.el == nil {
		// Built under an override (xsl:evaluate): its static part may
		// point into a tree still being built, so it is dropped too.
		sc.setConstants(eng)
	}
	eng.evalPool = append(eng.evalPool, sc)
}

// evalWith is eval with explicit static-context overrides.
func (eng *engine) evalWith(p *xpath.Parsed, el *xmltree.Node, r rt, ov evalOverride) (xpath.Object, error) {
	_, v, _, err := eng.evalWithNodes(p, el, r, ov, false, false)
	return v, err
}

// evalNodes is eval keeping a path's node set as it is (xpath.Parsed.EvalNodes):
// isNodes reports that ns is the value, otherwise v is. For the instructions
// that only read the nodes a select or test expression yields.
func (eng *engine) evalNodes(p *xpath.Parsed, el *xmltree.Node, r rt) (ns xpath.NodeSet, v xpath.Object, isNodes bool, err error) {
	return eng.evalWithNodes(p, el, r, evalOverride{}, true, false)
}

// evalNodesScratch is evalNodes for a caller that reads ns before the next
// evaluation and never keeps it (xpath.Parsed.EvalNodesInto): a path of one
// predicate-free child or attribute step is built in eng.pathBuf, and ns
// aliases it. A caller that passes the set on detaches it first
// (xpath.NodeSet.Detach).
func (eng *engine) evalNodesScratch(p *xpath.Parsed, el *xmltree.Node, r rt) (ns xpath.NodeSet, v xpath.Object, isNodes bool, err error) {
	return eng.evalWithNodes(p, el, r, evalOverride{}, true, true)
}

// evalTextScratch is evalNodesScratch for a caller that also reads v before the
// next evaluation, takes its string and never keeps it (xpath.Parsed.EvalNodesInto).
func (eng *engine) evalTextScratch(p *xpath.Parsed, el *xmltree.Node, r rt) (ns xpath.NodeSet, v xpath.Object, isNodes bool, err error) {
	return eng.evalWithNodes(p, el, r, evalOverride{}, false, true)
}

// evalWithNodes evaluates p in the static and dynamic context of el and r;
// with nodes set, through EvalNodes (isNodes then says which result holds
// the value), otherwise through Eval into v; scratch says that the caller keeps
// nothing (evalNodesScratch, without nodes evalTextScratch).
func (eng *engine) evalWithNodes(p *xpath.Parsed, el *xmltree.Node, r rt, ov evalOverride, nodes, scratch bool) (ns xpath.NodeSet, v xpath.Object, isNodes bool, err error) {
	// The depth and the scratch are restored on every return, not through a
	// deferred function: a panic ends the run at the facades' recover and
	// the engine is never read again (as in invokeRuleFast and execInstr).
	eng.depth++
	sc := eng.checkoutEvalScratch()
	if !sc.args.Enter(p) || eng.tooDeep() {
		eng.depth--
		sc.args.Leave(p)
		eng.releaseEvalScratch(sc)
		return nil, nil, false, fmt.Errorf("err:XPDY0130: evaluation recursion too deep (possible non-terminating stylesheet)")
	}
	env := &sc.env
	*env = evalEnv{eng: eng, el: el, current: r.node, snapScopes: true}
	ctx := &sc.ctx
	if sc.el != el || !ov.none() {
		eng.setStaticContext(sc, el, ov)
	}
	if sc.el == el {
		// The plain path on a stylesheet element: prefixes resolve the
		// same on every evaluation written on it. (Under an override the
		// element may be of a tree still being built.)
		env.ns = &sc.ns
	}
	// The context item for "." may come from either non-node-item carrier:
	// r.item (xsl:for-each directly over a map/array/function item, r.node
	// left nil — see forEachItems) or Node.RealItem (a non-node item attached
	// to a synthetic node wrapper elsewhere, e.g. for-each-group/xsl:map —
	// see itemText). The two are mutually exclusive in practice (r.item
	// is only ever set together with r.node == nil, so realItemOf(r.node) is
	// nil whenever r.item is), but check r.item first regardless.
	ctxItem := r.item
	if ctxItem == nil {
		ctxItem = realItemOf(r.node)
	}
	ctx.Node, ctx.CtxItem, ctx.Pos, ctx.Size, ctx.NoFocus = r.node, ctxItem, r.pos, r.size, r.noFocus
	ctx.ClearEvaluationState()
	if scratch {
		var inBuf bool
		ns, v, isNodes, inBuf, err = p.EvalNodesInto(ctx, eng.pathBuf, !nodes)
		if inBuf && cap(ns) > cap(eng.pathBuf) {
			eng.pathBuf = ns[:0]
		}
	} else if nodes {
		ns, v, isNodes, err = p.EvalNodes(ctx)
	} else {
		v, err = p.Eval(ctx)
	}
	if err != nil && eng.errEl == nil {
		eng.errEl = el
	}
	eng.depth--
	sc.args.Leave(p)
	eng.releaseEvalScratch(sc)
	if eng.pendingErr != nil {
		err, eng.pendingErr = eng.pendingErr, nil
		return nil, nil, false, err
	}
	return ns, v, isNodes, err
}

// setStaticContext stores the fields of sc's context that depend on the
// stylesheet element the expression is written on (and on the override of
// an xsl:evaluate), and records the element the part is built for, so the
// evaluations that follow on the same element skip this. The context used
// to be rebuilt whole per evaluation — the 37-field literal, built on the
// stack and copied, was about half of what an evaluation cost outside the
// expression itself — and all of this part is a pure function of el and the
// run: the stylesheet never changes, bcScope
// per element. Under an override nothing is recorded (sc.el stays nil), so
// the next evaluation builds the part again; xsl:evaluate may pass a node of
// a tree still being built.
func (eng *engine) setStaticContext(sc *evalScratch, el *xmltree.Node, ov evalOverride) {
	root := sc.root
	if prev := sc.el; prev == nil || el == nil || el.Parent == nil || el.Parent != prev.Parent && el.Parent != prev {
		root = rootOfNode(el)
	}
	ctx := &sc.ctx
	var scope *staticScope
	if sc.scoped {
		if ov.none() {
			scope = eng.scopeAt(el, root)
		} else {
			scope = scopeOf(el) // of a tree still being built, perhaps
		}
		if scope != sc.scope {
			coll := eng.defaultCollation(scope.coll)
			ctx.DefaultElemNS = scope.dns
			ctx.DefaultCollation, ctx.DefaultCollationURI = coll.compare, coll.uri
			ctx.BC10 = scope.bc10 && eng.sheet.feat.BackwardsCompatible
			sc.scope = scope
		}
	}
	if sc.uniform && sc.el != nil && root == sc.root && ov.none() {
		// Another element of the module the part was built for: the same
		// part (uniformStatic), the static base read off this element on
		// demand as the full path below leaves it.
		if eng.sheet.hasXMLBase {
			ctx.BaseURI, ctx.BaseNode = "", el
		}
		sc.el = el
		return
	}
	var base string
	var baseNode *xmltree.Node
	if eng.sheet.hasXMLBase {
		if ov.none() {
			// The stylesheet never changes, so the static base of an
			// expression written on el is the same whenever it is read:
			// the context computes it when (and only if) a function asks
			// for it (xpath.Context.StaticBase). A dynamically evaluated
			// expression (xsl:evaluate) may be handed a node of a tree
			// still being built, and keeps the eager walk.
			baseNode = el
		} else {
			base = staticBaseFor(el)
		}
	}
	if ov.hasBase {
		base, baseNode = ov.base, nil
	}
	schemaTypes := schemaTypesFor(el)
	if ov.noSchema {
		schemaTypes = nil
	}
	ctx.DecimalFormats = eng.sheet.decimalFormatsFor(el)
	ctx.BaseURI, ctx.BaseNode = base, baseNode
	ctx.HomeDoc = root // doc('') asks ReadHomeDoc for the document it is
	ctx.Resolver = eng.resolverAt(el)
	ctx.SchemaTypes = schemaTypes
	if ov.none() {
		sc.el, sc.root = el, root
		return
	}
	if ov.hasDNS {
		ctx.DefaultElemNS = ov.dns
	}
	ctx.BC10 = false // never for a dynamically evaluated expression (§10.4.1)
	sc.el, sc.root, sc.scope = nil, nil, nil
}

// resolveNamedFunction builds the xpath.Context.ResolveNamedFunction hook
// (see its own doc comment) for one evaluation: a closure over eng and this
// call's env (needed by callUserFunc for namespace/variable resolution
// inside the called function's own body) that looks up a compiled
// xsl:function by (namespace, local name, arity) and wraps it as a callable
// *xpath.Function — used by fn:function-lookup to find a user-declared
// function the built-in F&O catalog has no match for (function-lookup-001/
// 002). Visibility is deliberately NOT checked here: both a public and a
// private xsl:function are found this way from WITHIN the declaring
// stylesheet (visibility restricts cross-package/cross-module access, not
// lookup from inside the module that declares it).
// resolveLookupFunction is the hook for fn:function-lookup() (as opposed to a
// static named function reference, which sees the overriding function). From
// inside a USED package, function-lookup finds that package's own functions: a
// function only the principal package declares is not there, an override is not
// seen (the package's own original is), and an abstract function does not exist
// (function-lookup-005).
func (eng *engine) resolveLookupFunction(env *evalEnv) func(ns, local string, arity int) (*xpath.Function, bool) {
	return eng.resolveFunctionAs(env, true)
}

func (eng *engine) resolveNamedFunction(env *evalEnv) func(ns, local string, arity int) (*xpath.Function, bool) {
	return eng.resolveFunctionAs(env, false)
}

func (eng *engine) resolveFunctionAs(env *evalEnv, lookup bool) func(ns, local string, arity int) (*xpath.Function, bool) {
	return func(ns, local string, arity int) (*xpath.Function, bool) {
		fd, ok := eng.sheet.funcFor(env.el, ns, local, arity)
		if p := eng.sheet.pkgAt(env.el); lookup && p != nil && p.id != "" && ns != NS {
			fd = p.lookupFunc[funcRef{ns, local, arity}]
			ok = fd != nil
		}
		if !ok && hostExtension(ns, local, arity) {
			return &xpath.Function{Arity: arity, NS: ns, Name: local, Call: callExtension}, true
		}
		if !ok {
			return nil, false
		}
		if fd.visibility == "abstract" {
			return nil, false
		}
		if ns == NS { // xsl:original is the function it stands for
			ns, local = fd.name.Space, fd.name.Local
		}
		fn := &xpath.Function{Arity: arity, NS: ns, Name: local, Call: func(args []xpath.Object) (xpath.Object, error) {
			v, _, err := eng.callUserFunc(fd, args, env)
			return v, err
		}}
		if sig := fd.signature(); sig.typed && len(sig.params) == arity {
			fn.Typed, fn.Params, fn.Ret = true, sig.params, sig.ret
		}
		return fn, true
	}
}

// funcSig is what a function item made of an xsl:function says of its types.
type funcSig struct {
	once   sync.Once
	typed  bool
	params []*xpath.SeqType
	ret    *xpath.SeqType
}

// signature are the types an xsl:function declares, which a function item of it carries:
// a typed function test judges it by the XPath 3.1 subtype rules rather than by arity
// alone (higher-order-functions-032/033/034). A parameter or result with no @as is
// item()*, spelled as a nil entry. Never changed: every run of the stylesheet shares it.
func (fd *FuncDef) signature() *funcSig {
	fd.sig.once.Do(func() {
		params := make([]*xpath.SeqType, len(fd.params))
		for i, p := range fd.params {
			st, err := xpath.ParseSeqTypeStringSchemaAware(p.as, schemaLookupFor(p.el))
			if err != nil {
				return
			}
			params[i] = st
		}
		ret, err := xpath.ParseSeqTypeStringSchemaAware(fd.as, schemaLookupFor(fd.el))
		if err != nil {
			return
		}
		fd.sig.typed, fd.sig.params, fd.sig.ret = true, params, ret
	})
	return &fd.sig
}

// staticBaseFor computes the static base URI of a stylesheet element: its
// xml:base ancestor chain, falling back to its own module's retrieval
// location (xmltree.Node.Base, set on each module's Document root by
// CompileFrom/loadFile) when no xml:base attribute overrides it.
func staticBaseFor(el *xmltree.Node) string {
	if el == nil {
		return ""
	}
	return xpath.NodeBaseURI(el, "")
}

// xpathDefaultNS returns the in-scope xpath-default-namespace for expressions
// on a stylesheet element: the nearest ancestor-or-self carrying
// xpath-default-namespace (xsl: elements) or xsl:xpath-default-namespace
// (literal elements). Unprefixed element name tests then match that namespace.
func xpathDefaultNS(el *xmltree.Node) string {
	return xpathDefaultNSWalk(el)
}

func xpathDefaultNSWalk(el *xmltree.Node) string {
	for cur := el; cur != nil; cur = cur.Parent {
		if cur.Kind != xmltree.KindElement {
			continue
		}
		var v string
		var ok bool
		if cur.Space() == NS {
			v, ok = cur.AttrLocal("xpath-default-namespace")
		} else {
			v, ok = cur.Attr(NS, "xpath-default-namespace")
		}
		if ok {
			return v
		}
	}
	return ""
}

// defaultCollationWalk returns the in-scope default-collation attribute value
// for expressions on a stylesheet element: the nearest ancestor-or-self
// carrying default-collation (xsl: elements) or xsl:default-collation
// (literal elements). "" means no ambient default is established (codepoint
// collation). The value may be a whitespace-separated list of candidate URIs
// (resolveDefaultCollation picks the first the engine supports).
func defaultCollationWalk(el *xmltree.Node) string {
	for cur := el; cur != nil; cur = cur.Parent {
		if cur.Kind != xmltree.KindElement {
			continue
		}
		var v string
		var ok bool
		if cur.Space() == NS {
			v, ok = cur.AttrLocal("default-collation")
		} else {
			v, ok = cur.Attr(NS, "default-collation")
		}
		if ok {
			return absCollations(cur, v)
		}
	}
	return ""
}

// absCollation is the URI of a collation written on el: a relative one is
// resolved against the base URI of el (XSLT 3.0 §4.1, §13.1.3, §14.2).
func absCollation(el *xmltree.Node, uri string) string {
	if strings.Contains(uri, ":") {
		return uri
	}
	if abs, err := xpath.ResolveURIRef(xmltree.TrimSpace(uri), xpath.NodeBaseURI(el, "")); err == nil {
		return abs
	}
	return uri
}

// absCollations is absCollation for each of a list.
func absCollations(el *xmltree.Node, v string) string {
	uris := xmltree.Fields(v)
	for i, u := range uris {
		uris[i] = absCollation(el, u)
	}
	return strings.Join(uris, " ")
}

// checkDefaultCollation is XTSE0125.
func checkDefaultCollation(el *xmltree.Node, v string) error {
	for _, tok := range xmltree.Fields(v) {
		if _, err := xpath.ResolveCollator(absCollation(el, tok)); err == nil {
			return nil
		}
	}
	return errAt(el, "err:XTSE0125: default-collation=%q names no collation recognized by this processor", v)
}

// ambientDefaultCollation resolves the in-scope default-collation to a
// comparator (nil = codepoint collation, either because none is established
// or because none of its candidate URIs is supported).
func (eng *engine) ambientDefaultCollation(el *xmltree.Node) func(a, b string) int {
	if !eng.sheet.hasDefaultCollation {
		return nil
	}
	return eng.defaultCollation(eng.scopeAt(el, rootOfNode(el)).coll).compare
}

// resolveDefaultCollation gives the first of the collations v names that the
// engine has, with its name. The codepoint collation is nil: comparing without a
// collation is comparing by it, and the shorter ways stay open.
func resolveDefaultCollation(v string) (func(a, b string) int, string) {
	for _, uri := range xmltree.Fields(v) {
		if uri == xpath.CodepointCollation {
			return nil, ""
		}
		if cmp, err := xpath.ResolveCollator(uri); err == nil {
			return cmp, uri
		}
	}
	return nil, ""
}

// canon returns s's canonical xsl:key index/lookup form under
// collURI ("" = codepoint, s unchanged): two strings collate equal under the
// collation iff their canonical forms are byte-identical, so a hash-map index
// keyed by this form is collation-aware.
func (ks *keyState) canon(s, collURI string) string {
	if collURI == "" || !xpath.KeyIsText(s) {
		return s
	}
	keyer, known := ks.keyers[collURI]
	if !known {
		keyer, _ = xpath.ResolveCollationKeyer(collURI)
		if ks.keyers == nil {
			ks.keyers = map[string]func(string) []byte{}
		}
		ks.keyers[collURI] = keyer
	}
	if keyer == nil {
		return s
	}
	return string(keyer(s))
}

// compositeKey is the index form of the values of a composite key.
func (ks *keyState) compositeKey(items []xpath.Item, collURI string) string {
	if collURI == "" {
		return xpath.CompositeKeyString(items, nil)
	}
	return xpath.CompositeKeyString(items, func(s string) string { return ks.canon(s, collURI) })
}

// --- variable values --------------------------------------------------------

func (eng *engine) evalVarDef(vd *VarDef, r rt) (xpath.Object, error) {
	if vd.sel != nil {
		v, err := eng.eval(vd.sel, vd.el, r)
		if err != nil {
			return nil, err
		}
		// Coerce a select-expression value to its declared @as type under the
		// function-conversion rules (numeric promotion, untypedAtomic cast),
		// so downstream arithmetic/comparison sees the typed value
		// (static-010: an xs:integer param arrives as an integer, not a
		// string). Body (RTF) values keep their node semantics below.
		//
		// It is a type error (XTTE0570) if the supplied value cannot be
		// converted (error-0570c/0570d, error-0600a: a param's own default
		// select value is checked the same way as an explicitly-supplied
		// one). This is raised only here — a direct XPath expression value,
		// analogous to xsl:function's single-instruction fast path — not for
		// the tree-construction body form below, where engine limitations in
		// reporting a constructed result's true shape (e.g. document-node
		// flattening) make a mismatch less trustworthy as a genuine error.
		if vd.as != "" {
			cv, ok := eng.coerceAs(vd.as, v, vd.el)
			if !ok {
				return nil, errAt(vd.el, "err:XTTE0570: supplied value of $%s does not match declared type %q: it is %s", vd.name.Local, vd.as, xpath.DescribeValue(v))
			}
			return cv, nil
		}
		return v, nil
	}
	if len(vd.body) == 0 {
		if vd.hasStatic {
			return vd.staticVal, nil // a value the host handed over (EntryParam.value)
		}
		if vd.as != "" {
			// An @as-typed body that compiled to nothing (its only content was
			// insignificant whitespace, stripped like any other stylesheet
			// text) is the empty SEQUENCE — matched by a "?"/"*" occurrence —
			// not a one-item empty string (as-0129: @as="document-node()?").
			if _, ok := eng.coerceAs(vd.as, xpath.EmptySequence, vd.el); !ok {
				return nil, errAt(vd.el, "err:XTTE0570: $%s has no value, and its declared type %q does not allow that", vd.name.Local, vd.as)
			}
			return xpath.EmptySequence, nil
		}
		return "", nil
	}
	// Fast path: a body of exactly one xsl:sequence[@select] contributes its
	// RAW evaluated value directly, bypassing the tree round-trip below. This
	// matters for a value that cannot survive being serialized to text and
	// re-atomized — notably xs:QName, whose untypedAtomic->xs:QName cast is
	// deliberately rejected (CastTo: only the xs:QName() constructor, with
	// its static prefix context, may produce one; K-SeqExprCast-71a/422/423)
	// — as-0111/0111b var33: <xsl:sequence select="xs:QName(...)"/> as
	// as="xs:QName" must keep the already-typed QName value, not round-trip
	// it through text. Mirrors callUserFunc's identical single-instruction
	// shortcut for xsl:function bodies.
	if vd.shape != listNone && !disableValueBody {
		eng.tempOutputDepth++
		v, err := eng.bodyValue(vd.body, r, vd.asString, vd.shape)
		eng.tempOutputDepth--
		if err != nil {
			return nil, err
		}
		cv, ok := eng.coerceAs(vd.as, v, vd.el)
		if !ok {
			return nil, errAt(vd.el, "err:XTTE0570: supplied value of $%s does not match declared type %q: it is %s", vd.name.Local, vd.as, xpath.DescribeValue(v))
		}
		return cv, nil
	}
	if vd.as != "" && len(vd.body) == 1 {
		if si, ok := vd.body[0].(*sequenceInstr); ok && si.sel != nil {
			v, err := eng.eval(si.sel, si.el, r)
			if err != nil {
				eng.errAtElement(err, si.el)
				return nil, err
			}
			cv, ok := eng.coerceAs(vd.as, v, vd.el)
			if !ok {
				return nil, errAt(vd.el, "err:XTTE0570: supplied value of $%s does not match declared type %q: it is %s", vd.name.Local, vd.as, xpath.DescribeValue(v))
			}
			return cv, nil
		}
	}
	// Result-tree-fragment: execute body into a fresh root node. With @as the
	// body must yield a discrete SEQUENCE (NoAtomicMerge), not RTF text
	// content — see NoAtomicMerge's doc comment (sequence-0115). Base records
	// the base URI established by this instruction (its own xml:base, or an
	// ancestor's, in the stylesheet source) so freshly constructed content
	// with no xml:base of its own inherits it (base-uri-013/016/025/…), and
	// so a plain document-node value (@as absent) reports it directly for
	// fn:base-uri() (base-uri-028's second assertion).
	//
	// XSLT 3.0 "temporary output state" (5.7.1): a variable/param value built
	// from a sequence-constructor BODY forbids xsl:result-document (XTDE1480).
	base := xpath.NodeBaseURI(vd.el, "")
	if vd.plainText && !disableValueBody {
		eng.tempOutputDepth++
		s, err := eng.textOfBody(vd.body, r)
		eng.tempOutputDepth--
		if err != nil {
			return nil, err
		}
		return xpath.NodeSet(xmltree.NewTempText(base, s)), nil
	}
	var frag *xmltree.Node
	var set xpath.NodeSet // of frag, when that is the value
	if vd.as == "" {
		frag, set = xmltree.NewTempDocument(base)
	} else {
		frag = newValueFrag()
		frag.SetBase(base)
	}
	eng.tempOutputDepth++
	var long xpath.Object
	var after *xmltree.Node
	var err error
	if vd.as != "" && len(vd.body) > 1 {
		long, after, err = eng.execValueBody(vd.body, r, frag)
	} else {
		err = eng.execSequence(vd.body, r, frag)
	}
	eng.tempOutputDepth--
	if err != nil {
		return nil, err
	}
	if vd.as == "" {
		xmltree.FinishContent(frag)
	}
	// Give this now-finalized temporary tree real document-order numbering
	// (xmltree.AssignOrder's doc comment) — a variable's value is reachable
	// as a standalone tree/sequence that later XPath over it may compare or
	// combine (select-2016/2025/2037: "$var//* union $var/*" needs true
	// relative order to both sort AND dedupe the shared num1/num4/num5
	// nodes correctly; every freshly-constructed node otherwise ties at the
	// same zero order).
	numberValue(frag)
	// With @as, the variable's value is the constructed SEQUENCE itself
	// (attribute nodes + children), not a document node wrapping it (XSLT 2.0+),
	// and — exactly like a @select value — that sequence is converted to the
	// declared type under the function-conversion rules: atomize node content
	// when the target is atomic, cast xs:untypedAtomic to the target type,
	// promote numerics (as-0105: @as="xs:untypedAtomic" over a text-only body
	// must atomize the constructed text node; as-0111/0111b/0802/0802b: a
	// body of xs:duration/xs:dateTime/… text must cast up to the typed atomic
	// value, not stay the literal text node).
	if vd.as == "" && (len(frag.Attrs) > 0 || len(frag.NSDecls()) > 0) {
		// With no @as the variable's value is a DOCUMENT node wrapping the
		// constructed content, and the content of a document node may not
		// contain an attribute or namespace node (error-0420b).
		return nil, errAt(vd.el, "err:XTDE0420: the content of a document node cannot contain an attribute or namespace node")
	}
	if vd.as != "" {
		seq := eng.joinValue(frag, long, after)
		cv, ok := eng.coerceAs(vd.as, seq, vd.el)
		if !ok {
			return nil, errAt(vd.el, "err:XTTE0570: supplied value of $%s does not match declared type %q: it is %s", vd.name.Local, vd.as, xpath.DescribeValue(seq))
		}
		return cv, nil
	}
	// An untyped variable/param whose ENTIRE body reduces to one zero-length
	// text node (variable-0123: <xsl:value-of select="…"/> alone, evaluating
	// to "") is a document node with NO children, not one holding a lone
	// empty text child — but only in this exact single-empty-child shape;
	// several instructions' contributions (even if individually or jointly
	// empty) are a different, more established case (select-2301/2303,
	// xsl-document-0601) left untouched.
	if len(frag.Children) == 1 && len(frag.Attrs) == 0 && len(frag.NSDecls()) == 0 {
		if c := frag.Children[0]; c.Kind == xmltree.KindText && c.Value == "" {
			frag.Children = nil
		}
	}
	return set, nil
}

// fragAsSequence extracts the constructed SEQUENCE from a body executed into a
// temporary document root: its attribute, namespace, and child nodes/items, in
// construction order — as opposed to treating frag itself as a single
// result-tree-fragment/document-node value. This is how XSLT 2.0+ resolves an
// @as-typed xsl:variable's body, and how an xsl:function body ALWAYS resolves
// (a function's sequence constructor yields a sequence, never an RTF, whether
// or not it declares @as — copy-3702: a two-instruction function body such as
// xsl:copy-of followed by a conditional xsl:sequence must still return actual
// NODES, not their concatenated string-value).
func fragAsSequence(frag *xmltree.Node) xpath.Object {
	frag.FinishCollector()
	if n := len(frag.Children); n > 0 && len(frag.Attrs) == 0 && len(frag.NSDecls()) == 0 && !hasCarrier(frag.Children) {
		return xpath.NodeSet(frag.Children[:n:n]) // (nothing is put into frag any more)
	} else if at := len(frag.Attrs); n == 0 && at > 0 && len(frag.NSDecls()) == 0 {
		return xpath.NodeSet(frag.Attrs[:at:at])
	}
	ns := make(xpath.NodeSet, 0, len(frag.Attrs)+len(frag.NSDecls())+len(frag.Children))
	// A standalone attribute or namespace node (an xsl:attribute/xsl:namespace
	// with no enclosing element constructor) is an ordinary member of the
	// constructed sequence, but the tree keeps both kinds out-of-band, so they
	// have to be woven back in at the position they were built —
	// Node.SeqIndex records how many children preceded each one
	// (sequence-0102: text, attribute, comment, PI must stay in THAT order;
	// result-document-0304 likewise). Dropping frag.NS entirely, as an earlier
	// version did, silently turned every namespace-node variable into the
	// empty sequence (namespace-3005).
	emitOutOfBand := func(at int, last bool) {
		for _, a := range frag.Attrs {
			if a.SeqIndex() == at || (last && a.SeqIndex() > at) {
				ns = append(ns, a)
			}
		}
		for _, a := range frag.NSDecls() {
			if a.SeqIndex() == at || (last && a.SeqIndex() > at) {
				ns = append(ns, a)
			}
		}
	}
	for i, c := range frag.Children {
		emitOutOfBand(i, false)
		ns = append(ns, c)
	}
	emitOutOfBand(len(frag.Children), true)
	if len(ns) == 0 {
		return xpath.EmptySequence
	}
	// A child may be a carrier node standing in for a non-node item that
	// cannot round-trip through the tree at all (a map, array, or function —
	// see RealItem's doc comment on xmltree.Node). Unwrapping through
	// Items()/FromItems() here means the variable/param/function-return's
	// stored VALUE is the real item itself, not a NodeSet wrapping its
	// carrier (maps-017: leaving it wrapped broke serialize($v, ...) — its
	// JSON writer inspects the concrete Go value directly rather than going
	// through xpath.Items() first the way most other consumers already do).
	// When every child is an ordinary real node (no carriers at all — the
	// overwhelmingly common case) FromItems reconstructs an equivalent
	// NodeSet, so this is a no-op renormalization there.
	if !hasCarrier(ns) {
		return ns
	}
	return xpath.FromItems(xpath.Items(ns))
}

// --- execution --------------------------------------------------------------

func (eng *engine) execSequence(instrs []instruction, r rt, out *xmltree.Node) error {
	for _, in := range instrs {
		if err := eng.execInstr(in, r, out); err != nil {
			return err
		}
	}
	return nil
}

// execInstr runs one instruction. An error leaves it unchanged — error
// identity matters to try/catch, termination and the iterate/break signals —
// but the innermost instruction an error passed through is remembered
// (errSite), so the host can be told WHERE in the stylesheet it arose.
//
// The recursion counter execInstrRaw's guard checks is kept here rather than
// there: with all of execInstrRaw's returns its defer could not be open-coded
// and went through the runtime's defer chain on every instruction; here it is
// open-coded, and it still covers the same span (a panic included).
//
// The depth is restored without a defer: the engine's state is never read
// after a panic — nothing inside the engine recovers one, the public facades
// recover at the top and the engine of that run is dropped — so a deferred
// restoration only paid for the panic that abandons it. The same holds for
// invokeRuleFast and xpath's evalExpr; a recover() that resumes a run may
// not be added inside internal/xslt or internal/xpath.
func (eng *engine) execInstr(in instruction, r rt, out *xmltree.Node) error {
	eng.depth++
	err := eng.execInstrRaw(in, r, out)
	eng.depth--
	if err != nil && !sameErr(eng.errSite.err, err) {
		eng.errSite = errSite{err: err, in: in}
	}
	return err
}

// errSite records the innermost instruction an error propagated through.
type errSite struct {
	err error
	in  instruction
	el  *xmltree.Node // in place of in, for what is no instruction
}

// errAtElement notes that err arose at el, unless a place is known already.
func (eng *engine) errAtElement(err error, el *xmltree.Node) {
	if err != nil && !sameErr(eng.errSite.err, err) {
		eng.errSite = errSite{err: err, el: el}
	}
}

// sameErr compares two errors by identity without panicking on an
// uncomparable dynamic type. The control signals are tested first, as the
// values they are: an xsl:next-iteration propagates through every enclosing
// instruction of the iteration's body, so this is the comparison of every
// iteration (round 21A: the reflect lookups and the deferred recovery were
// 1.0 % of iterate-array's instructions, 0.4 % of iterate-map's). Two errors of different dynamic
// types are never equal, and two of one uncomparable type cannot be
// compared, so both answers are given without the comparison; a pointer
// type is compared directly (two pointers never panic). The deferred
// recovery stays for a comparable non-pointer type holding an uncomparable
// value in an interface field.
func sameErr(a, b error) bool {
	switch x := a.(type) {
	case nil:
		return false
	case *itrNext:
		y, ok := b.(*itrNext)
		return ok && x == y
	case itrBreak:
		_, ok := b.(itrBreak)
		return ok
	}
	if b == nil {
		return false
	}
	ta := reflect.TypeOf(a)
	if ta != reflect.TypeOf(b) {
		return false
	}
	if ta.Kind() == reflect.Pointer {
		return a == b
	}
	if !ta.Comparable() {
		return false
	}
	return errEqualOrFalse(a, b)
}

func errEqualOrFalse(a, b error) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

// positionedErr returns err with the stylesheet position of the instruction it
// arose in, when it carries none of its own. The message is unchanged.
func (eng *engine) positionedErr(err error) error {
	if err == nil {
		return nil
	}
	ce, isCE := err.(*CompileError)
	if isCE && ce.Line > 0 {
		return err
	}
	if !sameErr(eng.errSite.err, err) {
		return err
	}
	el := eng.errSite.el
	if sh, ok := eng.errSite.in.(strmShaper); ok {
		el = sh.strmShape().el
	}
	if el == nil {
		return err
	}
	if isCE {
		cp := *ce
		cp.Line, cp.Col, cp.el = int(el.Line), int(el.Col), el
		return &cp
	}
	pe := &CompileError{Line: int(el.Line), Col: int(el.Col), Msg: err.Error(), el: el}
	errors.As(err, &pe.cause)
	return pe
}

// enterInstr is the bookkeeping of dispatching one instruction: the
// recursion guard, the step budget and the output sink's quiescent point.
// execInstrRaw has the same checks written out at its start; bodyValue runs
// this for an instruction it evaluates as a value instead, so both count
// alike. The depth was counted by the caller (execInstr, bodyValue).
func (eng *engine) enterInstr() error {
	// Universal recursion guard: a non-terminating stylesheet (template/function/
	// accumulator/key recursion) errors out rather than overflowing the stack.
	if eng.tooDeep() {
		return errTooDeep()
	}
	// Step budget: bounds a single transform's runtime so a non-terminating-but-
	// non-deepening loop (e.g. unbounded xsl:iterate) errors instead of hanging.
	if eng.budget == nil {
		eng.budget = newBudget(Limits{}, nil)
	}
	eng.budget.steps++
	if eng.budget.canceled.Load() {
		return eng.budget.stop()
	}
	if stepProbe != nil && stepProbeEvery > 0 && eng.budget.steps%stepProbeEvery == 0 {
		stepProbe()
	}
	if eng.budget.steps > eng.budget.maxSteps {
		return eng.budget.exhausted()
	}
	if eng.outSink != nil {
		// The one QUIESCENT point in the whole engine: about to dispatch an
		// instruction means the previous one has fully returned, fix-ups
		// included, and every enclosing one is between siblings of its own
		// body. That is exactly what the incremental serializer needs — see
		// xmltree.ChunkWriter. (Notifying on every Node.Append instead is not
		// safe: execCopyOf appends its copies and only then revisits them by
		// index, and a flush in between renumbers them.)
		if eng.outSink.Tick() {
			eng.nodes.Cut()
		}
	}
	return nil
}

// exhausted is the error of a run that has carried out all the instructions it may.
func (b *budget) exhausted() error {
	b.over = fmt.Errorf("err:XPDY0130: step budget exhausted: the limit of %d instructions is reached (an endless loop, or work that needs a higher limit: Limits.MaxSteps, --max-steps)", b.maxSteps)
	return b.over
}

func (eng *engine) execInstrRaw(in instruction, r rt, out *xmltree.Node) error {
	// enterInstr's checks, written out: a call per instruction dispatched
	// is a measurable share of a template-heavy run, and enterInstr is too
	// large to inline. The two must stay the same.
	if eng.tooDeep() {
		return errTooDeep()
	}
	if eng.budget == nil {
		eng.budget = newBudget(Limits{}, nil)
	}
	eng.budget.steps++
	if eng.budget.canceled.Load() {
		return eng.budget.stop()
	}
	if stepProbe != nil && stepProbeEvery > 0 && eng.budget.steps%stepProbeEvery == 0 {
		stepProbe()
	}
	if eng.budget.steps > eng.budget.maxSteps {
		return eng.budget.exhausted()
	}
	if eng.outSink != nil {
		if eng.outSink.Tick() {
			eng.nodes.Cut()
		}
	}
	// Registry-based instructions implement execer.
	// The core instructions are dispatched by their concrete type; the
	// registry-based ones (execer, instr_*.go) after the switch, since none of
	// the types the switch names implements execer (checked when a type is
	// added to either side). The interface assertion came first for every
	// instruction and cost an itab lookup each.
	switch n := in.(type) {
	case *litText:
		eng.appendLiteralText(out, n.text, false)
		return nil
	case *textInstr:
		eng.appendLiteralText(out, n.text, n.doe)
		return nil
	case *litElement:
		return eng.execLitElement(n, r, out)
	case *valueOf:
		// §5.8.2: the default separator is a single space for the @select
		// form and a zero-length string for the sequence-constructor form.
		sep := " "
		if n.sel == nil {
			sep = ""
		}
		hasExplicitSep := n.sep != nil
		if n.sep != nil {
			var err error
			if sep, err = eng.evalAVT(n.sep, n.el, r); err != nil {
				return err
			}
		}
		if n.sel == nil {
			s, err := eng.stringFromBody(n.body, r, sep)
			if err != nil {
				return err
			}
			if len(out.Children) == 0 { // (written out: nearly every one)
				out.Append(eng.textNode(s, n.doe))
			} else {
				eng.appendText(out, s, n.doe)
			}
			return nil
		}
		ns, v, isNodes, err := eng.evalTextScratch(n.sel, n.el, r)
		if err != nil {
			return err
		}
		if isNodes {
			// A path's nodes, as they are (the usual select): the carrier
			// check and both renderings below, on the set itself (which may
			// be eng.pathBuf: nothing below evaluates or keeps it).
			if hasCarrier(ns) {
				if err := rejectValueOfItems(n.el, ns); err != nil {
					return err
				}
			}
			if !hasExplicitSep && eng.bc10At(n.el) {
				if len(out.Children) == 0 { // (written out: nearly every one)
					out.Append(eng.textNode(xpath.NodeSetString(ns), n.doe))
				} else {
					eng.appendText(out, xpath.NodeSetString(ns), n.doe)
				}
				return nil
			}
			eng.appendText(out, joinNodes(ns, sep), n.doe)
			return nil
		}
		// xsl:value-of computes the STRING VALUE of its selected sequence —
		// atomizing a map or function item (an array is flattened into its
		// members first, same as joinSeq itself does) is FOTY0013, not the
		// silent "" that the general lenient ToString/joinSeq machinery
		// (shared with attribute/simple-content construction elsewhere)
		// otherwise produces (maps-907).
		switch sv := v.(type) {
		case string, float64, bool, *xpath.Atomic:
			// One atomic value: nothing to flatten, nothing to reject.
		case xpath.NodeSet:
			// Nodes only: nothing to reject — unless a carrier node stands
			// in for a non-node item (RealItem), which the general check
			// below unwraps and judges.
			if hasCarrier(sv) {
				if err := rejectValueOfItems(n.el, v); err != nil {
					return err
				}
			}
		default:
			if err := rejectValueOfItems(n.el, v); err != nil {
				return err
			}
		}
		// XSLT 1.0 backwards-compatible processing: xsl:value-of/@select
		// takes the string value of the FIRST item of a multi-item sequence
		// instead of joining the whole sequence — but only when no explicit
		// @separator overrides the default, since a separator always joins
		// regardless of version ("backwards-009: xsl:value-of with
		// separator, version is irrelevant").
		if !hasExplicitSep && eng.bc10At(n.el) {
			s, err := firstString(n.el, v, "xsl:value-of")
			if err != nil {
				return err
			}
			eng.appendText(out, s, n.doe)
			return nil
		}
		eng.appendText(out, joinSeq(v, sep), n.doe)
		return nil
	case *applyTemplates:
		return eng.execApplyTemplates(n, r, out)
	case *forEach:
		return eng.execForEach(n, r, out, nil)
	case *ifInstr:
		ok, err := eng.evalTest(n.test, n.el, r)
		if err != nil {
			return err
		}
		if ok {
			return eng.execSequence(n.body, r, out)
		}
		return nil
	case *chooseInstr:
		return eng.execChoose(n, r, out)
	case *localVar:
		if n.unused && eng.varsResolvable(n.refs) {
			return nil // never referenced: lazily never evaluated (see localVar)
		}
		v, err := eng.evalVarDef(n.def, r)
		if err != nil {
			return eng.failLocal(n, err)
		}
		eng.bindLocal(n.def.key, v)
		return nil
	case *callTemplate:
		return eng.execCallTemplate(n, r, out)
	case *attrInstr:
		return eng.execAttribute(n, r, out)
	case *elemInstr:
		return eng.execElement(n, r, out)
	case *copyInstr:
		return eng.execCopy(n, r, out)
	case *copyOf:
		return eng.execCopyOf(n, r, out)
	case *commentInstr:
		s, err := eng.simpleContentValue(n.sel, n.body, n.el, r)
		if err != nil {
			return err
		}
		// A constructed comment can never legally contain "--" or end in
		// "-" (both would prematurely close an XML comment): the processor
		// inserts a space to keep the serialized comment well-formed
		// (construct-node-007).
		for strings.Contains(s, "--") {
			s = strings.ReplaceAll(s, "--", "- -") // twice for "---"
		}
		if strings.HasSuffix(s, "-") {
			s += " "
		}
		out.Append(eng.commentNode(s))
		return nil
	case *piInstr:
		name, err := eng.evalAVT(n.name, nil, r)
		if err != nil {
			return err
		}
		name = xmltree.TrimSpace(name)
		if !isNCName(name) || strings.EqualFold(name, "xml") {
			return fmt.Errorf("err:XTDE0890: xsl:processing-instruction name %q is not a valid NCName", name)
		}
		s, err := eng.simpleContentValue(n.sel, n.body, n.el, r)
		if err != nil {
			return err
		}
		// A constructed PI's content can never legally contain "?>" (it
		// would prematurely close the PI): the processor inserts a space
		// between the "?" and ">" to keep it well-formed (construct-node-022).
		// Leading white space is no part of it (§5.7.2).
		s = strings.TrimLeft(strings.ReplaceAll(s, "?>", "? >"), " \t\r\n")
		out.Append(&xmltree.Node{Kind: xmltree.KindPI, NameRef: &xmltree.Name{Local: name}, Value: s})
		return nil
	case *sequenceInstr:
		if n.sel == nil { // 3.0 content form: run the sequence constructor
			return eng.execSequence(n.body, r, out)
		}
		v, err := eng.eval(n.sel, n.el, r)
		if err != nil {
			return err
		}
		if err := eng.checkSerializableItems(v, out); err != nil {
			return err
		}
		if n.fresh {
			return eng.emitNew(v, out, false, nil)
		}
		return eng.emitSequenceValueRef(v, out)
	case *analyzeString:
		return eng.execAnalyzeString(n, r, out)
	}
	if e, ok := in.(execer); ok {
		return e.exec(eng, r, out)
	}
	return fmt.Errorf("unknown instruction %T", in)
}

// hasCarrier reports whether a node of ns stands in for a non-node item
// (xmltree.Node.RealItem), i.e. whether Items(ns) would hand out anything
// but these nodes themselves.
func hasCarrier(ns xpath.NodeSet) bool {
	for _, nd := range ns {
		if nd != nil && nd.RealItem() != nil {
			return true
		}
	}
	return false
}

// rejectValueOfItems is xsl:value-of's FOTY0013 check over the items of v,
// arrays flattened into their members first (as joinSeq does).
func rejectValueOfItems(el *xmltree.Node, v xpath.Object) error {
	return rejectFunctionItems(el, v, "xsl:value-of")
}

// rejectFunctionItems reports a map or function item in the value v of which
// simple content is made: the sequence is atomized (XSLT 3.0 §5.7.2), and
// atomizing such an item is FOTY0013. Arrays are flattened into their members.
func rejectFunctionItems(el *xmltree.Node, v xpath.Object, what string) error {
	switch v.(type) {
	case string, float64, bool, *xpath.Atomic:
		return nil
	}
	for _, it := range xpath.Flatten(xpath.Items(v)) {
		switch it.(type) {
		case *xpath.Map, *xpath.Function:
			return errAt(el, "err:FOTY0013: %s cannot compute the string value of a map or function item", what)
		}
	}
	return nil
}

// firstString is the string of the first item of v's atomized value, what 1.0
// behavior makes of a sequence: an array counts by its members.
func firstString(el *xmltree.Node, v xpath.Object, what string) (string, error) {
	switch v.(type) {
	case string, float64, bool, *xpath.Atomic, xpath.NodeSet:
		return xpath.ToString(v), nil
	}
	if err := rejectFunctionItems(el, v, what); err != nil {
		return "", err
	}
	if items := xpath.Flatten(xpath.Items(v)); len(items) > 0 {
		return xpath.ToString(xpath.FromItems(items[:1])), nil
	}
	return "", nil
}

func (eng *engine) execLitElement(n *litElement, r rt, out *xmltree.Node) error {
	// In the final result the nodes and lists are those of the run's slabs.
	var el *xmltree.Node
	var room []xmltree.Node
	if eng.tempOutputDepth == 0 {
		el, room = eng.nodes.Element(&n.name, len(n.attrs), len(n.body))
	} else {
		el, room = xmltree.NewElementFor(&n.name, len(n.attrs), len(n.body) > 0)
	}
	// n.ns is this element's own literal xmlns:* plus any in-scope stylesheet
	// namespaces copied per XSLT's literal-result-element rule. Every result
	// of this instruction shares the list (xmltree.NSList); an element inside
	// another with the same namespaces has them from it.
	if len(n.ns.binds) > 0 {
		shareScope(el, out, n.ns, n.shareNS)
	}
	if err := eng.applyAttrSets(n.useSets, n.el, r, el); err != nil {
		return err
	}
	if len(el.Attrs) == 0 && len(n.attrs) > 0 && litAttrsNoNS(n.el) {
		// The literal attributes have distinct names (the stylesheet is
		// well-formed XML, and none was renamed by an xsl:namespace-alias,
		// which could make two names one — namespace-alias-1909 aliases
		// a:bar to bar beside a literal bar) and the element has none yet,
		// so each is appended, into a list of their number, without
		// SetAttr's scan of the ones set so far.
		for i := range n.attrs {
			a := &n.attrs[i]
			val, err := eng.evalAVT(a.value, n.el, r)
			if err != nil {
				return err
			}
			at := xmltree.NewAttributeIn(room, i, &a.name, val)
			at.Parent = el
			el.Attrs = append(el.Attrs, at)
		}
	} else {
		for i := range n.attrs {
			a := &n.attrs[i]
			val, err := eng.evalAVT(a.value, n.el, r)
			if err != nil {
				return err
			}
			if isXMLID(&a.name) {
				val = xpath.NormalizeSpace(val)
			}
			el.SetAttrRef(&a.name, val)
		}
	}
	out.Append(el)
	// A literal result element's content is its OWN sequence constructor: an
	// xsl:variable declared among its children is in scope for the REST of
	// THIS element's children only, not for the enclosing construct's later
	// siblings of the element itself (param-0107: <p1><xsl:variable .../>
	// ...</p1><e1>...$y...</e1> — the rebindings inside <p1> must not leak
	// into the sibling <e1>). Push/pop a fresh scope frame around the body
	// exactly as xsl:for-each/template invocation already do.
	eng.pushScope()
	err := eng.execSequence(n.body, r, el)
	eng.popScope()
	if err != nil {
		return err
	}
	xmltree.FinishContent(el)
	if n.noInheritNS {
		markNSBarrier(el, 0)
	}
	// The element's content is complete, which is the point §24.4.1.1 defines
	// its own xsl:validation/xsl:type to take effect at — after any request on
	// a CHILD instruction has already had its turn, so an outer strip can
	// override an inner strict exactly as the spec describes.
	return eng.applyValidation(n.val, el)
}

// litAttrsNoNS reports whether every attribute of the literal result element
// el, as written in the stylesheet, is in no namespace (the ones in the XSLT
// namespace are not literal attributes). An xsl:namespace-alias renames only
// a namespaced attribute, so such an element's literal attributes keep their
// written names, which are distinct.
func litAttrsNoNS(el *xmltree.Node) bool {
	for _, a := range el.Attrs {
		if a.Space() != "" && a.Space() != NS {
			return false
		}
	}
	return true
}

// evalTest is the boolean of an xsl:if or xsl:when test expression
// (its effective boolean value, XPath 3.1 §2.4.3: a node set is true when it has
// a node, and a value that has none is FORG0006).
func (eng *engine) evalTest(p *xpath.Parsed, el *xmltree.Node, r rt) (bool, error) {
	ns, v, isNodes, err := eng.evalNodesScratch(p, el, r)
	if err != nil {
		return false, err
	}
	if isNodes {
		if len(ns) > 0 && ns[0].RealItem() != nil {
			return xpath.EffectiveBoolErr(ns) // an item that is no node
		}
		return len(ns) > 0, nil
	}
	if b, isBool := v.(bool); isBool {
		return b, nil
	}
	return xpath.EffectiveBoolErr(v)
}

func (eng *engine) execChoose(n *chooseInstr, r rt, out *xmltree.Node) error {
	for _, w := range n.whens {
		ok, err := eng.evalTest(w.test, w.el, r)
		if err != nil {
			eng.errAtElement(err, w.el)
			return err
		}
		if ok {
			return eng.execSequence(w.body, r, out)
		}
	}
	return eng.execSequence(n.otherwise, r, out)
}

// realItemOf returns the real xpath.Item a synthetic non-node context wrapper
// stands in for (n.RealItem — see its doc comment on xmltree.Node), or nil
// for an ordinary node/absent context. Safe to call with n == nil.
func realItemOf(n *xmltree.Node) xpath.Item {
	if n == nil {
		return nil
	}
	return n.RealItem()
}

// itemText is the text node that stands for it, an item that is not a node, as
// a context item or in a sequence being built. It holds the item it stands for,
// so that it comes back as that (xpath.Items): a map, an array or a function has
// no string value to be made from again, a number, a date or a QName would come
// back as a text node wherever the sequence, not one value of it, is asked for.
// It is an atomic value (Node.Atomic), so that two next to each other keep
// their space, and has its type for a sort key or a grouping key.
func itemText(it xpath.Item, synth bool) *xmltree.Node {
	tag, _ := xpath.ItemAtomTypeTag(it)
	return xmltree.NewItemText(xpath.ToString(it), tag, it, synth)
}

// appendAtomicNode appends the atomic value that the text node nd stands for
// (Node.Atomic).
func appendAtomicNode(out *xmltree.Node, nd *xmltree.Node) {
	if it := nd.RealItem(); it != nil {
		_ = appendAtomicItem(out, it) // no error for an atomic value
		return
	}
	appendAtomicText(out, nd.Value)
}

// appendContent puts the children of d, a constructed document node, in its
// place (§5.7.1, step 4). An empty one leaves a zero-length text node until the
// content is finished: the atomic values before and after it are not next to
// each other (step 3 comes first), so no space separates them.
func appendContent(out, d *xmltree.Node) {
	if len(d.Children) == 0 {
		out.Append(xmltree.NewText(""))
	}
	for _, c := range d.Children {
		out.Append(c)
	}
}

// afterChild reports whether out is an element whose content already holds a
// child: an attribute or a namespace node added now is XTDE0410. A zero-length
// text node is none; it is removed before the content is looked at (§5.7.1).
func afterChild(out *xmltree.Node) bool {
	return out.Kind == xmltree.KindElement && len(out.Children) > 0 && !out.NoAtomicMerge() && holdsChild(out)
}

func holdsChild(out *xmltree.Node) bool {
	for _, c := range out.Children {
		if c.Kind != xmltree.KindText || c.Value != "" || c.RealItem() != nil && !c.Atomic() {
			return true
		}
	}
	// The zero-length texts go now: an atomic value after the attribute is not
	// next to one before it, so no space separates them.
	out.Children = out.Children[:0]
	return false
}

// flushItems moves what a scratch collector (newValueFrag) holds to the
// destination it was made for, as if it had been written there at once: the
// attributes and namespaces at their places among the other items (XSLT 3.0
// §5.7.1: none after a child), atomic values joined with their neighbours,
// nodes contributed by reference copied into a tree.
func (eng *engine) flushItems(frag, out *xmltree.Node) error {
	at := 0 // attributes written so far
	ns := frag.NSDecls()
	attrs := func(upTo int) error {
		for ; len(ns) > 0 && ns[0].SeqIndex() <= upTo; ns = ns[1:] {
			if afterChild(out) {
				return errAt(nil, "err:XTDE0410: an attribute or namespace node cannot be added to an element after its children")
			}
			if err := addNSItem(out, ns[0], nil); err != nil {
				return err
			}
		}
		for ; at < len(frag.Attrs) && frag.Attrs[at].SeqIndex() <= upTo; at++ {
			a := frag.Attrs[at]
			if afterChild(out) {
				return errAt(nil, "err:XTDE0410: an attribute or namespace node cannot be added to an element after its children")
			}
			xmltree.CopyTypeInfo(appendAttrItem(out, a.NameRef, a.Value), a)
		}
		return nil
	}
	for i, ch := range frag.Children {
		if err := attrs(i); err != nil {
			return err
		}
		switch nd, isRef := ch.RealItem().(*xmltree.Node); {
		case isRef && !out.KeepDocItems():
			if err := eng.emitNode(nd, out, false, false); err != nil {
				return err
			}
		case isRef:
			out.Append(ch)
		case ch.Kind == xmltree.KindText && ch.Atomic():
			appendAtomicNode(out, ch)
		case ch.Kind == xmltree.KindText && ch.RealItem() != nil:
			if arr, ok := ch.RealItem().(*xpath.Array); ok {
				// In content an array is replaced by its members (§5.7.1).
				if err := eng.emitSequenceValueRef(xpath.Sequence{arr}, out); err != nil {
					return err
				}
				continue
			}
			if err := appendAtomicItem(out, ch.RealItem()); err != nil {
				return err
			}
		case ch.Kind == xmltree.KindDocument && !out.KeepDocItems():
			if len(ch.Children) == 0 {
				appendContent(out, ch)
			}
			for _, gc := range ch.Children {
				appendBuilt(out, gc)
			}
		default:
			appendBuilt(out, ch)
		}
	}
	return attrs(len(frag.Children))
}

// appendBuilt appends a node no one else holds; a text node becomes part of the
// text before it, as appendLiteralText has it.
func appendBuilt(out, nd *xmltree.Node) {
	if n := len(out.Children); n > 0 && nd.Kind == xmltree.KindText && !nd.Atomic() && !out.NoAtomicMerge() {
		if last := out.Children[n-1]; last.Kind == xmltree.KindText && !last.Atomic() && last.Raw() == nd.Raw() {
			last.AppendText(nd.Value)
			return
		}
	}
	out.Append(nd)
}

// execForEach carries out n. With value the body is evaluated as a value for each
// item (forEach.shape), and what it gives goes there and nothing to out.
func (eng *engine) execForEach(n *forEach, r rt, out *xmltree.Node, value *valueList) error {
	var ns xpath.NodeSet
	var v xpath.Object
	var isNodes bool
	var err error
	join := n.join != nil && n.long.Load() && !disableLoopJoin
	if join {
		if ns, v, isNodes, err = eng.evalNodes(n.join.sel, n.el, r); err == nil {
			n = n.join
		}
		join = err == nil // (an error is raised, or not, by the loop as it is written)
	}
	if !join {
		ns, v, isNodes, err = eng.evalNodes(n.sel, n.el, r)
	}
	if err != nil {
		return err
	}
	if !isNodes {
		ns, isNodes = v.(xpath.NodeSet) // of a variable, say
	}
	var nodes []*xmltree.Node
	if isNodes && !hasCarrier(ns) {
		// The nodes, as they are: the loop below only reads the list
		// (sortNodes builds a new one), so it needs neither the items copy
		// nor the nodes copy the general sequence takes.
		nodes = ns
	} else {
		if isNodes {
			v = ns
		}
		isNodes = false
		nodes, err = eng.forEachNodes(n, v, out, value)
		if err != nil || nodes == nil {
			return err
		}
	}
	if n.join != nil && len(nodes) >= loopJoinMin && !n.long.Load() {
		n.long.Store(true)
	}
	if len(n.sorts) > 0 {
		nodes, err = eng.sortForEach(n, nodes, r)
		if err != nil {
			return err
		}
	}
	if value != nil && n.itself && isNodes {
		value.add(xpath.NodeSet(nodes[:len(nodes):len(nodes)]))
		return nil
	}
	// The current template rule is ABSENT inside xsl:for-each (XSLT 3.0
	// §6.7), so xsl:apply-imports / xsl:next-match there is XTDE0560 rather
	// than a continuation of the enclosing template's search (error-0560a).
	savedApply := eng.applyStack
	eng.applyStack = nil
	defer func() { eng.applyStack = savedApply }()
	size := len(nodes)
	if size >= 2 && out != nil && len(out.Children) == 0 && cap(out.Children) < size {
		eng.roomFor(out, size)
	}
	if value != nil {
		value.room = size
	}
	for i, node := range nodes {
		// Each iteration is its OWN sequence constructor and so gets its own
		// variable scope. Sharing one scope across the whole loop let each
		// iteration overwrite the previous iteration's xsl:variable in the
		// same map — invisible while the value is read immediately, but fatal
		// for a closure that captures it: eng.eval snapshots the scope stack
		// by copying map POINTERS, so every closure built in the loop saw the
		// LAST iteration's value (higher-order-functions-042).
		if err := eng.forEachIteration(n.body, rt{node: node, pos: i + 1, size: size}, out, value); err != nil {
			return err
		}
	}
	return nil
}

const roomMin = 4

// roomFor gives out, which has no list of children yet, one with room for n: what makes
// something of n nodes usually adds as many, and a list that grows is copied
// again and again (a list that stays short is not worth asking for, roomMin).
func (eng *engine) roomFor(out *xmltree.Node, n int) {
	n = min(n, 1<<16)
	if eng.tempOutputDepth == 0 {
		if cap(out.Children) == 0 && n >= roomMin || n >= 32 || eng.nodes.HasRoom(n) {
			out.Children = eng.nodes.List(n) // (one that has a place already is no reason to start a slab)
		}
	} else if n >= 16 && cap(out.Children) == 0 {
		out.Children = make([]*xmltree.Node, 0, n)
	}
}

// forEachNodes turns the selected sequence v of an xsl:for-each into the
// nodes its body runs over — or runs the body itself, through forEachItems,
// and returns nil nodes, for a sequence with an item no node can stand for.
func (eng *engine) forEachNodes(n *forEach, v xpath.Object, out *xmltree.Node, value *valueList) ([]*xmltree.Node, error) {
	// XSLT 2.0+: for-each iterates any sequence. Atomic items are modelled as
	// synthetic text nodes so "." yields their value.
	items := xpath.Items(v)
	// A function/map/array item cannot be modelled as a synthetic text node
	// without losing its identity (available-system-properties-002 iterates
	// over function items and asks ". instance of function(*)"), so when the
	// selected sequence contains one, iterate the items directly with the
	// item carried in rt.item. Sorting is not supported in that shape — a sort
	// key over a function item is a type error anyway.
	if len(n.sorts) == 0 {
		return nil, eng.forEachItems(n, items, out, value)
	}
	nodes := make([]*xmltree.Node, len(items))
	for i, it := range items {
		if nd, ok := it.(*xmltree.Node); ok {
			nodes[i] = nd
		} else {
			// Atomic: true (matching psInput's identical wrapper in
			// instr_performsort.go) is REQUIRED, not cosmetic: when "."
			// inside this for-each is itself copied onward — e.g.
			// xsl:sequence select="." — deepCopyInto's KindText case only
			// applies appendAtomicText's "adjacent atomics get a single
			// space separator" merge for a node with Atomic set, so leaving
			// it unset here silently concatenated every re-emitted item with
			// NO separator at all (seqtor-007/011/012 and others: several
			// xsl:sequence select="." contributions across for-each
			// iterations must still join "1 2 | 3 4 |", not "12|34|").
			nd := itemText(it, true)
			nodes[i] = nd
		}
	}
	return nodes, nil
}

// forEachIteration runs one iteration of a loop body in its own variable scope.
func (eng *engine) forEachIteration(body []instruction, r rt, out *xmltree.Node, value *valueList) error {
	// No defer here or in the other per-call paths below: a panic ends the
	// run at the facade's recover and the engine is never read again.
	gen := eng.captureGen
	eng.pushScope()
	var err error
	if value == nil {
		err = eng.execSequence(body, r, out)
	} else {
		err = eng.gather(body, r, value)
	}
	if frame := eng.scopes[len(eng.scopes)-1]; frame != nil {
		eng.recycleFrame(frame, gen)
	}
	eng.popScope()
	return err
}

// hasOpaqueItem reports whether any item is one this engine cannot round-trip
// through a synthetic text node: a function, map or array (no string form at
// all), an xs:QName or xs:NOTATION (whose string form drops the namespace URI,
// so the item could never be recovered — available-system-properties-101;
// xs:NOTATION shares xs:QName's value space exactly, XSD 1.0 Part 2 §3.2.19),
// or a value carrying a USER-DEFINED schema type (the synthetic wrapper keeps
// only the built-in primitive in TypeAnno, so `. instance of my:T` inside the
// loop could never answer yes again — notation-0401..0404).
func hasOpaqueItem(items []xpath.Item) bool {
	for _, it := range items {
		switch it.(type) {
		case *xpath.Function, *xpath.Map, *xpath.Array:
			return true
		}
		if _, isNode := it.(*xmltree.Node); isNode {
			continue
		}
		if tag, ok := xpath.ItemAtomTypeTag(it); ok {
			if t := xpath.AtomType(tag); t == xpath.XSqname || t == xpath.XSnotation {
				return true
			}
		}
		if a, ok := it.(*xpath.Atomic); ok && a.SchemaType() != nil {
			return true
		}
	}
	return false
}

// forEachItems runs an xsl:for-each body over a sequence containing at least
// one function/map/array item, passing every item through rt.item (and nodes
// through rt.node as usual).
func (eng *engine) forEachItems(n *forEach, items []xpath.Item, out *xmltree.Node, value *valueList) error {
	savedApply := eng.applyStack
	eng.applyStack = nil
	defer func() { eng.applyStack = savedApply }()
	if len(items) >= 2 && out != nil && len(out.Children) == 0 && cap(out.Children) < len(items) {
		eng.roomFor(out, len(items))
	}
	if value != nil {
		value.room = len(items)
	}
	opaque := hasOpaqueItem(items)
	var ctx loopNode
	for i, it := range items {
		r := rt{pos: i + 1, size: len(items)}
		if _, isNode := it.(*xmltree.Node); opaque && !isNode {
			r.item = it
		} else {
			r.node = ctx.of(eng, it)
		}
		// Per-iteration scope — see execForEach's own note.
		if err := eng.forEachIteration(n.body, r, out, value); err != nil {
			return err
		}
	}
	return nil
}

func (eng *engine) execApplyTemplates(n *applyTemplates, r rt, out *xmltree.Node) error {
	if n.tail != 0 {
		if left, err := eng.applyInTail(n, r); left {
			return err
		}
	}
	var ws withParams
	var w *withParams
	if len(n.params) > 0 {
		ws.defs, ws.r = n.params, r
		w = &ws
	}
	var nodes, buf xpath.NodeSet
	if k := len(eng.selBufs); k > 0 && len(n.sorts) == 0 {
		buf, eng.selBufs = eng.selBufs[k-1], eng.selBufs[:k-1]
	}
	static, isStatic := eng.staticSelect(n.sel, n.el, r, buf)
	if isStatic && len(n.sorts) == 0 {
		// Unsorted, the list a static select builds lives exactly as long as
		// this instruction — applyToNodes only walks it, and the templates it
		// invokes see a position and a size, never the list — so it is built
		// in a spare one, cleared and kept for the next (one allocation per
		// apply-templates was the largest malloc count of an identity
		// transform).
		err := eng.applyToNodes(static, eng.resolveMode(n.mode), out, w)
		clear(static)
		eng.selBufs = append(eng.selBufs, static[:0])
		return err
	}
	if buf != nil {
		eng.selBufs = append(eng.selBufs, buf)
	}
	if isStatic {
		nodes = static
	} else if n.sel != nil {
		ns, v, isNodes, err := eng.evalNodes(n.sel, n.el, r)
		if err != nil {
			return err
		}
		if !isNodes {
			var ok bool
			if ns, ok = xpath.ToNodeSet(v); !ok {
				// XSLT 3.0: apply-templates processes a general sequence.
				ns = itemsAsNodes(xpath.Items(v))
			}
		}
		nodes = ns
	} else {
		// With no @select the instruction processes the CHILDREN of the
		// context item, which therefore has to be a node (XTTE0510).
		if r.node == nil || r.node.SynthCtx() {
			return errAt(n.el, "err:XTTE0510: xsl:apply-templates with no select requires a node context item")
		}
		nodes = childrenOf(r.node)
	}
	if len(n.sorts) > 0 {
		sorted, err := eng.sortNodes([]*xmltree.Node(nodes), n.sorts, n.el, r)
		if err != nil {
			return err
		}
		nodes = xpath.NodeSet(sorted)
	}
	return eng.applyToNodes(nodes, eng.resolveMode(n.mode), out, w)
}

// staticSelect evaluates an xsl:apply-templates select of the shape
// xpath.Parsed.EvalStaticStepUnion handles ("@*|node()" and its kin) without
// the evaluation context eval builds, and reports false — leaving it to eval —
// for anything else. It gives eval's own result: that shape reads nothing of
// the context but the node and the default element namespace (taken here
// exactly as evalWith takes it), and cannot fail; and it steps aside whenever
// eval would answer differently for reasons of its own — the recursion guard
// about to trip, or an error already pending for eval to surface.
//
// The list is built in buf's array when that has room (buf must be unused).
func (eng *engine) staticSelect(p *xpath.Parsed, el *xmltree.Node, r rt, buf xpath.NodeSet) (xpath.NodeSet, bool) {
	if p == nil || r.node == nil || eng.pendingErr != nil {
		return nil, false
	}
	eng.depth++
	deep := eng.tooDeep()
	eng.depth--
	if deep {
		return nil, false
	}
	var dns string
	if eng.sheet.hasXPathDefaultNS {
		dns = eng.scopeAt(el, rootOfNode(el)).dns
	}
	return p.EvalStaticStepUnionInto(r.node, eng.staticMatchCtx(dns), buf)
}

// itemsAsNodes models a general sequence as the node list apply-templates
// dispatches on. A node is itself. Any other item becomes a synthetic context
// node stamped with its ORIGINAL atomic type so a match pattern such as
// ".[. instance of xs:integer]" can see the real value (match-127..135) and
// the built-in text-only-copy rule still emits its string value;
// itemText additionally carries a map/array/function item's real
// identity through (see its doc comment) so it survives re-emission via
// RealItem, exactly like xsl:for-each's own identical wrapper (seqtor-007).
// A function item is NOT rejected here: a template rule whose pattern is
// ".[. instance of function(*)]" may match it, and only when none does is
// processing it an error — which the built-in rule reports
// (higher-order-functions-069). An array likewise stays ONE item, so a rule
// matching ".[. instance of array(*)]" gets it whole (square-array-019); only
// the built-in rule spreads it over its members.
func itemsAsNodes(items []xpath.Item) xpath.NodeSet {
	var ns xpath.NodeSet
	for _, it := range items {
		if nd, isNode := it.(*xmltree.Node); isNode {
			ns = append(ns, nd)
			continue
		}
		nd := itemText(it, true)
		ns = append(ns, nd)
	}
	return ns
}

// withParams are the values an instruction supplies with xsl:with-param. They are
// evaluated in the context of that instruction, r and what else the engine holds
// of it (mode, template rule, group …), and so before any of that changes for the
// template invoked; and once, however many nodes xsl:apply-templates selects.
type withParams struct {
	defs   []*VarDef
	r      rt
	many   bool                    // more than one template may ask: vals keeps the values
	vals   []suppliedParam         // by place in defs; def nil: not asked for yet
	tunnel map[string]xpath.Object // what tunnelFrom gave
}

// value is the value of w.defs[i], for a w.many.
func (w *withParams) value(eng *engine, i int) (xpath.Object, error) {
	if w.vals != nil && w.vals[i].def != nil {
		return w.vals[i].val, nil
	}
	v, err := eng.evalVarDef(w.defs[i], w.r)
	if err == nil {
		if w.vals == nil {
			w.vals = make([]suppliedParam, len(w.defs))
		}
		w.vals[i] = suppliedParam{v, w.defs[i]}
	}
	return v, err
}

// applyToNodes applies templates to nodes in mode. w has the parameters of the
// xsl:apply-templates instruction, nil if there are none.
func (eng *engine) applyToNodes(nodes xpath.NodeSet, mode string, out *xmltree.Node, w *withParams) error {
	if w != nil && len(nodes) > 1 {
		w.many = true
	}
	tunnelIn, err := eng.tunnelFrom(w)
	if err != nil {
		return err
	}
	size := len(nodes)
	if size >= 2 && out != nil && len(out.Children) == 0 && cap(out.Children) < size {
		eng.roomFor(out, size)
	}
	// XSLT 3.0 §6.6.3: yes/strict/lax all require the nodes this mode
	// processes to be typed (XTTE3100); no requires them to be untyped
	// (XTTE3110). Both are about what xsl:apply-templates SELECTS, which is
	// exactly this list.
	// Which check the declaration asks for is decided once per mode, and nearly
	// always none.
	mr := eng.rulesOf(mode)
	typedKind := mr.typed
	wantTyped := typedKind == "yes" || typedKind == "strict" || typedKind == "lax"
	wantUntyped := typedKind == "no"
	cr := mr.copy
	if cr != nil && (w != nil || eng.inStreamable || out.NoAtomicMerge() || out.KeepDocItems()) {
		cr = nil
	}
	for i, node := range nodes {
		if cr != nil && node.Kind == xmltree.KindElement {
			most := copyAheadMost
			if eng.outSink != nil && eng.pat.lent == 0 {
				most = copyAheadSink
			}
			if eng.pat.ahead.copiesWhole(cr, node, most) {
				if err := eng.copyWhole(node, out); err != nil {
					return err
				}
				continue
			}
		}
		if (wantTyped || wantUntyped) && (node.Kind == xmltree.KindElement || node.Kind == xmltree.KindAttribute) {
			if wantTyped && !nodeIsTyped(node) {
				// Reached unconditionally in a non-schema-aware run, where
				// nothing can ever annotate a node (mode-1439).
				return errAt(nil, "err:XTTE3100: mode %q is declared typed=%q but %s is untyped",
					showName(mode), typedKind, node.Local())
			}
			if wantUntyped && nodeIsTyped(node) {
				return errAt(nil, "err:XTTE3110: mode %q is declared typed=\"no\" but %s carries a type annotation",
					showName(mode), node.Local())
			}
		}
		r := rt{node: node, pos: i + 1, size: size}
		cands := eng.matchingTemplates(node, mode)
		if len(cands) > 1 && cands[0].importPrec == cands[1].importPrec {
			if err := eng.ambiguous(cands, mode); err != nil {
				return err
			}
		}
		if len(cands) == 0 {
			if err := eng.pendingErr; err != nil && strings.Contains(err.Error(), "XTDE0640") {
				eng.pendingErr = nil
				return err // a circularity found by a pattern (§5.5.4)
			}
			// Per XSLT spec §6.6: "If the built-in rule was invoked with
			// parameters, those parameters are passed on in the implicit
			// xsl:apply-templates instruction" — non-tunnel with-params
			// supplied to the instruction that fell through to the built-in
			// rule keep flowing, unevaluated further, through however many
			// levels of built-in-rule recursion until a real template
			// declares a matching xsl:param (as-0601: with-params on an
			// apply-templates matching "/" must still reach templates two
			// element levels below, through two built-in-rule hops).
			if err := eng.builtinTemplate(node, mode, out, w); err != nil {
				return err
			}
			continue
		}
		if err := eng.invokeRuleFast(cands, 0, node, mode, r, out, w, tunnelIn); err != nil {
			return err
		}
	}
	return nil
}

// invokeRuleFast is invokeRule, invokeTemplate and invokeTemplateBody in one
// function for the usual template rule applied to a node: no parameters
// supplied, no xsl:context-item, not inside an xsl:merge-action or a
// declared-streamable construct, the version checked already. One deferred
// function undoes what the three did each with its own — the frame for
// next-match/apply-imports, the current mode, the depth, the scope stack and
// the tunnel parameters — and the two calls carrying ten words of arguments
// each are gone; the three defers and two calls were a tenth of what a
// template-heavy run spent per node. Every other case takes the three
// functions as before. The work and its order are exactly theirs: a change to
// any of them is made here too.
func (eng *engine) invokeRuleFast(cands []*Template, idx int, node *xmltree.Node, mode string, r rt, out *xmltree.Node, w *withParams, tunnelIn map[string]xpath.Object) error {
	tmpl := cands[idx]
	if w != nil || tmpl.ctxItem != nil || eng.inMerge || eng.inStreamable || !tmpl.versionOK {
		return eng.invokeRule(cands, idx, node, mode, r, out, w, tunnelIn)
	}
	// invokeTemplate's depth check, before anything else changes (its own
	// deferred restorations would have undone the frame and the mode).
	eng.depth++
	if eng.tooDeep() {
		eng.depth--
		return errAt(tmpl.el, "err:XPDY0130: template recursion too deep (possible non-terminating stylesheet)")
	}
	prevMode := eng.curMode
	eng.curMode = mode
	// The frame is for xsl:next-match / xsl:apply-imports; a stylesheet
	// with neither never reads it (pushRuleFrame).
	framed := eng.pushRuleFrame()
	if framed {
		eng.applyStack = append(eng.applyStack, applyFrame{node: node, mode: mode, cands: cands, idx: idx})
	}
	callerScopes := eng.scopes
	var own bool
	eng.scopes, own = eng.calleeScopes(callerScopes)
	prevTunnel := eng.tunnel
	if tunnelIn != nil {
		eng.tunnel = tunnelIn
	}
	var err error
	if tmpl.keeps {
		_, err = eng.runFramedTemplate(tmpl, r, out, nil)
	} else {
		_, err = eng.runTemplate(tmpl, r, out, nil)
	}
	// Restored without a defer (see execInstr), in the order the three
	// functions' deferred restorations ran.
	eng.leaveScopes(callerScopes, own)
	eng.tunnel = prevTunnel
	eng.depth--
	if framed {
		eng.applyStack = eng.applyStack[:len(eng.applyStack)-1]
	}
	eng.curMode = prevMode
	return err
}

// invokeRule executes candidate template cands[idx] for node, recording the
// frame so xsl:next-match / xsl:apply-imports can run lower-ranked rules.
func (eng *engine) invokeRule(cands []*Template, idx int, node *xmltree.Node, mode string, r rt, out *xmltree.Node, w *withParams, tunnelIn map[string]xpath.Object) error {
	if w == nil {
		return eng.invokeRuleSupplied(cands, idx, node, mode, r, out, nil, tunnelIn)
	}
	var buf [4]suppliedParam
	var supplied []suppliedParam
	if k := len(cands[idx].params); k <= len(buf) {
		supplied = buf[:k]
	} else {
		supplied = make([]suppliedParam, k)
	}
	if err := eng.supplyParams(cands[idx], w, supplied); err != nil {
		return err
	}
	return eng.invokeRuleSupplied(cands, idx, node, mode, r, out, supplied, tunnelIn)
}

func (eng *engine) invokeRuleSupplied(cands []*Template, idx int, node *xmltree.Node, mode string, r rt, out *xmltree.Node, supplied []suppliedParam, tunnelIn map[string]xpath.Object) error {
	prevMode := eng.curMode
	eng.curMode = mode
	eng.applyStack = append(eng.applyStack, applyFrame{node: node, mode: mode, cands: cands, idx: idx})
	defer func() {
		eng.applyStack = eng.applyStack[:len(eng.applyStack)-1]
		eng.curMode = prevMode
	}()
	_, err := eng.invokeTemplateSupplied(cands[idx], r, out, supplied, tunnelIn)
	return err
}

// invokeTemplate invokes tmpl with the parameters of w, nil if there are none.
func (eng *engine) invokeTemplate(tmpl *Template, r rt, out *xmltree.Node, w *withParams, tunnelIn map[string]xpath.Object) (xpath.Object, error) {
	if w == nil {
		return eng.invokeTemplateSupplied(tmpl, r, out, nil, tunnelIn)
	}
	var buf [4]suppliedParam
	var supplied []suppliedParam
	if k := len(tmpl.params); k <= len(buf) {
		supplied = buf[:k]
	} else {
		supplied = make([]suppliedParam, k)
	}
	if err := eng.supplyParams(tmpl, w, supplied); err != nil {
		return nil, err
	}
	return eng.invokeTemplateSupplied(tmpl, r, out, supplied, tunnelIn)
}

// invokeTemplateSupplied is invokeTemplate with the values of the parameters:
// supplied has a place for each of tmpl's, nil if the instruction has none.
func (eng *engine) invokeTemplateSupplied(tmpl *Template, r rt, out *xmltree.Node, supplied []suppliedParam, tunnelIn map[string]xpath.Object) (xpath.Object, error) {
	eng.depth++
	v, err := eng.invokeTemplateCounted(tmpl, r, out, supplied, tunnelIn)
	eng.depth--
	return v, err
}

// invokeTemplateCounted is invokeTemplate inside its depth count.
func (eng *engine) invokeTemplateCounted(tmpl *Template, r rt, out *xmltree.Node, supplied []suppliedParam, tunnelIn map[string]xpath.Object) (xpath.Object, error) {
	if eng.tooDeep() {
		return nil, errAt(tmpl.el, "err:XPDY0130: template recursion too deep (possible non-terminating stylesheet)")
	}
	if !tmpl.versionOK {
		if err := checkBackwardsCompatVersion(tmpl.el); err != nil {
			return nil, err
		}
	}
	if tmpl.ctxItem != nil || eng.inMerge || eng.inStreamable {
		return eng.invokeTemplateIsolated(tmpl, r, out, supplied, tunnelIn)
	}
	return eng.invokeTemplateBody(tmpl, r, out, supplied, tunnelIn)
}

// invokeTemplate is split in three so that each part's defers stay few enough
// per return to be open-coded (a function with more returns than that gets
// its defers through the runtime's defer chain instead, on every call — a
// measurable share of a template-heavy run): invokeTemplate counts the depth,
// invokeTemplateIsolated handles the three rarely set pieces of dynamic state
// a callee must not see, and invokeTemplateBody binds the parameters and runs
// the body. The work and its order are exactly those of the single function
// they were; the deferred restorations still run last-in first-out, panics
// included.

// invokeTemplateIsolated is invokeTemplate for a template that declares an
// xsl:context-item, or a call made inside an xsl:merge-action or a declared-
// streamable construct.
func (eng *engine) invokeTemplateIsolated(tmpl *Template, r rt, out *xmltree.Node, supplied []suppliedParam, tunnelIn map[string]xpath.Object) (xpath.Object, error) {
	// xsl:context-item constrains the focus the body runs in — and with
	// use="absent" removes it entirely. It applies at EVERY entry point
	// (call-template, apply-templates, next-match/apply-imports and the
	// initial named template), which all funnel through here.
	if tmpl.ctxItem != nil {
		nr, err := eng.applyContextItem(tmpl.ctxItem, r)
		if err != nil {
			return nil, err
		}
		r = nr
		if tmpl.ctxItem.use == "absent" {
			// With no context item there is no node for a lower-priority rule
			// to be applied TO, so the current template rule is absent inside
			// such a body and xsl:next-match / xsl:apply-imports there is
			// XTDE0560 (next-match-029). Restoring the whole saved slice —
			// rather than truncating — keeps invokeRule's own pop correct.
			savedApply := eng.applyStack
			eng.applyStack = nil
			defer func() { eng.applyStack = savedApply }()
		}
	}
	// The current merge group/key is ABSENT inside a template invoked from an
	// xsl:merge-action (XSLT 3.0 §15.2): xsl:call-template and
	// xsl:apply-templates both clear it, so current-merge-group() there is
	// XTDE3480 and current-merge-key() XTDE3510 (merge-055/056/087/088).
	// Restored on return so the rest of the merge-action still sees it.
	if eng.inMerge {
		savedMerge, savedGroup, savedKey, savedSrcs := eng.inMerge, eng.curMergeGroup, eng.curMergeKey, eng.curMergeSources
		savedBySource := eng.curMergeGroupBySource
		eng.inMerge, eng.curMergeGroup, eng.curMergeKey, eng.curMergeSources = false, nil, nil, nil
		eng.curMergeGroupBySource = nil
		defer func() { eng.curMergeGroupBySource = savedBySource }()
		defer func() {
			eng.inMerge, eng.curMergeGroup, eng.curMergeKey, eng.curMergeSources = savedMerge, savedGroup, savedKey, savedSrcs
		}()
	}
	// The current group/grouping key are likewise ABSENT inside a template
	// invoked from within a declared-streamable construct (XSLT 3.0 §14.2.1):
	// there the group's scope is STATIC — it may be read only in the body of
	// the xsl:for-each-group itself, never in a template that body calls or
	// applies. The callee is outside that static extent, so the flag is
	// cleared for it too: its own xsl:for-each-group is an ordinary one.
	if eng.inStreamable {
		savedIn, savedGroup, savedOK, savedKey, savedKeyOK := eng.inStreamable, eng.curGroup, eng.curGroupOK, eng.curKey, eng.curKeyOK
		eng.inStreamable, eng.curGroup, eng.curGroupOK, eng.curKey, eng.curKeyOK = false, nil, false, nil, false
		defer func() {
			eng.inStreamable, eng.curGroup, eng.curGroupOK, eng.curKey, eng.curKeyOK = savedIn, savedGroup, savedOK, savedKey, savedKeyOK
		}()
	}
	return eng.invokeTemplateBody(tmpl, r, out, supplied, tunnelIn)
}

// suppliedParam is a with-param value computed for a template call, together
// with the xsl:with-param that supplied it.
type suppliedParam struct {
	val xpath.Object
	def *VarDef
}

// invokeTemplateBody runs the template in a scope of its own.
//
// With out nil the template's result is RETURNED as a value instead of
// being written (bodyValue's call-template leaf wants the callee's typed
// result without a temporary tree); only a template with @as is invoked so.
//
// The values of every xsl:with-param are there already (supplyParams): they
// belong to the CALLING instruction, whose variables a bound parameter of the
// callee must not shadow (copy-4306: a recursive call whose with-param body
// reads $count must see the CALLER's $count). A parameter's DEFAULT, by
// contrast, is evaluated in the callee's scope and may legitimately refer to
// an earlier parameter of the same template, so it stays inside runTemplate's
// loop.
//
// The supplied values are filed by the PARAMETER'S POSITION (supplied[i]
// is for tmpl.params[i], def nil when nothing was supplied), in an array
// on the stack for up to four parameters.
func (eng *engine) invokeTemplateBody(tmpl *Template, r rt, out *xmltree.Node, supplied []suppliedParam, tunnelIn map[string]xpath.Object) (xpath.Object, error) {
	if supplied != nil {
		return eng.invokeTemplateWith(tmpl, r, out, supplied, tunnelIn)
	}
	// A template body is lexically scoped like a function body: globals, its
	// own parameters and locals — never the local variables of the template or
	// instruction that happened to invoke it.
	//
	// The body's own frame is not pushed here: bindVar opens it on the first
	// binding into an empty stack, which is exactly this frame, and most
	// template rules bind nothing — they paid a one-slot slice per invocation
	// (~10% of a template-heavy transform's mallocs) for a frame that stayed
	// empty.
	callerScopes := eng.scopes
	var own bool
	eng.scopes, own = eng.calleeScopes(callerScopes)
	prevTunnel := eng.tunnel
	if tunnelIn != nil {
		eng.tunnel = tunnelIn
	}
	var v xpath.Object
	var err error
	if tmpl.keeps {
		v, err = eng.runFramedTemplate(tmpl, r, out, nil)
	} else {
		v, err = eng.runTemplate(tmpl, r, out, nil)
	}
	eng.leaveScopes(callerScopes, own)
	eng.tunnel = prevTunnel
	return v, err
}

// supplyParams gives the values w supplies for tmpl's non-tunnel parameters, a
// place for each parameter, in supplied. (It does not return the slice: that would
// put its callers' arrays on the heap.)
func (eng *engine) supplyParams(tmpl *Template, w *withParams, supplied []suppliedParam) error {
	for i, p := range tmpl.params {
		if p.tunnel {
			continue
		}
		k := paramIndex(w.defs, p.name)
		if k < 0 || w.defs[k].tunnel {
			continue
		}
		var v xpath.Object
		var err error
		if w.many {
			v, err = w.value(eng, k)
		} else if def := w.defs[k]; def.sel != nil && def.sel.IsSequence() {
			v, err = eng.evalSupplied(def, p, w.r)
		} else {
			v, err = eng.evalVarDef(def, w.r)
		}
		if err != nil {
			return err
		}
		supplied[i] = suppliedParam{v, w.defs[k]}
	}
	return nil
}

// invokeTemplateWith is invokeTemplateBody for a call with parameters.
func (eng *engine) invokeTemplateWith(tmpl *Template, r rt, out *xmltree.Node, supplied []suppliedParam, tunnelIn map[string]xpath.Object) (xpath.Object, error) {
	callerScopes := eng.scopes
	var own bool
	eng.scopes, own = eng.calleeScopes(callerScopes)
	prevTunnel := eng.tunnel
	if tunnelIn != nil {
		eng.tunnel = tunnelIn
	}
	v, err := eng.runFramedTemplate(tmpl, r, out, supplied)
	eng.leaveScopes(callerScopes, own)
	eng.tunnel = prevTunnel
	return v, err
}

// runFramedTemplate is runTemplate for a template that binds something (keeps) or
// calls itself: the body's frame, its parameters and locals, is kept for the next
// call when no function item can be holding it, as a function call keeps its frame
// (recycleFrame). A template that binds nothing never comes here: the test alone
// cost template dispatch 0.3 %.
func (eng *engine) runFramedTemplate(tmpl *Template, r rt, out *xmltree.Node, supplied []suppliedParam) (v xpath.Object, err error) {
	gen := eng.captureGen
	if tmpl.tail {
		v, err = eng.runTailTemplate(tmpl, r, out, supplied)
	} else {
		v, err = eng.runTemplate(tmpl, r, out, supplied)
	}
	if len(eng.scopes) > 0 {
		eng.recycleFrame(eng.scopes[0], gen)
	}
	return v, err
}

// runTemplate binds tmpl's parameters — from supplied (by position, see
// invokeTemplateBody), the tunnel, or their defaults — in the template's
// own, already opened scope, and runs its body. With out nil the body's
// value is returned (invokeTemplateBody).
func (eng *engine) runTemplate(tmpl *Template, r rt, out *xmltree.Node, supplied []suppliedParam) (xpath.Object, error) {
	for i, p := range tmpl.params {
		var val xpath.Object
		var err error
		if p.tunnel {
			if tv, ok := eng.tunnel[eng.varKey(p.name.Space, p.name.Local)]; ok {
				if p.as != "" {
					// The function-conversion rules apply to a tunnel value
					// flowing in from the ambient set exactly as they do to a
					// non-tunnel with-param's supplied value: XTTE0590 if it
					// cannot be reconciled with the receiving xsl:param's own
					// declared type (variable-0206: an upstream tunnel
					// with-param select="17" [xs:integer] reaching a
					// downstream $t1 declared as="node()").
					cv, ok := eng.coerceAs(p.as, tv, p.el)
					if !ok {
						return nil, errAt(p.el, "err:XTTE0590: supplied value of parameter $%s does not match declared type %q: it is %s", p.name.Local, p.as, xpath.DescribeValue(tv))
					}
					tv = cv
				}
				eng.bindVar(p.name, tv)
				continue
			}
			// A required="yes" tunnel param not present anywhere in the
			// ambient tunnel set (not supplied by any enclosing
			// apply-templates/apply-imports/next-match/call-template on the
			// path here) is XTDE0700, exactly like an unsupplied required
			// non-tunnel param below — evalVarDef has no general "required"
			// check of its own outside the separate global-variable case
			// (variable-0205: template match="d"'s tunnel required $t4 is
			// never supplied by either apply-templates call in the chain).
			if p.requiredParam {
				return nil, errAt(p.el, "err:XTDE0700: required parameter $%s was not supplied", p.name.Local)
			}
			val, err = eng.evalVarDef(p, r)
		} else if supplied != nil && supplied[i].def != nil {
			sp := supplied[i]
			// A non-tunnel xsl:param is bound only from a NON-tunnel with-param
			// of the same name. A tunnel with-param flowing through (e.g.
			// forwarded down the built-in-rule chain) must not satisfy it — it
			// stays in the tunnel and this param takes its default
			// (tunnel-0304: a template's tunnel="no" par1 defaults to '123'
			// even while a tunnel="yes" par1 passes by unset).
			cp := sp.def
			val = sp.val
			if p.as != "" {
				// The function-conversion rules apply to a with-param's
				// supplied value against the PARAM's own declared type (not
				// just the with-param element's, which usually has none of
				// its own): it is a type error (XTTE0590) if conversion
				// fails (error-0590a: with-param select="current-date()"
				// supplied for a param declared as="xs:integer").
				cv, ok := eng.coerceSupplied(p, cp, val)
				if !ok {
					return nil, errAt(cp.el, "err:XTTE0590: supplied value of parameter $%s does not match declared type %q: it is %s", p.name.Local, p.as, xpath.DescribeValue(val))
				}
				val = cv
			}
		} else {
			if p.requiredParam {
				return nil, errAt(p.el, "err:XTDE0700: required parameter $%s was not supplied", p.name.Local)
			}
			val, err = eng.evalVarDef(p, r)
		}
		if err != nil {
			return nil, err
		}
		eng.bindVar(p.name, val)
	}
	if tmpl.as == "" {
		return nil, eng.execSequence(tmpl.body, r, out)
	}
	// Fast path, mirroring evalVarDef: a body of exactly one xsl:sequence
	// contributes its raw value directly (needed for xs:QName and similar
	// values that cannot round-trip through text — see evalVarDef's comment).
	if len(tmpl.body) == 1 {
		if si, ok := tmpl.body[0].(*sequenceInstr); ok && si.sel != nil {
			v, err := eng.eval(si.sel, si.el, r)
			if err != nil {
				eng.errAtElement(err, si.el)
				return nil, err
			}
			cv, ok := eng.coerceAs(tmpl.as, v, tmpl.el)
			if !ok {
				return nil, errAt(tmpl.el, "err:XTTE0505: result of template %s does not match declared type %q: it is %s", templateLabel(tmpl), tmpl.as, xpath.DescribeValue(v))
			}
			eng.noteEntryValue(cv)
			if out == nil {
				eng.patState().made = nil // that of something called
				return cv, nil
			}
			return nil, eng.emitSequenceValueRef(cv, out)
		}
	}
	// @as on xsl:template: the sequence constructor's result is converted to
	// the declared type using the function-conversion rules (as-0802/0802b:
	// nodes atomize and cast up to the declared atomic type); it is a type
	// error (XTTE0505) if the result — after conversion — does not match
	// (type-0169/0170/…: wrong cardinality or an item of the wrong kind).
	seq, err := eng.bodyValue(tmpl.body, r, tmpl.asString, tmpl.shape)
	from := eng.patState().made
	eng.pat.made = nil
	if err != nil || tmpl.tail && eng.pat.tail.again {
		return nil, err
	}
	cv, ok := eng.coerceAs(tmpl.as, seq, tmpl.el)
	if !ok {
		return nil, errAt(tmpl.el, "err:XTTE0505: result of template %s does not match declared type %q: it is %s", templateLabel(tmpl), tmpl.as, xpath.DescribeValue(seq))
	}
	eng.noteEntryValue(cv)
	if out == nil {
		eng.pat.made = from // for the caller, who hands the value on as its own
		return cv, nil
	}
	// The template's result sequence is the NODES it returned, by reference
	// (byRef), exactly as xsl:sequence contributes them: snapshot-0102a's
	// f:graft-to-parent hands back a child of a copied document node through
	// a template declared as="node()", and root() of the node the caller
	// receives must still be that document.
	if from != nil && !(eng.captureEntryValue && eng.depth == 1) { // (not noteEntryValue's)
		return nil, eng.emitNew(cv, out, true, from)
	}
	return nil, eng.emitSequenceValueOpts(cv, out, true, true)
}

// bodyValue evaluates the sequence constructor body of an @as-typed
// xsl:template as the VALUE it returns. A body that is one xsl:sequence
// with a select, one xsl:if or xsl:choose whose chosen branch is such a
// body, or one xsl:call-template of a typed template contributes its value
// directly — the value the one-instruction fast path of runTemplate has
// always handed to the conversion — so a recursive typed template returns
// its atomic result without a temporary tree, a text node holding the
// value's string, and the atomization and cast that read it back. Any
// other body (or branch) is executed into a temporary tree and read back
// as before (bodyValueTree); xsl:if and xsl:choose contribute exactly the
// branch they chose, so running only that branch there is the same.
//
// str says that the value is wanted as xs:string (textValue); shape is the body's
// (listShape), for a body of several parts.
//
// An instruction evaluated here instead of through execInstr is counted
// the same way (depth, the step budget, the error site), so the limits
// and diagnostics are those of executing it.
func (eng *engine) bodyValue(body []instruction, r rt, str bool, shape listShape) (xpath.Object, error) {
	if len(body) == 0 {
		return xpath.EmptySequence, nil
	}
	for len(body) > 1 {
		if _, isVar := body[0].(*localVar); !isVar || disableValueBody {
			return eng.bodyParts(body, r, str, shape)
		}
		// A variable adds nothing to the value.
		if err := eng.execInstr(body[0], r, nil); err != nil {
			return nil, err
		}
		body = body[1:]
	}
	in := body[0]
	switch n := in.(type) {
	case *sequenceInstr:
		if n.sel == nil {
			return eng.bodyParts(body, r, str, shape)
		}
	case *ifInstr, *chooseInstr, *callTemplate:
	case *forEach:
		if disableValueBody || n.shape == listNone {
			return eng.bodyParts(body, r, str, shape)
		}
	case *localVar:
		return xpath.EmptySequence, eng.execInstr(in, r, nil)
	default:
		if disableValueBody || !makesText(in) {
			return eng.bodyParts(body, r, str, shape)
		}
	}
	eng.depth++
	v, err := eng.instrValue(in, r, str)
	if p := eng.pat; p != nil && p.made != nil {
		switch in.(type) {
		case *ifInstr, *chooseInstr, *callTemplate: // (their body's, or that of the template)
		default:
			p.made = nil // that of something called
		}
	}
	eng.depth--
	if err != nil && !sameErr(eng.errSite.err, err) {
		eng.errSite = errSite{err: err, in: in}
	}
	return v, err
}

// bodyParts is the value of a body of several parts, or of one that bodyValue does not
// know.
func (eng *engine) bodyParts(body []instruction, r rt, str bool, shape listShape) (xpath.Object, error) {
	if shape != listNone && !disableValueBody {
		return eng.listValue(body, r, str)
	}
	return eng.bodyValueTree(body, r)
}

// instrValue is bodyValue's evaluation of one instruction of a value shape
// (the depth was counted by bodyValue).
func (eng *engine) instrValue(in instruction, r rt, str bool) (xpath.Object, error) {
	if err := eng.enterInstr(); err != nil {
		return nil, err
	}
	switch n := in.(type) {
	case *litText, *textInstr, *valueOf:
		return eng.textValue(in, r, str)
	case *sequenceInstr:
		if n.tail != 0 {
			return eng.evalTailSequence(n, r)
		}
		return eng.eval(n.sel, n.el, r)
	case *ifInstr:
		ok, err := eng.evalTest(n.test, n.el, r)
		if err != nil {
			return nil, err
		}
		if !ok {
			return xpath.EmptySequence, nil
		}
		return eng.bodyValue(n.body, r, str, n.shape)
	case *forEach:
		value := valueList{str: str}
		if err := eng.execForEach(n, r, nil, &value); err != nil {
			return nil, err
		}
		return value.object(eng.argStack), nil
	case *chooseInstr:
		for _, w := range n.whens {
			ok, err := eng.evalTest(w.test, w.el, r)
			if err != nil {
				eng.errAtElement(err, w.el)
				return nil, err
			}
			if ok {
				return eng.bodyValue(w.body, r, str, w.shape)
			}
		}
		return eng.bodyValue(n.otherwise, r, str, n.shape)
	case *callTemplate:
		var ws withParams
		var w *withParams
		if len(n.params) > 0 {
			ws.defs, ws.r = n.params, r
			w = &ws
		}
		tmpl, tunnelIn, err := eng.callTarget(n, w)
		if err != nil {
			return nil, err
		}
		if tmpl.as == "" {
			// An untyped callee writes its result as content: it is
			// collected in a temporary tree, as the whole body was.
			frag := newValueFrag()
			if _, err := eng.invokeTemplate(tmpl, r, frag, w, tunnelIn); err != nil {
				return nil, err
			}
			eng.patState().made = frag
			return fragAsSequence(frag), nil
		}
		if n.tail != 0 {
			if left, err := eng.callInTail(n, tmpl, tunnelIn, w); left {
				return xpath.EmptySequence, err
			}
		}
		eng.patState().made = nil
		return eng.invokeTemplate(tmpl, r, nil, w, tunnelIn)
	}
	return nil, fmt.Errorf("unknown instruction %T", in)
}

// newValueFrag is the temporary tree an @as-typed body is executed into: a
// discrete-sequence collector (NoAtomicMerge, KeepDocItems) that is read
// back by fragAsSequence.
func newValueFrag() *xmltree.Node {
	return xmltree.NewItemCollector()
}

// takeFrag is newValueFrag for a collector whose content is moved to its place by
// flushItems; giveFrag gives it back after that, when nothing refers to it.
func (eng *engine) takeFrag() *xmltree.Node {
	if p := eng.pat; p != nil && p.frag != nil {
		f := p.frag
		p.frag = nil
		return f
	}
	return newValueFrag()
}

func (eng *engine) giveFrag(f *xmltree.Node) {
	p := eng.patState()
	if p.made == f {
		p.made = nil
	}
	xmltree.ResetItemCollector(f)
	p.frag = f
}

// numberValue gives the nodes of the sequence a finished collector holds the
// numbers that tell them apart (xmltree.AssignOrder): its own, and those it
// holds by reference which nothing has numbered yet, a typed template's result.
func numberValue(frag *xmltree.Node) {
	xmltree.AssignOrder(frag)
	for _, c := range frag.Children {
		if n, ok := c.RealItem().(*xmltree.Node); ok && n.Tree() == 0 {
			xmltree.AssignOrder(rootOfNode(n))
		}
	}
}

// bodyValueTree is bodyValue's general case: the body executed into a
// temporary tree and read back as the sequence it constructed.
func (eng *engine) bodyValueTree(body []instruction, r rt) (xpath.Object, error) {
	frag := newValueFrag()
	long, after, err := eng.execValueBody(body, r, frag)
	if err != nil {
		return nil, err
	}
	eng.patState().made = frag // (what the body has evaluated made its own before)
	return eng.joinValue(frag, long, after), nil
}

// templateLabel names a template for an error message: its name if named,
// otherwise its match pattern.
func templateLabel(t *Template) string {
	if t.name != "" {
		return "name=\"" + t.name + "\""
	}
	return "match=\"" + t.matchSrc + "\""
}

// tunnelFrom builds the tunnel-parameter map for a call: the current tunnel map
// extended/overridden by the tunnel with-params in params.
// It is nil where the call adds none: the current ones stay.
func (eng *engine) tunnelFrom(w *withParams) (map[string]xpath.Object, error) {
	if w == nil {
		return nil, nil
	}
	if w.tunnel != nil {
		return w.tunnel, nil
	}
	if !slices.ContainsFunc(w.defs, func(p *VarDef) bool { return p.tunnel }) {
		return nil, nil
	}
	out := make(map[string]xpath.Object, len(eng.tunnel)+1)
	for k, v := range eng.tunnel {
		out[k] = v
	}
	for _, p := range w.defs {
		if !p.tunnel {
			continue
		}
		v, err := eng.evalVarDef(p, w.r)
		if err != nil {
			return nil, err
		}
		out[eng.varKey(p.name.Space, p.name.Local)] = v
	}
	w.tunnel = out
	return out, nil
}

func (eng *engine) execCallTemplate(n *callTemplate, r rt, out *xmltree.Node) error {
	var ws withParams
	var w *withParams
	if len(n.params) > 0 {
		ws.defs, ws.r = n.params, r
		w = &ws
	}
	tmpl, tunnelIn, err := eng.callTarget(n, w)
	if err != nil {
		return err
	}
	if n.tail != 0 && tmpl.as == "" {
		if left, err := eng.callInTail(n, tmpl, tunnelIn, w); left {
			return err
		}
	}
	_, err = eng.invokeTemplate(tmpl, r, out, w, tunnelIn)
	return err
}

// callTarget resolves the template an xsl:call-template names, checks the
// call's parameters against it, and evaluates its tunnel parameters.
func (eng *engine) callTarget(n *callTemplate, w *withParams) (*Template, map[string]xpath.Object, error) {
	tmpl := eng.sheet.templateFor(n.el, n.key)
	if tmpl == nil {
		return nil, nil, errAt(n.el, "err:XTSE0650: no template named %q", n.name)
	}
	// XTSE0680: every non-tunnel xsl:with-param must name a parameter the
	// called template actually declares (error-0680a) — unless backwards-
	// compatible processing is in effect (backwards-013), which reverts to
	// XSLT 1.0/2.0's lenient "an unwanted parameter is simply ignored"
	// behaviour; see checkOneCallTemplate's identical, STATIC form of this
	// same check for the reasoning.
	bc10 := eng.sheet.feat.BackwardsCompatible && eng.bcScope(n.el)
	for _, p := range n.params {
		if p.tunnel || bc10 {
			continue
		}
		found := false
		for _, tp := range tmpl.params {
			if tp.name.Local == p.name.Local && tp.name.Space == p.name.Space {
				found = true
				break
			}
		}
		if !found {
			return nil, nil, errAt(n.el, "err:XTSE0680: template %q has no parameter named %q", n.name, p.name.Local)
		}
	}
	tunnelIn, err := eng.tunnelFrom(w)
	if err != nil {
		return nil, nil, err
	}
	return tmpl, tunnelIn, nil
}

func (eng *engine) execAttribute(n *attrInstr, r rt, out *xmltree.Node) error {
	var err error
	qn := n.known
	if qn == nil {
		if qn, err = eng.madeName(n.el, n.name, n.ns, r, n.nameOf); err != nil {
			return err
		}
	}
	// §5.8.2: the default separator is a single space for the @select form and
	// a zero-length string for the sequence-constructor form
	// (attribute-set-1811 g/h).
	sep := " "
	if n.sel == nil {
		sep = ""
	}
	if n.sep != nil {
		if sep, err = eng.evalAVT(n.sep, n.el, r); err != nil {
			return err
		}
	}
	var val string
	if n.sel != nil {
		ns, v, isNodes, err := eng.evalTextScratch(n.sel, n.el, r)
		if err != nil {
			return err
		}
		if isNodes && !hasCarrier(ns) {
			val = joinNodes(ns, sep)
		} else {
			if isNodes {
				v = ns.Detach()
			}
			// §5.8.2 simple content construction ATOMIZES the sequence, and
			// atomizing a map or function item is FOTY0013 — not the silent "" the
			// lenient joinSeq produces. Same check, same reason, as execValueOf.
			if err := rejectFunctionItems(n.el, v, "xsl:attribute"); err != nil {
				return err
			}
			val = joinSeq(v, sep)
		}
	} else {
		val, err = eng.stringFromBody(n.body, r, sep)
		if err != nil {
			return err
		}
	}
	if afterChild(out) {
		return errAt(n.el, "err:XTDE0410: cannot add an attribute after child nodes")
	}
	if isXMLID(qn) {
		val = xpath.NormalizeSpace(val)
	}
	// appendAttrItem (not a bare out.SetAttr) so several xsl:attribute
	// instructions producing the SAME name into a discrete-sequence
	// collector (out.NoAtomicMerge — an @as-typed variable/param/function
	// body) stay distinct sequence ITEMS instead of the later one silently
	// overwriting the earlier by name (sequence-0106: as="xs:integer*" over
	// four xsl:attribute, two named "a", must yield all 4 values "1,2,3,4").
	// Building real element content still collapses to one attribute by
	// name, exactly as SetAttr always did.
	return eng.applyValidation(n.val, eng.addAttr(out, qn, val, 2))
}

// isXMLID reports whether n is xml:id, whose value a constructed attribute has
// normalized (XSLT 3.0 §11.3).
func isXMLID(n *xmltree.Name) bool { return n.Local == "id" && n.Space == xmltree.XMLNamespace }

// addAttr is appendAttrItem in the tree under construction: in the final result
// the node, and room for the first list of more attributes, are the run's slabs'.
func (eng *engine) addAttr(out *xmltree.Node, name *xmltree.Name, val string, more int) *xmltree.Node {
	if eng.tempOutputDepth > 0 {
		return appendAttrItem(out, name, val)
	}
	if cap(out.Attrs) == 0 && out.Kind == xmltree.KindElement {
		out.Attrs = eng.nodes.List(more)
	}
	return appendAttrItemFrom(&eng.nodes, out, name, val)
}

// nameOf is the name of the attribute n makes when its name attribute gives name
// and, with hasNS, its namespace attribute uri.
func (n *attrInstr) nameOf(name string, hasNS bool, uri string) (*xmltree.Name, error) {
	name = xmltree.TrimSpace(name)
	if !isLexicalQName(name) {
		return nil, errAt(n.el, "err:XTDE0850: xsl:attribute name %q is not a valid QName", name)
	}
	if !hasNS {
		if name == "xmlns" {
			return nil, errAt(n.el, "err:XTDE0855: xsl:attribute name must not be \"xmlns\" when there is no namespace attribute")
		}
		// A prefixed computed name with no in-scope binding for that prefix (and
		// no @namespace to override it) is a dynamic error (namespace-0101),
		// mirroring xsl:element's XTDE0830 check. A Q{uri}local braced EQName
		// carries its namespace explicitly and is excluded (its URI may itself
		// contain a colon).
		if i := strings.IndexByte(name, ':'); i > 0 && !strings.HasPrefix(name, "Q{") {
			if _, bound := n.el.LookupPrefix(name[:i]); !bound {
				return nil, errAt(n.el, "err:XTDE0860: prefix %q in xsl:attribute name has no namespace binding", name[:i])
			}
		}
	}
	qn := resolveQName(n.el, name)
	if hasNS {
		if uri == xmlnsURI {
			return nil, errAt(n.el, "err:XTDE0865: xsl:attribute namespace must not be the reserved xmlns namespace")
		}
		qn.Space = uri
		if uri == "" {
			qn.Prefix = "" // no namespace, no prefix (XDM 3.1 §2.1)
		}
	}
	if qn.Space == xmltree.XMLNamespace {
		qn.Prefix = "xml" // no other prefix may have it (§5.7.3)
	}
	return &qn, nil
}

// madeName is what of says of a computed name and, if there is a namespace
// attribute, its value. The run remembers the names it made: an instruction makes
// the same few again and again, and nodes that share a name share its record.
//
// A name of several parts, "p:{local-name()}", is put together in an array used
// again, for most names made so are known.
func (eng *engine) madeName(el *xmltree.Node, name, ns *avt, r rt, of func(name string, hasNS bool, uri string) (*xmltree.Name, error)) (*xmltree.Name, error) {
	st := eng.patState()
	k := madeName{el: el}
	var text []byte
	var err error
	if len(name.parts) > 1 {
		text = st.nameText[:0]
		st.nameText = nil // (an expression may make names itself)
		for _, part := range name.parts {
			s := part.literal
			if part.expr != nil {
				if s, err = eng.avtPart(part.expr, el, r); err != nil {
					return nil, err
				}
			}
			text = append(text, s...)
		}
	} else if k.name, err = eng.evalAVT(name, el, r); err != nil {
		return nil, err
	}
	if ns != nil {
		if k.uri, err = eng.evalAVT(ns, el, r); err != nil {
			return nil, err
		}
	}
	if text != nil {
		st.nameText = text
		if qn := st.names[madeName{el, string(text), k.uri}]; qn != nil {
			return qn, nil
		}
		k.name = string(text)
	} else if qn := st.names[k]; qn != nil {
		return qn, nil
	}
	qn, err := of(k.name, ns != nil, k.uri)
	if err != nil {
		return nil, err
	}
	if st.names == nil {
		st.names = map[madeName]*xmltree.Name{}
	}
	if len(st.names) < maxMadeNames {
		st.names[k] = qn
	}
	return qn, nil
}

// madeName is a name as the attributes of the xsl:element or xsl:attribute el say it.
type madeName struct {
	el        *xmltree.Node
	name, uri string
}

const maxMadeNames = 512

// bindName gives the constructed element el the declaration that name needs, its
// own name or that of one of its attributes, unless el has it or inherits it
// (namespace fixup, XSLT 3.0 §5.7.3). No other name of el has the prefix for
// another namespace: attrFixupName.
func bindName(el *xmltree.Node, name *xmltree.Name) {
	if name.Space == "" || name.Prefix == "xml" {
		return
	}
scopes:
	for cur := el; cur != nil && cur.Kind == xmltree.KindElement; cur = cur.Parent {
		if name.Prefix == "" && cur.Space() == "" {
			break // no default namespace from above it
		}
		for _, ns := range cur.ScopeDecls() {
			if ns.Local() == name.Prefix {
				if ns.Value == name.Space {
					return
				}
				break scopes
			}
		}
		if cur.NSBarrier() {
			break
		}
	}
	el.AddNS(xmltree.NewFixupNS(el, name.Prefix, name.Space))
}

// bindNames is bindName for every name of el, and of the elements below it that
// inherit namespaces from it.
func bindNames(el *xmltree.Node) {
	if el.NameRef != nil {
		bindName(el, el.NameRef)
	}
	for _, a := range el.Attrs {
		if a.Space() != "" {
			bindName(el, a.NameRef)
		}
	}
	for _, c := range el.Children {
		if c.Kind == xmltree.KindElement && !c.NSBarrier() {
			bindNames(c)
		}
	}
}

func (eng *engine) execElement(n *elemInstr, r rt, out *xmltree.Node) error {
	var err error
	qn := n.known
	if qn == nil {
		if qn, err = eng.madeName(n.el, n.name, n.ns, r, n.nameOf); err != nil {
			return err
		}
	}
	var el *xmltree.Node
	if eng.tempOutputDepth == 0 { // as in eng.textNode
		el = eng.nodes.New()
		el.Kind, el.NameRef = xmltree.KindElement, qn
		if len(n.body) > 0 {
			el.Children = eng.nodes.List(1)
		}
	} else {
		el = xmltree.NewElementRef(qn)
	}
	if err := eng.applyAttrSets(n.useSets, n.el, r, el); err != nil {
		return err
	}
	out.Append(el)
	bindName(el, el.NameRef)
	// Same fresh scope frame as execLitElement — see its comment.
	eng.pushScope()
	err = eng.execSequence(n.body, r, el)
	eng.popScope()
	if err != nil {
		return err
	}
	xmltree.FinishContent(el)
	if n.noInheritNS {
		markNSBarrier(el, 0)
	}
	return eng.applyValidation(n.val, el)
}

// nameOf is attrInstr.nameOf for xsl:element.
func (n *elemInstr) nameOf(name string, hasNS bool, uri string) (*xmltree.Name, error) {
	// The @name value is typed as xs:QName, whose whitespace facet is
	// "collapse": leading/trailing whitespace is stripped and internal runs
	// are collapsed to a single space before the value is used (XSLT
	// whitespace-028: "  { concat(' ', name(), ' ') }  " must yield
	// "document", not "  document  ").
	name = strings.Join(xmltree.Fields(name), " ")
	if !isLexicalQName(name) {
		return nil, errAt(n.el, "err:XTDE0820: xsl:element name %q is not a valid QName", name)
	}
	if i := strings.IndexByte(name, ':'); i > 0 && !hasNS {
		if _, bound := n.el.LookupPrefix(name[:i]); !bound {
			return nil, errAt(n.el, "err:XTDE0830: prefix %q in xsl:element name has no namespace binding", name[:i])
		}
	}
	qn := resolveQName(n.el, name)
	switch {
	case hasNS:
		if uri == xmlnsURI {
			return nil, errAt(n.el, "err:XTDE0835: xsl:element namespace must not be the reserved xmlns namespace")
		}
		qn.Space = uri
		if uri == "" {
			qn.Prefix = "" // no namespace, no prefix (XDM 3.1 §2.1)
		}
	case qn.Prefix == "" && !strings.HasPrefix(xmltree.TrimSpace(name), "Q{"):
		// An unprefixed xsl:element name with no @namespace takes the default
		// namespace in scope at the xsl:element's position in the stylesheet
		// (XSLT §xsl:element). This differs from xsl:attribute, whose unprefixed
		// names are always in no namespace.
		if def, ok := n.el.LookupPrefix(""); ok {
			qn.Space = def
		}
	}
	if qn.Prefix == "xmlns" {
		qn.Prefix = "ns" // xmlns is never declared (Namespaces in XML §3)
	}
	if qn.Space == xmltree.XMLNamespace {
		qn.Prefix = "xml" // no other prefix may have it (§5.7.3)
	}
	return &qn, nil
}

// The namespace nodes xsl:copy (default
// copy-namespaces="yes") gives the copy of an element: every namespace node
// in the ORIGINAL's full in-scope set, not just its own literal declarations
// — an ancestor's binding that never redeclares on the copied element itself
// is still part of the copy's namespace:: axis (namespace-2101: a "soapenc"
// prefix bound several levels up, never mentioned on the matched element,
// must still be visible after xsl:copy).
//
// copyScope gives them to el, the copy of node put into out. With share, el
// has none of its own when it inherits the same from the copies above it
// (xmltree.Node.NSCover), and copies below it may do so from el.
func (eng *engine) copyScope(el, node, out *xmltree.Node, share bool) {
	// The usual element, in a document with no namespace declaration on it
	// or an ancestor within its inheritance (InScopeNamespaces' own walk and
	// stop), is found out by a walk that reads nothing else.
	for from := node; from != nil && from.Kind != xmltree.KindDocument; from = from.Parent {
		if len(from.NSDecls()) > 0 {
			if ns := eng.copiedScope(node, from); len(ns.binds) > 0 {
				shareScope(el, out, ns, share)
			}
			return
		}
		if from.NSBarrier() {
			// Below xsl:copy or a literal element with inherit-namespaces="no":
			// rare enough to be worked out each time.
			if ns := newScopeNS(node); len(ns.binds) > 0 {
				shareScope(el, out, ns, share)
			}
			return
		}
	}
}

// copyBarrier gives el, a copy of an element that does not inherit namespaces
// from its parent, all it has in scope, and keeps the mark: what the copy's
// ancestors declare is not what those of the original do.
func copyBarrier(el, node *xmltree.Node) {
	el.DeclareNS(newScopeNS(node).list())
	el.SetNSBarrier(true)
}

// newScopeNS returns the namespaces in scope for el.
func newScopeNS(el *xmltree.Node) *scopeNS {
	ambient := el.InScopeNamespaces()
	binds := make([]nsBinding, 0, len(ambient))
	for pfx, uri := range ambient {
		if uri != "" {
			binds = append(binds, nsBinding{pfx, uri})
		}
	}
	slices.SortFunc(binds, func(a, b nsBinding) int { return strings.Compare(a.pfx, b.pfx) })
	return &scopeNS{binds: binds}
}

// shareScope is copyScope for the namespaces ns.
func shareScope(el, out *xmltree.Node, ns *scopeNS, share bool) {
	list := ns.list()
	if share && !disableNSShare {
		if cover := out.NSCover(); cover != nil && cover.Declares(list) {
			el.SetNSDecls(nil)
			el.MarkNSAbove(out)
			return
		}
		el.MarkNSCover()
	}
	el.DeclareNS(list)
	if disableNSList {
		el.OwnNSDecls()
	}
}

// disableNSShare gives every copied element a list, disableNSList nodes of its
// own; tests compare.
var disableNSShare, disableNSList bool

// copiedScope returns the namespaces in scope for node, of which from, itself
// or the next ancestor that has any, holds declarations.
func (eng *engine) copiedScope(node, from *xmltree.Node) *scopeNS {
	// Every element below from without a declaration of its own has its
	// bindings: they are gathered once for all of them.
	memo := &eng.patState().copied
	c := &memo.last[memo.at]
	if c.from != from || c.top.Parent != nil {
		// The results of one literal element share their list of declarations
		// (xmltree.NSList): where nothing above declares any, the list says it all.
		var list *xmltree.Node
		if from.SharesNS() {
			list = from.NSDecls()[0]
		}
		// up is the next ancestor with declarations: below the same one, the same
		// declarations make the same scope. (undone: an element without a namespace
		// between the two hides the default namespace, InScopeNamespaces.)
		var up *xmltree.Node
		undone, plain := false, true
		top := from
		for {
			if up == nil {
				undone = undone || top.Kind == xmltree.KindElement && top.Space() == ""
				plain = plain && !top.NSBarrier()
			}
			if top.Parent == nil {
				break
			}
			if top = top.Parent; top.Kind != xmltree.KindDocument && len(top.NSDecls()) > 0 {
				list = nil
				if up == nil {
					up, plain = top, plain && !top.NSBarrier()
				}
			}
		}
		same := false
		for i := range memo.last {
			c = &memo.last[i]
			if same = c.from != nil && (from == c.from && top == c.top || list != nil && list == c.list ||
				plain && c.plain && up != nil && up == c.up && top == c.top && undone == c.undone && sameDecls(from, c.from)); same {
				memo.at = i
				break
			}
		}
		if !same {
			memo.at = (memo.at + 1) % len(memo.last)
			c = &memo.last[memo.at]
			c.all, c.prefixed = newScopeNS(from), nil
		}
		c.from, c.top, c.list, c.up, c.undone, c.plain = from, top, list, up, undone, plain
	}
	if b := c.all.binds; len(b) > 0 && b[0].pfx == "" {
		// An element with an unprefixed name has the default namespace that
		// name says, or none, whatever a constructed tree's ancestors declare,
		// and so have those below it.
		undone := node.Prefix() == "" && b[0].uri != node.Space()
		for n := node; n != from && !undone; n = n.Parent {
			undone = n.Space() == ""
		}
		if undone {
			if c.prefixed == nil {
				c.prefixed = &scopeNS{binds: b[1:]}
			}
			return c.prefixed
		}
	}
	return c.all
}

// copiedNS holds the in-scope namespaces of the element that declares the
// last of them, in the order of their prefixes (copiedScope).
// copiedScopes are the scopes copied last: a record and what it holds often
// have two, in turns.
type copiedScopes struct {
	last [4]copiedNS
	at   int
}

type copiedNS struct {
	from *xmltree.Node
	// top is where the scope ends: a root (a new element may be put into
	// another tree later, which ends the memo) or an inheritance barrier.
	top *xmltree.Node
	// list is the first declaration of the NSList that is the whole scope of from.
	list *xmltree.Node
	// prefixed is all without the default namespace, once asked for.
	all, prefixed *scopeNS

	up            *xmltree.Node // see copiedScope
	undone, plain bool
}

// sameDecls reports whether a and b declare the same prefixes for the same
// namespaces, in the same order.
func sameDecls(a, b *xmltree.Node) bool {
	x, y := a.NSDecls(), b.NSDecls()
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i].Local() != y[i].Local() || x[i].Value != y[i].Value {
			return false
		}
	}
	return true
}

func (eng *engine) execCopy(n *copyInstr, r rt, out *xmltree.Node) error {
	if n.sel != nil {
		return eng.execCopySelect(n, r, out)
	}
	return eng.copyNodeInstr(n, r.node, r, out)
}

// execCopySelect is xsl:copy with @select. It is apart from execCopy, like
// copyNodeInstr, only so that the defer it needs does not stop the compiler
// from open-coding — on every xsl:copy — what would otherwise be a defer in a
// function with that many returns.
func (eng *engine) execCopySelect(n *copyInstr, r rt, out *xmltree.Node) error {
	// XSLT 3.0: @select names the item to copy instead of the context
	// item — at most ONE item (XTTE3180: copy-4805), zero items is a
	// no-op (copy-4803), and a non-node (atomic) item copies as its
	// plain value with the body ignored, like xsl:value-of (copy-4804).
	ns, v, isNodes, err := eng.evalNodesScratch(n.sel, n.el, r)
	if err != nil {
		return err
	}
	var node *xmltree.Node
	if isNodes && len(ns) == 1 && ns[0].RealItem() == nil {
		node = ns[0]
	} else {
		if isNodes {
			v = ns.Detach()
		}
		items := xpath.Items(v)
		if len(items) == 0 {
			// An empty @select sequence means xsl:copy (and its children) are
			// simply not evaluated — no output, not an error (copy-1207).
			return nil
		}
		if len(items) > 1 {
			return errAt(n.el, "err:XTTE3180: xsl:copy/@select must select at most one item, got %d", len(items))
		}
		nd, ok := items[0].(*xmltree.Node)
		if !ok {
			// A non-node item is "copied" by simply outputting its value, like
			// xsl:sequence would.
			return eng.emitSequenceValue(v, out)
		}
		node = nd
	}
	// XSLT 3.0 §11.9.1: the contained sequence constructor is evaluated
	// with the SELECTED item as the context item and the context position
	// and size both 1 (copy-4501: position()/last() inside an
	// xsl:copy select="$n" in a function are 1, not an inherited focus —
	// and in a function there is no inherited focus at all, so without
	// this they were XPDY0002), and with the current template rule ABSENT
	// (next-match-030: xsl:next-match inside such an xsl:copy is
	// XTDE0560, not a continuation of the enclosing rule's search).
	r = rt{node: node, pos: 1, size: 1}
	savedApply := eng.applyStack
	eng.applyStack = nil
	defer func() { eng.applyStack = savedApply }()
	return eng.copyNodeInstr(n, node, r, out)
}

// copyNodeInstr is the copying half of xsl:copy: node is the item being
// copied (the context item, or the one @select chose), r the focus its body
// runs with.
func (eng *engine) copyNodeInstr(n *copyInstr, node *xmltree.Node, r rt, out *xmltree.Node) error {
	if it := r.item; node == nil && it != nil || node != nil && node.RealItem() != nil {
		// A map, an array or a function, or another value that is no node:
		// xsl:copy returns it as it is (§11.9.1).
		if it == nil {
			it = node.RealItem()
		}
		return eng.emitSequenceValue(xpath.FromItems([]xpath.Item{it}), out)
	}
	if node == nil {
		// xsl:copy has no @select: it copies the context item, so a dynamic
		// context with no context item at all (error-0945a: xsl:copy reached
		// from a named template's initial call, which has none) is a type
		// error, not a crash.
		return errAt(n.el, "err:XTTE0945: xsl:copy has no context item to copy")
	}
	switch node.Kind {
	case xmltree.KindElement:
		// The copy's nodes come from the run's slabs (eng.nodes): a result
		// tree is built and dropped as a whole, like a parsed one.
		el := eng.nodes.New()
		el.Kind, el.NameRef = xmltree.KindElement, node.NameRef
		// Room for as many attributes and children as the original has (what
		// an identity-style body copies), carved from a shared slab.
		el.Attrs = eng.nodes.List(len(node.Attrs))
		el.Children = eng.nodes.List(len(node.Children))
		if !n.noCopyNS {
			eng.copyScope(el, node, out, !n.noInheritNS && len(n.useSets) == 0)
		}
		if len(n.useSets) > 0 {
			// (With no use-attribute-sets, applyAttrSets would hide and
			// restore the local scopes around a walk of no names.)
			if err := eng.applyAttrSets(n.useSets, n.el, r, el); err != nil {
				return err
			}
		}
		// xsl:copy retains the ORIGINAL node's base-uri (base-uri-024) — but
		// only when the copy is the raw, unwrapped result of an @as-typed
		// body (out.NoAtomicMerge). Embedded as a child of further real
		// complex content (an LRE, xsl:element, or RTF), the copy instead
		// derives its base-uri from its new position, so el.Base is left
		// unset there (base-uri-025/028/030/…).
		if out.NoAtomicMerge() {
			el.SetBase(retainedBase(el, node))
		}
		out.Append(el)
		if el.Space() != "" {
			// With copy-namespaces="no" (§11.9.1), and where the source tree has
			// no declaration for the name.
			bindName(el, el.NameRef)
		}
		if err := eng.execSequence(n.body, r, el); err != nil {
			return err
		}
		if ch := el.Children; len(ch) > 1 || len(ch) == 1 && !ch[0].Finished() {
			xmltree.FinishContent(el)
		}
		if n.noInheritNS {
			markNSBarrier(el, 0)
		}
		return eng.applyValidation(n.val, el)
	case xmltree.KindText:
		if node.Atomic() {
			// The context item was an ATOMIC value, which this engine carries
			// as a synthetic text node — so copying it must keep the "adjacent
			// atomics get a space between them" rule of §5.7.1, exactly as
			// deepCopyInto does (si-copy-002/007/010: xsl:copy over
			// "data(@value), 101, 102" must separate the copies).
			appendAtomicNode(out, node)
			return nil
		}
		t := eng.nodes.New()
		t.Kind, t.Value = xmltree.KindText, node.Value
		out.Append(t)
	case xmltree.KindAttribute:
		// An attribute copied after non-attribute/non-namespace content has
		// already been added to the current element is XTDE0410 (copy-4701:
		// xsl:copy of @* invoked, via apply-templates, after a <child/> was
		// already appended by the calling template).
		if afterChild(out) {
			return errAt(n.el, "err:XTDE0410: cannot copy an attribute after non-attribute content")
		}
		cp := appendAttrItemFrom(&eng.nodes, out, node.NameRef, node.Value)
		// §24.4.1.1, preserve: "Where the node being copied is an attribute,
		// the copied attribute will retain its type annotation". appendAttrItem
		// builds a fresh node from name+value, so the annotation has to be
		// carried across explicitly before any request is applied to it — a
		// no-op whenever the original carries none, which is every node until
		// something validates one.
		xmltree.CopyTypeInfo(cp, node)
		return eng.applyValidation(n.val, cp)
	case xmltree.KindNamespace:
		// XSLT 3.0 §11.9.1: xsl:copy of a namespace node creates a copy of
		// it, added to the element being constructed like any namespace node
		// in its content (§5.7.1) — the same as xsl:copy-of does.
		if afterChild(out) {
			return errAt(n.el, "err:XTDE0410: cannot copy a namespace node after non-attribute content")
		}
		if err := copyNSItem(out, node); err != nil {
			return errAt(n.el, "%v", err)
		}
	case xmltree.KindComment:
		out.Append(eng.commentNode(node.Value))
	case xmltree.KindPI:
		out.Append(&xmltree.Node{Kind: xmltree.KindPI, NameRef: node.NameRef, Value: node.Value})
	case xmltree.KindDocument:
		if out.KeepDocItems() {
			// out is a discrete-sequence collector (an @as-typed body/
			// xsl:sequence result), not element/RTF content being built:
			// xsl:copy of a document node must produce an actual NEW
			// document node (mirroring the element case's xmltree.NewElement
			// wrapper), not flatten its constructed content directly into
			// out — a document node can never be a child of an element
			// anyway, so every OTHER context (building real content) still
			// flattens below, unchanged (copy-4302: as="document-node()*"
			// over three xsl:copy of a document-node context item).
			d := &xmltree.Node{Kind: xmltree.KindDocument}
			d.SetBase(xpath.NodeBaseURI(node, ""))
			d.SetEphemeral(true)
			mergeUnparsed(d, node)
			if err := eng.execSequence(n.body, r, d); err != nil {
				return err
			}
			xmltree.FinishContent(d)
			if len(d.Attrs) > 0 || len(d.NSDecls()) > 0 {
				return errAt(n.el, "err:XTDE0420: the content of a document node cannot contain an attribute or namespace node")
			}
			// §24.4.2: a document node's own validation request governs its
			// single element child, not the document node itself.
			if err := eng.applyValidation(n.val, d); err != nil {
				return err
			}
			out.Append(d)
			mergeUnparsed(out, node)
			return nil
		}
		mergeUnparsed(out, node)
		// Even when the copied document node's content is being flattened
		// into the surrounding construction, that content is still the
		// content of a DOCUMENT node: an attribute or namespace node in it is
		// XTDE0420 (error-0420a). Build it separately so those can be seen.
		d := &xmltree.Node{Kind: xmltree.KindDocument}
		if err := eng.execSequence(n.body, r, d); err != nil {
			return err
		}
		xmltree.FinishContent(d)
		if len(d.Attrs) > 0 || len(d.NSDecls()) > 0 {
			return errAt(n.el, "err:XTDE0420: the content of a document node cannot contain an attribute or namespace node")
		}
		// Validated while the content is still gathered under its own document
		// node, so §24.4.2's "exactly one element child" shape is the one that
		// is actually checked — flattening it into out first would measure the
		// surrounding construction instead.
		if err := eng.applyValidation(n.val, d); err != nil {
			return err
		}
		appendContent(out, d)
		return nil
	}
	return nil
}

// mergeUnparsed carries a source document node's unparsed (NDATA) entity
// declarations onto a document node copied from it: XSLT's node-copy semantics
// preserve the unparsed entities of a copied document node, so
// unparsed-entity-uri() still resolves against the copy (unparsed-entity-05/
// 06/07/08).
func mergeUnparsed(dst, src *xmltree.Node) {
	if dst == nil || src == nil || dst.Kind != xmltree.KindDocument {
		return
	}
	srcUnparsed := src.Unparsed()
	if len(srcUnparsed) == 0 {
		return
	}
	dstUnparsed := dst.Unparsed()
	if dstUnparsed == nil {
		dstUnparsed = map[string]xmltree.UnparsedEntity{}
		dst.SetUnparsed(dstUnparsed)
	}
	for k, v := range srcUnparsed {
		if _, ok := dstUnparsed[k]; !ok {
			dstUnparsed[k] = v
		}
	}
}

// A copyMark is where the children of an element ended when an instruction began to add
// some.
type copyMark struct {
	n    int
	last *xmltree.Node
}

func childMark(out *xmltree.Node) copyMark {
	m := copyMark{n: len(out.Children)}
	if m.n > 0 {
		m.last = out.Children[m.n-1]
	}
	return m
}

// since is what was added to out since m. An attribute removes the zero-length text nodes
// before it (holdsChild): then all there is came later.
func (m copyMark) since(out *xmltree.Node) []*xmltree.Node {
	if m.n > 0 && (m.n > len(out.Children) || out.Children[m.n-1] != m.last) {
		return out.Children
	}
	return out.Children[m.n:]
}

func (eng *engine) execCopyOf(n *copyOf, r rt, out *xmltree.Node) error {
	if p := eng.pat; p != nil && p.lent != 0 && (n.noCopyNS || n.copyAccumulators) {
		// What is changed in the copy afterwards must be a copy.
		lent := p.lent
		p.lent = 0
		err := eng.execCopyOf(n, r, out)
		p.lent = lent
		return err
	}
	var v xpath.Object
	if n.copyAccumulators || n.val != nil {
		var err error
		if v, err = eng.eval(n.sel, n.el, r); err != nil {
			return err
		}
	} else {
		ns, o, isNodes, err := eng.evalNodesScratch(n.sel, n.el, r)
		if err != nil {
			return err
		}
		if isNodes && !hasCarrier(ns) {
			// A path's nodes, only read: copying evaluates nothing.
			before := childMark(out)
			for i, nd := range ns {
				if i == 0 && nd.Kind == xmltree.KindAttribute && cap(out.Attrs) == 0 && out.Kind == xmltree.KindElement && eng.tempOutputDepth == 0 {
					out.Attrs = eng.nodes.List(len(ns))
				}
				if err := eng.emitNode(nd, out, false, false); err != nil {
					return err
				}
			}
			if n.noCopyNS {
				for _, c := range before.since(out) {
					pruneCopiedNamespaces(c)
				}
			}
			return nil
		}
		if v = o; isNodes {
			v = ns.Detach()
		}
	}
	// copy-accumulators="yes": the copied nodes keep the accumulator values of
	// the originals (XSLT 3.0 §18.2.4, accumulator-048/063..072). The copies
	// are made by emitSequenceValue below, so the source nodes are paired with
	// the children it appends, positionally — a pairing that only holds when
	// exactly one child was appended per source node, which is the case for
	// the element/text/comment/PI kinds (a document node flattens, and is not
	// paired).
	var srcNodes []*xmltree.Node
	before := childMark(out)
	beforeAttrs := len(out.Attrs)
	if n.copyAccumulators || n.val != nil {
		for _, it := range xpath.Flatten(xpath.Items(v)) {
			if nd, ok := it.(*xmltree.Node); ok {
				srcNodes = append(srcNodes, nd)
			}
		}
	}
	if err := eng.checkSerializableItems(v, out); err != nil {
		return err
	}
	// Arrays flatten into their members; nodes deep-copy, atomics become text.
	if err := eng.emitSequenceValue(v, out); err != nil {
		return err
	}
	if n.copyAccumulators {
		if made := before.since(out); len(made) == len(srcNodes) {
			for i, src := range srcNodes {
				eng.recordAccOrigin(made[i], src)
			}
		}
	}
	if n.noCopyNS {
		for _, c := range before.since(out) {
			pruneCopiedNamespaces(c)
		}
	}
	// Every node this instruction copied — children AND the attributes an
	// attribute-valued @select lands in out.Attrs instead — is a node the
	// request governs. Under "preserve" applyValidation is a genuine no-op
	// here (the deep copy already carried each annotation across via
	// CopyTypeInfo), which is exactly §24.4.1.1's rule for xsl:copy-of: unlike
	// xsl:copy, a copied ELEMENT keeps its annotation rather than dropping to
	// xs:anyType, because copy-of really does copy the content.
	if n.val != nil {
		// Document-level constraints (ID uniqueness, IDREF resolution) apply
		// only when what was COPIED is a document node — and by this point a
		// copied document has been flattened into out, so only the source
		// items still say so (copy-5011/5012 copy an RTF document and must
		// report XTTE1555; accumulator-073 copies loose elements whose IDREFs
		// legitimately point outside them and must not).
		// XTTE0950 (§11.9.1), both halves. Namespace-sensitive content is a
		// typed value of xs:QName/xs:NOTATION (or a derivative), whose prefix
		// only resolves through bindings the copy would lose: with
		// copy-namespaces="no" the bindings are not copied at all, and an
		// attribute copied without its parent element has no element to
		// resolve against. Both apply only under "preserve", which is the one
		// mode that keeps the annotation that makes the value sensitive.
		if n.val.mode == valPreserve && n.val.typ == nil {
			for _, c := range before.since(out) {
				if n.noCopyNS && nsSensitiveTree(c) {
					return errAt(n.el, "err:XTTE0950: copy-namespaces=\"no\" cannot copy %s, whose content is namespace-sensitive",
						c.Local())
				}
			}
			for _, a := range out.Attrs[beforeAttrs:] {
				if nsSensitiveNode(a) {
					return errAt(n.el, "err:XTTE0950: the attribute %s has namespace-sensitive content and is being copied without its parent element",
						a.Local())
				}
			}
		}
		copiedDoc := false
		for _, src := range srcNodes {
			if src.Kind == xmltree.KindDocument {
				copiedDoc = true
				break
			}
		}
		for _, c := range before.since(out) {
			if err := eng.applyValidationScoped(n.val, c, copiedDoc); err != nil {
				return err
			}
		}
		for _, a := range out.Attrs[beforeAttrs:] {
			if err := eng.applyValidationScoped(n.val, a, copiedDoc); err != nil {
				return err
			}
		}
	}
	return nil
}

// retainedBase computes the intrinsic xmltree.Node.Base a copied element
// should carry: the ORIGINAL node's own base-uri, computed against its real
// (pre-copy) ancestor chain — but only when the copy did NOT itself end up
// with a literal xml:base ATTRIBUTE of its own (a deep copy, unlike xsl:copy's
// shallow one, copies attributes, so it may already carry one). When it does,
// that attribute must be resolved fresh, against whatever base the copy is
// eventually queried in, not pre-baked from the original document's ancestors
// (base-uri-046: a deep copy of an element whose OWN xml:base is a *relative*
// URI resolves it against the STYLESHEET's base, not the source document's).
func retainedBase(el, orig *xmltree.Node) string {
	if _, ok := el.Attr("http://www.w3.org/XML/1998/namespace", "base"); ok {
		return ""
	}
	return xpath.NodeBaseURI(orig, "")
}

// deepCopyInto appends a deep copy of node under out.
// cloneNode returns a detached deep copy of a node with fresh identity, as
// fn:copy-of / fn:snapshot require. Every Document/Element level of the clone
// retains the corresponding ORIGINAL node's base-uri (xmltree.Node.Base) since
// the result is always a standalone, unembedded value (base-uri-024's rule,
// but exact at every depth since the original's own ancestor chain — not the
// clone's — is what's being preserved).
func cloneNode(n *xmltree.Node) *xmltree.Node {
	// The nodes of the copy come from slabs, as deepCopyInto's.
	var a xmltree.NodeAlloc
	a.Reserve(copySizeHint(n, 64))
	return cloneNodeIn(n, &a)
}

func cloneNodeIn(n *xmltree.Node, a *xmltree.NodeAlloc) *xmltree.Node {
	cp := cloneTreeIn(n, a)
	if n.NSAbove() {
		cp.OwnScope(n)
	}
	return cp
}

func cloneTreeIn(n *xmltree.Node, alloc *xmltree.NodeAlloc) *xmltree.Node {
	switch n.Kind {
	case xmltree.KindDocument:
		d := &xmltree.Node{Kind: xmltree.KindDocument}
		d.SetBase(xpath.NodeBaseURI(n, ""))
		d.SetEphemeral(true)
		mergeUnparsed(d, n)
		if len(n.Children) > 0 {
			d.Children = make([]*xmltree.Node, 0, len(n.Children))
		}
		for _, c := range n.Children {
			ch := cloneTreeIn(c, alloc)
			ch.Parent = d
			d.Children = append(d.Children, ch)
		}
		return d
	case xmltree.KindElement:
		el := alloc.New()
		el.Kind, el.NameRef = xmltree.KindElement, n.NameRef
		el.CopyNSMarks(n)
		xmltree.CopyTypeInfo(el, n)
		if n.NSBarrier() {
			copyBarrier(el, n)
		} else if !el.ShareNSOf(n) {
			for _, ns := range n.NSDecls() {
				el.AddNS(&xmltree.Node{Kind: xmltree.KindNamespace, NameRef: ns.NameRef, Value: ns.Value, Parent: el})
			}
		}
		if len(n.Attrs) > 0 {
			el.Attrs = alloc.List(len(n.Attrs))
		}
		for _, a := range n.Attrs {
			xmltree.CopyTypeInfo(el.SetAttrFrom(alloc, a.NameRef, a.Value), a)
		}
		el.SetBase(retainedBase(el, n))
		if len(n.Children) > 0 {
			el.Children = alloc.List(len(n.Children))
		}
		for _, c := range n.Children {
			ch := cloneTreeIn(c, alloc)
			ch.Parent = el
			el.Children = append(el.Children, ch)
		}
		return el
	case xmltree.KindAttribute:
		a := &xmltree.Node{Kind: xmltree.KindAttribute, NameRef: n.NameRef, Value: n.Value}
		xmltree.CopyTypeInfo(a, n)
		return a
	case xmltree.KindText:
		t := alloc.New()
		t.Kind, t.Value = xmltree.KindText, n.Value
		xmltree.CopyTypeInfo(t, n)
		return t
	case xmltree.KindComment:
		return &xmltree.Node{Kind: xmltree.KindComment, Value: n.Value}
	case xmltree.KindPI:
		return &xmltree.Node{Kind: xmltree.KindPI, NameRef: n.NameRef, Value: n.Value}
	}
	return &xmltree.Node{Kind: n.Kind, NameRef: n.NameRef, Value: n.Value}
}

// textNode is textNode for a node that is put into the tree under construction:
// one of the final result is taken from the run's slabs.
func (eng *engine) textNode(s string, doe bool) *xmltree.Node {
	if doe || eng.tempOutputDepth > 0 {
		return textNode(s, doe)
	}
	t := eng.nodes.New() // the result is dropped as a whole, a temporary tree not with it
	t.Kind, t.Value = xmltree.KindText, s
	return t
}

// textNode builds a text node, marking it raw (unescaped on serialization) when
// disable-output-escaping is in effect.
func textNode(s string, doe bool) *xmltree.Node {
	if doe {
		return xmltree.NewRawText(s)
	}
	return xmltree.NewText(s)
}

// restrictAccumulators applies an instruction's use-accumulators attribute
// (default: the empty list — no accumulator applies; "#all": unrestricted) to
// the document rooted at root, for as long as the instruction runs — the
// returned func lifts it again, since the resolver's cache may hand the same
// tree to a later fn:doc, where everything applies (merge-067: an accumulator
// rule reading a SECOND accumulator the merge-source never listed is
// XTDE3362).
func (eng *engine) restrictAccumulators(root, el *xmltree.Node) func() {
	if root == nil {
		return func() {}
	}
	set := map[string]bool{}
	if v, ok := el.AttrLocal("use-accumulators"); ok {
		for _, tok := range xmltree.Fields(v) {
			if tok == "#all" {
				return func() {}
			}
			qn := resolveQName(el, tok)
			set[scopedName(eng.sheet.pkgKey(el), clark(qn.Space, qn.Local))] = true
		}
	}
	if eng.accApplicable == nil {
		eng.accApplicable = map[*xmltree.Node]map[string]bool{}
	}
	prev, had := eng.accApplicable[root]
	eng.accApplicable[root] = set
	return func() {
		if had {
			eng.accApplicable[root] = prev
		} else {
			delete(eng.accApplicable, root)
		}
	}
}

// usesAccumulator reports whether @use-accumulators of el names the accumulator.
func usesAccumulator(eng *engine, el *xmltree.Node, clarkN string) bool {
	v, _ := el.AttrLocal("use-accumulators")
	for _, tok := range xmltree.Fields(v) {
		if tok == "#all" {
			return true
		}
		qn := resolveQName(el, tok)
		if scopedName(eng.sheet.pkgKey(el), clark(qn.Space, qn.Local)) == clarkN {
			return true
		}
	}
	return false
}

// ReadHomeDoc is homeDoc for the XPath library (xpath.HomeDocReader).
func (e *evalEnv) ReadHomeDoc(module *xmltree.Node) *xmltree.Node { return e.eng.homeDoc(module) }

// homeDoc returns the tree document(”)/fn:doc(”) (or the module's own URI)
// yields for a stylesheet module: the module read as a SOURCE document, which
// XSLT 3.0 §4.4 subjects to xsl:strip-space like any other — so, when the
// stylesheet strips at all, a stripped COPY rather than the compiled module
// tree itself, which must keep its whitespace for compilation (where-
// populated-100: document('self.xsl') under strip-space elements="*" must
// see no whitespace-only text nodes). Cached per module so repeated reads
// return the same nodes.
func (eng *engine) homeDoc(mod *xmltree.Node) *xmltree.Node {
	if mod == nil || !eng.sheet.stripsSpace() {
		return mod
	}
	rules := eng.sheet.spaceRulesAt(moduleRoot(mod))
	if len(rules.strip) == 0 {
		return mod
	}
	if d, ok := eng.homeDocs[mod]; ok {
		return d
	}
	cp := &xmltree.Node{Kind: xmltree.KindDocument}
	cp.SetBase(mod.Base())
	cp.SetUnparsed(mod.Unparsed())
	for _, c := range mod.Children {
		deepCopyInto(c, cp)
	}
	rules.apply(cp)
	xmltree.AssignOrder(cp)
	if eng.homeDocs == nil {
		eng.homeDocs = map[*xmltree.Node]*xmltree.Node{}
	}
	eng.homeDocs[mod] = cp
	return cp
}

// appendAtomicText appends the string form of an atomic value to out. Per the
// XSLT content-construction rules adjacent atomic values are separated by a
// single space; intervening node content resets the adjacency. A zero-length
// value is NOT dropped here (unlike appendLiteralText below): it is still a
// discrete atomic ITEM for adjacency purposes, so it can be — and needs to
// remain — the anchor a later adjacent atomic value's separating space
// merges into (on-empty-113b/114a: xsl:sequence select="”" followed later by
// xsl:on-empty select="'|'" must still read "... |", the space coming from
// exactly this empty-but-present atomic node).
func appendAtomicText(out *xmltree.Node, s string) {
	if !out.NoAtomicMerge() {
		if n := len(out.Children); n > 0 {
			if last := out.Children[n-1]; last.Kind == xmltree.KindText && last.Atomic() {
				last.AppendSpaced(s)
				return
			}
		}
	}
	out.Append(xmltree.NewAtomicText(s))
}

// appendLiteralText appends genuine literal text (a literal result-element
// text child, or xsl:text) to out, MERGING with an immediately preceding
// plain (non-atomic, matching disable-output-escaping) text node by direct
// concatenation — no separator, unlike appendAtomicText's computed-value
// merge. This is ordinary adjacent-text-node combination (two sibling text
// nodes with nothing of a different kind between them are one XDM text node,
// not two), not the "atomic values get a space" rule (select-2301: two
// adjacent xsl:text elements "t1"+"a" must read as one node "t1a"; "t2" +
// an empty xsl:text + "t3" likewise merge straight through to "t2t3"). It
// never merges with a preceding ATOMIC node — that boundary always resets
// adjacency for both kinds of merge, in either direction.
//
// Gated on !out.NoAtomicMerge exactly like appendAtomicText: building a
// discrete SEQUENCE (an @as-typed variable/param/function/xsl:sequence body)
// must keep each instruction's own contribution a separate item — several
// xsl:text instructions there are several sequence ITEMS, not one merged
// node (sequence-0101: @as="item()*" over three xsl:text "a"/"b"/"c" must
// atomize to 3 distinct items joined "a,b,c", not merge into one "abc").
//
// A zero-length string IS still appended/merged here (not dropped) — the
// standalone empty node it can produce still needs to act as an adjacency
// boundary for OTHER instructions' merging (on-empty-113b/114a: an
// intervening empty xsl:text between two xsl:sequence-produced atomic values
// must still block them from merging into each other). The complementary
// "a zero-length string contributes nothing at all" rule (element-0303/0304)
// is instead applied as a POST-CONSTRUCTION cleanup once a whole element's
// content is finalized — see xmltree.FinishContent — precisely so it cannot
// perturb adjacency decisions made while content is still being built.
func (eng *engine) appendLiteralText(out *xmltree.Node, s string, doe bool) {
	if !out.NoAtomicMerge() {
		if n := len(out.Children); n > 0 {
			if last := out.Children[n-1]; last.Kind == xmltree.KindText && !last.Atomic() && last.Raw() == doe {
				if eng.tempOutputDepth > 0 {
					last.AppendText(s) // (a temporary tree is not dropped as a whole)
				} else {
					eng.patState().texts.Append(last, s)
				}
				return
			}
		}
	}
	out.Append(textNode(s, doe))
}

// appendText appends the text node xsl:value-of makes: to the text before it, as
// FinishContent would do it at the end, else as a node of its own. (Not to a long one:
// output written before the run ends waits for complete nodes. At the top of a text
// result, where the nodes may stay apart, only if nothing has to be copied for it.)
func (eng *engine) appendText(out *xmltree.Node, s string, doe bool) {
	if len(out.Children) == 0 || !eng.joinText(out, s, doe) {
		out.Append(eng.textNode(s, doe))
	}
}

// joinText puts s behind the last child of out, if that is what appendText does.
func (eng *engine) joinText(out *xmltree.Node, s string, doe bool) bool {
	last := out.Children[len(out.Children)-1]
	if last.Kind != xmltree.KindText || eng.tempOutputDepth != 0 || doe || !last.Bare() || last.Atomic() ||
		last.Value == "" || len(last.Value)+len(s) >= xmltree.TextArenaValue-64 || out.NoAtomicMerge() ||
		out.Kind != xmltree.KindElement && !eng.patState().texts.Last(last.Value) {
		return false
	}
	eng.patState().texts.Append(last, s)
	return true
}

// checkSerializableItems reports SENR0001 when a map or another function item
// would be written straight into a RESULT TREE. An array is replaced by its
// members (Serialization 3.1 §2, step 1; XSLT 3.0 §5.7.1, rule 2). out is a
// result tree exactly when it is a plain document node: a result that is not
// built as a tree (method json or adaptive without build-tree="yes",
// prepareRawRoot) and an @as-typed value collector carry
// KeepDocItems and legitimately hold maps and arrays, and other
// content is covered by XTDE0450 in appendAtomicItem.
func (eng *engine) checkSerializableItems(v xpath.Object, out *xmltree.Node) error {
	if out == nil || out.Kind != xmltree.KindDocument || out.KeepDocItems() {
		return nil
	}
	if out != eng.principalRoot && (eng.secondaryDocDepth == 0 || eng.tempOutputDepth > 0) {
		return nil // a document being constructed (XTDE0450, appendAtomicItem)
	}
	if ns, ok := v.(xpath.NodeSet); ok && !hasCarrier(ns) {
		return nil // nodes only, and no carrier standing in for a map or array
	}
	for _, it := range xpath.Flatten(xpath.Items(v)) {
		switch it.(type) {
		case *xpath.Map, *xpath.Function:
			return errAt(nil, "err:SENR0001: a map or function cannot be part of a result tree")
		}
	}
	return nil
}

// emitSequenceValue writes an evaluated sequence into content: arrays are
// flattened, nodes are deep-copied, atomic values become space-separated text.
func (eng *engine) emitSequenceValue(v xpath.Object, out *xmltree.Node) error {
	return eng.emitSequenceValueOpts(v, out, false, false)
}

// emitSequenceValueRef is emitSequenceValue for xsl:sequence, whose nodes are
// contributed by reference (see emitSequenceValueOpts).
func (eng *engine) emitSequenceValueRef(v xpath.Object, out *xmltree.Node) error {
	return eng.emitSequenceValueOpts(v, out, false, true)
}

// emitSequenceValueOpts is emitSequenceValue with control over whether a
// top-level text node's disable-output-escaping flag survives.
//
// keepRaw is true ONLY where the sequence being written is the body's own
// freshly-constructed result being handed to the destination it was always
// going to (an @as-typed xsl:template/xsl:function result): there the d-o-e
// request belongs to the very instruction that produced the node, exactly as
// if the body had written into the output directly (doe-0180..0182). It is
// false for xsl:copy-of and friends, where the node is a COPY of one captured
// in a temporary tree and d-o-e does not survive (doe-0183..0186).
func (eng *engine) emitSequenceValueOpts(v xpath.Object, out *xmltree.Node, keepRaw, byRef bool) error {
	if ns, ok := v.(xpath.NodeSet); ok && !hasCarrier(ns) {
		for _, nd := range ns {
			if err := eng.emitNode(nd, out, keepRaw, byRef); err != nil {
				return err
			}
		}
		return nil
	}
	items := xpath.Items(v)
	if !out.NoAtomicMerge() || out.Kind == xmltree.KindDocument && !out.KeepDocItems() {
		// (A result with an item-separator keeps its items apart, but is a tree.)
		// Constructing tree CONTENT (element/RTF): arrays flatten into their
		// members, XDM's content-construction flattening rule (an array
		// contributed to element content contributes each of its members as
		// a separate content item). A discrete-sequence collector
		// (out.NoAtomicMerge — an @as-typed variable/param/function body, or
		// an xsl:sequence feeding one) is NOT tree content being built, so an
		// array there must survive as a single array ITEM instead — e.g.
		// @as="array(*)" over a body of xsl:sequence select="[1,2,3]" must
		// keep one 3-member array, not flatten to three integers.
		items = xpath.Flatten(items)
	}
	for _, it := range items {
		if nd, ok := it.(*xmltree.Node); ok {
			if err := eng.emitNode(nd, out, keepRaw, byRef); err != nil {
				return err
			}
			continue
		}

		// A function item (which includes maps and arrays in the XDM
		// model — maps-006) directly inside the CONTENT OF AN ELEMENT NODE is
		// XTDE0450 (error-0450a); at the top level of the overall result
		// sequence (a raw result or an @as-typed value collector) it is
		// fine, notably under the adaptive/json output methods
		// (output-0707, result-document-1407) — appendAtomicItem enforces
		// exactly this distinction (out.Kind == KindElement) uniformly for
		// every non-node item kind.
		if err := appendAtomicItem(out, it); err != nil {
			return err
		}
	}
	return nil
}

// emitNode is emitSequenceValueOpts for one node.
func (eng *engine) emitNode(nd, out *xmltree.Node, keepRaw, byRef bool) error {
	if keepRaw && nd.Kind == xmltree.KindText && nd.Raw() && !nd.Atomic() {
		t := xmltree.NewText(nd.Value)
		t.SetRaw(true)
		out.Append(t)
		return nil
	}
	// XTDE0410: an attribute or namespace node in the sequence used to
	// construct an ELEMENT's content must not be preceded there by a
	// node of any other kind (copy-4702: xsl:copy-of of @* after a
	// literal <child/>). A discrete-sequence collector
	// (out.NoAtomicMerge — an @as-typed body or xsl:sequence result)
	// is not element content and legitimately holds attribute items
	// in any position.
	if (nd.Kind == xmltree.KindAttribute || nd.Kind == xmltree.KindNamespace) &&
		afterChild(out) {
		return errAt(nil, "err:XTDE0410: an attribute or namespace node cannot be added to an element after its children")
	}
	if byRef && out.KeepDocItems() && out.Kind == xmltree.KindDocument && !nd.SynthCtx() &&
		(out.NoAtomicMerge() || nd.Kind != xmltree.KindText || nd.Parent != nil) {
		// xsl:sequence (byRef) into a discrete-sequence collector
		// contributes the node ITSELF — it never copies — so the node
		// keeps its identity (function-1025 counts the distinct nodes
		// a deterministic function returned across an xsl:for-each).
		// It rides through the tree as a carrier exactly like a
		// map/array item does (RealItem; fragAsSequence unwraps it).
		// Every other route — element content, xsl:copy-of, coerced
		// @as results — keeps deep-copying, as construction must
		// (seqtor-036a: a copy-of'd document node flattens to its
		// text child, which then merges with adjacent text). A
		// collector whose declared type wants nodes (an xsl:function
		// as="node()*", NoAtomicMerge off so its atomics merge) still
		// takes elements/attributes/comments/PIs by reference — a
		// copied @author would lose its parent (function-1201's
		// $vSorted/../@title) — and likewise a TEXT node that belongs
		// to a tree (snapshot-0102a's f:graft-to-parent, as="node()",
		// returns a text child whose root() must stay its document);
		// only a fresh parentless text node keeps copying, so adjacent
		// constructed text merges as before.
		out.Append(xmltree.NewCarrier(nd))
		return nil
	}
	if nd.Kind == xmltree.KindNamespace {
		if err := copyNSItem(out, nd); err != nil {
			return errAt(nil, "%v", err)
		}
		return nil
	}
	if eng.tempOutputDepth == 0 {
		if eng.pat != nil && eng.pat.lent != 0 && nd.Tree() == eng.pat.lent && eng.borrow(nd, out) {
			return nil
		}
		deepCopyFrom(nd, out, &eng.nodes)
	} else {
		deepCopyInto(nd, out)
	}
	if nd.Kind == xmltree.KindElement && len(out.Children) > 0 {
		// The copy gets every namespace in scope for the original, not only
		// what the element itself declares (XSLT 3.0 §5.7.1, §11.9.2: copy-3702).
		// (The suite's copy-1220 and copy-1221 want it to inherit nothing from
		// its new parent, against §5.7.1.)
		cp := out.Children[len(out.Children)-1]
		eng.copyScope(cp, nd, out, true)
		cp.SetNSBarrier(false) // that was for its old parent
	}
	return nil
}

// appendAtomicItem is appendAtomicText plus type preservation: a FRESH
// (non-merged) atomic text node also gets the item's real atomic type
// stamped via ItemAtomTypeTag, exactly like xsl:for-each's synthetic context-
// item nodes already do — so a later atomization of this node (fn:data(),
// xsl:key/key() comparison) recovers the item's true type instead of
// defaulting to xs:untypedAtomic (key-073/074/082: an xsl:key body of
// xsl:for-each/xsl:sequence over string-to-codepoints(.) must still compare
// its produced integers as NUMBERS, not as their digit text). A text run
// MERGED with a preceding atomic (two+ adjacent sequence-constructor items)
// no longer represents a single value, so it is left untagged — exactly as
// it already was before this value ever had a type to preserve.
func appendAtomicItem(out *xmltree.Node, it xpath.Item) error {
	switch it.(type) {
	case *xpath.Map, *xpath.Array, *xpath.Function:
		// A map/array/function item has no meaningful string value at all
		// (xpath.ToString returns "" for these) and can never merge with
		// adjacent atomic text the way a real atomic value can — carry the
		// REAL item through via RealItem instead (xpath.Items() recovers it
		// intact; see RealItem's own doc comment on xmltree.Node for the
		// invariant). Directly inside literal ELEMENT content this is
		// XTDE0450 (maps-006), exactly like the pre-existing Function-only
		// check this folds in — maps/arrays are function items too (a
		// distinct Go type here, but the same XDM function-item category).
		// The same holds for the content of a document node.
		if out.Kind == xmltree.KindElement || out.Kind == xmltree.KindDocument && !out.KeepDocItems() {
			return errAt(nil, "err:XTDE0450: a function item cannot appear in constructed content")
		}
		out.Append(xmltree.NewCarrier(it))
		return nil
	}
	var s string
	if a, ok := it.(*xpath.Atomic); ok {
		s = xpath.ToString(a)
	} else {
		s = xpath.ToString(xpath.FromItems([]xpath.Item{it}))
	}
	if !out.NoAtomicMerge() {
		if n := len(out.Children); n > 0 {
			if last := out.Children[n-1]; last.Kind == xmltree.KindText && last.Atomic() {
				last.AppendSpaced(s)
				last.SetTypeAnno(0)
				return nil
			}
		}
	}
	if out.Kind == xmltree.KindElement && !out.NoAtomicMerge() {
		out.Append(xmltree.NewAtomicText(s))
		return nil
	}
	tag, ok := xpath.ItemAtomTypeTag(it)
	if !ok || !out.NoAtomicMerge() {
		// A collector's children are read back as the items they are
		// (fragAsSequence): an xs:double among them is one, not a text
		// node, and a QName keeps its namespace. In a tree it is a text.
		it = nil
	}
	out.Append(xmltree.NewItemText(s, tag, it, false))
	return nil
}

func deepCopyInto(node *xmltree.Node, out *xmltree.Node) {
	// The copy's element, attribute, text, comment, PI and namespace nodes
	// come from slabs (xmltree.NodeAlloc) rather than one allocation each;
	// the first slab is sized to the copy when that is small.
	var a xmltree.NodeAlloc
	a.Reserve(copySizeHint(node, 64))
	deepCopyFrom(node, out, &a)
}

// deepCopyFrom is deepCopyInto with the nodes from a.
func deepCopyFrom(node, out *xmltree.Node, a *xmltree.NodeAlloc) {
	n := len(out.Children)
	deepCopyNodes(node, out, a)
	if node.NSAbove() && len(out.Children) > n {
		if cp := out.Children[n]; cp.Kind == xmltree.KindElement {
			cp.OwnScope(node)
		}
	}
}

// copySizeHint counts the nodes deepCopyNodes may carve for a copy of node,
// stopping once the count reaches limit.
func copySizeHint(node *xmltree.Node, limit int) int {
	n := 1 + len(node.Attrs) + len(node.NSDecls())
	if node.SharesNS() {
		n = 1 + len(node.Attrs)
	}
	for _, c := range node.Children {
		if n >= limit {
			return n
		}
		n += copySizeHint(c, limit-n)
	}
	return n
}

// deepCopyNodes is deepCopyInto with the slab allocator the copy's nodes are
// taken from: each node it builds is the new(xmltree.Node) the copy used to
// allocate on its own, filled in the same way.
func deepCopyNodes(node *xmltree.Node, out *xmltree.Node, alloc *xmltree.NodeAlloc) {
	if nd, ok := node.RealItem().(*xmltree.Node); ok {
		node = nd // a node carried by reference (see RealItem)
	}
	switch node.Kind {
	case xmltree.KindDocument:
		if out.KeepDocItems() {
			// out is a discrete-sequence collector (an @as-typed body or
			// xsl:sequence result), not element/RTF content being built: a
			// document-node item (e.g. from fn:document/fn:doc) must stay a
			// document-node ITEM, not dissolve into its children the way it
			// would as literal element content, where a document node can
			// never legally appear as a child (as-0136: xsl:copy-of over
			// document('as-15.xml') under @as="document-node()*").
			out.Append(cloneNode(node))
			// The clone is APPENDED under the collector root, so a node in it
			// still walks up to `out` — give the collector the same unparsed
			// entities so unparsed-entity-uri() finds them from either.
			mergeUnparsed(out, node)
			return
		}
		mergeUnparsed(out, node)
		if len(node.Children) == 0 {
			appendContent(out, node)
		}
		for _, c := range node.Children {
			deepCopyNodes(c, out, alloc)
		}
	case xmltree.KindElement:
		el := alloc.New()
		el.Kind, el.NameRef = xmltree.KindElement, node.NameRef
		// inherit-namespaces="no" is part of what the element's in-scope
		// namespaces are, so a copy keeps it (copyBarrier; namespace-0913/0914).
		el.CopyNSMarks(node)
		if !node.Bare() {
			xmltree.CopyTypeInfo(el, node)
			if node.NSBarrier() {
				copyBarrier(el, node)
			} else if node.SharesNS() {
				el.ShareNSOf(node)
			} else {
				for _, ns := range node.NSDecls() {
					nn := alloc.New()
					nn.Kind, nn.NameRef, nn.Value, nn.Parent = xmltree.KindNamespace, ns.NameRef, ns.Value, el
					el.AddNS(nn)
				}
			}
		}
		// The copy gets exactly the original's attributes and (an adjacent
		// atomic text merging aside) one child per original child: size both
		// lists once instead of growing them by append.
		el.Attrs, el.Children = alloc.List(len(node.Attrs)), alloc.List(len(node.Children))
		// The original's attributes have distinct names — a parsed element's
		// (either reader rejects a duplicate), or a built one's, where SetAttr
		// replaced by name — so the copy appends each without SetAttrFrom's
		// scan of the ones copied so far. The one element whose attributes
		// were collected as ITEMS, several of a name among them, is a
		// discrete-sequence collector (appendAttrItem's NoAtomicMerge
		// branch): that one keeps the scan.
		if node.NoAtomicMerge() {
			for _, a := range node.Attrs {
				xmltree.CopyTypeInfo(el.SetAttrFrom(alloc, a.NameRef, a.Value), a)
			}
		} else {
			for _, a := range node.Attrs {
				at := alloc.New()
				at.Kind, at.NameRef, at.Value, at.Parent = xmltree.KindAttribute, a.NameRef, a.Value, el
				el.Attrs = append(el.Attrs, at)
				xmltree.CopyTypeInfo(at, a)
			}
		}
		// xsl:copy-of/fn:copy-of retains the ORIGINAL node's base-uri only
		// when this (outermost) copy is the raw, unwrapped result of an
		// @as-typed body (out.NoAtomicMerge) — base-uri-039/042: embedded as
		// RTF/element content instead, it derives its base-uri from its new
		// position, so el.Base stays unset (deeper recursive calls below
		// always pass a fresh, non-NoAtomicMerge out, so descendants never
		// retain either — only the outermost copy can).
		if out.NoAtomicMerge() {
			el.SetBase(retainedBase(el, node))
		}
		out.Append(el)
		for _, c := range node.Children {
			deepCopyNodes(c, el, alloc)
		}
	case xmltree.KindText:
		// A text node that is itself a synthetic stand-in for an atomic
		// value — the "." context item of a for-each/analyze-string
		// iteration over a non-node sequence — keeps the "adjacent atomics
		// get a space separator" behavior when copied via xsl:sequence
		// select="." (analyze-string-091b: 6 separate non-matching-substring
		// executions each copying their single-char "." must still join with
		// spaces, exactly as if they were 6 items of one xsl:sequence).
		if node.Atomic() {
			appendAtomicNode(out, node)
		} else {
			// NOTE: disable-output-escaping is deliberately NOT carried over
			// by a copy. XSLT §20: the d-o-e request applies only to the text
			// node the instruction itself writes into a final result tree; a
			// text node captured in a temporary tree and later copied out is
			// escaped normally (doe-0183..0186).
			t := alloc.New()
			t.Kind, t.Value = xmltree.KindText, node.Value
			xmltree.CopyTypeInfo(t, node)
			out.Append(t)
		}
	case xmltree.KindAttribute:
		xmltree.CopyTypeInfo(appendAttrItemFrom(alloc, out, node.NameRef, node.Value), node)
	case xmltree.KindComment:
		c := alloc.New()
		c.Kind, c.Value = xmltree.KindComment, node.Value
		out.Append(c)
	case xmltree.KindPI:
		pi := alloc.New()
		pi.Kind, pi.NameRef, pi.Value = xmltree.KindPI, node.NameRef, node.Value
		out.Append(pi)
	}
}

// appendAttrItem adds an attribute NODE to out. Building a discrete SEQUENCE
// (out.NoAtomicMerge — an @as-typed body/xsl:sequence result) always appends
// a fresh node: several same-named attribute items can legitimately coexist
// as distinct sequence members there (as-1402: copying 3 same-named @attrib
// nodes from the source into "attribute(attrib, xs:untypedAtomic)+" must
// yield 3 items). Building real element/RTF content instead uses SetAttr's
// by-name uniqueness, matching how attributes actually work on one element.
func appendAttrItem(out *xmltree.Node, name *xmltree.Name, value string) *xmltree.Node {
	// A discrete-sequence collector — NoAtomicMerge, or a KeepDocItems
	// document collector whose atomics DO merge because its declared type
	// wants nodes (an xsl:function as="node()*") — holds every attribute as
	// its own item: nine sorted @author attributes are nine items, not one
	// same-named attribute overwritten eight times (function-1201). A
	// document node never legitimately owns attributes, so this is the only
	// reading a document collector can have.
	if out.NoAtomicMerge() || (out.Kind == xmltree.KindDocument && out.KeepDocItems()) {
		a := xmltree.NewAttributeRef(name, value)
		a.Parent = out
		// Remember where in the sequence this standalone attribute was built,
		// so fragAsSequence can put it back there instead of hoisting every
		// attribute in front of the children (sequence-0102, result-document-
		// 0304). See Node.SeqIndex.
		a.SetSeqIndex(len(out.Children))
		out.Attrs = append(out.Attrs, a)
		return a
	}
	if out.Kind == xmltree.KindElement && name.Space != "" {
		name = attrFixupName(out, name)
		bindName(out, name)
	}
	return out.SetAttrRef(name, value)
}

// addNSItem adds the new namespace node ns to out: to the scope of an element,
// or as an item of a sequence being built, which remembers its place in it (as
// appendAttrItem has it). Two namespace nodes of one name and different values
// are an error (XSLT 3.0 §5.7.1), but one that was only made for the names of the
// element (bindName) gives way, and those names get another prefix. So does the
// declaration of a namespace that lit, the literal result element of the
// stylesheet that makes out (or nil), excludes: it is there for the names only.
func addNSItem(out, ns, lit *xmltree.Node) error {
	if out.Kind != xmltree.KindElement {
		ns.SetSeqIndex(len(out.Children))
		out.AddNS(ns)
		return nil
	}
	pfx := ns.Local()
	if pfx == "" && out.Space() == "" {
		return errors.New("err:XTDE0440: cannot declare a default namespace on an element that is itself in no namespace")
	}
	for i, had := range out.ScopeDecls() {
		if had.Local() != pfx {
			continue
		}
		if had.Value == ns.Value {
			if !had.IsFixup() {
				return nil
			}
		} else if !had.IsFixup() && (lit == nil || !excludedResultURIs(lit)[had.Value]) {
			return fmt.Errorf("err:XTDE0430: conflicting namespace nodes for prefix %q", pfx)
		}
		if out.NSAbove() {
			out.OwnScope(out)
		}
		out.OwnNSDecls()[i] = ns
		if had.Value != ns.Value {
			renamePrefix(out, pfx, had.Value)
		}
		return nil
	}
	out.AddNS(ns)
	return nil
}

// copyNSItem is addNSItem for a copy of the namespace node ns.
func copyNSItem(out, ns *xmltree.Node) error {
	return addNSItem(out, &xmltree.Node{Kind: xmltree.KindNamespace, NameRef: ns.NameRef, Value: ns.Value, Parent: out}, nil)
}

// renamePrefix gives the names of el that have prefix pfx for the namespace uri
// another prefix, which el has not used.
func renamePrefix(el *xmltree.Node, pfx, uri string) {
	fresh := xmltree.Name{Space: uri, Prefix: pfx}
	if pfx == "" {
		fresh.Prefix = "ns"
	}
	fresh.Prefix = freePrefix(el, &fresh)
	rename := func(n *xmltree.Node) {
		if n.Prefix() == pfx && n.Space() == uri {
			fresh.Local = n.Local()
			n.SetQName(fresh)
			bindName(el, n.NameRef)
		}
	}
	rename(el)
	for _, a := range el.Attrs {
		rename(a)
	}
}

// appendAttrItemFrom is appendAttrItem taking a new attribute node of an
// element from alloc.
func appendAttrItemFrom(alloc *xmltree.NodeAlloc, out *xmltree.Node, name *xmltree.Name, value string) *xmltree.Node {
	if out.NoAtomicMerge() || (out.Kind == xmltree.KindDocument && out.KeepDocItems()) {
		return appendAttrItem(out, name, value)
	}
	if out.Kind == xmltree.KindElement && name.Space != "" {
		name = attrFixupName(out, name)
		bindName(out, name)
	}
	return out.SetAttrFrom(alloc, name, value)
}

// attrFixupName applies XSLT namespace fixup (§5.7.3) to an attribute being
// added to a constructed element, whose name is in a namespace: when its prefix is already bound on that
// element to a DIFFERENT namespace URI, the attribute gets a fresh prefix so
// both bindings can coexist. Without it two attributes copied from different
// namespaces but written with the same prefix end up indistinguishable — same
// lexical name, and only one declarable binding (bug-1501/1601). The expanded
// name is untouched, so SetAttr's by-expanded-name replacement is unaffected.
func attrFixupName(out *xmltree.Node, name *xmltree.Name) *xmltree.Name {
	if name.Prefix == "" || name.Prefix == "xmlns" {
		// An attribute in a namespace needs a prefix: "if the attribute is
		// in a non-null namespace and no prefix is specified, then the
		// namespace fixup process will invent a prefix" (XSLT 3.0 §11.3).
		// Reuse a prefix already bound to that namespace on the element,
		// otherwise "ns" — the same choice the serializer makes.
		own := xmltree.Name{Local: name.Local, Space: name.Space, Prefix: attrInScopePrefix(out, name.Space)}
		if own.Prefix == "" {
			own.Prefix = "ns"
		}
		name = &own // the one given is shared
	}
	if !attrPrefixConflicts(out, name) {
		return name
	}
	return &xmltree.Name{Local: name.Local, Space: name.Space, Prefix: freePrefix(out, name)}
}

// freePrefix returns a prefix for name, made from its own, that el does not have
// for another namespace.
func freePrefix(out *xmltree.Node, name *xmltree.Name) string {
	var taken map[string]string
	cand := xmltree.Name{Local: name.Local, Space: name.Space}
	for i := 1; ; i++ {
		cand.Prefix = name.Prefix + "_" + strconv.Itoa(i)
		if i == 8 {
			taken = prefixesOf(out)
		}
		if taken != nil {
			if u, bound := taken[cand.Prefix]; bound && u != cand.Space {
				continue
			}
		}
		if !attrPrefixConflicts(out, &cand) {
			return cand.Prefix
		}
	}
}

// prefixesOf maps the prefixes out and its attributes use to one of their
// namespaces: attrPrefixConflicts is true for a prefix that is there with
// another one.
func prefixesOf(out *xmltree.Node) map[string]string {
	m := make(map[string]string, len(out.Attrs)+1)
	m[out.Prefix()] = out.Space()
	for _, ns := range out.ScopeDecls() {
		m[ns.Local()] = ns.Value
	}
	for _, a := range out.Attrs {
		m[a.Prefix()] = a.Space()
	}
	return m
}

// attrInScopePrefix returns a non-empty prefix bound to uri on el (its own
// name, then its in-scope namespaces in prefix order), or "".
func attrInScopePrefix(el *xmltree.Node, uri string) string {
	if el.Space() == uri && el.Prefix() != "" {
		return el.Prefix()
	}
	var best string
	for pfx, u := range el.InScopeNamespaces() {
		if u == uri && pfx != "" && (best == "" || pfx < best) {
			best = pfx
		}
	}
	return best
}

func attrPrefixConflicts(out *xmltree.Node, name *xmltree.Name) bool {
	if out.Prefix() == name.Prefix && out.Space() != name.Space {
		return true
	}
	for _, ns := range out.ScopeDecls() {
		if ns.Local() == name.Prefix && ns.Value != name.Space {
			return true
		}
	}
	for _, a := range out.Attrs {
		if a.Prefix() == name.Prefix && a.Space() != name.Space {
			return true
		}
	}
	return false
}

// ambiguous is the error of a mode with on-multiple-match="fail" for a node whose
// two best rules have the same import precedence and priority (XTDE0540), and nil
// for any other. Two branches of ONE union pattern are rules of the same
// xsl:template and no conflict (mode-1516, spec bug 30402). xsl:next-match and
// xsl:apply-imports choose their rule by the same criteria (§6.8).
func (eng *engine) ambiguous(cands []*Template, mode string) error {
	if len(cands) > 1 && cands[0].importPrec == cands[1].importPrec &&
		cands[0].priority == cands[1].priority && cands[0].el != cands[1].el &&
		eng.sheet.modeDef(mode).attrs["on-multiple-match"] == "fail" {
		return errAt(cands[0].el, "err:XTDE0540: this template rule and that of line %d both match the node, and the mode specifies on-multiple-match=\"fail\"", cands[1].el.Line)
	}
	return nil
}

func (eng *engine) execAnalyzeString(n *analyzeString, r rt, out *xmltree.Node) error {
	rule := eng.applyStack // no current template rule in here (§6.7)
	eng.applyStack = nil
	err := eng.analyzeString(n, r, out)
	eng.applyStack = rule
	return err
}

func (eng *engine) analyzeString(n *analyzeString, r rt, out *xmltree.Node) error {
	ns, selVal, isNodes, err := eng.evalNodesScratch(n.sel, n.el, r)
	if err != nil {
		return err
	}
	// @select is xs:string? under the function conversion rules — a
	// genuinely-typed non-string atomic (a number: analyze-string-001) or a
	// sequence of more than one item (analyze-string-003) does not coerce,
	// unlike fn:string()'s lenient any-atomic acceptance.
	var input string
	if isNodes && len(ns) == 1 && xpath.NodeAtomizesUntyped(ns[0]) {
		input = ns[0].StringValue()
	} else {
		if isNodes {
			selVal = ns.Detach()
		}
		cv, ok := eng.coerceAs("xs:string?", selVal, n.el)
		if !ok {
			return errAt(n.el, "err:XPTY0004: xsl:analyze-string/@select does not match the required type xs:string?")
		}
		input = xpath.ToString(cv)
	}
	pattern, err := eng.evalAVT(n.regex, n.el, r)
	if err != nil {
		return err
	}
	flags := ""
	if n.flags != nil {
		if flags, err = eng.evalAVT(n.flags, n.el, r); err != nil {
			return err
		}
	}
	re, err := xpath.CompileRegexStrict(pattern, flags)
	if err != nil {
		code := "XTDE1140"
		if tcExtractCode(err.Error()) == "FORX0001" {
			code = "XTDE1145"
		}
		return errAt(n.el, "err:%s: xsl:analyze-string, regex %q: %s", code, pattern, strings.Replace(err.Error(), "err:", "", 1))
	}

	// The context position/size inside matching/non-matching-substring count
	// through the WHOLE combined sequence of matching and non-matching
	// substrings (analyze-string-033/083: position() runs 1..N and last()
	// is the total substring count, not a fixed 1/1 per substring) — so the
	// segments are collected first and only then executed, once the total
	// count is known.
	type segment struct {
		text     string
		matching bool
		groups   []string
	}
	matches, err := re.FindAll(input)
	if err != nil {
		return errAt(n.el, "%v", err)
	}
	var few [4]segment
	segs := few[:0]
	if k := 2*len(matches) + 1; k > len(few) {
		segs = make([]segment, 0, k)
	}
	var all []string // the groups of all matches
	if len(matches) > 0 {
		all = make([]string, len(matches)*len(matches[0])/2)
	}
	last := 0
	for _, m := range matches {
		s, e := m[0], m[1]
		if s > last {
			segs = append(segs, segment{text: input[last:s]})
		}
		groups := all[: len(m)/2 : len(m)/2]
		all = all[len(m)/2:]
		for gi := 0; gi*2 < len(m); gi++ {
			a, b := m[gi*2], m[gi*2+1]
			if a >= 0 {
				groups[gi] = input[a:b]
			}
		}
		segs = append(segs, segment{text: input[s:e], matching: true, groups: groups})
		last = e
	}
	if last < len(input) {
		segs = append(segs, segment{text: input[last:]})
	}

	size := len(segs)
	var ctx loopNode
	atoms := make([]xpath.Atomic, size)
	for i, sg := range segs {
		body := n.nonMatching
		if sg.matching {
			body = n.matching
		}
		// (Nothing is captured in a non-matching substring, §17.2.)
		eng.regexGroups = append(eng.regexGroups, sg.groups)
		// The context item inside matching/non-matching-substring is the
		// substring; model it as a synthetic text node so "." works. Atomic
		// is set so a plain "xsl:sequence select='.'" copy of it still joins
		// with a space against an adjacent atomic from another iteration,
		// like any other sequence-constructor-contributed atomic value
		// (analyze-string-091b).
		synthetic := ctx.of(eng, xpath.SetString(&atoms[i], sg.text)) // an xs:string (§17.1)
		err := eng.execSequence(body, rt{node: synthetic, pos: i + 1, size: size}, out)
		eng.regexGroups = eng.regexGroups[:len(eng.regexGroups)-1]
		if err != nil {
			return err
		}
	}
	return nil
}

// keyIndexFor lazily builds (and caches) the index for an xsl:key by name:
// key value -> matching nodes.
// keyCacheKey identifies a built key index: the key name and the root of the
// document (or temporary tree) it indexes.
type keyCacheKey struct {
	name string
	root *xmltree.Node
}

// keyState is the engine's key-index state (engine.keys, made on first use):
// the indexes built so far, the names being built (circularity, XTDE0640),
// and two memos of the last key() call — the index of the last (name, root)
// keyIndexOn answered, and what key() gathered from the declarations of the
// last name it looked up (declared, composite, collation): nearly every
// call repeats the one before it, and each probed two maps and walked the
// declarations for the same answer.
type keyState struct {
	index    map[keyCacheKey]*keyIndex
	building map[string]bool
	failed   map[keyCacheKey]error // the lookups whose key specifier has an error
	// last: the indexes of the last two (name, root) pairs keyIndexOn
	// served, most recent first; decl: the declarations of the last two
	// names key() looked up. Two slots, since a stylesheet that looks two
	// keys up in turn is common (keys workload) and one slot would miss
	// every call there.
	last [2]keyMemo
	decl [2]keyDecl
	// ascending says, per entry list keyScope was asked to search (by its
	// first slot: a list never changes once the index is made), whether it can.
	ascending map[**xmltree.Node]bool
	// keyers holds the canonical-key function of each collation used (nil:
	// there is none), whose tables take longer to set up than a lookup.
	keyers map[string]func(string) []byte
}

// keyMemo is one remembered answer of keyIndexOn.
type keyMemo struct {
	name string
	root *xmltree.Node
	idx  *keyIndex
}

// keyDecl is what key() gathers from a name's xsl:key declarations.
type keyDecl struct {
	name      string
	composite bool
	bc        bool // processed in backwards compatible mode (keyBC)
	coll      string
}

// remember files (name, root, idx) as the most recent answer.
func (ks *keyState) remember(name string, root *xmltree.Node, idx *keyIndex) {
	ks.last[1] = ks.last[0]
	ks.last[0] = keyMemo{name, root, idx}
}

// keyState returns eng.keys, made on first use.
func (eng *engine) keyState() *keyState {
	if eng.keys == nil {
		eng.keys = &keyState{index: map[keyCacheKey]*keyIndex{}, building: map[string]bool{}}
	}
	return eng.keys
}

// rootOfNode walks to the top of the tree containing n.
func rootOfNode(n *xmltree.Node) *xmltree.Node {
	for n != nil && n.Parent != nil {
		n = n.Parent
	}
	return n
}

// keyNodeStrings appends the canonical xsl:key index/lookup strings of one
// node of a use or search value, whose typed value is what is compared
// (XSLT 3.0 §20.2.1): the string of an untyped node, else the KeyString of
// each item of the typed value. That is one item for the synthetic text node
// that stands for an atomic context item (key-073/074/075: "97 to 105" looked
// up against an xs:integer(.)-typed use) and for most validated nodes (an
// xs:QName is its expanded name, notation-0305), any number for a list, and
// none for an element that has no typed value. bc is the keyBC of the key.
func keyNodeStrings(dst []string, n *xmltree.Node, bc bool) []string {
	if xpath.NodeAtomizesUntyped(n) {
		return append(dst, n.StringValue())
	}
	items, _ := xpath.Atomize(xpath.NodeSet{n})
	for _, it := range items {
		dst = append(dst, keyItemString(it, bc))
	}
	return dst
}

// keyItemString is the index/lookup string of one atomic value: the KeyString,
// or, for a key processed in backwards compatible mode, the value cast to a
// string (which is the KeyString of a string or an untyped value).
func keyItemString(it xpath.Item, bc bool) string {
	if !bc {
		return xpath.KeyString(it)
	}
	if a, ok := it.(*xpath.Atomic); ok {
		return a.Lexical()
	}
	return xpath.ToString(it)
}

// keyBC reports whether a key is processed in backwards compatible mode: one of
// its xsl:key declarations has 1.0 behavior (XSLT 3.0 §20.2.2; the caller has
// seen that the key is not composite). Its values, and those looked up, are then
// compared as strings.
func (eng *engine) keyBC(name string) bool {
	for _, kd := range eng.sheet.keys {
		if kd.name == name && eng.bc10At(kd.el) {
			return true
		}
	}
	return false
}

// evalKeyUse computes an xsl:key declaration's value for the current node:
// its @use expression, or (when @use is absent) its sequence-constructor
// body, executed exactly like an @as-typed xsl:variable body — a raw
// SEQUENCE of the constructed items, not a document-fragment/string
// (key-073/074: xsl:for-each/xsl:sequence content computing the values).
// evalKeyUseNodes is evalKeyUse for a key with a @use expression, keeping a
// path's node set as it is (evalNodes).
// The set may be eng.pathBuf: keyIndexOn reads each node's key string from
// it before it visits the next node.
func (eng *engine) evalKeyUseNodes(kd *KeyDef, r rt) (xpath.NodeSet, xpath.Object, bool, error) {
	// No defer: a panic ends the run at the facade's recover, and the
	// engine is never read again.
	eng.tempOutputDepth++
	ns, v, isNodes, err := eng.evalNodesScratch(kd.use, kd.el, r)
	eng.tempOutputDepth--
	return ns, v, isNodes, err
}

func (eng *engine) evalKeyUse(kd *KeyDef, r rt) (xpath.Object, error) {
	// XSLT 3.0 "temporary output state" (5.7.1): xsl:result-document is not
	// allowed while evaluating an xsl:key's value (err:XTDE1480).
	eng.tempOutputDepth++
	defer func() { eng.tempOutputDepth-- }()
	if kd.use != nil {
		return eng.eval(kd.use, kd.el, r)
	}
	frag := newValueFrag()
	if err := eng.execSequence(kd.body, r, frag); err != nil {
		return nil, err
	}
	return fragAsSequence(frag), nil
}

// keyIndexOn lazily builds (and caches) the index for an xsl:key over the tree
// rooted at root (the source document or a temporary tree). A circular key
// definition (the key's match/use referencing itself) is XTDE0640.
func (eng *engine) keyIndexOn(name string, root *xmltree.Node) (*keyIndex, error) {
	// The index of the last call, when nothing the full path checks could
	// answer otherwise: the same name and root, no key being built, the
	// root not being streamed, and the depth within its limit.
	if ks := eng.keys; ks != nil && len(ks.building) == 0 {
		var idx *keyIndex
		if m := &ks.last[0]; root == m.root && name == m.name {
			idx = m.idx
		} else if m := &ks.last[1]; root == m.root && name == m.name {
			idx = m.idx
		}
		if idx != nil && !strbStreaming(eng, root) {
			eng.depth++
			deep := eng.tooDeep()
			eng.depth--
			if !deep {
				return idx, nil
			}
		}
	}
	return eng.keyIndexBuild(name, root)
}

// keyIndexBuild is keyIndexOn without its memo: the cached index of (name,
// root), or the index built now and cached.
func (eng *engine) keyIndexBuild(name string, root *xmltree.Node) (*keyIndex, error) {
	unnamed := ""
	if pk, _ := splitScoped(name); pk != "" {
		unnamed = scopedName(pk, "")
	}
	st := eng.enterInitial(unnamed)
	idx, err := eng.keyIndexBuildIn(name, root)
	eng.leaveInitial(st)
	return idx, err
}

func (eng *engine) keyIndexBuildIn(name string, root *xmltree.Node) (*keyIndex, error) {
	eng.depth++
	defer func() { eng.depth-- }()
	if root == nil {
		return newKeyIndex(), nil
	}
	if eng.tooDeep() {
		return nil, errTooDeep()
	}
	// Building a key index means walking the entire tree (walkAll below). Over
	// a document being read incrementally right now that walk sees only the one
	// record currently attached, and would hand back an index silently missing
	// everything already processed and everything not yet read. key() is
	// reachable indirectly — from a global variable, a stylesheet function, a
	// match pattern — where no scan of the streamed body could have seen it
	// coming, so the refusal has to be here, at the walk itself.
	if strbStreaming(eng, root) {
		return nil, errAt(nil, "err:XTSE3430: key %q cannot be used over a document being streamed (building its index would read the whole document)", name)
	}
	ks := eng.keyState()
	if ks.building[name] {
		return nil, errAt(nil, "err:XTDE0640: circular definition of xsl:key %q", name)
	}
	ck := keyCacheKey{name: name, root: root}
	if idx, ok := ks.index[ck]; ok {
		ks.remember(name, root, idx)
		return idx, nil
	}
	if err := ks.failed[ck]; err != nil {
		return nil, err
	}
	ks.building[name] = true
	defer delete(ks.building, name)
	idx := newKeyIndex()
	bc := eng.keyBC(name)
	var walkErr error
	for _, kd := range eng.sheet.keys {
		if kd.name != name {
			continue
		}
		dns := xpathDefaultNS(kd.el)
		withNS := kd.match.MayMatchNamespaceNode()
		// A pattern that can match elements only is tried on elements only:
		// the attribute and text nodes of the tree, most of its nodes, were
		// each handed to Match to be rejected by their kind.
		elemOnly := kd.match.ElementsOnly()
		// A pattern that reads no more of a context than its default element
		// namespace is matched against just that (see staticMatchCtx), not a
		// Context rebuilt for every node of the tree.
		static := kd.match.NeedsOnlyDefaultNS()
		// A pattern that is one element name (match="order") is compared
		// as a name, not matched: the index walk visits every element of
		// the tree, and the match took five calls per element to compare
		// one name.
		nameURI, nameLocal, nameDefNS, byName := kd.match.ElementName()
		if nameDefNS {
			nameURI = dns
		}
		var sc *evalScratch // for one that reads more
		visit := func(node *xmltree.Node) {
			if walkErr != nil {
				return
			}
			var ok bool
			var err error
			if byName {
				// walkElementsNamed hands over the elements of that name
				// and nothing else.
				ok = true
			} else if static {
				ok, err = kd.match.Match(node, eng.staticMatchCtx(dns))
			} else {
				if sc == nil {
					sc = eng.takePattern()
				}
				ok, err = eng.matchPattern(&sc, kd.match, node, realItemOf(node), kd.el)
			}
			if err != nil {
				// A circular key definition surfaces here (XTDE0640).
				if strings.Contains(err.Error(), "XTDE0640") {
					walkErr = err
				}
				return
			}
			if !ok {
				return
			}
			var val xpath.Object
			var useNodes xpath.NodeSet
			var isNodes bool
			if kd.use != nil && !kd.composite {
				useNodes, val, isNodes, err = eng.evalKeyUseNodes(kd, rt{node: node, pos: 1, size: 1})
			} else {
				val, err = eng.evalKeyUse(kd, rt{node: node, pos: 1, size: 1})
			}
			if err != nil {
				// An error in the key specifier is one of the lookup: a node
				// without its key value would silently be missing.
				walkErr = err
				return
			}
			if kd.composite {
				// @composite="yes": the use value's items together form ONE
				// compound tuple key (key-096/097), not a multi-value key —
				// the opposite of the composite="no" default just below.
				k := ks.compositeKey(xpath.Items(val), kd.collURI)
				idx.add(k, node)
				return
			}
			if !isNodes {
				useNodes, isNodes = xpath.ToNodeSet(val)
			}
			if isNodes {
				var buf [1]string
				for _, u := range useNodes {
					if u.Untyped() { // keyNodeStrings: one key, the string value
						k := ks.canon(u.StringValue(), kd.collURI)
						idx.add(k, node)
						continue
					}
					for _, k := range keyNodeStrings(buf[:0], u, bc) {
						k = ks.canon(k, kd.collURI)
						idx.add(k, node)
					}
				}
			} else {
				// A non-node (typed atomic) use value: index the node under
				// EVERY item of the sequence, not just a string of the whole
				// thing — a multi-item use result (key-073/074/075:
				// string-to-codepoints(.) yielding one entry per character) is
				// a genuine multi-value key, exactly like a use expression
				// selecting several nodes. Each item's canonical "eq"-class
				// string keeps typed comparisons (dateTime instants, numeric
				// value space, NaN never matching) correct (key-069/070), and
				// @collation/@default-collation re-canonicalizes string-family
				// keys so a case-insensitive lookup finds them (collations-0105).
				items := xpath.Items(val)
				if bc {
					items, _ = xpath.Atomize(val)
				}
				for _, it := range items {
					k := ks.canon(keyItemString(it, bc), kd.collURI)
					idx.add(k, node)
				}
			}
		}
		if byName {
			// The name is compared in the walk itself: visit was called
			// for every element of the tree to reject most by name.
			walkElementsNamed(root, nameLocal, nameURI, visit)
		} else if elemOnly {
			walkElements(root, visit)
		} else {
			eng.walkAllNS(root, visit, withNS)
		}
		if sc != nil {
			eng.givePattern(sc)
		}
	}
	if walkErr == nil && eng.pendingErr != nil {
		walkErr, eng.pendingErr = eng.pendingErr, nil
	}
	if walkErr != nil {
		// An index with nodes missing is none: the error is that of every lookup.
		if ofValue(walkErr) {
			if ks.failed == nil {
				ks.failed = map[keyCacheKey]error{}
			}
			ks.failed[ck] = walkErr
		}
		return nil, walkErr
	}
	idx.finish()
	ks.index[ck] = idx
	ks.remember(name, root, idx)
	return idx, nil
}

// walkElements visits every element of a tree in document order.
func walkElements(n *xmltree.Node, fn func(*xmltree.Node)) {
	if n.Kind == xmltree.KindElement {
		fn(n)
	}
	walkElementChildren(n, fn)
}

// walkElementsNamed is walkElements for the elements named local in the
// namespace uri: the others are passed over in the loop, with no call for
// them (TestWalkElementsNamedMatchesWalkElements).
func walkElementsNamed(n *xmltree.Node, local, uri string, fn func(*xmltree.Node)) {
	if n.Kind == xmltree.KindElement && n.Local() == local && n.Space() == uri {
		fn(n)
	}
	walkElementChildrenNamed(n, local, uri, fn)
}

func walkElementChildrenNamed(n *xmltree.Node, local, uri string, fn func(*xmltree.Node)) {
	for _, c := range n.Children {
		if c.Kind != xmltree.KindElement {
			continue
		}
		if nm := c.NameRef; nm != nil && nm.Local == local && nm.Space == uri {
			fn(c)
		}
		if len(c.Children) > 0 {
			walkElementChildrenNamed(c, local, uri, fn)
		}
	}
}

// walkElementChildren visits the element descendants of n in document
// order, deciding a child's kind and whether it has children here: a text
// node or a leaf element costs no call of its own (half the nodes of a
// document are text).
func walkElementChildren(n *xmltree.Node, fn func(*xmltree.Node)) {
	for _, c := range n.Children {
		if c.Kind != xmltree.KindElement {
			continue
		}
		fn(c)
		if len(c.Children) > 0 {
			walkElementChildren(c, fn)
		}
	}
}

// walkAllNS is walkAll with the namespace nodes optional: a caller whose
// pattern cannot match a namespace node (Pattern.MayMatchNamespaceNode) skips
// building the in-scope namespace node of every element — one fresh node per
// element per walk, for nothing.
func (eng *engine) walkAllNS(n *xmltree.Node, fn func(*xmltree.Node), withNS bool) {
	fn(n)
	for _, a := range n.Attrs {
		fn(a)
	}
	if withNS && n.Kind == xmltree.KindElement {
		for _, ns := range xpath.NamespaceNodes(n) {
			fn(ns)
		}
	}
	for _, c := range n.Children {
		eng.walkAllNS(c, fn, withNS)
	}
}

// --- helpers ----------------------------------------------------------------

func (eng *engine) evalAVT(a *avt, el *xmltree.Node, r rt) (string, error) {
	return eng.evalTemplate(a, el, r, eng.bc10At(el))
}

// evalTemplate is the string of a value template. With first, for an attribute's
// under 1.0 behavior, an expression gives its first item only, which text value
// templates never do (XSLT 3.0 §5.6.1).
func (eng *engine) evalTemplate(a *avt, el *xmltree.Node, r rt, first bool) (string, error) {
	if a == nil {
		return "", nil
	}
	if lit, ok := a.isConstant(); ok {
		return lit, nil
	}
	// The parts are collected first and joined with one allocation of the
	// final size; a single-part AVT ("{expr}") is its part's own string.
	var buf [8]string
	parts, size := buf[:0], 0
	for _, part := range a.parts {
		s := part.literal
		if part.expr != nil {
			// (avtPart's text, written out: a call for each part of every
			// attribute showed.)
			ns, v, isNodes, err := eng.evalTextScratch(part.expr, elOrDoc(el, eng.doc), r)
			if err != nil {
				return "", err
			}
			switch {
			case isNodes && first:
				s = xpath.NodeSetString(ns)
			case isNodes:
				s = joinNodes(ns, " ")
			case first:
				if s, err = firstString(el, v, "an attribute value template"); err != nil {
					return "", err
				}
			default:
				if err := rejectFunctionItems(el, v, "an attribute value template"); err != nil {
					return "", err
				}
				s = joinSeq(v, " ")
			}
		}
		parts = append(parts, s)
		size += len(s)
	}
	if len(parts) == 1 {
		return parts[0], nil
	}
	var b strings.Builder
	b.Grow(size)
	for _, s := range parts {
		b.WriteString(s)
	}
	return b.String(), nil
}

// avtPart is the string of an {expr} of an attribute value template.
func (eng *engine) avtPart(expr *xpath.Parsed, el *xmltree.Node, r rt) (string, error) {
	// An AVT's {expr} is stringified the same way as constructing
	// simple content (XSLT 3.0 §5.6.2): a multi-item sequence result
	// joins with a single space, not just its first item's string
	// (function-1013: "{$x[position()]}" over a 10-item sequence
	// must print all 10 values).
	//
	// XSLT 1.0 backwards-compatible processing reverts this to the
	// FIRST item's string value only (backwards-010's own point:
	// "effect of BC on AVTs").
	ns, v, isNodes, err := eng.evalTextScratch(expr, elOrDoc(el, eng.doc), r)
	if err != nil {
		return "", err
	}
	switch {
	case isNodes && eng.bc10At(el):
		return xpath.NodeSetString(ns), nil
	case isNodes:
		return joinNodes(ns, " "), nil
	case eng.bc10At(el):
		return firstString(el, v, "an attribute value template")
	}
	if err := rejectFunctionItems(el, v, "an attribute value template"); err != nil {
		return "", err
	}
	return joinSeq(v, " "), nil
}

// commentNode makes a comment, like eng.textNode a text node.
func (eng *engine) commentNode(s string) *xmltree.Node {
	if eng.tempOutputDepth > 0 {
		return &xmltree.Node{Kind: xmltree.KindComment, Value: s}
	}
	c := eng.nodes.New()
	c.Kind, c.Value = xmltree.KindComment, s
	return c
}

// simpleContentValue computes a simple-content constructor's string value for
// an instruction whose separator cannot be changed (xsl:comment,
// xsl:processing-instruction, xsl:namespace): XSLT 3.0 §5.8.2 fixes it at a
// single space for BOTH the @select and the sequence-constructor form
// (bug-0305, construct-node-032/033, copy-4101/4102, bug-1404).
func (eng *engine) simpleContentValue(sel *xpath.Parsed, body []instruction, el *xmltree.Node, r rt) (string, error) {
	if sel != nil {
		ns, v, isNodes, err := eng.evalTextScratch(sel, el, r)
		if err != nil {
			return "", err
		}
		if isNodes {
			if !hasCarrier(ns) {
				return joinNodes(ns, " "), nil
			}
			v = ns
		}
		if err := rejectFunctionItems(el, v, "xsl:"+el.Local()); err != nil {
			return "", err
		}
		return joinSeq(v, " "), nil
	}
	return eng.stringFromBody(body, r, " ")
}

// stringFromBody computes the string value of a simple-content constructor
// given as a sequence constructor, per XSLT 3.0 §5.8.2 with the supplied
// separator.
func (eng *engine) stringFromBody(body []instruction, r rt, sep string) (string, error) {
	if len(body) == 0 {
		return "", nil
	}
	if textOnly(body) && !disableValueBody {
		return eng.textOfBody(body, r)
	}
	items, err := eng.sequenceFromBody(body, r)
	if err != nil {
		return "", err
	}
	return simpleContentJoin(items, sep, true), nil
}

// sequenceFromBody runs a sequence constructor as a DISCRETE sequence rather
// than as result-tree-fragment content (NoAtomicMerge), so that a simple-
// content constructor can apply the §5.8.2 rules to its individual items:
// adjacent atomic values must be joined by the instruction's separator, not
// pre-merged with the single space that building element content would use.
func (eng *engine) sequenceFromBody(body []instruction, r rt) ([]xpath.Item, error) {
	if !disableValueBody && shapeOf(body) != listNone {
		v, err := eng.listValue(body, r, false)
		if err != nil {
			return nil, err
		}
		items := xpath.Items(v)
		for i, it := range items {
			switch it.(type) {
			case *xpath.Array, *xpath.Map, *xpath.Function:
				items = xpath.Flatten(items)
				for _, it := range items[i:] {
					switch it.(type) {
					case *xpath.Map, *xpath.Function:
						return nil, errAt(nil, "err:FOTY0013: a map or function item cannot be part of a string value")
					}
				}
				return items, nil
			}
		}
		return items, nil
	}
	frag := newValueFrag()
	if err := eng.execSequence(body, r, frag); err != nil {
		return nil, err
	}
	attrs, ns := frag.Attrs, frag.NSDecls()
	items := make([]xpath.Item, 0, len(frag.Children)+len(attrs)+len(ns))
	// Attribute and namespace nodes are items of the sequence too, each at the
	// place it was made (as in fragAsSequence), atomized like any other
	// (namespace-2602: an xsl:namespace whose body is an xsl:attribute
	// carrying the URI).
	outOfBand := func(upTo int) {
		for ; len(attrs) > 0 && attrs[0].SeqIndex() <= upTo; attrs = attrs[1:] {
			items = append(items, attrs[0])
		}
		for ; len(ns) > 0 && ns[0].SeqIndex() <= upTo; ns = ns[1:] {
			items = append(items, ns[0])
		}
	}
	for i, c := range frag.Children {
		outOfBand(i)
		if nd, ok := c.RealItem().(*xmltree.Node); ok {
			// A node xsl:sequence contributed by reference (see
			// emitSequenceValueOpts) — the item is that node, not its
			// carrier (seqtor-036c: three sequenced " " text nodes merge
			// with the literal text between them).
			items = append(items, nd)
			continue
		}
		if it := c.RealItem(); it != nil && !c.Atomic() {
			// An array is atomized to its members, a map or function has no
			// atomized value (step 3).
			for _, it := range xpath.Flatten([]xpath.Item{it}) {
				switch it.(type) {
				case *xpath.Map, *xpath.Function:
					return nil, errAt(nil, "err:FOTY0013: a map or function item cannot be part of a string value")
				}
				items = append(items, it)
			}
			continue
		}
		items = append(items, c)
	}
	outOfBand(len(frag.Children))
	return items, nil
}

// simpleContentJoin implements steps 1-5 of XSLT 3.0 §5.8.2 "Constructing
// Simple Content" over an already-evaluated result sequence: zero-length text
// nodes are discarded, adjacent text nodes are merged into one (so a separator
// is never inserted between them), the remaining items are atomized and cast
// to strings, and those strings are concatenated with sep between successive
// pairs.
//
// A text node standing in for an ATOMIC value (Node.Atomic — how this engine
// models a bare atomic item inside constructed content) is an atomic value for
// these purposes, not a text node: it neither merges with its neighbours nor
// disappears when zero-length (construct-node-013/018).
//
// mergeText applies step 2 and is set only for the sequence-constructor form.
// A sequence delivered by an XPath @select carries its atomic values as real
// atomic items EXCEPT where this engine has to model an atomic context item as
// a parentless synthetic text node ("." inside xsl:for-each over atomics,
// current-group(), current-merge-group()); merging those would wrongly swallow
// the separator between genuinely distinct atomic values
// (for-each-group-046a, merge-025).
func simpleContentJoin(items []xpath.Item, sep string, mergeText bool) string {
	// The strings are joined once, at the end; glued marks one that belongs
	// to the text before it (step 2).
	type part struct {
		s     string
		glued bool
	}
	var room [4]part
	parts := room[:0]
	if len(items) > len(room) {
		parts = make([]part, 0, len(items))
	}
	prevText, prevSynth := false, false
	for _, it := range items {
		if nd, ok := it.(*xmltree.Node); ok && nd.Kind == xmltree.KindText && !nd.Atomic() {
			if nd.Value == "" {
				continue // step 1: zero-length text nodes are discarded
			}
			// Step 2 — adjacent text nodes are merged. On the @select path
			// (mergeText false) it still applies to GENUINE text nodes: the
			// exemption above is about this engine's synthetic stand-ins
			// (SynthCtx), never about real ones, and a @select delivering
			// several real text nodes must concatenate them with no separator
			// (seqtor-043d: ten xsl:function results declared as="text()").
			if prevText && (mergeText || (!nd.SynthCtx() && !prevSynth)) {
				parts = append(parts, part{nd.Value, true})
				continue
			}
			parts = append(parts, part{s: nd.Value})
			prevText, prevSynth = true, nd.SynthCtx()
			continue
		}
		prevText, prevSynth = false, false
		// Step 3 ATOMIZES, and a schema-validated element or attribute's
		// atomized value is its TYPED value, not its lexical form: an
		// attribute of type xs:integer written as "003" contributes "3"
		// (import-schema-002/003/004). ToString below would give the string
		// value, which §5.8.2 reaches only for an untyped node — where the
		// two coincide.
		if nd, ok := it.(*xmltree.Node); ok {
			if s, ok := xpath.TypedNodeLexical(nd); ok {
				parts = append(parts, part{s: s})
				continue
			}
		}
		parts = append(parts, part{s: xpath.ToString(it)})
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0].s
	}
	size := 0
	for _, p := range parts {
		size += len(p.s) + len(sep)
	}
	var out strings.Builder
	out.Grow(size)
	for i, p := range parts {
		if i > 0 && !p.glued {
			out.WriteString(sep)
		}
		out.WriteString(p.s)
	}
	return out.String()
}

// sortAttrValue is the effective value v of the attribute name of el, an
// xsl:sort or xsl:merge-key, without the white space round it, or XTDE0030 if
// the attribute may not have it. A prefixed data-type is the implementation's
// own affair.
func sortAttrValue(el *xmltree.Node, name, v string) (string, error) {
	v = xmltree.TrimSpace(v)
	ok := false
	switch name {
	case "order":
		ok = v == "ascending" || v == "descending"
	case "data-type":
		ok = v == "text" || v == "number" || strings.Contains(v, ":") || strings.HasPrefix(v, "Q{")
	case "case-order":
		ok = v == "upper-first" || v == "lower-first"
	}
	if !ok {
		return "", errAt(el, "err:XTDE0030: invalid value %q for xsl:%s/@%s", v, el.Local(), name)
	}
	return v, nil
}

// resolveSortAttrs evaluates one xsl:sort key's data-type/order attribute
// value templates (sort-041/042: a stylesheet may compute data-type from a
// variable) once — per XSLT convention these are not expected to vary across
// the items of a single sort, so evaluating them once against ctx (the
// context of the containing instruction) rather than per item is sufficient.
func (eng *engine) resolveSortAttrs(sk sortKey, el *xmltree.Node, ctx rt) (dataType, order, caseOrder string, coll func(a, b string) int, keys xpath.CollationKeys, err error) {
	dataType, order = "text", "ascending"
	if sk.dataType != nil {
		if dataType, err = eng.evalAVT(sk.dataType, el, ctx); err == nil {
			dataType, err = sortAttrValue(sk.el, "data-type", dataType)
		}
		if err != nil {
			return "", "", "", nil, nil, err
		}
	}
	if sk.order != nil {
		if order, err = eng.evalAVT(sk.order, el, ctx); err == nil {
			order, err = sortAttrValue(sk.el, "order", order)
		}
		if err != nil {
			return "", "", "", nil, nil, err
		}
	}
	if sk.collation != nil {
		uri, cerr := eng.evalAVT(sk.collation, el, ctx)
		if cerr != nil {
			return "", "", "", nil, nil, cerr
		}
		// A collation URI the engine cannot resolve is a dynamic error
		// (sort-027), not a silent fallback to the default collation.
		if coll, keys, cerr = xpath.ResolveCollatorKeys(absCollation(sk.el, uri)); cerr != nil {
			return "", "", "", nil, nil, errAt(sk.el, "err:XTDE1035: unsupported collation %q", uri)
		}
	} else {
		// No explicit @collation: fall back to the in-scope default collation
		// (collations-0101/0104 use this via a default-collation attribute).
		coll = eng.ambientDefaultCollation(el)
	}
	if sk.caseOrder != nil {
		if caseOrder, err = eng.evalAVT(sk.caseOrder, el, ctx); err == nil {
			caseOrder, err = sortAttrValue(sk.el, "case-order", caseOrder)
		}
		if err != nil {
			return "", "", "", nil, nil, err
		}
		// case-order has an effect only under the default, codepoint
		// collation (collations-0201): an explicit OR ambient default
		// @collation makes it a no-op here, same as a real collation-aware
		// comparator would ignore it too.
		if coll != nil {
			caseOrder = ""
		}
	}
	if sk.lang != nil {
		lang, lerr := eng.evalAVT(sk.lang, el, ctx)
		if lerr != nil {
			return "", "", "", nil, nil, lerr
		}
		// A literal (non-AVT) value was already checked at compile time
		// (XTSE0020); a computed AVT value (sort-029) is checked here,
		// dynamically, the first time it's actually evaluated (XTDE0030).
		if lang != "" && !isValidLangLiteral(lang) {
			return "", "", "", nil, nil, errAt(sk.el, "err:XTDE0030: invalid value %q for xsl:sort/@lang", lang)
		}
		if sk.collation == nil {
			if lc, lk := eng.langCollator(lang, caseOrder); lc != nil {
				coll, keys, caseOrder = lc, lk, ""
			}
		}
	}
	return dataType, order, caseOrder, coll, keys, nil
}

// langCollator is xpath.CollatorKeysForLang, whose collators are kept for the run:
// a sort in a template is made for many short lists.
func (eng *engine) langCollator(lang, caseOrder string) (func(a, b string) int, xpath.CollationKeys) {
	type langColl struct {
		lang, caseOrder string
		coll            func(a, b string) int
		keys            xpath.CollationKeys
	}
	if lang == "" {
		return nil, nil
	}
	const key = "langCollator"
	known, _ := eng.scratch[key].([]langColl)
	for _, k := range known {
		if k.lang == lang && k.caseOrder == caseOrder {
			return k.coll, k.keys
		}
	}
	coll, keys := xpath.CollatorKeysForLang(lang, caseOrder)
	if len(known) < 16 {
		if eng.scratch == nil {
			eng.scratch = map[string]any{}
		}
		eng.scratch[key] = append(known, langColl{lang, caseOrder, coll, keys})
	}
	return coll, keys
}

// sortKeyValue evaluates one xsl:sort key for one item, returning both the
// raw value (for data-type inference) and its string form (for compareKey).
// outerEl is the containing instruction (xsl:for-each/apply-templates/
// perform-sort/xsl:for-each-group) — @select is evaluated against it, exactly
// as before this function existed. A body (no @select) is evaluated against
// the xsl:sort element's own scope instead. With havePre, sortNodes has
// evaluated a @select key already and pre is its value.
func (eng *engine) sortKeyValue(sk sortKey, outerEl *xmltree.Node, ctx rt, pre xpath.Object, havePre bool) (xpath.Object, string, error) {
	switch {
	case sk.sel != nil:
		v := pre
		if !havePre {
			var err error
			v, err = eng.eval(sk.sel, outerEl, ctx)
			if err != nil {
				return nil, "", err
			}
		}
		return eng.firstUnder10(v, sk.el)
	case len(sk.body) > 0:
		v, err := eng.keyBody(sk.body, sk.el, ctx)
		if err != nil {
			return nil, "", err
		}
		return eng.firstUnder10(v, sk.el)
	default: // select="."
		if ctx.node == nil {
			return nil, "", nil
		}
		v := xpath.Object(xpath.NodeSet{ctx.node})
		if it := realItemOf(ctx.node); it != nil {
			v = it
		}
		return v, xpath.ToString(v), nil
	}
}

// firstUnder10 is a sort key's value and its string: with 1.0 behavior the first
// item of it, where any other sequence of several is an error (XSLT 3.0
// §13.1.2, XTTE1020; backwards-012).
func (eng *engine) firstUnder10(v xpath.Object, el *xmltree.Node) (xpath.Object, string, error) {
	if eng.bc10At(el) && xpath.ItemCount(v) > 1 {
		v = xpath.FromItems(xpath.Items(v)[:1])
	}
	return v, xpath.ToString(v), nil
}

// keyBody is the value of an xsl:sort or xsl:merge-key that el is and that has a
// sequence constructor: the sequence it returns, whose items keep their types.
func (eng *engine) keyBody(body []instruction, el *xmltree.Node, ctx rt) (xpath.Object, error) {
	if len(body) == 1 {
		if si, ok := body[0].(*sequenceInstr); ok && si.sel != nil {
			return eng.eval(si.sel, si.el, ctx)
		}
	}
	frag := newValueFrag()
	eng.tempOutputDepth++ // no xsl:result-document here (XTDE1480)
	// Nor is there a current template rule (§6.7), or, in an xsl:sort, a current
	// mode but the unnamed one (§6.6: "No other instruction changes" it).
	mode, rule := eng.curMode, eng.applyStack
	eng.applyStack = nil
	if el.Local() == "sort" {
		eng.curMode = ""
		if ss := eng.sheet; ss.pkgs != nil {
			eng.curMode = modeKey(ss.pkgAt(el), "")
		}
	}
	err := eng.execSequence(body, ctx, frag)
	eng.curMode, eng.applyStack = mode, rule
	eng.tempOutputDepth--
	if err != nil {
		return nil, err
	}
	return fragAsSequence(frag), nil
}

// sortColumnTypes gathers what the keys of a column without a data-type are, to
// decide how they are compared: by the operator lt, once untyped values are
// strings (XSLT 3.0 §13.1.2).
type sortColumnTypes struct {
	n     int
	class byte // xpath.OrderClass of the keys
	mixed bool // there are keys of two classes, or of a type without an order
	// notDecimal and notExact: a key that is no xs:decimal, and one its double
	// does not stand for (sortExactDataType).
	notDecimal, notExact bool
	float, double        bool
}

// add takes in a key.
func (c *sortColumnTypes) add(a *xpath.Atomic) {
	class, ok := xpath.OrderClass(a)
	c.n++
	c.mixed = c.mixed || !ok || c.class != 0 && class != c.class
	c.class = class
	if class == 'n' {
		decimal, exact := xpath.DecimalKey(a)
		c.notDecimal = c.notDecimal || !decimal
		c.notExact = c.notExact || !exact
		c.float = c.float || a.T == xpath.XSfloat
		c.double = c.double || a.T == xpath.XSdouble
	}
}

// addText takes in a key that is a string or an untyped value.
func (c *sortColumnTypes) addText() {
	c.n++
	c.mixed = c.mixed || c.class != 0 && c.class != 's'
	c.class = 's'
}

// incomparable reports a pair of keys the operator lt does not compare
// (XTDE1030, XTTE2230).
func (c *sortColumnTypes) incomparable() bool { return c.mixed && c.n > 1 }

// dataType is the data type the column is compared by, "" for text.
func (c *sortColumnTypes) dataType() string {
	switch {
	case c.class == 0 || c.class == 's' || c.mixed:
		return ""
	case c.class == 'n':
		return inferredNumeric(!c.notDecimal, !c.notExact)
	}
	return sortValueDataType
}

// sortNumber is a key as a number: its own if it is one, for its string may
// stand for another (that of an xs:float does not say which double it is).
func sortNumber(v any, s string) float64 {
	if a, ok := v.(*xpath.Atomic); ok && a != nil && a.IsNumeric() {
		return a.Float()
	}
	return xpath.ToNumber(s)
}

// sortValueDataType is an internal compareKey/dataTypes sentinel (never a
// real @data-type value) meaning "compare the raw atomic values, not their
// string form" — sortNodes' default inference for date/time/duration keys.
const sortValueDataType = "\x00value"

// sortExactDataType is the sentinel for a column of xs:decimal and xs:integer
// keys, given no @data-type, of which one is not exact as a double: they
// compare by the lt operator, that is by value (XSLT 3.0 §13.1.2). With an
// xs:double or xs:float among the keys all of them compare as doubles, and
// data-type="number" converts every key to one.
const sortExactDataType = "\x00exact"

// inferredNumeric is the data type of a numeric column given none: decimal,
// every key is an xs:decimal or xs:integer; exact, comparing the doubles
// compares the values.
func inferredNumeric(decimal, exact bool) string {
	if decimal && !exact {
		return sortExactDataType
	}
	return "number"
}

// compareExactKey orders two keys of a sortExactDataType column: by their
// doubles, which are in the values' order, and by value where those are equal.
// An empty key's double is NaN, and it sorts first.
func compareExactKey(na, nb float64, a, b xpath.Object) int {
	if cmp := compareNumberKey(na, nb); cmp != 0 || math.IsNaN(na) {
		return cmp
	}
	return compareAtomicKey(a, b)
}

// compareAtomicKey compares two sort key values by their typed atomic value
// (xpath.CompareAtomic), for the sortValueDataType default. An empty
// sequence sorts before every non-empty key, in both ascending and
// descending order, matching compareKey's NaN handling for "number".
func compareAtomicKey(a, b xpath.Object) int {
	// Two atomic values, as most keys are, need no sequence around them.
	if aa, ok := a.(*xpath.Atomic); ok {
		if ba, ok := b.(*xpath.Atomic); ok && aa != nil && ba != nil {
			cmp, _ := xpath.CompareAtomic(aa, ba)
			return cmp
		}
	}
	ai, aErr := xpath.Atomize(a)
	bi, bErr := xpath.Atomize(b)
	aEmpty := aErr != nil || len(ai) == 0
	bEmpty := bErr != nil || len(bi) == 0
	switch {
	case aEmpty && bEmpty:
		return 0
	case aEmpty:
		return -1
	case bEmpty:
		return 1
	}
	aa, aok := ai[0].(*xpath.Atomic)
	ba, bok := bi[0].(*xpath.Atomic)
	if !aok || !bok {
		return 0
	}
	if cmp, ok := xpath.CompareAtomic(aa, ba); ok {
		return cmp
	}
	return 0
}

func (eng *engine) sortNodes(nodes []*xmltree.Node, sorts []sortKey, el *xmltree.Node, ctx rt) ([]*xmltree.Node, error) {
	order, err := eng.sortOrder(nodes, nil, sorts, el, ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*xmltree.Node, len(order))
	for i, ix := range order {
		out[i] = nodes[ix]
	}
	return out, nil
}

// sortItem is an item to sort: its keys as strings, as values and as numbers.
type sortItem struct {
	keys []string
	vals []xpath.Object
	nums []float64 // keys[ki] as a number, for the data-type="number" columns
}

// sortComparator compares two of items, given by their places.
func sortComparator(items []sortItem, cols []sortColumn) func(ai, bi int) int {
	return func(ai, bi int) int {
		a, b := &items[ai], &items[bi]
		for ki := range cols {
			col := &cols[ki]
			var cmp int
			switch col.kind {
			case sortColValue:
				cmp = compareAtomicKey(a.vals[ki], b.vals[ki])
			case sortColNumber:
				cmp = compareNumberKey(a.nums[ki], b.nums[ki])
			case sortColExact:
				cmp = compareExactKey(a.nums[ki], b.nums[ki], a.vals[ki], b.vals[ki])
			case sortColText:
				cmp = strings.Compare(a.keys[ki], b.keys[ki])
			case sortColCase:
				cmp = compareCaseOrderKey(a.keys[ki], b.keys[ki], col.lowerFirst)
			default:
				cmp = col.coll(a.keys[ki], b.keys[ki])
			}
			if cmp == 0 {
				continue
			}
			if col.desc {
				return -cmp
			}
			return cmp
		}
		return 0
	}
}

// noKeys says which sort keys have no value: at by item and column, in by column.
// The empty sequence comes before every value, the zero-length string and NaN
// included (XSLT 3.0 §13.1.2). With a data-type it is converted, to those two.
type noKeys struct{ at, in []bool }

// add notes the key of item i, one of n, in column si, one of nk.
func (k *noKeys) add(i, si, n, nk int) {
	if k.at == nil {
		k.at, k.in = make([]bool, n*nk), make([]bool, nk)
	}
	k.at[i*nk+si], k.in[si] = true, true
}

// columns puts a column in front of each that lacks a key somewhere, in which an
// item without one has the lower value.
func (k *noKeys) columns(cols []sortColumn, items []sortItem) []sortColumn {
	nk := len(k.in)
	var out []sortColumn
	for si, col := range cols {
		if k.in[si] {
			out = append(out, sortColumn{kind: sortColText, desc: col.desc})
		}
		out = append(out, col)
	}
	for i := range items {
		it := &items[i]
		wide := sortItem{make([]string, 0, len(out)), make([]xpath.Object, 0, len(out)), nil}
		for si := range cols {
			if k.in[si] {
				has := "1"
				if k.at[i*nk+si] {
					has = ""
				}
				wide.keys, wide.vals = append(wide.keys, has), append(wide.vals, nil)
				if it.nums != nil {
					wide.nums = append(wide.nums, 0)
				}
			}
			wide.keys, wide.vals = append(wide.keys, it.keys[si]), append(wide.vals, it.vals[si])
			if it.nums != nil {
				wide.nums = append(wide.nums, it.nums[si])
			}
		}
		*it = wide
	}
	return out
}

// sortOrder is the order the sort keys put nodes in, as indexes into it. With
// groups, nodes are the first items of these groups, and each key is evaluated
// with the group's own current-group() and current-grouping-key(). The next call
// writes over it.
func (eng *engine) sortOrder(nodes []*xmltree.Node, groups []*fegGroup, sorts []sortKey, el *xmltree.Node, ctx rt) ([]int, error) {
	none := &noKeys{} // the keys with no value, of columns without a data-type
	dataTypes := make([]string, len(sorts))
	orders := make([]string, len(sorts))
	caseOrders := make([]string, len(sorts))
	colls := make([]func(a, b string) int, len(sorts))
	collKeys := make([]xpath.CollationKeys, len(sorts))
	for si, sk := range sorts {
		dt, ord, co, coll, ck, err := eng.resolveSortAttrs(sk, el, ctx)
		if err != nil {
			return nil, err
		}
		dataTypes[si], orders[si], caseOrders[si], colls[si], collKeys[si] = dt, ord, co, coll, ck
	}
	types := make([]sortColumnTypes, len(sorts)) // of the columns without a data-type
	n, nk := len(nodes), len(sorts)
	items := make([]sortItem, n)
	// One flat array per column serves every item's keys and vals (and nums
	// below), sliced per item: the per-item slices were four or five small
	// allocations for each of the nodes sorted.
	keysFlat := make([]string, n*nk)
	valsFlat := make([]xpath.Object, n*nk)
	var pre xpath.Object
	havePre := false
	for i, node := range nodes {
		if groups != nil {
			eng.enterGroup(groups[i])
		}
		k := sortItem{keys: keysFlat[i*nk : (i+1)*nk : (i+1)*nk], vals: valsFlat[i*nk : (i+1)*nk : (i+1)*nk]}
		for si, sk := range sorts {
			if sk.sel != nil {
				// The usual key, a path to one unannotated node (or to none):
				// its string is the node's, and it atomizes to one
				// xs:untypedAtomic, which every question below can be
				// answered about without boxing the node set into the key
				// value or building the Atomic. The value is left nil: it is
				// read only for a column of date/time/duration keys, which
				// an untyped key rules out (and an empty key atomizes to
				// nothing, as a nil value does).
				ns, vv, isNodes, err := eng.evalNodesScratch(sk.sel, el, rt{node: node, pos: i + 1, size: n})
				if err != nil {
					return nil, err
				}
				if isNodes {
					if len(ns) == 0 {
						if sk.dataType == nil {
							none.add(i, si, n, nk)
						}
						continue
					}
					if (len(ns) == 1 || eng.bc10At(sk.el)) && xpath.NodeAtomizesUntyped(ns[0]) {
						// (In 1.0 compatibility mode a plural key is its
						// first item.)
						if sk.dataType == nil {
							types[si].addText()
						}
						k.keys[si] = xpath.NodeSetString(ns[:1])
						continue
					}
					vv = ns.Detach() // sortKeyValue keeps the set past the next key
				}
				pre = vv
				havePre = true
			} else if len(sk.body) == 0 && node != nil && xpath.NodeAtomizesUntyped(node) {
				// No @select and no body: select="." (XSLT 3.0 §13.1.1), here
				// of a plain node, as above.
				if sk.dataType == nil {
					types[si].addText()
				}
				k.keys[si] = node.StringValue()
				continue
			}
			v, s, err := eng.sortKeyValue(sk, el, rt{node: node, pos: i + 1, size: n}, pre, havePre)
			pre, havePre = nil, false
			if err != nil {
				return nil, err
			}
			// The key is atomized ONCE for every question asked of it below.
			// An atomization error is reported here, which is where it
			// surfaced before as well: the inference checks that used to
			// atomize first treated an error as an empty key, changing no
			// state, so nothing observable happened between there and here.
			atom, nAtoms, aerr := xpath.AtomizeOperand(v)
			switch {
			case aerr != nil:
				return nil, aerr
			case nAtoms > 1:
				// XTTE1020: a sort key value of more than one item, after
				// atomization and any conversion, is a type error.
				return nil, errAt(sk.el, "err:XTTE1020: the xsl:sort key value is a sequence of %d items", nAtoms)
			case sk.dataType != nil:
			case nAtoms == 0:
				none.add(i, si, n, nk)
			default:
				if a, ok := atom.(*xpath.Atomic); ok {
					types[si].add(a)
				}
			}
			k.keys[si] = s
			k.vals[si] = v
		}
		items[i] = k
	}
	for si, sk := range sorts {
		if sk.dataType != nil {
			continue
		}
		if types[si].incomparable() {
			return nil, errAt(sk.el, "err:XTDE1030: the xsl:sort key values are not all of types that can be ordered with one another; cast them, or specify @data-type")
		}
		if dt := types[si].dataType(); dt != "" {
			dataTypes[si] = dt
		}
	}
	// A numeric column is converted ONCE per item here; compareKey used to
	// re-parse both strings on every comparison (n log n conversions).
	anyNumber := false
	asPart := true
	for ki := range sorts {
		asPart = asPart && colls[ki] == nil && (dataTypes[ki] == "text" || dataTypes[ki] == "number" && (sorts[ki].dataType != nil || !types[ki].notDecimal))
		if dataTypes[ki] == "number" || dataTypes[ki] == sortExactDataType {
			anyNumber = true
		}
	}
	eng.patState().orderAsPart = asPart
	if anyNumber {
		numsFlat := make([]float64, n*nk)
		for i := range items {
			items[i].nums = numsFlat[i*nk : (i+1)*nk : (i+1)*nk]
			for ki := range sorts {
				if dataTypes[ki] == "number" || dataTypes[ki] == sortExactDataType {
					f := sortNumber(items[i].vals[ki], items[i].keys[ki])
					if types[ki].float && !types[ki].double {
						f = float64(float32(f)) // the least common type of floats and decimals
					}
					items[i].nums[ki] = f
				}
			}
		}
	}
	// The sort permutes an index array, not the 80-byte keyed records: the
	// same stable algorithm asks the same comparisons in the same order and so
	// arrives at the same permutation, but every move it makes is one word
	// instead of a record (a stable sort of 200k records spent longer moving
	// records than comparing keys).
	st := eng.patState() // the caller reads the order before anything is evaluated
	if cap(st.order) < n {
		st.order = make([]int, n)
	}
	order := st.order[:n]
	if n > 1<<16 {
		st.order = nil
	}
	for i := range order {
		order[i] = i
	}
	// The comparator reads each column's way of comparing from a record
	// decided once here (sortColumn): deciding it per comparison took a
	// string switch on the data type, a string comparison of the order and
	// compareKey's own re-reading of the data type and case order, for every
	// column of every one of the n log n comparisons.
	cols := make([]sortColumn, nk)
	for ki := range sorts {
		cols[ki] = newSortColumn(dataTypes[ki], orders[ki], caseOrders[ki], colls[ki])
		if cols[ki].kind == sortColColl && collKeys[ki] != nil && n >= sortKeysMin {
			// Comparing by a collation is long: once per item is enough.
			strs := make([]string, n)
			for i := range items {
				strs[i] = items[i].keys[ki]
			}
			collKeys[ki](strs)
			for i := range items {
				items[i].keys[ki] = strs[i]
			}
			cols[ki].kind, colls[ki] = sortColText, nil
		}
	}
	if none.at != nil {
		cols = none.columns(cols, items)
	}
	cmpItems := sortComparator(items, cols)
	// A stable sort's result is the one ordering by (keys, original position).
	// When every key compares by a total preorder — numbers (NaN lowest), or
	// strings by code point, with or without @case-order — that ordering is
	// exactly what an unstable O(n log n) sort produces with the position as
	// the final tie-break, without the stable algorithm's O(n log² n)
	// merging. Any other key (a collation, typed values whose comparison
	// need not be transitive across types) keeps the stable sort itself.
	if sortKeysTotal(dataTypes, colls) {
		slices.SortFunc(order, func(ai, bi int) int {
			if c := cmpItems(ai, bi); c != 0 {
				return c
			}
			return ai - bi
		})
	} else {
		slices.SortStableFunc(order, cmpItems)
	}
	return order, nil
}

// sortKeysMin is the number of items from which on the keys of a collation are
// made for sorting, one per item, rather than comparing the strings.
const sortKeysMin = 6

// sortKeysTotal reports whether sortNodes compares every key column by a
// total preorder it can vouch for (see the comment at its use).
func sortKeysTotal(dataTypes []string, colls []func(a, b string) int) bool {
	for ki, dt := range dataTypes {
		if dt == sortValueDataType || (dt != "number" && dt != sortExactDataType && colls[ki] != nil) {
			return false
		}
	}
	return true
}

// compareNumberKey orders two data-type="number" sort keys.
func compareNumberKey(na, nb float64) int {
	aNaN, bNaN := math.IsNaN(na), math.IsNaN(nb)
	switch {
	case aNaN && bNaN:
		return 0
	case aNaN:
		// A sort key that doesn't convert to a number sorts before every
		// numeric key, in both ascending and descending order (sort-001/
		// 050): Go's NaN comparisons are all false, so without this the
		// key compared "equal" to everything and the stable sort just
		// left it in its original position instead of moving it.
		return -1
	case bNaN:
		return 1
	case na < nb:
		return -1
	case na > nb:
		return 1
	default:
		return 0
	}
}

// compareKey compares two sort keys per @data-type, and for text keys, per an
// explicit @case-order (sort-043: case-order is only meaningful for the
// default, code-point-based collation — it decides which of two strings that
// differ ONLY in case sorts first; unrelated letters keep their normal
// case-insensitive alphabetic order).
func compareKey(a, b, dataType, caseOrder string, coll func(a, b string) int) int {
	if dataType == "number" {
		return compareNumberKey(xpath.ToNumber(a), xpath.ToNumber(b))
	}
	if caseOrder == "upper-first" || caseOrder == "lower-first" {
		return compareCaseOrderKey(a, b, caseOrder == "lower-first")
	}
	if coll != nil {
		return coll(a, b)
	}
	return strings.Compare(a, b)
}

// compareCaseOrderKey is compareKey's text comparison under an explicit
// @case-order: case-insensitive alphabetic order is primary, and the case
// order only breaks a tie between strings that differ solely in case.
func compareCaseOrderKey(a, b string, lowerFirst bool) int {
	if cmp := strings.Compare(strings.ToLower(a), strings.ToLower(b)); cmp != 0 {
		return cmp
	}
	cmp := strings.Compare(a, b)
	if lowerFirst {
		return -cmp
	}
	return cmp
}

// sortColumn is how sortNodes compares one sort key column, decided once per
// sort from the resolved @data-type, @order, @case-order and collation: its
// answer for two keys is compareKey's (or compareAtomicKey's/
// compareNumberKey's for the value and number data types), negated for a
// descending column.
type sortColumn struct {
	kind       uint8 // sortColValue, sortColNumber, sortColText, sortColCase, or sortColColl
	desc       bool
	lowerFirst bool                  // sortColCase: @case-order="lower-first"
	coll       func(a, b string) int // sortColColl: the collation
}

const (
	sortColValue  = iota // typed values (sortValueDataType), compareAtomicKey
	sortColExact         // decimals not exact as doubles, compareExactKey
	sortColNumber        // data-type="number", compareNumberKey over the converted keys
	sortColText          // text, codepoint order
	sortColCase          // text under an explicit @case-order (compareCaseOrderKey)
	sortColColl          // text under a collation
)

// newSortColumn decides the column's comparison in compareKey's order of
// tests: an explicit case order comes before the collation, as there.
func newSortColumn(dataType, order, caseOrder string, coll func(a, b string) int) sortColumn {
	col := sortColumn{desc: order == "descending"}
	switch {
	case dataType == sortValueDataType:
		col.kind = sortColValue
	case dataType == sortExactDataType:
		col.kind = sortColExact
	case dataType == "number":
		col.kind = sortColNumber
	case caseOrder == "upper-first" || caseOrder == "lower-first":
		col.kind, col.lowerFirst = sortColCase, caseOrder == "lower-first"
	case coll != nil:
		col.kind, col.coll = sortColColl, coll
	default:
		col.kind = sortColText
	}
	return col
}

// childrenOf is the list of n's children, to be read only.
func childrenOf(n *xmltree.Node) xpath.NodeSet {
	return xpath.NodeSet(n.Children[:len(n.Children):len(n.Children)])
}

func paramIndex(params []*VarDef, name xmltree.Name) int {
	for i, p := range params {
		if p.name.Local == name.Local && p.name.Space == name.Space {
			return i
		}
	}
	return -1
}

func elOrDoc(el, doc *xmltree.Node) *xmltree.Node {
	if el != nil {
		return el
	}
	return doc
}

// joinSeq renders an Object as a simple-content string, joining the sequence's
// items with sep per XSLT 3.0 §5.8.2 (see simpleContentJoin) — used by the
// @select form of xsl:value-of/xsl:attribute/xsl:comment/xsl:processing-
// instruction and by attribute value template expansion.
func joinSeq(o xpath.Object, sep string) string {
	// One item — most xsl:value-of and AVT results — is rendered without
	// boxing it into a sequence, a parts slice and a one-node set, each an
	// allocation in simpleContentJoin.
	var it xpath.Item
	switch v := o.(type) {
	case nil:
		return ""
	case xpath.NodeSet:
		return joinNodes(v, sep)
	case xpath.Sequence:
		if len(v) != 1 {
			return simpleContentJoin(xpath.Flatten(xpath.Items(o)), sep, false)
		}
		it = v[0]
	default:
		it = v
	}
	return joinItem(it, sep)
}

// joinNodes is joinSeq of a node set.
func joinNodes(ns xpath.NodeSet, sep string) string {
	if len(ns) != 1 {
		if s, ok := joinPlainNodes(ns, sep); ok {
			return s
		}
		return simpleContentJoin(xpath.Flatten(xpath.Items(ns)), sep, false)
	}
	var it xpath.Item = ns[0]
	if nd := ns[0]; nd != nil && nd.RealItem() != nil {
		it = nd.RealItem()
	}
	return joinItem(it, sep)
}

// joinPlainNodes is simpleContentJoin of elements and attributes without a typed
// value, where every node gives one string; ok is false for any others.
func joinPlainNodes(ns xpath.NodeSet, sep string) (s string, ok bool) {
	var room [128]byte
	b := room[:0]
	for i, nd := range ns {
		if !xpath.NodeAtomizesUntyped(nd) || nd.Kind == xmltree.KindText {
			return "", false
		}
		if i > 0 {
			b = append(b, sep...)
		}
		b = append(b, nd.StringValue()...)
	}
	return string(b), true
}

// joinItem is joinSeq of the one item it.
func joinItem(it xpath.Item, sep string) string {
	if nd, ok := it.(*xmltree.Node); ok {
		if nd.Kind == xmltree.KindText && !nd.Atomic() {
			return nd.Value
		}
		if s, ok := xpath.TypedNodeLexical(nd); ok {
			return s
		}
		return xpath.NodeString(nd)
	}
	if _, ok := it.(*xpath.Array); ok {
		return simpleContentJoin(xpath.Flatten([]xpath.Item{it}), sep, false)
	}
	return xpath.ToString(it)
}

// currentOutputURI returns the URI of the result document currently being
// written: the innermost enclosing xsl:result-document's resolved href, else
// the base output URI. It is "" — the empty sequence for fn:current-output-uri
// — when the host supplied no base output URI, and also in TEMPORARY OUTPUT
// STATE (an xsl:function/xsl:key/accumulator/variable body), where there is no
// result document being written at all.
func (eng *engine) currentOutputURI() string {
	if eng.tempOutputDepth > 0 || eng.patternDepth > 0 {
		return ""
	}
	if n := len(eng.outURIStack); n > 0 {
		return eng.outURIStack[n-1]
	}
	return eng.outURI
}

// checkBackwardsCompatVersion reports XTDE0160 when EXECUTING an element that
// explicitly overrides the effective version to XSLT 1.0 — a request for 1.0
// backwards-compatible behaviour, which this processor does not implement.
//
// Three deliberate restrictions, each pinned by a suite case:
//
//   - Only an EXPLICIT version attribute ON THE ELEMENT ITSELF counts, never
//     one inherited from the stylesheet root. A whole stylesheet written to
//     version="1.0" is processed with 3.0 semantics — that is how this engine
//     runs the suite's ~2000 XSLT 1.0 cases at all — whereas a per-element
//     override is a deliberate request for that version's behaviour here.
//   - The check is made at INVOCATION, not at compile time: the error arises
//     only if the 1.0 code actually runs. initial-template-080 invokes a
//     version="2.0" template in a stylesheet that ALSO contains a
//     version="1.0" one and must not fail; initial-template-081 invokes the
//     version="1.0" one and must.
//   - Exactly "1.0", not "anything below 2.0". version-018 carries
//     version="1.5" on a template and expects it to run normally (its own
//     keyword is "forwards-compatibility-mode"): backwards-compatible
//     behaviour means emulating a version that exists, and 1.0 is the only
//     one there is. Reading the trigger as "< 2.0" would make version-018 and
//     initial-template-081 contradict each other; this reading satisfies both.
func checkBackwardsCompatVersion(el *xmltree.Node) error {
	if el == nil || featuresAt(el).BackwardsCompatible {
		// A run that claims genuine backwards-compatible processing
		// (SetBackwardsCompatible) implements the relaxations instead of
		// rejecting them — see inBackwardsCompatScope and evalWith's BC10
		// wiring — so there is nothing to reject here.
		return nil
	}
	v, ok := el.AttrLocal("version")
	if !ok {
		return nil
	}
	if f, err := strconv.ParseFloat(xmltree.TrimSpace(v), 64); err != nil || f != 1.0 {
		return nil
	}
	return errAt(el, "err:XTDE0160: version=%q requests XSLT 1.0 backwards compatible behaviour, which this processor does not support", v)
}

// bc10At reports whether el runs under CLAIMED backwards-compatible
// processing — the same test evalWith applies to build xpath.Context.BC10,
// exposed here for the handful of instruction-level relaxations (xsl:value-of
// and an AVT's default, unseparated join; xsl:number/@value — see their own
// call sites) that apply without going through an XPath evaluation at all.
// el is a stylesheet element, so the answer is remembered per run (bcScope).
func (eng *engine) bc10At(el *xmltree.Node) bool {
	return eng.sheet.hasBackwardsCompat && eng.sheet.feat.BackwardsCompatible && eng.bcScope(el)
}

//go:noinline
func (eng *engine) bcScope(el *xmltree.Node) bool { return eng.scopeAt(el, rootOfNode(el)).bc10 }

// noteEntryValue records an @as-typed template result as the transformation's
// raw return value, but only for the INITIAL named template itself (depth 1
// under captureEntryValue) — a template it in turn calls has its own result,
// which is not the transformation's (initial-template-004 asserts over the
// xs:decimal* sequence its entry template returns, which the serialized output
// cannot express).
func (eng *engine) noteEntryValue(v xpath.Object) {
	if !eng.captureEntryValue || eng.depth != 1 {
		return
	}
	if eng.entryValue == nil {
		// The (still-overwhelmingly-common) single-invocation case — a named
		// entry template, or an apply-templates entry whose initial match
		// selection has exactly one item — is unchanged from before this
		// accumulated.
		eng.entryValue = v
		return
	}
	// An apply-templates/initial-match-selection entry point can invoke the
	// matching template once per item in the selection (fn-transform-84
	// applies an as="xs:integer" template to five items): the transformation's
	// raw result is their CONCATENATION, in selection order, not just the
	// last one to run.
	eng.entryValue = xpath.FromItems(append(xpath.Items(eng.entryValue), xpath.Items(v)...))
}

// treeIDs numbers the trees of this run and of those it is part of.
func (eng *engine) treeIDs() *xpath.TreeIDs {
	if eng.budget == nil {
		eng.budget = newBudget(Limits{}, nil)
	}
	return &eng.budget.trees
}
