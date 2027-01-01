package xslt

import (
	"math/rand"
	"testing"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

// TestSpaceIndexMatchesScan compares the index of a long list of name tests
// with the search through the list.
func TestSpaceIndexMatchesScan(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	spaces, locals := []string{"", "u", "v"}, []string{"a", "b", "c", "d"}
	for i := 0; i < 2000; i++ {
		rules := &spaceRules{}
		add := func(set *[]spaceTest) {
			for n := r.Intn(20); n > 0; n-- {
				k := spaceTest{importPrec: r.Intn(3)}
				switch r.Intn(6) {
				case 0:
				case 1:
					k.kind, k.space = 1, spaces[r.Intn(3)]
				case 2:
					k.kind, k.anyNS, k.local = 1, true, locals[r.Intn(4)]
				default:
					k.kind, k.space, k.local = 2, spaces[r.Intn(3)], locals[r.Intn(4)]
				}
				*set = append(*set, k)
			}
		}
		add(&rules.strip)
		add(&rules.preserve)
		ref := *rules
		rules.stripIdx, rules.preserveIdx = indexSpace(rules.strip), indexSpace(rules.preserve)
		for _, u := range spaces {
			for _, l := range append(locals, "e") {
				n := xmltree.Name{Space: u, Local: l}
				if got, want := rules.stripped(n), ref.stripped(n); got != want {
					t.Fatalf("%v: %v, want %v (strip %v, preserve %v)", n, got, want, rules.strip, rules.preserve)
				}
			}
		}
	}
}

// TestLongStripSpaceList: a stylesheet with a list long enough for the index.
func TestLongStripSpaceList(t *testing.T) {
	ss, err := CompileWith(`<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:p="u">
<xsl:strip-space elements="a b c d e f g h p:i *:j k"/><xsl:preserve-space elements="p:j"/>
<xsl:template match="/"><xsl:value-of select="//text()[not(normalize-space())]/name(..)"/></xsl:template></xsl:stylesheet>`, "", CompileOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ss.space.stripIdx == nil || ss.space.preserveIdx != nil {
		t.Fatal("the long list has an index, the short one none")
	}
}
