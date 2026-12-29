package xslt

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestNumberMatchesItsDefinition compares what xsl:number gives for every node of
// random documents, visited in several orders, with the expressions XSLT 3.0
// §12.3 defines it by (NUMBER_GEN=20000 NUMBER_SEED=n for a longer run).
func TestNumberMatchesItsDefinition(t *testing.T) {
	// A pattern, and the condition on a node that says the same.
	patterns := [][2]string{
		{"a", "self::a"}, {"*", "self::*"}, {"a|b", "self::a or self::b"}, {"a[@k]", "self::a[@k]"},
		{"a[2]", "self::a and count(preceding-sibling::a) = 1"}, {"a/b", "self::b and parent::a"},
		{"a//b", "self::b and ancestor::a"}, {"text()", "self::text()"}, {"node()", "self::node() and not(self::attribute()) and not(self::document-node())"},
		{"*[last()]", "self::* and not(following-sibling::*)"}, {"b[../@k = 1]", "self::b and ../@k = 1"},
		{"a[position() mod 2 = 1]", "self::a and count(preceding-sibling::a) mod 2 = 0"}, {"@k", "self::attribute(k)"},
		{"c[@k = 2]", "self::c and @k = 2"}, {"*[b]", "self::*[b]"}, {"comment()|c", "self::comment() or self::c"},
		{"a[c][1]", "self::a[c] and not(preceding-sibling::a[c])"}, {"/", "self::document-node()"}, {"/*/*", "self::* and count(ancestor::*) = 1"},
		{"b[string-length(.) gt 2]", "self::b and string-length(.) gt 2"}, {"*[@k > 1]", "self::* and @k > 1"},
	}
	same := `(if (self::*) then self::* and $s/self::* and node-name(.) = node-name($s) else if (self::attribute()) then $s/self::attribute() and node-name(.) = node-name($s) else if (self::text()) then $s/self::text() else if (self::comment()) then $s/self::comment() else $s/self::document-node())`
	n, seed := 150, int64(1)
	if v, err := strconv.Atoi(os.Getenv("NUMBER_GEN")); err == nil {
		n = v
	}
	if v, err := strconv.ParseInt(os.Getenv("NUMBER_SEED"), 10, 64); err == nil {
		seed = v
	}
	rnd := rand.New(rand.NewSource(seed))
	var tree func(b *strings.Builder, depth int)
	tree = func(b *strings.Builder, depth int) {
		for i := rnd.Intn(5); i > 0; i-- {
			switch r := rnd.Intn(8); {
			case r == 0:
				b.WriteString("t")
			case r == 1:
				b.WriteString("<!--c-->")
			default:
				e := string("abc"[rnd.Intn(3)])
				b.WriteString("<" + e)
				if rnd.Intn(2) == 0 {
					fmt.Fprintf(b, ` k="%d"`, rnd.Intn(4))
				}
				b.WriteString(">")
				if depth > 0 {
					tree(b, depth-1)
				}
				b.WriteString("</" + e + ">")
			}
		}
	}
	for i := 0; i < n; i++ {
		var src strings.Builder
		src.WriteString("<a>")
		tree(&src, 1+rnd.Intn(4))
		src.WriteString("</a>")
		var body strings.Builder
		for range 2 {
			count, from, level := patterns[rnd.Intn(len(patterns))], patterns[rnd.Intn(len(patterns))], []string{"single", "multiple", "any"}[rnd.Intn(3)]
			attrs, mc, mf := ` level="`+level+`"`, same, "not(..)"
			if rnd.Intn(5) > 0 {
				attrs += ` count="` + strings.ReplaceAll(count[0], ">", "&gt;") + `"`
				mc = count[1]
			}
			if rnd.Intn(5) > 1 {
				attrs += ` from="` + strings.ReplaceAll(from[0], ">", "&gt;") + `"`
				mf += " or (" + from[1] + ")"
			}
			mc, mf = strings.ReplaceAll(mc, ">", "&gt;"), strings.ReplaceAll(mf, ">", "&gt;")
			def := `let $s := ., $A := $s/ancestor-or-self::node()[` + mc + `]`
			if level == "single" {
				def += `[1]`
			}
			def += `, $F := $s/ancestor-or-self::node()[` + mf + `][1], $AF := $A[ancestor-or-self::node()[. is $F]] return for $af in $AF return 1 + count($af/preceding-sibling::node()[` + mc + `])`
			if level == "any" {
				def = `let $s := ., $all := $s/(preceding::node() | ancestor-or-self::node()), $A := $all[` + mc + `], $F := $all[` + mf + `][last()], $AF := $A[. is $F or . &gt;&gt; $F] return count($AF)[. gt 0]`
			}
			if rnd.Intn(2) == 0 {
				body.WriteString(`<n><xsl:number` + attrs + `/></n>`)
			} else {
				body.WriteString(`<n><xsl:number select="."` + attrs + `/></n>`)
			}
			body.WriteString(`<d><xsl:value-of select="` + def + `" separator="."/></d>`)
		}
		sort := []string{"", `<xsl:sort select="position()" order="descending" data-type="number"/>`, `<xsl:sort select="position() mod 7" data-type="number"/>`}[rnd.Intn(3)]
		sheet := `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform"><xsl:template match="/"><o><xsl:for-each select="//node() | //@* | /">` + sort + body.String() + `</xsl:for-each></o></xsl:template></xsl:stylesheet>`
		out, err := mtERun(t, sheet, src.String())
		if err != nil {
			t.Fatalf("%v\n%s\n%s", err, sheet, src.String())
		}
		out = strings.NewReplacer("<n/>", "<n></n>", "<d/>", "<d></d>").Replace(out)
		for at, rest := range strings.Split(out, "<n>")[1:] {
			got, rest, _ := strings.Cut(rest, "</n><d>")
			want, _, _ := strings.Cut(rest, "</d>")
			if got != want {
				t.Fatalf("NUMBER_SEED=%d, sheet %d, result %d: %q, by the definition %q\n%s\n%s", seed, i, at, got, want, body.String(), src.String())
			}
		}
	}
}
