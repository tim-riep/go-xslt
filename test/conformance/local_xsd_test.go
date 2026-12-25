package conformance

// go-xslt's own XSD conformance cases (localtests/xsd): rules of the
// specification that no case of the W3C suite covers. They are written in the
// suite's catalog format and run by the same code as TestXSD, but counted
// apart, so the published numbers stay those of the W3C suite. They are part
// of the repository: the test never skips, and every case has to pass.
//
// Run:  go test ./test/conformance/ -run TestLocalXSD -v

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalXSD(t *testing.T) {
	root := filepath.Join(repoRoot(), "test", "conformance", "localtests", "xsd")
	b, err := os.ReadFile(filepath.Join(root, "suite.xml"))
	if err != nil {
		t.Fatal(err)
	}
	var suite xsdSuite
	if err := unmarshalFOTS(b, &suite); err != nil {
		t.Fatalf("parse suite.xml: %v", err)
	}
	if len(suite.Refs) == 0 {
		t.Fatal("suite.xml names no test set")
	}
	for _, ver := range []string{"1.0", "1.1"} {
		pass, ran := 0, 0
		for _, ref := range suite.Refs {
			r := runXSDSet(filepath.Join(root, filepath.FromSlash(ref.Href)), ver, true)
			for _, f := range r.fails {
				t.Errorf("[%s] %s", ver, f)
			}
			// A case that was not judged (a file missing, a construct the
			// engine does not support) is an error here, not a skip.
			if r.fail+r.skip+r.unsup+r.queried > 0 {
				t.Errorf("[%s] %s: %d failed, %d skipped %v, %d unsupported, %d queried", ver, ref.Href, r.fail, r.skip, r.skipReasons, r.unsup, r.queried)
			}
			n := r.pass + r.fail + r.skip + r.unsup + r.queried
			if n == 0 {
				t.Errorf("[%s] %s: no case ran", ver, ref.Href)
			}
			pass, ran = pass+r.pass, ran+n
		}
		t.Logf("local XSD %s: %d/%d passed", ver, pass, ran)
	}
}
