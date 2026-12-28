package xsd

import "github.com/tim-riep/go-xslt/internal/xmltree"

// The names of the rules a schema can break, as the code of an error gives
// them: the constraint of XML Schema Part 1 or 2 with the number of the clause
// (src-element.3), by its number in the version in force, since the two
// versions number some of them differently. What the schema for schema documents
// refuses is no constraint with a name of its own (it would be a cvc-… rule of
// the schema document's validation); it has the customary names that begin with
// s4s-.

const (
	attNotAllowed  = "s4s-att-not-allowed"
	attMustAppear  = "s4s-att-must-appear"
	attInvalid     = "s4s-att-invalid-value"
	eltCharacter   = "s4s-elt-character"
	cosApplicable  = "cos-applicable-facets"
	facetsRestrict = "st-restrict-facets"
	rootRule       = "schema_reference.4" // the customary name: no schema document at all
)

// rule picks the name for the version: the constraint's number in 1.0 or 1.1.
func (v Version) rule(v10, v11 string) string {
	if v == Version10 {
		return v10
	}
	return v11
}

// resolvedDocRule: what a directive refers to is not a schema document.
func resolvedDocRule(directive string) string {
	switch directive {
	case "redefine", "import":
		return "src-" + directive + ".2"
	}
	return "src-" + directive + ".1"
}

// namespaceRule: the document a directive refers to has the wrong target
// namespace.
func namespaceRule(directive *xmltree.Node) string {
	switch directive.Local() {
	case "redefine":
		return "src-redefine.3.1"
	case "import":
		if _, ok := directive.AttrLocal("namespace"); ok {
			return "src-import.3.1"
		}
		return "src-import.3.2"
	}
	return "src-" + directive.Local() + ".2.1"
}

// selfReferenceRule: a redefined group refers to itself twice.
func selfReferenceRule(kind string) string {
	if kind == "group" {
		return "src-redefine.6.1.1"
	}
	return "src-redefine.7.1"
}

// redefineTargetRule: there is no component to redefine.
func redefineTargetRule(kind string) string {
	switch kind {
	case "group":
		return "src-redefine.6.2.1"
	case "attributeGroup":
		return "src-redefine.7.2.1"
	}
	return "src-expredef"
}

// identityPathRule: a selector or a field is no path of the grammar for them.
func identityPathRule(isField bool) string {
	if isField {
		return "c-fields-xpaths"
	}
	return "c-selector-xpath"
}

// valueConstraintRule: the default or fixed value is not one of the type. An
// attribute use has a constraint of its own since 1.1.
func valueConstraintRule(node *xmltree.Node, v Version) string {
	switch {
	case node.Local() == "element":
		return "e-props-correct.2"
	case v == Version11 && !isTopLevelParent(node.Parent):
		return "au-props-correct.2"
	}
	return "a-props-correct.2"
}

// idValueRule: a declaration of type xs:ID has a value constraint (1.0).
func idValueRule(node *xmltree.Node) string {
	if node.Local() == "element" {
		return "e-props-correct.5"
	}
	return "a-props-correct.3"
}

// finalRule: the base of a complex type forbids the derivation.
func finalRule(derivation string) string {
	if derivation == "restriction" {
		return "derivation-ok-restriction.1"
	}
	return "cos-ct-extends.1.1"
}

// simpleFinalRule: a simple type forbids the derivation from it.
func simpleFinalRule(method string, v Version) string {
	switch method {
	case "extension":
		return "cos-ct-extends.2.2"
	case "list":
		return v.rule("cos-st-restricts.2.3.1.1", "cos-st-restricts.2.2.1.1")
	case "union":
		return v.rule("cos-st-restricts.3.3.1.1", "cos-st-restricts.3.2.1.1")
	}
	return "st-props-correct.3"
}

// contentRule: the content of a complex type is no restriction of its base's.
func contentRule(ct *ComplexType, v Version) string {
	if ct.kind == contentEmpty {
		return v.rule("derivation-ok-restriction.5.3.2", "derivation-ok-restriction.2.3.2")
	}
	return v.rule("derivation-ok-restriction.5.4.2", "derivation-ok-restriction.2.4.2")
}

// complexBaseRule: xs:complexContent derives from a simple type.
func complexBaseRule(derivation string, v Version) string {
	switch {
	case v == Version10:
		return "src-ct.1"
	case derivation == "restriction":
		return "derivation-ok-restriction.1"
	}
	return "cos-ct-extends.2.1"
}

// simpleBaseRule: xs:simpleContent derives from a complex type without.
func simpleBaseRule(derivation string, v Version) string {
	switch {
	case v == Version10:
		return "src-ct.2.1"
	case derivation == "restriction":
		return "derivation-ok-restriction.2.2.2"
	}
	return "cos-ct-extends.1.4.1"
}

// urBaseRule: xs:simpleType or xs:simpleContent restricts a type at the root of
// the hierarchy.
func urBaseRule(parent string, v Version) string {
	if parent == "simpleContent" {
		return v.rule("src-ct.2.1", "derivation-ok-restriction.2.2.2")
	}
	return "cos-st-restricts.1.1"
}

// localNamespaceRule: @targetNamespace of a local declaration is another one
// where it may not be; clause is .1 or .2 of the rule for elements or attributes.
func localNamespaceRule(node *xmltree.Node, clause string) string {
	if node.Local() == "element" {
		return "src-element.4.3" + clause
	}
	return "src-attribute.6.3" + clause
}

// localNameRule: a local declaration without a name has broken missing, one
// with an impossible name the schema for schema documents.
func localNameRule(node *xmltree.Node, missing string) string {
	if _, ok := node.AttrLocal("name"); ok {
		return attInvalid
	}
	return missing
}

// inlineTypeRule: a restriction or list has its type by name and inline.
func inlineTypeRule(el string) string {
	if el == "list" {
		return "src-simple-type.3"
	}
	return "src-simple-type.2"
}

// refContentRule: a reference has content.
func refContentRule(el string) string {
	switch el {
	case "element":
		return "src-element.2.2"
	case "attribute":
		return "src-attribute.3.2"
	}
	return errElementContent
}

// openContentRule: open content without a wildcard.
func openContentRule(el string) string {
	if el == "openContent" {
		return "src-ct.3"
	}
	return errElementContent
}

// boundOrderRule: the lower bound is above the upper one. Each pair of facets
// has a rule of its own.
func boundOrderRule(loExcl, hiExcl bool) string {
	switch {
	case loExcl && hiExcl:
		return "minExclusive-less-than-equal-to-maxExclusive"
	case loExcl:
		return "minExclusive-less-than-maxInclusive"
	case hiExcl:
		return "minInclusive-less-than-maxExclusive"
	}
	return "minInclusive-less-than-equal-to-maxInclusive"
}

// boundRestrictionRule: a bound (min or max) is no restriction of the base's.
func boundRestrictionRule(side string, exclusive bool) string {
	if exclusive {
		return side + "Exclusive-valid-restriction"
	}
	return side + "Inclusive-valid-restriction"
}
