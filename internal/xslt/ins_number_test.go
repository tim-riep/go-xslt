package xslt

import (
	"fmt"
	"strings"
	"testing"
)

// TestInsNumberFormats: @format, @ordinal, @grouping-*, @start-at and @lang of
// xsl:number (XSLT 3.0 §12.3, §12.4).
func TestInsNumberFormats(t *testing.T) {
	var cases []insCase
	for _, c := range [][3]string{
		{`value="7" format=""`, "7", ""}, // an empty format is "1"
		{`value="7" format="{''}"`, "7", ""},
		{`value="5" format="*"`, "*5*", ""}, // no alphanumeric token: a prefix and a suffix around the default one
		{`value="1,2,3,4" format="A.1-i"`, "A.2-iii-iv", ""},
		{`value="0" format="a"`, "0", ""}, // no letter stands for zero
		{`value="0" format="α"`, "0", ""},
		{`value="1,24,25,26" format="Α"`, "Α.Ω.ΑΑ.ΑΒ", ""}, // 24 capital letters
		{`value="0" format="i"`, "0", ""},
		{`value="12" format="1٠"`, "12", ""},            // digits of two families are no token of their own
		{`value="12345" format="٠٠٠٠٠٠"`, "٠١٢٣٤٥", ""}, // Arabic-Indic digits
		{`value="12" format="ab"`, "12", ""},            // a token not known: "1"
		{`value="1234567" grouping-separator="," grouping-size="3"`, "1,234,567", ""},
		{`value="123" grouping-separator="," grouping-size="3"`, "123", ""},
		{`value="1234567" grouping-separator=","`, "1234567", ""}, // both or none
		{`value="1234567" grouping-size="3"`, "1234567", ""},
		{`value="1234567" grouping-separator="," grouping-size=" "`, "1234567", ""},
		{`value="1234567" grouping-separator="," grouping-size="x"`, "", "XTDE0030"},
		{`value="1e20"`, "100000000000000000000", ""}, // beyond a 64-bit integer
		{`value="12345678901234567890123"`, "12345678901234567890123", ""},
		{`value="12345678901234567890123" start-at="2"`, "12345678901234567890124", ""},
		{`value="12345678901234567890123" grouping-separator="." grouping-size="3"`, "12.345.678.901.234.567.890.123", ""},
		{`value="100000000000000000000" format="` + strings.Repeat("0", 23) + `"`, "00100000000000000000000", ""},
		{`value="100000000000000000000" format="a"`, "100000000000000000000", ""},
		{`value="100000000000000000000" format="٠"`, "١٠٠٠٠٠٠٠٠٠٠٠٠٠٠٠٠٠٠٠٠", ""},
		{`value="1e20" start-at="-9223372036854775807" format="1"`, "90776627963145224192", ""},

		// @start-at (§12.3): one integer for each number, the last repeated.
		{`value="1,1,1" start-at="5 7"`, "5.7.7", ""},
		{`value="1" start-at=""`, "1", ""},
		{`value="1" start-at="{'  '}"`, "1", ""},
		{`value="1" start-at="{3}"`, "3", ""},
		{`value="1" start-at="{'x'}"`, "", "XTDE0030"},
		{`value="1" start-at="x"`, "", "XTSE0020"},
		{`value="1" start-at="-5"`, "-5", ""},
		{`value="1" start-at="-5" format="001"`, "-005", ""},
		{`value="1" start-at="-5" format="1" ordinal="yes"`, "-5th", ""},
		{`value="1" start-at="-1" format="1" ordinal="yes"`, "-1st", ""},
		{`value="1" start-at="-21" format="w"`, "minus twenty one", ""},

		// Words and ordinals in English.
		{`value="0" format="w"`, "zero", ""},
		{`value="21" format="Ww"`, "Twenty One", ""},
		{`value="21" format="W" ordinal="yes"`, "TWENTY FIRST", ""},
		{`value="1000005" format="w"`, "one million five", ""}, // the empty group of thousands says nothing
		{`value="342" format="w"`, "three hundred forty two", ""},
		{`value="100" format="w" ordinal="yes"`, "one hundredth", ""},
		{`value="3,11,22,40" format="1" ordinal="yes"`, "3rd.11th.22nd.40th", ""},
		{`value="21" format="w" lang="de"`, "einundzwanzig", ""},

		// @lang must be a language code (§12.4: XTDE0030).
		{`value="1" lang="42"`, "", "XTDE0030"},
		{`value="1" lang="en-"`, "", "XTDE0030"},
		{`value="1" lang="abcdefghi"`, "", "XTDE0030"},
		{`value="1" lang="en-u-1994"`, "1", ""},
		{`value="1" lang=""`, "1", ""},

		// @value (§12.1): XTDE0980 for what is no non-negative integer.
		{`value="1.5, 2.49, -0.5"`, "2.2.0", ""},
		{`value="-1"`, "", "XTDE0980"},
		{`value="-0.6"`, "", "XTDE0980"},
		{`value="1 div 0e0"`, "", "XTDE0980"},
		{`value="'fizz'"`, "", "XTDE0980"},
		{`value="-12345678901234567890123"`, "", "XTDE0980"},
		{`value="()"`, "", ""},
	} {
		cases = append(cases, insCase{name: c[0], sheet: insOne(`<xsl:number ` + c[0] + `/>`), want: c[1], code: c[2]})
	}
	insEnv{}.check(t, cases)
}

// TestInsNumberBackwards: under XSLT 1.0 behavior @value takes the first item
// and a value that is no number is "NaN" (XSLT 3.0 §12.1, §3.9.1).
func TestInsNumberBackwards(t *testing.T) {
	bc := insEnv{feat: Features{BackwardsCompatible: true}}
	var cases []insCase
	for v, want := range map[string]string{
		"1 to 5": "1", "()": "NaN", "'fizz'": "NaN", "2.5": "3", "-3": "NaN", "1 div 0": "NaN", "'7'": "7",
	} {
		cases = append(cases, insCase{name: v, sheet: insOne(`<xsl:number version="1.0" value="` + v + `"/>`), want: want})
	}
	bc.check(t, cases)
}

const insNumDoc = `<doc><s><p>1</p><q/><p>2</p></s><s><p>3</p><t><p>4</p></t></s><p>5</p></doc>`

// TestInsNumberCounting: @level, @count, @from and @select (XSLT 3.0 §12.2).
func TestInsNumberCounting(t *testing.T) {
	list := func(order, attrs string) string {
		return `<xsl:template match="/"><xsl:for-each select="` + order + `">[<xsl:number ` + attrs + `/>]</xsl:for-each></xsl:template>`
	}
	insEnv{}.check(t, []insCase{
		{"single", list("//p", ""), insNumDoc, "[1][2][1][1][1]", ""},
		{"single, from", list("//p", `count="s" from="s[2]"`), insNumDoc, "[1][1][2][2][]", ""},
		{"single, from below count", list("//p", `count="doc" from="s"`), insNumDoc, "[][][][][1]", ""},
		{"multiple", list("//p", `level="multiple" count="s|p" format="1.1"`), insNumDoc, "[1.1][1.2][2.1][2.1][3]", ""},
		{"multiple, from", list("//p", `level="multiple" count="*" from="doc" format="1.1"`), insNumDoc, "[1.1.1][1.1.3][1.2.1][1.2.2.1][1.3]", ""},
		{"multiple, from in between", list("//p", `level="multiple" count="*" from="t" format="1.1"`), insNumDoc, "[1.1.1][1.1.3][1.2.1][2.1][1.3]", ""},
		{"any", list("//p", `level="any"`), insNumDoc, "[1][2][3][4][5]", ""},
		{"any, from", list("//p", `level="any" from="s"`), insNumDoc, "[1][2][1][2][3]", ""},
		{"any, backwards", list("reverse(//p)", `level="any"`), insNumDoc, "[5][4][3][2][1]", ""},
		{"any, backwards, from", list("reverse(//p)", `level="any" from="s"`), insNumDoc, "[3][2][1][2][1]", ""},
		{"any, no match", list("//q", `level="any" count="nothing"`), insNumDoc, "[]", ""},
		{"any, attribute", `<xsl:template match="/"><xsl:for-each select="//@a">[<xsl:number level="any"/>]</xsl:for-each></xsl:template>`, `<d><b a="1"/><b c="2" a="3"/></d>`, "[1][1]", ""},
		{"single, attribute", `<xsl:template match="/"><xsl:for-each select="//@a">[<xsl:number count="@a"/>]</xsl:for-each></xsl:template>`, `<d><b a="1"/><b c="2" a="3"/></d>`, "[1][1]", ""},
		{"select", insOne(`<xsl:number select="//p[.='4']" level="any"/>`), insNumDoc, "4", ""},
		{"select nothing", insOne(`<xsl:number select="//zz"/>`), insNumDoc, "", "XTTE1000"},
		{"select two", insOne(`<xsl:number select="//p"/>`), insNumDoc, "", "XTTE1000"},
		{"select no node", insOne(`<xsl:number select="1"/>`), insNumDoc, "", "XTTE1000"},
		{"context item no node", insOne(`<xsl:for-each select="1"><xsl:number/></xsl:for-each>`), insNumDoc, "", "XTTE0990"},
		{"level", insOne(`<xsl:number level="all"/>`), insNumDoc, "", "XTSE0020"},
		{"count no pattern", insOne(`<xsl:number count="1 +"/>`), insNumDoc, "", "XTSE0340"},
		{"from no pattern", insOne(`<xsl:number from="1 +"/>`), insNumDoc, "", "XTSE0340"},
		// current-group() in a pattern is a static error, XTSE1060/XTSE1070.
		{"count current-group", insOne(`<xsl:number count="a[current-group()]"/>`), insNumDoc, "", "XTSE1060"},
		{"from current-grouping-key", insOne(`<xsl:number from="a[current-grouping-key()]"/>`), insNumDoc, "", "XTSE1070"},
		{"comment and pi", `<xsl:template match="/"><xsl:for-each select="//comment()|//processing-instruction()|//text()">[<xsl:number/>]</xsl:for-each></xsl:template>`,
			`<d><!--a-->x<?p 1?><!--b--><?q 1?>y<?p 2?></d>`, "[1][1][1][2][1][2][2]", ""},
	})
}

// TestInsNumberManySiblings numbers more siblings than the engine counts one
// by one, in four orders: the order of asking must not change a number.
func TestInsNumberManySiblings(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("<doc>")
	want := map[string]*strings.Builder{"": {}, "reverse": {}}
	const n = 200
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&doc, `<x/><p i="%d"/>`, i)
	}
	doc.WriteString("</doc>")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(want[""], "%d ", i)
		fmt.Fprintf(want["reverse"], "%d ", n+1-i)
	}
	for _, level := range []string{"single", "any"} {
		for order, w := range want {
			for _, count := range []string{"", ` count="p"`, ` count="p[@i]"`} {
				insEnv{}.check(t, []insCase{{
					name:  level + order + count,
					sheet: `<xsl:template match="/"><xsl:for-each select="` + order + `(//p)"><xsl:number level="` + level + `"` + count + ` format="1 "/></xsl:for-each></xsl:template>`,
					src:   doc.String(), want: w.String(),
				}})
			}
		}
	}
}

// TestInsCircularKeyInPattern: a key defined in terms of itself is an error
// (XSLT 3.0 §9.11 and §20.2.2, XTDE0640) that the instruction which evaluates
// the pattern must report, not take for a node that does not match.
func TestInsCircularKeyInPattern(t *testing.T) {
	const p = `*[key('circ', '1')]`
	var many strings.Builder
	for i := 0; i < 70; i++ {
		many.WriteString("<p/>")
	}
	for _, c := range []insCase{
		{name: "single count", sheet: insOne(`<xsl:for-each select="//p[1]"><xsl:number count="` + p + `"/></xsl:for-each>`)},
		{name: "single from", sheet: insOne(`<xsl:for-each select="//p[1]"><xsl:number count="nothing" from="` + p + `"/></xsl:for-each>`)},
		{name: "single siblings", sheet: insOne(`<xsl:for-each select="//p[2]"><xsl:number count="p[2]|q[key('circ','1')]|*[self::q][key('circ', '1')]|p[1][key('circ','1')]"/></xsl:for-each>`)},
		{name: "multiple count", sheet: insOne(`<xsl:for-each select="//p[1]"><xsl:number level="multiple" count="` + p + `"/></xsl:for-each>`)},
		{name: "multiple from", sheet: insOne(`<xsl:for-each select="//p[1]"><xsl:number level="multiple" count="nothing" from="` + p + `"/></xsl:for-each>`)},
		{name: "any count", sheet: insOne(`<xsl:for-each select="//p[1]"><xsl:number level="any" count="` + p + `"/></xsl:for-each>`)},
		{name: "any from", sheet: insOne(`<xsl:for-each select="//p[1]"><xsl:number level="any" from="` + p + `"/></xsl:for-each>`)},
		{name: "template rule", sheet: insOne(`<xsl:apply-templates select="//p[1]"/>`) + `<xsl:template match="` + p + `"/>`},
		{name: "template rule after a match", sheet: insOne(`<xsl:apply-templates select="//p[1]"/>`) + `<xsl:template match="p" priority="9"/><xsl:template match="` + p + `"/>`},
		{name: "template rule of a key", sheet: insOne(`<xsl:apply-templates select="//p[1]"/>`) + `<xsl:template match="key('circ', '1')"/>`},
		{name: "group-starting-with", sheet: insOne(`<xsl:for-each-group select="//p" group-starting-with="` + p + `">1</xsl:for-each-group>`)},
		{name: "group-ending-with", sheet: insOne(`<xsl:for-each-group select="//p" group-ending-with="` + p + `">1</xsl:for-each-group>`)},
		{name: "accumulator-rule", sheet: insOne(`<xsl:value-of select="accumulator-after('c')"/>`) + `<xsl:mode use-accumulators="c"/><xsl:accumulator name="c" initial-value="0"><xsl:accumulator-rule match="` + p + `" select="1"/></xsl:accumulator>`},
	} {
		c.sheet += insCircularKey
		c.src = "<doc>" + many.String() + "</doc>"
		c.code = "XTDE0640"
		insEnv{}.check(t, []insCase{c})
	}
}

// xsl:number where counting goes back and forth in the document, and where its
// patterns run into a circular definition (XSLT 3.0 §12.2, §5.5.4).
func TestInsNumberOrderAndErrors(t *testing.T) {
	const src = `<l><b/><c/><b/><b/><c x="1"/><b/><b y="1"/></l>`
	each := func(sel, attrs string) string {
		return insOne(`<xsl:for-each select="` + sel + `"><xsl:number ` + attrs + `/></xsl:for-each>`)
	}
	back, circ := "reverse(l/b), l/b, l/b[2], l/b[5], l/b[1]", insCircularKey
	insEnv{}.check(t, []insCase{
		{name: "any", src: src, sheet: each(back, `level="any"`), want: "5432112345251"},
		{name: "any, from", src: src, sheet: each(back, `level="any" from="c"`), want: "2121111212121"},
		{name: "single", src: src, sheet: each(back, `level="single"`), want: "5432112345251"},
		{name: "any, circular count at the end", src: src, sheet: circ + each("l/b", `level="any" count="b[if (@y) then key('circ', '1') else true()]"`), code: "XTDE0640"},
		{name: "any, circular from", src: src, sheet: circ + each("l/b", `level="any" from="c[key('circ', '1')]"`), code: "XTDE0640"},
		{name: "any, circular count, backwards", src: src, sheet: circ + each("reverse(l/b)", `level="any" count="b[if (. is ../b[2]) then key('circ', '1') else true()]"`), code: "XTDE0640"},
		{name: "single, circular count", src: src, sheet: circ + each("reverse(l/b)", `count="b[if (. is ../b[1]) then key('circ', '1') else true()]"`), code: "XTDE0640"},
		{name: "multiple, circular from", src: src, sheet: circ + each("l/b", `level="multiple" from="l[key('circ', '1')]"`), code: "XTDE0640"},
		{name: "multiple, circular count", src: src, sheet: circ + each("l/b", `level="multiple" count="l[key('circ', '1')] | b"`), code: "XTDE0640"},
		{name: "a start below zero, grouped", sheet: insOne(`<xsl:number value="1" start-at="-1234567" grouping-size="3" grouping-separator="."/>`), want: "-1.234.567"},
	})
}
