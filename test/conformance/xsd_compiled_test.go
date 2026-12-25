package conformance

// The W3C suite as a differential test of engine.CompileSchema: one compiled
// Schema, shared by several goroutines and used for every instance of its test
// group, must give what engine.ValidateContext gives compiling anew each time.
// Diagnostics are compared whole, not only the verdict.
//
//	go test ./test/conformance/ -run TestXSDCompiledSchema     (XSD_ONLY=<set>)
//	go test -race … is the check that nothing shared is written to.

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tim-riep/go-xslt/engine"
)

func TestXSDCompiledSchema(t *testing.T) {
	root := filepath.Join(repoRoot(), "test", "conformance", "xsdtests")
	sb, err := os.ReadFile(filepath.Join(root, "suite.xml"))
	if err != nil {
		t.Skip("xsdtests not present (see TestXSD)")
	}
	var suite xsdSuite
	if err := unmarshalFOTS(sb, &suite); err != nil {
		t.Fatalf("parse suite.xml: %v", err)
	}
	var compared, invalid atomic.Int64
	for _, ver := range []engine.XSDVersion{engine.XSD10, engine.XSD11} {
		var wg sync.WaitGroup
		sem := make(chan struct{}, runtime.NumCPU())
		for _, ref := range suite.Refs {
			if !strings.Contains(ref.Href, os.Getenv("XSD_ONLY")) {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer func() { <-sem; wg.Done() }()
				setPath := filepath.Join(root, filepath.FromSlash(ref.Href))
				b, err := os.ReadFile(setPath)
				var set xsdTestSet
				if err != nil || unmarshalFOTS(b, &set) != nil {
					return
				}
				for _, g := range set.Groups {
					n, bad := compareCompiledGroup(t, g, filepath.Dir(setPath), ver)
					compared.Add(n)
					invalid.Add(bad)
				}
			}()
		}
		wg.Wait()
	}
	t.Logf("%d validations compared, %d of them invalid", compared.Load(), invalid.Load())
	if compared.Load() == 0 {
		t.Error("nothing was compared")
	}
}

// compareCompiledGroup compares the two ways for the instances of one group:
// all errors, and the first one only.
func compareCompiledGroup(t *testing.T, g xsdTestGroup, dir string, ver engine.XSDVersion) (compared, invalid int64) {
	req := engine.ValidateRequest{Version: ver, Security: engine.Security{AllowAllFiles: true}}
	if g.Schema != nil {
		for i, d := range g.Schema.Docs {
			p := filepath.Clean(filepath.Join(dir, d.Href))
			data, err := os.ReadFile(p)
			if err != nil {
				return 0, 0
			}
			req.Schemas = append(req.Schemas, string(data))
			if i == 0 {
				req.BaseDir = filepath.Dir(p)
			}
		}
	}
	var reqs []engine.InstanceRequest
	for _, it := range g.Instances {
		p := filepath.Clean(filepath.Join(dir, it.Doc.Href))
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if g.Schema == nil && req.BaseDir == "" {
			req.BaseDir = filepath.Dir(p)
		}
		reqs = append(reqs, engine.InstanceRequest{Instance: string(data)}, engine.InstanceRequest{Instance: string(data), MaxErrors: 1})
	}
	if len(reqs) == 0 {
		return 0, 0
	}
	schema, diags := engine.CompileSchema(req)
	if schema == nil {
		req.Instance = reqs[0].Instance
		if r := engine.Validate(req); r.Valid || len(diags) == 0 {
			t.Errorf("[%s] %s: CompileSchema refuses what Validate accepts: %+v", ver, g.Name, diags)
		}
		return 0, 0
	}
	want := make([]engine.ValidateResult, len(reqs))
	for i, r := range reqs {
		one := req
		one.Instance, one.MaxErrors = r.Instance, r.MaxErrors
		want[i] = engine.ValidateContext(context.Background(), one)
		if !want[i].Valid {
			invalid++
		}
	}
	var wg sync.WaitGroup
	for w := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range reqs {
				i := (k + w) % len(reqs)
				got := schema.Validate(reqs[i])
				if got.Valid != want[i].Valid || !reflect.DeepEqual(got.Diagnostics, want[i].Diagnostics) {
					t.Errorf("[%s] %s instance %d (MaxErrors %d):\n got %+v\nwant %+v", ver, g.Name, i/2, reqs[i].MaxErrors, got, want[i])
				}
			}
		}()
	}
	wg.Wait()
	return int64(len(reqs)), invalid
}
