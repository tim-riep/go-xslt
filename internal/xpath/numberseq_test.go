package xpath

import "testing"

func TestNumberInSequence(t *testing.T) {
	for _, c := range []struct {
		n     int64
		token string
		want  string
	}{
		{1, "あ", "あ"}, {48, "あ", "ん"}, {49, "あ", "ああ"}, {28, "ア", "フ"}, {78, "ア", "アホ"},
		{2, "い", "ろ"}, {47, "い", "す"}, {51, "イ", "イニ"}, {702, "イ", "カヒ"},
		{24, "Α", "Ω"}, {25, "α", "αα"},
		{702, "一", "七百二"}, {10000, "一", "一万"}, {1234567, "一", "百二十三万四千五百六十七"}, {99999999, "一", "九千九百九十九万九千九百九十九"},
		{20, "①", "⑳"}, {3, "⑴", "⑶"},
	} {
		if got, ok := NumberInSequence(c.n, c.token); !ok || got != c.want {
			t.Errorf("%d in %s: %s, %v, want %s", c.n, c.token, got, ok, c.want)
		}
	}
	for _, c := range []struct {
		n     int64
		token string
	}{{0, "あ"}, {-1, "一"}, {100000000, "一"}, {21, "①"}, {1, "あい"}, {1, "1"}, {1, "A"}, {1, "ß"}, {1, ""}} {
		if got, ok := NumberInSequence(c.n, c.token); ok {
			t.Errorf("%d in %q: %s", c.n, c.token, got)
		}
	}
	for expr, want := range map[string]string{
		"format-integer(28, 'ア')": "フ", "format-integer(-3, 'α')": "-γ", "format-integer(0, 'あ')": "0", "format-integer(21, '①')": "21",
		"format-date(xs:date('2020-03-28'), '[Y一]年[M一]月[D一]日')": "二千二十年三月二十八日",
		"format-date(xs:date('2020-03-28'), '[M①] [Dα] [M⒈]')":  "③ αδ ⒊",
		"format-date(xs:date('2020-03-28'), '[D①]')":            "28",
	} {
		p, err := Parse(expr)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Eval(&Context{})
		if err != nil || ToString(v) != want {
			t.Errorf("%s: %v, %v, want %s", expr, v, err, want)
		}
	}
}
