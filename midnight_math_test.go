package lua

import "testing"

func TestMathRandomseed(t *testing.T) {
	run := func(L *LState, source string) string {
		t.Helper()
		if err := L.DoString(source); err != nil {
			t.Fatal(err)
		}
		defer L.Pop(1)
		return L.Get(-1).String()
	}
	const roll = `local out = {}
		for i = 1, 5 do out[#out + 1] = math.random() .. ' ' .. math.random(1000) .. ' ' .. math.random(-50, 50) end
		return table.concat(out, ' ')`
	a, b := NewState(), NewState()
	defer a.Close()
	defer b.Close()

	if run(a, roll) == run(b, roll) {
		t.Error("states that aren't seeded should differ")
	}
	want := run(a, "math.randomseed(42) "+roll)
	if got := run(a, "math.randomseed(42) "+roll); got != want {
		t.Errorf("same seed: got %s, want %s", got, want)
	}
	if got := run(a, "math.randomseed(43) "+roll); got == want {
		t.Error("another seed should differ")
	}
	// other states don't affect it, and coroutines share it
	run(a, "math.randomseed(42) return 1")
	run(b, "math.randomseed(7) return math.random()")
	if got := run(a, "return coroutine.wrap(function() "+roll+" end)()"); got != want {
		t.Errorf("in a coroutine: got %s, want %s", got, want)
	}
}
