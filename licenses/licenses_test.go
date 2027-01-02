package licenses

import "testing"

// Every entry names an embedded license file, and no dependency is listed twice.
func TestEntriesHaveTheirLicense(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range All() {
		if seen[e.Name] {
			t.Errorf("%s is listed twice", e.Name)
		}
		seen[e.Name] = true
		if e.Text() == "" {
			t.Errorf("%s: license file %s missing or empty", e.Name, e.path)
		}
		if e.License == "" || e.Kind == "" {
			t.Errorf("%s: License and Kind are required", e.Name)
		}
	}
	if (Entry{path: "none"}).Text() != "" {
		t.Error("a file that is not there has a text")
	}
}
