package lua

import (
	"context"
	"strings"
	"sync"
	"testing"
)

// Code the VM has shortcuts for (see execute), in the cases where it can't take
// them.
const vmShortcuts = `
local function eq(a, b, what)
  if a ~= b then error(what .. ': got ' .. tostring(a) .. ', want ' .. tostring(b), 2) end
end

-- one instruction, keys at different places in each table
local function name(t) return t.name end
local big = {}
for i = 1, 20 do big['k' .. i] = i end
big.name = 'big'
local class = { name = 'class' }
local logged
local tables = {
  { { name = 'a' }, 'a' }, { { x = 1, y = 2, name = 'b' }, 'b' }, { big, 'big' }, { {}, nil },
  { setmetatable({}, { __index = class }), 'class' },
  { setmetatable({}, { __index = setmetatable({}, { __index = class }) }), 'class' },
  { setmetatable({}, { __index = function(_, k) return k .. '!' end }), 'name!' },
  { setmetatable({}, {}), nil },
}
for _ = 1, 3 do
  for i, t in ipairs(tables) do eq(name(t[1]), t[2], 'name ' .. i) end
end
eq(pcall(name, nil), false, 'index nil')
eq(pcall(name, 5), false, 'index a number')

local function set(t, v) t.name = v end
local plain = { z = 1 }
set(plain, 1) eq(plain.name, 1, 'set')
set(plain, nil) eq(plain.name, nil, 'delete')
set(plain, 2) eq(plain.name, 2, 'set again')
local proxy = setmetatable({}, { __newindex = function(_, k, v) logged = k .. v end })
set(proxy, 3) eq(rawget(proxy, 'name'), nil, '__newindex') eq(logged, 'name3', '__newindex')
local had = setmetatable({ name = 1 }, { __newindex = function() error('called') end })
set(had, 4) eq(had.name, 4, '__newindex with the key there')
eq(pcall(set, table.freeze({ name = 1 }), 2), false, 'set on a frozen table')

-- arithmetic and comparisons
eq('10' + 5, 15, 'string + number') eq(7 / 2, 3.5, 'div')
local mt = { __add = function() return 'add' end, __eq = function() return true end, __lt = function() return true end, __le = function() return false end }
local a, b = setmetatable({}, mt), setmetatable({}, mt)
eq(a + 1, 'add', '__add') eq(a == b, true, '__eq') eq(a < b, true, '__lt') eq(a <= b, false, '__le')
eq(a == nil, false, 'nil') eq(1 == '1', false, 'types') eq(0/0 == 0/0, false, 'nan') eq('a' < 'b', true, 'strings')
eq(pcall(function() return 1 < 'a' end), false, 'number < string')

-- comparisons and tests jump on their own, forward, back, or nowhere
local function branch(a, b)
  local out = {}
  if a == b then out[#out + 1] = '==' elseif a < b then out[#out + 1] = '<' else out[#out + 1] = '>' end
  if a ~= b then out[#out + 1] = '~=' end
  if a <= b and not (a == 2) or b == 9 then out[#out + 1] = 'mixed' end
  if a == b then end
  if a then else out[#out + 1] = 'never' end
  return table.concat(out, ' ')
end
eq(branch(1, 1), '== mixed', 'branch 1 1') eq(branch(1, 2), '< ~= mixed', 'branch 1 2')
eq(branch(2, 1), '> ~=', 'branch 2 1') eq(branch(2, 9), '< ~= mixed', 'branch 2 9')
local i, sum = 0, 0
while i < 10 do
  i = i + 1
  if i == 8 then break end
  repeat sum = sum + 1 until sum % 3 == 0 or sum > 15
end
eq(i, 8, 'while') eq(sum, 17, 'repeat')
local function pick(a, b, c) local x = a and b or c return x, a or b, a and b, not a end
local function picks(...) local r = { pick(...) } return tostring(r[1]) .. tostring(r[2]) .. tostring(r[3]) .. tostring(r[4]) end
eq(picks(1, 2, 3), '212false', 'and/or') eq(picks(nil, 2, 3), '32niltrue', 'and/or nil')
eq(picks(false, 2, 3), '32falsetrue', 'and/or false') eq(picks(1, false, 3), '31falsefalse', 'and/or, b false')
eq((a == b) and (a < b) and not (a <= b), true, 'metamethods')

-- lengths, and writes to lists
local function put(t, k, v) t[k] = v end
local function len(v) return #v end
local list = {}
for i = 1, 100 do list[#list + 1] = i * 2 end
eq(#list, 100, 'append') eq(list[1], 2, 'append') eq(list[100], 200, 'append')
put(list, 50, 'x') eq(list[50], 'x', 'write in a list') eq(len(list), 100, 'write in a list')
put(list, 100, nil) eq(len(list), 99, 'delete the last') put(list, 100, 1) eq(len(list), 100, 'put it back')
list[#list + 1] = nil eq(len(list), 100, 'append nil') list[#list + 1] = 'y' eq(list[101], 'y', 'append after nil')
local odd = { 1 }
put(odd, 0, 'zero') put(odd, -1, 'minus') put(odd, 1.5, 'half') put(odd, 4, 'gap') put(odd, '2', 'string')
eq(odd[0] .. odd[-1] .. odd[1.5] .. odd[4] .. odd['2'], 'zerominushalfgapstring', 'keys not next in a list')
eq(odd[2], nil, 'gap') eq(odd[3], nil, 'gap') put(odd, 2, 'two') eq(odd[2], 'two', 'fill the gap')
eq(pcall(put, odd, nil, 1), false, 'nil key') eq(pcall(put, odd, 0/0, 1), false, 'nan key')
eq(pcall(put, nil, 1, 1), false, 'write to nil') eq(pcall(put, table.freeze({ 1 }), 1, 2), false, 'write to a frozen list')
eq(pcall(put, table.freeze({ 1 }), 2, 2), false, 'append to a frozen list')
local wrote = {}
local watched = setmetatable({ 1 }, { __newindex = function(_, k, v) wrote[#wrote + 1] = k .. v end, __len = function() return 7 end })
put(watched, 1, 'a') put(watched, 2, 'b') eq(watched[1], 'a', 'no __newindex') eq(rawget(watched, 2), nil, '__newindex')
eq(table.concat(wrote), '2b', '__newindex') eq(len(watched), 7, '__len')
eq(len('héy'), 4, 'string length') eq(len(''), 0, 'string length') eq(len({}), 0, 'empty')
eq(pcall(len, 5), false, 'length of a number') eq(pcall(len, nil), false, 'length of nil')

-- pairs and ipairs
local t, seen = { 1, 2, nil, 4, a = 'x', [true] = 'y', b = 'z', [2.5] = 'w' }, {}
for k, v in pairs(t) do seen[#seen + 1] = tostring(k) .. tostring(v) end
eq(table.concat(seen, ' '), '11 22 44 ax truey bz 2.5w', 'pairs')
local n = 0
for k in pairs(t) do t[k] = nil n = n + 1 end
eq(n, 7, 'clearing') eq(next(t), nil, 'cleared')
n = 0
for i, v, extra in ipairs({ 5, 6, nil, 7 }) do n = n + i * v eq(extra, nil, 'extra') end
eq(n, 17, 'ipairs')
for k, v in pairs({}) do error('empty') end
for i in ipairs(setmetatable({}, { __index = { 1 } })) do error('ipairs is raw') end
local step, state, first = pairs({ q = 1 })
eq(step(state, first), 'q', 'calling the iterator')
eq(pcall(function() for _ in ipairs() do end end), false, 'no table')

-- iterating across a yield
local co = coroutine.wrap(function() for k, v in pairs({ 1, 2, c = 3 }) do coroutine.yield(k) end end)
eq(co(), 1, 'co') eq(co(), 2, 'co') eq(co(), 'c', 'co')
eq(('x'):rep(2) .. 1 .. 2 .. 3 .. 4 .. 5 .. 6 .. 7 .. 8 .. 9, 'xx123456789', 'long concat')
`

func TestVMShortcuts(t *testing.T) {
	for _, opts := range []Options{{}, {MinimizeStackMemory: true, CallStackSize: 256}} {
		for _, ctx := range []context.Context{nil, context.Background()} {
			L := NewState(opts)
			if ctx != nil {
				L.SetContext(ctx)
			}
			if err := L.DoString(vmShortcuts); err != nil {
				t.Error(err)
			}
			L.Close()
		}
	}
}

// States in different goroutines run the same compiled code (run with -race).
func TestVMSharedProto(t *testing.T) {
	L := NewState()
	defer L.Close()
	fn, err := L.Load(strings.NewReader(vmShortcuts), "shared")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			L := NewState()
			defer L.Close()
			for i := 0; i < 20; i++ {
				L.Push(L.NewFunctionFromProto(fn.Proto))
				if err := L.PCall(0, 0, nil); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// Assigning a call to a function's last parameter, and closures in a function's
// last register.
func TestMidnightCallIntoParameter(t *testing.T) {
	L := NewState()
	defer L.Close()
	if err := L.DoString(`
		local function half(n) n = (math.floor(n / 2)) return n end
		assert(half(10) == 5)
		local function name(v) v = (type(v)) return v end
		assert(name(1) == 'number')
		local function default(a, b) if b == nil then b = (type(a)) end return b end
		assert(default(1) == 'number' and default(1, 'x') == 'x')
		local function upper(s) s = (s:upper()) return s end
		assert(upper('q') == 'Q')
		local function outer(x)
			local function inner(a, b)
				if b == nil then b = ((function() if x > 1 then return x else return 0 end end)()) end
				return b
			end
			return inner(1)
		end
		assert(outer(7) == 7)
	`); err != nil {
		t.Error(err)
	}
}

// An error only closes the upvalues of the functions it ends.
func TestMidnightPCallUpvalues(t *testing.T) {
	L := NewState()
	defer L.Close()
	if err := L.DoString(`
		for name, protect in pairs({
			pcall = function(f) return pcall(f) end,
			xpcall = function(f) return xpcall(f, function(e) return e end) end,
			nested = function(f) return pcall(function() pcall(error, 'inner') f() end) end,
			table = function(f) return pcall(function() pcall(error, {}) f() end) end,
		}) do
			local x = 1
			local bump = function() x = x + 1 return x end
			local get
			assert(not protect(function()
				local y = 1
				get = function() y = y + 1 return y end
				bump()
				error('e')
			end), name)
			bump()
			assert(x == 3, name)
			x = 10
			assert(bump() == 11, name)
			-- (what the failed function made still works, and its registers are reused)
			local a, b, c, d, e = 0, 0, 0, 0, 0
			assert(get() == 2 and get() == 3 and a + b + c + d + e == 0, name)
		end
	`); err != nil {
		t.Error(err)
	}
}

// A jump closes the captured locals it leaves the scope of, and no others.
func TestMidnightJumpUpvalues(t *testing.T) {
	for _, tt := range []struct{ name, source string }{
		{"continue", `
			local n = 0
			local add = (v) -> { n += v }
			for i = 1, 4 {
				if i % 2 == 0 { continue }
				add(i)
			}
			add(100)
			assert(n == 104, n)
		`},
		{"continue, the loop's own locals", `
			local fs = {}
			for i = 1, 3 {
				local v = i * 10
				fs[i] = () -> { v += 1; return v }
				if i < 9 { continue }
				v = 0
			}
			assert(fs[1]() == 11 && fs[2]() == 21 && fs[3]() == 31 && fs[1]() == 12)
		`},
		{"break out of a nested block", `
			local f
			for i = 1, 3 {
				if i == 2 {
					local x = 5
					f = () -> x
					break
				}
			}
			local a, b, c, d, e, g = 1, 2, 3, 4, 6, 7
			assert(f() == 5, f())
		`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			L := NewState()
			defer L.Close()
			if err := L.DoMidnightString(tt.source); err != nil {
				t.Error(err)
			}
		})
	}

	for _, tt := range []struct{ name, source string }{
		{"goto backward", `
			local fs, i = {}, 0
			::top::
			local v = i
			fs[#fs + 1] = function() return v end
			i = i + 1
			if i < 3 then goto top end
			v = 9
			assert(fs[1]() == 0 and fs[2]() == 1 and fs[3]() == 9)
		`},
		{"break before the capture in the source", `
			local f
			for i = 1, 3 do
				local x = i
				::again::
				if f then break end
				f = function() return x end
				goto again
			end
			local a, b, c, d, e, g = 11, 12, 13, 14, 16, 17
			assert(f() == 1, f())
		`},
		{"goto in repeat", `
			local n = 0
			repeat
				local x = n
				local bump = function() x = x + 1 end
				if n < 5 then goto continue end
				::continue::
				bump()
				n = n + 1
			until x >= 3
			assert(n == 3, n)
		`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			L := NewState()
			defer L.Close()
			if err := L.DoString(tt.source); err != nil {
				t.Error(err)
			}
		})
	}
}
