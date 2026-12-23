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
