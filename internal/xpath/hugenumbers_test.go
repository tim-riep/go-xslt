package xpath

import (
	"strings"
	"testing"
)

// TestHugePositions passes integers beyond int64 (and beyond a 32-bit int) as
// positions, lengths, precisions and code points: they are farther than every
// place, on every platform. The conversion of such a float64 to an int gives
// the smallest one on amd64, which put insert-before's item in front.
func TestHugePositions(t *testing.T) {
	for _, n := range []string{"18446744073709551617", "4294967297", "2147483648"} {
		var cases []specCase
		for _, c := range [][2]string{
			{"string-join(insert-before(('1','2'), N, '3'))", "xs:string 123|"},
			{"string-join(insert-before(('1','2'), -N, '3'))", "xs:string 312|"},
			{"count(remove((1,2), N))", "xs:integer 2|"},
			{"array:get([1,2], N)", "!FOAY0001"},
			{"array:put([1,2], N, 3)", "!FOAY0001"},
			{"array:insert-before([1,2], N, 3)", "!FOAY0001"},
			{"array:remove([1,2], (1, N))", "!FOAY0001"},
			{"array:subarray([1,2], N)", "!FOAY0001"},
			{"array:subarray([1,2], 1, N)", "!FOAY0001"},
			{"array:subarray([1,2], 1, -N)", "!FOAY0002"},
			{"[1,2](N)", "!FOAY0001"},
			{"[1,2]?(N)", "!FOAY0001"},
			{"codepoints-to-string(N)", "!FOCH0001"},
			{"codepoints-to-string(-N)", "!FOCH0001"},
			{"substring('abc', -N, 2*N)", "xs:string abc|"},
			{"count(subsequence((1,2), -N, 2*N + 1))", "xs:integer 2|"},
			{"count((1,2)[N])", "xs:integer 0|"},
			{"count((1,2)[position() < N])", "xs:integer 2|"},
			{"count((1,2)[position() > -N])", "xs:integer 2|"},
			{"count((1 to 30)[position() mod N = 2])", "xs:integer 1|"},
			{"round(1.55, N)", "xs:decimal 1.55|"},
			{"round(155, -N)", "xs:integer 0|"},
			{"round-half-to-even(3.5e0, N)", "xs:double 3.5|"},
			{"empty(function-lookup(function-name(abs#1), N))", "xs:boolean true|"},
		} {
			cases = append(cases, specCase{strings.ReplaceAll(c[0], "N", n), c[1]})
		}
		specCheck(t, false, cases)
	}
}
