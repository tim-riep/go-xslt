package xsd

import (
	"strings"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// The content of the elements of a schema document, as the XML representation
// summaries of Structures and Datatypes give it, without the annotation that
// comes first in nearly all of them (checkSchemaElement tests it). "+" is
// written where the summary has one too, but what is missing is for other
// checks to say: these models find what stands in the wrong place or occurs too
// often. xs:schema, xs:redefine and xs:override have checks of their own.
var contentSummaries = map[string]string{
	"element":        "simpleType|complexType? alternative* unique|key|keyref*",
	"attribute":      "simpleType?",
	"alternative":    "simpleType|complexType?",
	"complexType":    "simpleContent|complexContent? openContent? group|all|choice|sequence? attribute|attributeGroup* anyAttribute? assert*",
	"simpleContent":  "restriction|extension?",
	"complexContent": "restriction|extension?",
	"attributeGroup": "attribute|attributeGroup* anyAttribute?",
	"group":          "all|choice|sequence?",
	"unique":         "selector? field*",
	"key":            "selector? field*",
	"keyref":         "selector? field*",
	"openContent":    "any?",
	"simpleType":     "restriction|list|union?",
	"list":           "simpleType?",

	"defaultOpenContent": "any?",

	"simpleType/restriction": "simpleType? " + facetNames + "*",
	"simpleContent/restriction": "simpleType? " + facetNames +
		"* attribute|attributeGroup* anyAttribute? assert*",
	"simpleContent/extension":    "attribute|attributeGroup* anyAttribute? assert*",
	"complexContent/restriction": complexDerivation,
	"complexContent/extension":   complexDerivation,
}

const (
	facetNames = "minExclusive|minInclusive|maxExclusive|maxInclusive|totalDigits|fractionDigits|" +
		"length|minLength|maxLength|enumeration|whiteSpace|pattern|assertion|explicitTimezone"
	complexDerivation = "openContent? group|all|choice|sequence? attribute|attributeGroup* anyAttribute? assert*"
)

// A contentPart is one step of a content model: any of the names, once or as
// often as one likes. No name is in two parts of one model.
type contentPart struct {
	names map[string]bool
	many  bool
}

// contentModels is contentSummaries taken apart (schemaTables).
var contentModels map[string][]contentPart

func makeContentModels() map[string][]contentPart {
	models := make(map[string][]contentPart, len(contentSummaries))
	for el, summary := range contentSummaries {
		var parts []contentPart
		for _, p := range strings.Fields(summary) {
			names, many := strings.CutSuffix(p, "*")
			parts = append(parts, contentPart{set(strings.Split(strings.TrimSuffix(names, "?"), "|")...), many})
		}
		models[el] = parts
	}
	return models
}

// checkContentOrder reports the first child of el that stands in the wrong
// place or is one too many.
func checkContentOrder(el *xmltree.Node) error {
	name := el.Local()
	if (name == "restriction" || name == "extension") && el.Parent != nil {
		name = el.Parent.Local() + "/" + name
	}
	parts := contentModels[name]
	if parts == nil {
		return nil
	}
	at, taken := 0, false
	for _, ch := range el.Children {
		if !isXSElement(ch) || ch.Local() == "annotation" {
			continue
		}
		for at < len(parts) && (!parts[at].names[ch.Local()] || taken && !parts[at].many) {
			at, taken = at+1, false
		}
		if at == len(parts) {
			return invalidAt(ch, errElementContent, "xs:%s stands in the wrong place in xs:%s, or occurs too often", ch.Local(), el.Local())
		}
		taken = true
	}
	return nil
}
