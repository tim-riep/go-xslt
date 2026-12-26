package engine_test

import (
	"fmt"

	"github.com/tim-riep/go-xslt/engine"
)

func ExampleDocument_Root() {
	sheet, _ := engine.Compile(engine.Request{Stylesheet: `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
		<xsl:template match="/"><report><xsl:apply-templates select="//price[. &lt; 0]"/></report></xsl:template>
		<xsl:template match="price"><failed at="{path()}">negative: <xsl:value-of select="."/></failed></xsl:template>
	</xsl:stylesheet>`})
	res := sheet.Transform(engine.TransformRequest{
		Source:            `<order><price>3</price><price>-1</price></order>`,
		OutputAndDocument: true,
	})
	for n := range res.Document.Root().Descendants() {
		if n.Is("", "failed") {
			at, _ := n.Attr("", "at")
			fmt.Println(at, n.Value())
		}
	}
	fmt.Println(res.Output)
	// Output:
	// /Q{}order[1]/Q{}price[2] negative: -1
	// <?xml version="1.0" encoding="UTF-8"?><report><failed at="/Q{}order[1]/Q{}price[2]">negative: -1</failed></report>
}
