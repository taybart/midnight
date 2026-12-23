package lua

import (
	"math"
	"runtime"
	"testing"
)

// value relies on how Go lays out interfaces: every kind of LValue has to come
// back the same.
func TestValueLayout(t *testing.T) {
	L := NewState()
	defer L.Close()
	co, _ := L.NewThread()
	for _, v := range []LValue{
		LNil, LTrue, LFalse, LString(""), LString("a"), LString("a\x00b"), L.NewTable(),
		L.NewFunction(func(*LState) int { return 0 }), L.NewUserData(), co, LChannel(make(chan LValue)),
		LNumber(0), LNumber(1), LNumber(127), LNumber(128), LNumber(-1), LNumber(0.5), LNumber(1 << 53), LNumber(-1e300),
		LNumber(5e-324), LNumber(math.MaxFloat64), LNumber(math.Inf(1)), LNumber(math.Inf(-1)),
	} {
		for _, got := range []LValue{ofLV(v).lv(), ofLV(v).lvA(L.alloc)} {
			if got != v || got.Type() != v.Type() {
				t.Errorf("%v (%v) came back as %v (%v)", v, v.Type(), got, got.Type())
			}
		}
		if ofLV(v).truthy() != LVAsBool(v) || ofLV(v).isNil() != (v == LNil) || ofLV(v).isNum() != (v.Type() == LTNumber) {
			t.Errorf("%v (%v): wrong kind of value", v, v.Type())
		}
	}
	if n := ofLV(LNumber(math.NaN())).lv().(LNumber); n == n {
		t.Errorf("nan came back as %v", n)
	}
	if n := ofLV(LNumber(math.Copysign(0, -1))).lv().(LNumber); !math.Signbit(float64(n)) {
		t.Error("-0 lost its sign")
	}
	var table *LTable
	if !ofLV(nil).isNil() || !ofLV(table).isNil() {
		t.Error("a Go nil isn't nil")
	}
}

// Values in tables, upvalues, and coroutines survive the GC.
func TestValueGC(t *testing.T) {
	L := NewState()
	defer L.Close()
	L.SetGlobal("gc", L.NewFunction(func(*LState) int { runtime.GC(); return 0 }))
	if err := L.DoString(`
		local list, named, fs = {}, {}, {}
		for i = 1, 500 do
			list[i] = i % 3 == 0 and i / 7 or i % 3 == 1 and 's' .. i or { n = i }
			named['k' .. i] = i + 0.25
			local kept = { i / 3 }
			fs[i] = function() kept[1] = kept[1] + 1 return kept[1] end
			if i % 100 == 0 then gc() end
		end
		local co = coroutine.wrap(function(a) local t = { a / 3 } while true do gc() a = coroutine.yield(t[1] + a) end end)
		assert(co(1.5) == 2) gc() assert(co(2.5) == 3)
		for i = 1, 500 do
			local v = list[i]
			assert(i % 3 == 0 and v == i / 7 or i % 3 == 1 and v == 's' .. i or v.n == i)
			assert(named['k' .. i] == i + 0.25)
			assert(fs[i]() == i / 3 + 1)
		end`); err != nil {
		t.Error(err)
	}
}

// Math doesn't allocate, in locals, fields, lists, upvalues, or w/ math.max.
func TestMathAllocs(t *testing.T) {
	L := NewState()
	defer L.Close()
	if err := L.DoString(`
		local p, list, up = { x = 0.5 }, { 0.5, 1.5 }, 0.5
		return function()
			local a = 0.1
			for i = 1, 1000 do
				a = a * 1.0001 + i / 3 - (-a) % 7
				p.x = p.x + a
				list[2] = list[1] + p.x
				up = math.max(up, list[2]) + math.sqrt(a)
			end
		end`); err != nil {
		t.Fatal(err)
	}
	fn := L.Get(-1)
	L.Pop(1)
	if n := testing.AllocsPerRun(10, func() { L.CallByParam(P{Fn: fn}) }); n > 5 {
		t.Errorf("1000 rounds of math took %v allocations", n)
	}
}
