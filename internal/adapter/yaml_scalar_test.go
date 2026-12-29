package adapter

import "testing"

func TestYAMLScalar(t *testing.T) {
	for in, want := range map[string]string{
		"Plain words.":     "Plain words.",
		"é plain":          "é plain",
		"":                 `""`,
		"- a list":         `"- a list"`,
		"? a key":          `"? a key"`,
		"123":              `"123"`,
		"2026-01-01":       `"2026-01-01"`,
		"~":                `"~"`,
		"Null":             `"Null"`,
		"Off":              `"Off"`,
		"a: b":             `"a: b"`,
		"end ":             `"end "`,
		"say \"hi\" \\o":   `"say \"hi\" \\o"`,
		"one\r\ntwo\tx":    `"one\ntwo\u0009x"`,
		"bell\x07 \u2028x": `"bell\u0007 \u2028x"`,
	} {
		if got := YAMLScalar(in); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
}
