<!-- a document type's stylesheet: a hundred template rules, picked by element name, by @class as DITA's are and by predicates, over a document whose every element has eight namespaces in scope; then an identity copy of the result -->
<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:doc="urn:example:doc" xmlns:xl="http://www.w3.org/1999/xlink" xmlns:m="http://www.w3.org/1998/Math/MathML" xmlns:s="http://www.w3.org/2000/svg" xmlns:a="urn:example:a" xmlns:b="urn:example:b" xmlns:c="urn:example:c" exclude-result-prefixes="xs">
  <xsl:mode name="copy" on-no-match="shallow-copy"/>
  <xsl:template match="/">
    <xsl:variable name="d">
      <doc:orders>
        <xsl:for-each select="orders/order">
          <doc:order id="{@id}" class="- topic/{('p', 'li', 'note')[1 + position() mod 3]} ">
            <doc:entry type="{position() mod 7}"><xsl:value-of select="customer"/></doc:entry>
            <doc:row><xsl:value-of select="price"/></doc:row>
          </doc:order>
        </xsl:for-each>
      </doc:orders>
    </xsl:variable>
    <xsl:variable name="r"><xsl:apply-templates select="$d/*"/></xsl:variable>
    <xsl:apply-templates select="$r/*" mode="copy"/>
  </xsl:template>
  <xsl:template match="@*|node()"><xsl:copy><xsl:apply-templates select="@*|node()"/></xsl:copy></xsl:template>
  <xsl:template match="doc:para"><doc:para-out><xsl:apply-templates/></doc:para-out></xsl:template>
  <xsl:template match="doc:para[@type = '4']" priority="2"><doc:para kind="t"><xsl:apply-templates/></doc:para></xsl:template>
  <xsl:template match="doc:para/doc:item" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:title"><doc:title-out><xsl:apply-templates/></doc:title-out></xsl:template>
  <xsl:template match="doc:title[@type = '5']" priority="2"><doc:title kind="t"><xsl:apply-templates/></doc:title></xsl:template>
  <xsl:template match="doc:title/doc:table" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:list"><doc:list-out><xsl:apply-templates/></doc:list-out></xsl:template>
  <xsl:template match="doc:list[@type = '4']" priority="2"><doc:list kind="t"><xsl:apply-templates/></doc:list></xsl:template>
  <xsl:template match="doc:list/doc:row" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:item"><doc:item-out><xsl:apply-templates/></doc:item-out></xsl:template>
  <xsl:template match="doc:item[@type = '4']" priority="2"><doc:item kind="t"><xsl:apply-templates/></doc:item></xsl:template>
  <xsl:template match="doc:item/doc:entry" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:table"><doc:table-out><xsl:apply-templates/></doc:table-out></xsl:template>
  <xsl:template match="doc:table[@type = '5']" priority="2"><doc:table kind="t"><xsl:apply-templates/></doc:table></xsl:template>
  <xsl:template match="doc:table/doc:figure" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:row[@type = '3']" priority="2"><doc:row kind="t"><xsl:apply-templates/></doc:row></xsl:template>
  <xsl:template match="doc:row/doc:caption" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:entry[@type = '5']" priority="2"><doc:entry kind="t"><xsl:apply-templates/></doc:entry></xsl:template>
  <xsl:template match="doc:entry/doc:note" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:figure"><doc:figure-out><xsl:apply-templates/></doc:figure-out></xsl:template>
  <xsl:template match="doc:figure[@type = '6']" priority="2"><doc:figure kind="t"><xsl:apply-templates/></doc:figure></xsl:template>
  <xsl:template match="doc:figure/doc:code" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:caption"><doc:caption-out><xsl:apply-templates/></doc:caption-out></xsl:template>
  <xsl:template match="doc:caption[@type = '0']" priority="2"><doc:caption kind="t"><xsl:apply-templates/></doc:caption></xsl:template>
  <xsl:template match="doc:caption/doc:link" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:note"><doc:note-out><xsl:apply-templates/></doc:note-out></xsl:template>
  <xsl:template match="doc:note[@type = '4']" priority="2"><doc:note kind="t"><xsl:apply-templates/></doc:note></xsl:template>
  <xsl:template match="doc:note/doc:quote" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:code"><doc:code-out><xsl:apply-templates/></doc:code-out></xsl:template>
  <xsl:template match="doc:code[@type = '4']" priority="2"><doc:code kind="t"><xsl:apply-templates/></doc:code></xsl:template>
  <xsl:template match="doc:code/doc:term" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:link"><doc:link-out><xsl:apply-templates/></doc:link-out></xsl:template>
  <xsl:template match="doc:link[@type = '4']" priority="2"><doc:link kind="t"><xsl:apply-templates/></doc:link></xsl:template>
  <xsl:template match="doc:link/doc:image" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:quote"><doc:quote-out><xsl:apply-templates/></doc:quote-out></xsl:template>
  <xsl:template match="doc:quote[@type = '5']" priority="2"><doc:quote kind="t"><xsl:apply-templates/></doc:quote></xsl:template>
  <xsl:template match="doc:quote/doc:section" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:term"><doc:term-out><xsl:apply-templates/></doc:term-out></xsl:template>
  <xsl:template match="doc:term[@type = '4']" priority="2"><doc:term kind="t"><xsl:apply-templates/></doc:term></xsl:template>
  <xsl:template match="doc:term/doc:chapter" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:image"><doc:image-out><xsl:apply-templates/></doc:image-out></xsl:template>
  <xsl:template match="doc:image[@type = '5']" priority="2"><doc:image kind="t"><xsl:apply-templates/></doc:image></xsl:template>
  <xsl:template match="doc:image/doc:index" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:section"><doc:section-out><xsl:apply-templates/></doc:section-out></xsl:template>
  <xsl:template match="doc:section[@type = '0']" priority="2"><doc:section kind="t"><xsl:apply-templates/></doc:section></xsl:template>
  <xsl:template match="doc:section/doc:footnote" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:chapter"><doc:chapter-out><xsl:apply-templates/></doc:chapter-out></xsl:template>
  <xsl:template match="doc:chapter[@type = '0']" priority="2"><doc:chapter kind="t"><xsl:apply-templates/></doc:chapter></xsl:template>
  <xsl:template match="doc:chapter/doc:example" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:index"><doc:index-out><xsl:apply-templates/></doc:index-out></xsl:template>
  <xsl:template match="doc:index[@type = '5']" priority="2"><doc:index kind="t"><xsl:apply-templates/></doc:index></xsl:template>
  <xsl:template match="doc:index/doc:para" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:footnote"><doc:footnote-out><xsl:apply-templates/></doc:footnote-out></xsl:template>
  <xsl:template match="doc:footnote[@type = '1']" priority="2"><doc:footnote kind="t"><xsl:apply-templates/></doc:footnote></xsl:template>
  <xsl:template match="doc:footnote/doc:title" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="doc:example"><doc:example-out><xsl:apply-templates/></doc:example-out></xsl:template>
  <xsl:template match="doc:example[@type = '0']" priority="2"><doc:example kind="t"><xsl:apply-templates/></doc:example></xsl:template>
  <xsl:template match="doc:example/doc:list" priority="1"><xsl:apply-templates/></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/p ')]" priority="3"><doc:block n="p"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/li ')]" priority="3"><doc:block n="li"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/ul ')]" priority="3"><doc:block n="ul"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/note ')]" priority="3"><doc:block n="note"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/fig ')]" priority="3"><doc:block n="fig"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/xref ')]" priority="3"><doc:block n="xref"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/ph ')]" priority="3"><doc:block n="ph"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/keyword ')]" priority="3"><doc:block n="keyword"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/image ')]" priority="3"><doc:block n="image"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/table ')]" priority="3"><doc:block n="table"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/entry ')]" priority="3"><doc:block n="entry"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/row ')]" priority="3"><doc:block n="row"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/stentry ')]" priority="3"><doc:block n="stentry"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/codeblock ')]" priority="3"><doc:block n="codeblock"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/lines ')]" priority="3"><doc:block n="lines"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/sli ')]" priority="3"><doc:block n="sli"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/dl ')]" priority="3"><doc:block n="dl"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/dt ')]" priority="3"><doc:block n="dt"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/dd ')]" priority="3"><doc:block n="dd"><xsl:apply-templates/></doc:block></xsl:template>
  <xsl:template match="*[contains(@class, ' topic/lq ')]" priority="3"><doc:block n="lq"><xsl:apply-templates/></doc:block></xsl:template>
</xsl:stylesheet>
