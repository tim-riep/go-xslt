package xslt

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// contentSummaries is the content of the XSLT elements whose children have an
// order or a number, as the element syntax summaries of XSLT 3.0 give it. A
// step names the XSLT elements it takes, separated by "|", and how often: "*",
// "+", "?" or exactly once. "body" is a sequence constructor. What holds an
// element's children is a sequence of such steps; elements whose content is a
// plain set of names are in xsltElemSpecs, and those with a sequence
// constructor alone are in none of the two.
var contentSummaries = map[string]string{
	"template":        "context-item? param* body",
	"function":        "param* body",
	"for-each":        "sort* body",
	"for-each-group":  "sort* body",
	"perform-sort":    "sort+ body",
	"iterate":         "param* on-completion? body",
	"try":             "body catch catch|fallback*",
	"choose":          "when+ otherwise?",
	"merge":           "merge-source+ merge-action fallback*",
	"merge-source":    "merge-key+",
	"analyze-string":  "matching-substring? non-matching-substring? fallback*",
	"accumulator":     "accumulator-rule+",
	"apply-templates": "sort|with-param*",
	"apply-imports":   "with-param*",
	"next-match":      "with-param|fallback*",
	"call-template":   "with-param*",
	"evaluate":        "with-param|fallback*",
	"use-package":     "accept|override*",
	"override":        "template|function|variable|param|attribute-set*",
}

// sequenceInstructions are the XSLT elements a sequence constructor may hold.
var sequenceInstructions = fieldSet("apply-templates apply-imports next-match for-each iterate " +
	"next-iteration break if choose try where-populated on-empty on-non-empty variable " +
	"call-template evaluate element attribute text value-of document processing-instruction " +
	"namespace comment copy copy-of sequence number perform-sort for-each-group merge fork " +
	"analyze-string source-document map map-entry message assert fallback result-document")

// contentStep is one step of a content summary.
type contentStep struct {
	set    elemSet // the elements it takes, as vSpec.id has them
	body   bool    // a sequence constructor
	text   string  // as written, for the message
	needed bool    // at least one
	many   bool    // more than one
}

// bodySteps is the content of an element that holds a sequence constructor.
var bodySteps = []contentStep{{body: true, many: true}}

// sequenceSet is the set of what a sequence constructor may hold: any element of
// another namespace, sequenceInstructions, and an element that XSLT does not
// have, which is reported as such elsewhere.
func sequenceSet() elemSet {
	set := elemSetOf(sequenceInstructions)
	set.add(notXSLT.id)
	set.add(unknownXSLT.id)
	return set
}

// parseContentSummary takes a summary of contentSummaries apart.
func parseContentSummary(s string) []contentStep {
	var steps []contentStep
	for _, w := range strings.Fields(s) {
		if w == "body" {
			steps = append(steps, contentStep{set: sequenceSet(), body: true, many: true})
			continue
		}
		st := contentStep{needed: true}
		switch w[len(w)-1] {
		case '*':
			st.needed, st.many = false, true
		case '+':
			st.many = true
		case '?':
			st.needed = false
		}
		w = strings.TrimRight(w, "*+?")
		st.text = "xsl:" + strings.ReplaceAll(w, "|", " or xsl:")
		st.set = elemSetOf(fieldSet(strings.ReplaceAll(w, "|", " ")))
		steps = append(steps, st)
	}
	return steps
}

// checkContentOrder compares the children of an XSLT element with its content
// summary (XTSE0010), whatever its version: forwards compatible processing
// (§3.10) excuses unknown attributes, declarations and instructions only.
func checkContentOrder(el *xmltree.Node, steps []contentStep, specs *specCache) error {
	i, n := 0, 0
	next := func(ch *xmltree.Node) error {
		if steps[i].needed && n == 0 {
			if ch != nil {
				return errAt(ch, "err:%s: <%s> stands in xsl:%s where %s is needed", misplacedCode(ch.Local()), tagName(ch), el.Local(), steps[i].text)
			}
			return errAt(el, "err:XTSE0010: xsl:%s needs %s", el.Local(), steps[i].text)
		}
		i, n = i+1, 0
		return nil
	}
	for _, ch := range el.Children {
		switch ch.Kind {
		case xmltree.KindText:
			if xmltree.TrimSpace(ch.Value) == "" {
				continue
			}
			for i < len(steps) && !steps[i].body {
				if steps[i].needed && n == 0 || i == len(steps)-1 {
					return errAt(el, "err:XTSE0010: text is not allowed here in xsl:%s", el.Local())
				}
				i, n = i+1, 0
			}
			if i == len(steps) {
				return errAt(el, "err:XTSE0010: text is not allowed here in xsl:%s", el.Local())
			}
		case xmltree.KindElement:
			id := specs.of(ch).id
			for i < len(steps) && (n > 0 && !steps[i].many || !steps[i].set.has(id)) {
				if err := next(ch); err != nil {
					return err
				}
			}
			if i == len(steps) {
				return errAt(ch, "err:%s: <%s> is not allowed here in xsl:%s", misplacedCode(ch.Local()), tagName(ch), el.Local())
			}
		default:
			continue
		}
		n++
	}
	for i < len(steps) {
		if err := next(nil); err != nil {
			return err
		}
	}
	return nil
}

// tagName is the name of an element as written, for a message.
func tagName(el *xmltree.Node) string {
	if p := el.Prefix(); p != "" {
		return p + ":" + el.Local()
	}
	return el.Local()
}

// checkForkContent: the branches of an xsl:fork are any number of xsl:sequence,
// or one xsl:for-each-group.
func checkForkContent(el *xmltree.Node) error {
	seqs, groups := 0, 0
	for _, ch := range elementChildren(el) {
		if ch.Space() == NS {
			switch ch.Local() {
			case "sequence":
				seqs++
			case "for-each-group":
				groups++
			}
		}
		if groups > 1 || groups == 1 && seqs > 0 {
			return errAt(ch, "err:XTSE0010: xsl:fork holds either xsl:sequence instructions or one xsl:for-each-group")
		}
	}
	return nil
}
