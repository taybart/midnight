package lint

import "testing"

func TestIgnores(t *testing.T) {
	const text = `a() -- midnight-lint: ignore
b() ---@diagnostic disable-line
c() -- why ---@diagnostic disable-line: nil, type
---@diagnostic disable-next-line: need-check-nil
d()
--- @diagnostic disable-next-line
e()
f() ---@diagnostic disable-line: typo
print('@diagnostic disable-line')
`
	ignored := Ignores(text)
	for _, test := range []struct {
		line int
		rule string
		want bool
	}{
		{1, "nil", true}, {2, "nil", true}, {3, "nil", true}, {3, "type", true}, {3, "arguments", false},
		{4, "nil", false}, {5, "nil", true}, {5, "type", false}, {6, "nil", false}, {7, "type", true},
		{8, "nil", false}, {9, "nil", false},
	} {
		if got := ignored.Has(test.line, test.rule); got != test.want {
			t.Errorf("line %d, %s: got %v", test.line, test.rule, got)
		}
	}
	file := Ignores("a()\n---@diagnostic disable: nil\nb()\n")
	if !file.Has(1, "nil") || !file.Has(3, "nil") || file.Has(3, "type") {
		t.Error("whole file")
	}
}
