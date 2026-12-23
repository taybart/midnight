package lua

import (
	"strings"
	"testing"
)

// error's level is whose line it reports: 1 is where error was called, 2 where
// the function that called it was.
func TestErrorLevel(t *testing.T) {
	L := NewState()
	defer L.Close()
	for _, c := range []struct{ level, want string }{
		{"", ":2: bad"}, {", 1", ":2: bad"}, {", 2", ":5: bad"}, {", 3", ":8: bad"}, {", 0", "bad"},
	} {
		err := L.DoString(`local function f(x)
  error('bad'` + c.level + `)
end
local function g()
  f(1)
end
_, msg = pcall(function()
  g()
end)`)
		if err != nil {
			t.Fatal(err)
		}
		got := L.GetGlobal("msg").String()
		if !strings.HasSuffix(got, c.want) || c.level == ", 0" && got != "bad" {
			t.Errorf("error('bad'%s): got %q, want %q", c.level, got, c.want)
		}
	}
}
