package xslt

import (
	"runtime"
	"strings"
	"sync"
	"testing"
	"weak"

	"github.com/tim-riep/go-xslt/internal/xmltree"
)

const importSchemaXSL = `<xsl:stylesheet version="3.0" xmlns:xsl="http://www.w3.org/1999/XSL/Transform" xmlns:xs="http://www.w3.org/2001/XMLSchema">
  <xsl:import-schema><xs:schema><xs:simpleType name="t"><xs:restriction base="xs:int"/></xs:simpleType></xs:schema></xsl:import-schema>
  <xsl:template name="xsl:initial-template"><r aware="{system-property('xsl:is-schema-aware')}" ok="{3 castable as t}"/></xsl:template>
</xsl:stylesheet>`

// Features belong to the compiled stylesheet: a schema-aware and a basic
// stylesheet compiled and run at the same time each keep their own.
func TestFeaturesArePerStylesheet(t *testing.T) {
	if DefaultFeatures().SchemaAware {
		t.Skip("process-wide schema awareness is on")
	}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for i := 0; i < 16; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			ss, err := CompileWith(importSchemaXSL, "", CompileOptions{Features: &Features{SchemaAware: true, StreamingClaim: true}})
			if err != nil {
				errs <- "schema-aware compile: " + err.Error()
				return
			}
			rr, err := ss.TransformEntry("", Entry{Template: "xsl:initial-template"}, "")
			if err != nil || !strings.Contains(rr.Output, `aware="yes" ok="true"`) {
				errs <- "schema-aware run: " + rr.Output
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := CompileWith(importSchemaXSL, "", CompileOptions{}); err == nil || !strings.Contains(err.Error(), "optional feature") {
				errs <- "basic compile must reject xsl:import-schema"
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

func registryLen(m *sync.Map) int {
	n := 0
	m.Range(func(_, _ any) bool { n++; return true })
	return n
}

// The registries must not keep compiled stylesheets alive: a host that
// compiles one stylesheet after another would otherwise grow without bound.
func TestRegistriesReleaseStylesheets(t *testing.T) {
	before := registryLen(&featureRegistry)
	beforeSchemas := registryLen(&schemaRegistry)
	for i := 0; i < 200; i++ {
		if _, err := CompileWith(importSchemaXSL, "", CompileOptions{Features: &Features{SchemaAware: true}}); err != nil {
			t.Fatal(err)
		}
	}
	if registryLen(&schemaRegistry) == 0 {
		t.Fatal("control: compiling registered no schema at all")
	}
	// Cleanups run after a collection, on their own goroutine; give them a
	// bounded number of collections, not a wall-clock wait.
	for i := 0; i < 50 && (registryLen(&featureRegistry) > before+10 || registryLen(&schemaRegistry) > beforeSchemas+10); i++ {
		runtime.GC()
		runtime.Gosched()
	}
	if n := registryLen(&featureRegistry); n > before+10 {
		t.Errorf("feature registry still holds %d entries after 200 discarded compiles", n-before)
	}
	if n := registryLen(&schemaRegistry); n > beforeSchemas+10 {
		t.Errorf("schema registry still holds %d entries after 200 discarded compiles", n-beforeSchemas)
	}
}

// TestFeaturesAtCacheMatchesRegistry checks featuresAt's one-entry cache
// against the registry it fronts: two modules compiled with different
// features, asked alternately and through a child element, answer what
// their entries hold, and a module registered again answers the new
// features at once.
func TestFeaturesAtCacheMatchesRegistry(t *testing.T) {
	parse := func() *xmltree.Node {
		doc, err := xmltree.Parse(`<xsl:stylesheet xmlns:xsl="http://www.w3.org/1999/XSL/Transform" version="3.0"><xsl:template match="/"><a/></xsl:template></xsl:stylesheet>`)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	direct := func(el *xmltree.Node) Features {
		v, ok := featureRegistry.Load(weak.Make(rootOfNode(el)))
		if !ok {
			return DefaultFeatures()
		}
		return v.(*featEntry).f
	}
	d1, d2, d3 := parse(), parse(), parse()
	registerFeatures(d1, Features{SchemaAware: true})
	registerFeatures(d2, Features{BackwardsCompatible: true, StreamingClaim: true})
	leaf := func(doc *xmltree.Node) *xmltree.Node { return doc.Children[0].Children[0].Children[0] }
	for i := 0; i < 6; i++ {
		for _, el := range []*xmltree.Node{d1, leaf(d1), d2, leaf(d2), leaf(d3), d3} {
			if got, want := featuresAt(el), direct(el); got != want {
				t.Fatalf("round %d: featuresAt = %+v, registry says %+v", i, got, want)
			}
		}
	}
	registerFeatures(d1, Features{StrictStreaming: true})
	if got := featuresAt(leaf(d1)); got != (Features{StrictStreaming: true}) {
		t.Fatalf("after re-registration: %+v", got)
	}
	runtime.KeepAlive(d1)
	runtime.KeepAlive(d2)
	runtime.KeepAlive(d3)
}
