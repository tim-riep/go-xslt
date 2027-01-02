package xslt

import "testing"

// Numbers in the language of xsl:number/@lang, and a collation with an order of scripts.
func TestNumberLanguages(t *testing.T) {
	for _, c := range []struct{ attrs, want string }{
		{`format="w" lang="es"`, "veintiuno"},
		{`format="Ww" lang="nl"`, "Eenentwintig"},
		{`format="w" lang="ru" ordinal="yes"`, "двадцать первый"},
		{`format="w" lang="pl" ordinal="-a"`, "dwudziesta pierwsza"},
		{`format="1" lang="fr" ordinal="yes"`, "21e"},
		{`format="1" lang="de" ordinal="yes"`, "21."},
		{`format="1" lang="sv" ordinal="yes"`, "21:a"},
		{`format="1" lang="xib" ordinal="yes"`, "21"},
		{`format="w" lang="xib"`, "21"},
		{`format="1" ordinal="yes"`, "21st"},
	} {
		got := languageRun(t, `<xsl:number value="21" `+c.attrs+`/>`)
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.attrs, got, c.want)
		}
	}
	got := languageRun(t, `<xsl:for-each select="'beta','вода','7','Alpha'">
		<xsl:sort select="." collation="http://www.w3.org/2013/collation/UCA?fallback=no;reorder=Cyrl,Latn,digit"/>
		<xsl:value-of select="., ''"/></xsl:for-each>`)
	if got != "вода Alpha beta 7 " {
		t.Errorf("sorted: %q", got)
	}
}

func languageRun(t *testing.T, body string) string {
	t.Helper()
	return insRun(t, `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:output method="text"/>
		<xsl:template match="/">`+body+`</xsl:template></xsl:stylesheet>`, `<r/>`)
}
