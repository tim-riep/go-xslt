package xpath

import "testing"

// Names in any script are names in patterns, with and without a union.
func TestPatternsWithForeignNames(t *testing.T) {
	for _, p := range []string{"文档", "文档|b", "a|文档", "文档/字[é]|ü", "é union b", "x[文档 union b]|c", "ä:字|b", "a字b|c", "(字|é)/b"} {
		pat, err := ParsePattern(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		_ = pat
	}
	for p, n := range map[string]int{"字 | é": 2, "字 union é union b": 3, "字": 1} {
		if got := len(splitTopLevelUnion(p)); got != n {
			t.Errorf("%s: %d parts, want %d", p, got, n)
		}
	}
}
