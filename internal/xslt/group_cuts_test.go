package xslt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// TestGroupsMatchReference compares the four kinds of xsl:for-each-group over
// random populations with groups formed in the test: the members lie in shared
// arrays (fegGroups.layOut) or are cuts of the population, so a wrong bound
// would show as a member too many, missing or in the neighbour's group.
func TestGroupsMatchReference(t *testing.T) {
	rnd := rand.New(rand.NewSource(39))
	var cases []specCase
	show := `<xsl:variable name="g" select="current-group()"/><xsl:value-of select="'{', $g/@n, '|', ($g, $g[1])[last()]/@n, count($g), '}'" separator=" "/>`
	for round := 0; round < 40; round++ {
		n := rnd.Intn(200)
		keys := make([][]string, n) // group-by keys of each item
		var src strings.Builder
		src.WriteString("<r>")
		for i := range keys {
			for k := rnd.Intn(4); k > 0; k-- {
				keys[i] = append(keys[i], fmt.Sprint(rnd.Intn(1+rnd.Intn(30))))
			}
			fmt.Fprintf(&src, `<i n="%d" k="%s" s="%s"/>`, i, strings.Join(keys[i], " "), strings.Repeat("x", len(keys[i])))
		}
		src.WriteString("</r>")

		type group struct {
			key string
			m   []int
		}
		var by, comp, adj, start, end []*group
		add := func(l *[]*group, key string, i int) {
			for _, g := range *l {
				if g.key == key {
					if g.m[len(g.m)-1] != i {
						g.m = append(g.m, i)
					}
					return
				}
			}
			*l = append(*l, &group{key, []int{i}})
		}
		for i, ks := range keys {
			for _, k := range ks {
				add(&by, k, i)
			}
			add(&comp, strings.Join(ks, " "), i)
			put := func(l *[]*group, fresh bool) {
				if fresh || i == 0 {
					*l = append(*l, &group{})
				}
				g := (*l)[len(*l)-1]
				g.m = append(g.m, i)
			}
			put(&adj, i > 0 && len(ks) != len(keys[i-1]))
			put(&start, len(ks) == 0)
			put(&end, i > 0 && len(keys[i-1]) == 0)
		}
		want := func(l []*group) string {
			var b strings.Builder
			for _, g := range l {
				b.WriteString("{ ")
				for _, i := range g.m {
					fmt.Fprint(&b, i, " ")
				}
				fmt.Fprintf(&b, "| %d %d }", g.m[0], len(g.m))
			}
			return b.String()
		}
		for _, c := range []struct {
			attr string
			want []*group
		}{
			{`group-by="tokenize(@k)"`, by},
			{`group-by="tokenize(@k) ! xs:integer(.)"`, by},
			{`group-by="tokenize(@k) ! xs:float(.)"`, by},
			{`group-by="tokenize(@k)" collation="http://www.w3.org/2005/xpath-functions/collation/html-ascii-case-insensitive"`, by},
			{`group-by="tokenize(@k) ! (xs:date('2024-01-01') + xs:dayTimeDuration('P1D') * xs:integer(.))"`, by},
			{`group-by="tokenize(@k)" composite="yes"`, comp},
			{`group-adjacent="string(@s)"`, adj},
			{`group-adjacent="string-length(@s), 1" composite="yes"`, adj},
			{`group-starting-with="i[@s = '']"`, start},
			{`group-ending-with="i[@s = '']"`, end},
		} {
			cases = append(cases, specCase{name: fmt.Sprint(round, " ", c.attr), src: src.String(), want: want(c.want),
				sheet: `<xsl:template match="/"><xsl:for-each-group select="r/i" ` + c.attr + `>` + show + `</xsl:for-each-group></xsl:template>`})
		}
	}
	specRunAll(t, "", cases)
}
