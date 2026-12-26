package xpath

import (
	"strings"
	"testing"
)

// TestSigCatalogErrors: a line of a signature catalogue that is none is
// reported with its number and what is wrong, and no catalogue comes back; a
// host's catalogue (XSLT's functions) goes through the same reader.
func TestSigCatalogErrors(t *testing.T) {
	prefixes := map[string]string{"x": "urn:x"}
	for line, want := range map[string]string{
		`x:f`:                                            "no parameter list",
		`f($a as item()) as item()`:                      "has no prefix",
		`x:f($a as item() as item()`:                     "unbalanced parentheses",
		`x:f($a as item())`:                              "no return type",
		`y:f() as item()`:                                "unknown prefix",
		`x:f(a as item()) as item()`:                     "does not start with $",
		`x:f($a) as item()`:                              "has no type",
		`x:f($a as xs:none) as item()`:                   "unparsable type",
		`x:f(...) as item()`:                             "misplaced ...",
		`x:f($a as item(), ..., $b as item()) as item()`: "misplaced ...",
	} {
		set, err := parseSigCatalog("// a comment\n\nx:ok() as item()\n"+line, prefixes)
		if err == nil || set != nil || !strings.Contains(err.Error(), want) || !strings.HasPrefix(err.Error(), "line 4: ") {
			t.Errorf("%s: %v, %v, want line 4 and %q", line, set, err, want)
		}
	}
	set, err := parseSigCatalog("x:f($a as xs:integer, $b as item()*, ...) as item()\nx:g($a as item()) as item()\nx:g() as item()", prefixes)
	if err != nil {
		t.Fatal(err)
	}
	f, g := set["urn:x"]["f"], set["urn:x"]["g"]
	if f == nil || f.lo != 2 || f.hi != arityVariadic || g == nil || g.lo != 0 || g.hi != 1 {
		t.Errorf("f %+v, g %+v", f, g)
	}
}
