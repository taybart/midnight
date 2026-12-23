package lua

import "testing"

// Assigning several things at once uses the values from before any of them
// changed.
func TestMultipleAssignment(t *testing.T) {
	for _, c := range []struct{ code, want string }{
		{`a, b = b, a`, `2 1 3 nil nil`},
		{`a, b, c = c, a, b`, `3 1 2 nil nil`},
		{`a, b = a + b, a * 10`, `3 10 3 nil nil`},
		{`a, b = nil, a`, `nil 1 3 nil nil`},
		{`a, b = not a, a`, `false 1 3 nil nil`},
		{`a, b = a and b, b or a`, `2 2 3 nil nil`},
		{`a, b = a .. 'y', a .. 'z'`, `1y 1z 3 nil nil`},
		{`a, b, c = 0`, `0 nil nil nil nil`},
		{`a, b = 7, 8, 9`, `7 8 3 nil nil`},
		{`a = b, error == nil and a`, `2 2 3 nil nil`},
		{`a = nil, t[a]`, `nil 2 3 nil nil`},
		{`a, b = two()`, `7 8 3 nil nil`},
		{`a, b = b, two()`, `2 7 3 nil nil`},
		{`a, b = a + 5, get()`, `6 1 3 nil nil`},
		{`a, t[a] = 2, 'v'`, `2 2 3 v nil`},
		{`t[a], a = 'v', 2`, `2 2 3 v nil`},
		{`t[1], t[2], a = b, a, t[2]`, `nil 2 3 2 1`},
		{`t, t[1] = { 5 }, 6`, `1 2 3 5 nil`},
		{`up, a = a, up`, `9 2 3 nil nil`},
		{`glob, a = a, 4 b = glob`, `4 1 3 nil nil`},
	} {
		L := NewState()
		err := L.DoString(`
			local up = 9
			return (function()
				local a, b, c, t = 1, 2, 3, {}
				local function two() return 7, 8 end
				local function get() return a end
				` + c.code + `
				return table.concat({ tostring(a), tostring(b), tostring(c), tostring(t[1]), tostring(t[2]) }, ' ')
			end)()`)
		if err != nil {
			t.Errorf("%s: %v", c.code, err)
		} else if got := L.Get(-1).String(); got != c.want {
			t.Errorf("%s: got %s, want %s", c.code, got, c.want)
		}
		L.Close()
	}

	L := NewState()
	defer L.Close()
	if err := L.DoMidnightString(`
		local x, y = 0, 1
		for i = 1, 10 { x, y = y, x + y }
		return x`); err != nil {
		t.Fatal(err)
	}
	if got := L.Get(-1).String(); got != "55" {
		t.Errorf("fibonacci: got %s, want 55", got)
	}
}
