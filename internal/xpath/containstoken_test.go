package xpath

import "testing"

// The codepoint collation named explicitly is the default one (F&O 3.1
// §5.3.1); contains-token took it for a collation without a comparison.
func TestContainsTokenCodepointCollation(t *testing.T) {
	const uri = "'http://www.w3.org/2005/xpath-functions/collation/codepoint'"
	for x, want := range map[string]bool{
		"contains-token('red green', 'green', " + uri + ")":        true,
		"contains-token('red green', 'Green', " + uri + ")":        false,
		"contains-token(('red', ' blue '), ' blue ', " + uri + ")": true,
		"contains-token((), 'red', " + uri + ")":                   false,
		"contains-token('red', '', " + uri + ")":                   false,
	} {
		p, err := Parse(x)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := p.Eval(&Context{}); err != nil || ToBool(got) != want {
			t.Errorf("%s: %v %v, want %v", x, got, err, want)
		}
	}
}
