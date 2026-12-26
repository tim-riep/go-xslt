package xpath

import (
	"strings"
	"testing"
)

// TestFormatAndJSONCorrections: differences to another processor that the W3C
// texts settle.
func TestFormatAndJSONCorrections(t *testing.T) {
	for _, c := range []struct{ expr, want string }{
		// F&O 3.1 §9.8.4.1: "a" is a second presentation modifier after any first one.
		{`format-time(xs:time('00:00:00'),'[hwa] [hIa] [hWa] [haa] [hNna]')`, "twelve XII TWELVE l 12"},
		{`format-date(xs:date('2024-12-30'),'[MNa] [YIa]')`, "DECEMBER MMXXIV"},
		// F&O 3.1 §17.5.4: a text that ends too early is no JSON.
		{`json-to-xml('[')`, "!FOJS0001"},
		{`json-to-xml('[1')`, "!FOJS0001"},
		{`json-to-xml('{"a":[1]')`, "!FOJS0001"},
		{`json-to-xml('{"a":1', map{'escape':true()})`, "!FOJS0001"},
		{`string(json-to-xml('[1]'))`, "1"},
		// Serialization 3.1 §9: the number itself, and the codes of the method.
		{`serialize([12345678901234567890123, 1000000, 0.10], map{'method':'json'})`, "[12345678901234567890123,1000000,0.1]"},
		{`serialize((1,2), map{'method':'json'})`, "!SERE0023"},
		{`serialize([(1,2)], map{'method':'json'})`, "!SERE0023"},
		{`serialize([xs:double('NaN')], map{'method':'json'})`, "!SERE0020"},
		{`serialize([true#0], map{'method':'json'})`, "!SERE0021"},
	} {
		got, err := rxEval(c.expr)
		if code, bad := strings.CutPrefix(c.want, "!"); bad {
			if err == nil || !strings.Contains(err.Error(), code) {
				t.Errorf("%s = %q, %v, want %s", c.expr, got, err, code)
			}
		} else if err != nil || got != c.want {
			t.Errorf("%s = %q, %v, want %q", c.expr, got, err, c.want)
		}
	}
}
