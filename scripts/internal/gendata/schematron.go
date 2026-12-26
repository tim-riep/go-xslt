package gendata

import (
	"fmt"
	"math/rand"
	"strings"
)

// The namespaces of a trade document: long URIs that differ in a few letters
// near the end, as the schemas of such documents have them.
const tradeNS = ` xmlns:rsm="urn:example:organisation:trade:data:standard:CrossBorderInvoiceMessage:release:100"` +
	` xmlns:ram="urn:example:organisation:trade:data:standard:ReusableBusinessInformationEntity:100"` +
	` xmlns:udt="urn:example:organisation:trade:data:standard:UnqualifiedDataTypeEntity:release:100"` +
	` xmlns:qdt="urn:example:organisation:trade:data:standard:QualifiedDataTypeEntity:release:100"`

// taxCategories are the codes the rules of a trade document come for: one rule
// each for the totals, the lines, the allowances and the charges.
var taxCategories = []string{"S", "Z", "E", "AE", "IC", "G", "O", "IG", "IP", "B"}

// Trade returns an invoice of n lines in a vocabulary of deep, long names.
func Trade(n int) string {
	r := rand.New(rand.NewSource(1))
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\"?>\n<rsm:Message" + tradeNS + ">\n" +
		" <rsm:Context><ram:Guideline><ram:ID>urn:example:guideline:1</ram:ID></ram:Guideline></rsm:Context>\n" +
		" <rsm:Document><ram:ID>R-1</ram:ID><ram:TypeCode>380</ram:TypeCode><ram:IssueDate><udt:Date format=\"102\">20260115</udt:Date></ram:IssueDate>" +
		"<ram:Note><ram:Content>Thank you</ram:Content></ram:Note></rsm:Document>\n <rsm:Transaction>\n")
	for i := 1; i <= n; i++ {
		q, p := 1+r.Intn(9), 1+r.Intn(500)
		fmt.Fprintf(&b, "  <ram:IncludedLine><ram:LineDocument><ram:LineID>%d</ram:LineID></ram:LineDocument><ram:Product><ram:SellerID>A%d</ram:SellerID><ram:Name>Article %d</ram:Name></ram:Product>\n"+
			"   <ram:LineAgreement><ram:NetPrice><ram:Amount>%d.00</ram:Amount></ram:NetPrice></ram:LineAgreement><ram:LineDelivery><ram:Quantity unitCode=\"C62\">%d</ram:Quantity></ram:LineDelivery>\n"+
			"   <ram:LineSettlement><ram:Tax><ram:TypeCode>VAT</ram:TypeCode><ram:CategoryCode>S</ram:CategoryCode><ram:Rate>19</ram:Rate></ram:Tax><ram:Total><ram:LineAmount>%d.00</ram:LineAmount></ram:Total></ram:LineSettlement></ram:IncludedLine>\n",
			i, r.Intn(100000), i, p, q, p*q)
	}
	party := func(name, role string) {
		fmt.Fprintf(&b, "   <ram:%s><ram:ID>%s</ram:ID><ram:Name>%s Ltd</ram:Name><ram:Contact><ram:PersonName>N N</ram:PersonName><ram:Phone><ram:Number>0123 456</ram:Number></ram:Phone></ram:Contact>"+
			"<ram:Address><ram:Postcode>12345</ram:Postcode><ram:Line>Street 1</ram:Line><ram:City>Town</ram:City><ram:Country>DE</ram:Country></ram:Address>"+
			"<ram:TaxRegistration><ram:ID schemeID=\"FC\">12/345</ram:ID></ram:TaxRegistration><ram:TaxRegistration><ram:ID schemeID=\"VA\">DE123456789</ram:ID></ram:TaxRegistration></ram:%s>\n", name, role, role, name)
	}
	b.WriteString("  <ram:Agreement>\n")
	party("SellerParty", "Seller")
	party("BuyerParty", "Buyer")
	b.WriteString("  </ram:Agreement>\n  <ram:Delivery><ram:Event><ram:Date><udt:Date format=\"102\">20260114</udt:Date></ram:Date></ram:Event></ram:Delivery>\n  <ram:Settlement><ram:Reference>R-1</ram:Reference><ram:Currency>EUR</ram:Currency>\n" +
		"   <ram:Means><ram:TypeCode>58</ram:TypeCode><ram:Account><ram:IBAN>DE0012</ram:IBAN></ram:Account></ram:Means>\n")
	for _, c := range []string{"S", "Z", "AE"} {
		fmt.Fprintf(&b, "   <ram:Tax><ram:Amount>19.00</ram:Amount><ram:TypeCode>VAT</ram:TypeCode><ram:Basis>100.00</ram:Basis><ram:CategoryCode>%s</ram:CategoryCode><ram:Rate>19</ram:Rate></ram:Tax>\n", c)
	}
	b.WriteString("   <ram:Allowance><ram:Charge><udt:Indicator>false</udt:Indicator></ram:Charge><ram:Amount>1.00</ram:Amount><ram:Reason>Bonus</ram:Reason><ram:Tax><ram:TypeCode>VAT</ram:TypeCode><ram:CategoryCode>S</ram:CategoryCode><ram:Rate>19</ram:Rate></ram:Tax></ram:Allowance>\n" +
		"   <ram:Summation><ram:LineTotal>300.00</ram:LineTotal><ram:TaxBasisTotal>299.00</ram:TaxBasisTotal><ram:TaxTotal currencyID=\"EUR\">57.00</ram:TaxTotal><ram:GrandTotal>356.00</ram:GrandTotal><ram:Due>356.00</ram:Due></ram:Summation>\n" +
		"  </ram:Settlement>\n </rsm:Transaction>\n</rsm:Message>\n")
	return b.String()
}

// TradeRules returns the compiled Schematron of Trade: one mode with a hundred
// rules, most of them for a few names and told apart by the value of a child
// element or by the path, and tests of a hundred characters and more that begin
// at the root and join paths by "and" and "or".
func TradeRules() string {
	var b strings.Builder
	b.WriteString(`<xsl:stylesheet version="2.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:svrl="http://purl.oclc.org/dsdl/svrl"` + tradeNS + `>
  <xsl:output method="xml" indent="yes"/>
  <xsl:template match="*" mode="path"><xsl:apply-templates select="parent::*" mode="path"/><xsl:text>/</xsl:text><xsl:value-of select="name()"/><xsl:text>[</xsl:text><xsl:value-of select="1 + count(preceding-sibling::*[name() = name(current())])"/><xsl:text>]</xsl:text></xsl:template>
  <xsl:template match="/"><svrl:schematron-output title="trade"><xsl:apply-templates select="/" mode="m"/></svrl:schematron-output></xsl:template>
  <xsl:template match="text()" priority="-1" mode="m"/>
  <xsl:template match="@*|node()" priority="-2" mode="m"><xsl:apply-templates select="*" mode="m"/></xsl:template>
`)
	n, priority := 0, 1200
	rule := func(match string, tests ...string) {
		priority--
		fmt.Fprintf(&b, "  <xsl:template match=\"%s\" priority=\"%d\" mode=\"m\">\n    <svrl:fired-rule context=\"%s\"/>\n", match, priority, match)
		for _, test := range tests {
			n++
			fmt.Fprintf(&b, `    <xsl:choose><xsl:when test="%s"/><xsl:otherwise><svrl:failed-assert test="%s"><xsl:attribute name="id">TR-%d</xsl:attribute><xsl:attribute name="location"><xsl:apply-templates select="." mode="path"/></xsl:attribute><svrl:text>[TR-%d] is not met.</svrl:text></svrl:failed-assert></xsl:otherwise></xsl:choose>
`, test, test, n, n)
		}
		b.WriteString("    <xsl:apply-templates select=\"*\" mode=\"m\"/>\n  </xsl:template>\n")
	}
	const (
		taxID  = `ram:TaxRegistration/ram:ID[@schemeID = 'VA']`
		seller = `//ram:SellerParty/` + taxID
		agent  = `//ram:SellerAgentParty/` + taxID
		buyer  = `//ram:BuyerParty/` + taxID
	)
	for _, c := range taxCategories {
		is := `[ram:CategoryCode = '` + c + `']`
		rule(`//ram:Settlement/ram:Tax`+is,
			`(//ram:Settlement/ram:Tax/ram:Amount) and ram:Rate != ''`,
			`not((`+seller+` or `+agent+`) and not(`+buyer+` or //ram:BuyerParty/ram:Legal/ram:ID))`,
			`count(//ram:Settlement/ram:Tax`+is+`) = 1`)
		rule(`//ram:LineSettlement/ram:Tax`+is,
			`(`+seller+` or `+agent+`) and ram:Rate &gt;= 0`,
			`exists(//ram:Settlement/ram:Tax[ram:TypeCode = 'VAT']`+is+`) or not(ram:TypeCode = 'VAT')`)
		for _, ind := range []string{"false", "true"} {
			rule(`//ram:Allowance[ram:Charge/udt:Indicator = '`+ind+`']/ram:Tax`+is,
				`(`+seller+` or `+agent+`) and not(ram:Rate = 0)`)
		}
	}
	rule(`/rsm:Message`,
		`normalize-space(rsm:Context/ram:Guideline/ram:ID) != ''`,
		`not(//ram:IncludedLine/ram:LineSettlement/ram:Tax[ram:CategoryCode = 'O']) or not(//ram:Settlement/ram:Tax[ram:CategoryCode != 'O'])`,
		`not(//ram:Tax/ram:CategoryCode[. = 'IC']) or (//ram:Delivery/ram:Address/ram:Country and //ram:Delivery/ram:Event/ram:Date)`,
		`exists(//ram:IncludedLine) and not(//ram:Settlement/ram:Payee[ram:Name = //ram:SellerParty/ram:Name])`)
	rule(`//ram:Summation`,
		`ram:LineTotal and ram:TaxBasisTotal and ram:GrandTotal and ram:Due`,
		`xs:decimal(ram:GrandTotal) = xs:decimal(ram:TaxBasisTotal) + sum(ram:TaxTotal[@currencyID = //ram:Settlement/ram:Currency]/xs:decimal(.))`,
		`ram:Due = 0 or (//ram:Settlement/ram:Means/ram:TypeCode = '58' and //ram:Settlement/ram:Means/ram:Account/ram:IBAN)`)
	rule(`//ram:IncludedLine`,
		`ram:LineDocument/ram:LineID != '' and ram:Product/ram:Name != ''`,
		`ram:LineDelivery/ram:Quantity/@unitCode and ram:LineAgreement/ram:NetPrice/ram:Amount &gt;= 0`,
		`round(ram:LineAgreement/ram:NetPrice/ram:Amount * ram:LineDelivery/ram:Quantity * 100) div 100 = ram:LineSettlement/ram:Total/ram:LineAmount`)
	for _, p := range []string{"SellerParty", "BuyerParty", "SellerAgentParty", "ShipToParty", "Payee"} {
		rule(`//ram:Agreement/ram:`+p+`/ram:Address`, `ram:Country != '' and ram:City and not(ram:Postcode = '')`)
		rule(`//ram:Agreement/ram:`+p, `ram:Name != '' and (ram:Address or ram:Contact/ram:Phone/ram:Number)`)
		for _, s := range []string{"VA", "FC"} {
			rule(`//ram:`+p+`/ram:TaxRegistration/ram:ID[@schemeID = '`+s+`']`, `string-length(normalize-space(.)) &gt; 3 and not(contains(., '  '))`)
		}
	}
	for i := 0; i < 40; i++ { // for elements such a document can have, and has not
		rule(fmt.Sprintf("//ram:Settlement/ram:Optional%d/ram:Date", i), `. != ''`)
	}
	b.WriteString("</xsl:stylesheet>\n")
	return b.String()
}
