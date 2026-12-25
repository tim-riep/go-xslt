<!-- sibling and following axes with positions, patterns with predicates, numbering across the document, id(): shapes that read a whole list per node unless the engine stops early or remembers -->
<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform">
  <xsl:output method="text"/>
  <xsl:variable name="dear" select="/orders/order[price &gt; 500]"/>
  <xsl:template match="/">
    <xsl:apply-templates select="orders/order"/>
    <xsl:value-of select="count(//order[following::item[@qty = '9']]), count(//item/preceding::price)"/>
  </xsl:template>
  <xsl:template match="order[position() mod 5 = 0]">
    <xsl:number level="any" count="item"/>
    <xsl:value-of select="following-sibling::order[1]/@id, id(@id)/price"/>
  </xsl:template>
  <xsl:template match="$dear" priority="0.4">
    <xsl:value-of select="preceding-sibling::*[1]/customer, not(following-sibling::*)"/>
  </xsl:template>
  <xsl:template match="order[@id = 'o7']"><xsl:value-of select="price"/></xsl:template>
  <xsl:template match="order">,</xsl:template>
</xsl:stylesheet>
