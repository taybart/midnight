package lua

// midnight: tables start small (they grow as needed): most are small (ex.
// markup elements and their props), and gopher-lua's 32 slot defaults made
// each one allocate ~1-2KB.
const defaultArrayCap = 4
const defaultHashCap = 0

// smallKeys is the most keys a table finds a key in by scanning them. With more,
// it indexes them in a map: until then a scan is faster than hashing, and most
// tables never allocate a map.
const smallKeys = 8

// strField is a string key and its value (LNil if it was deleted: it keeps its
// place, like in keys).
type strField struct {
	key   string
	value value
}

type lValueArraySorter struct {
	L      *LState
	Fn     *LFunction
	Values []value
}

func (lv lValueArraySorter) Len() int {
	return len(lv.Values)
}

func (lv lValueArraySorter) Swap(i, j int) {
	lv.Values[i], lv.Values[j] = lv.Values[j], lv.Values[i]
}

func (lv lValueArraySorter) Less(i, j int) bool {
	if lv.Fn != nil {
		lv.L.Push(lv.Fn)
		lv.L.reg.PushV(lv.Values[i])
		lv.L.reg.PushV(lv.Values[j])
		lv.L.Call(2, 1)
		return lv.L.reg.PopV().truthy()
	}
	if a, b := lv.Values[i], lv.Values[j]; a.p == nil && b.p == nil {
		return a.num() < b.num()
	}
	return lessThan(lv.L, lv.Values[i].lv(), lv.Values[j].lv())
}

func newLTable(acap int, hcap int) *LTable {
	if acap < 0 {
		acap = 0
	}
	if hcap < 0 {
		hcap = 0
	}
	tb := &LTable{tableHash: noHash}
	tb.Metatable = LNil
	if acap != 0 {
		tb.array = make([]value, 0, acap)
	}
	if hcap != 0 {
		tb.fields = make([]strField, 0, hcap)
	}
	return tb
}

// Len returns length of this LTable without using __len.
func (tb *LTable) Len() int {
	if tb.array == nil {
		return 0
	}
	prevNil := true
	for i := len(tb.array) - 1; i >= 0; i-- {
		v := tb.array[i]
		if prevNil && !v.isNil() {
			return i + 1
		}
		prevNil = v.isNil()
	}
	return 0
}

// Append appends a given LValue to this LTable.
func (tb *LTable) Append(value LValue) {
	tb.checkWritable() // midnight: read-only tables
	if value == LNil {
		return
	}
	if tb.array == nil {
		tb.array = newArray()
	}
	if len(tb.array) == 0 || !tb.array[len(tb.array)-1].isNil() {
		tb.array = append(tb.array, ofLV(value))
	} else {
		i := len(tb.array) - 2
		for ; i >= 0; i-- {
			if !tb.array[i].isNil() {
				break
			}
		}
		tb.array[i+1] = ofLV(value)
	}
}

// Insert inserts a given LValue at position `i` in this table.
func (tb *LTable) Insert(i int, value LValue) {
	tb.checkWritable() // midnight: read-only tables
	if tb.array == nil {
		tb.array = newArray()
	}
	if i > len(tb.array) {
		tb.RawSetInt(i, value)
		return
	}
	if i <= 0 {
		tb.RawSet(LNumber(i), value)
		return
	}
	i -= 1
	tb.array = append(tb.array, vNil)
	copy(tb.array[i+1:], tb.array[i:])
	tb.array[i] = ofLV(value)
}

// MaxN returns a maximum number key that nil value does not exist before it.
func (tb *LTable) MaxN() int {
	if tb.array == nil {
		return 0
	}
	for i := len(tb.array) - 1; i >= 0; i-- {
		if !tb.array[i].isNil() {
			return i + 1
		}
	}
	return 0
}

// Remove removes from this table the element at a given position.
func (tb *LTable) Remove(pos int) LValue {
	tb.checkWritable() // midnight: read-only tables
	if tb.array == nil {
		return LNil
	}
	larray := len(tb.array)
	if larray == 0 {
		return LNil
	}
	i := pos - 1
	oldval := LNil
	switch {
	case i >= larray:
		// nothing to do
	case i == larray-1 || i < 0:
		oldval = tb.array[larray-1].lv()
		tb.array = tb.array[:larray-1]
	default:
		oldval = tb.array[i].lv()
		copy(tb.array[i:], tb.array[i+1:])
		tb.array[larray-1] = value{}
		tb.array = tb.array[:larray-1]
	}
	return oldval
}

// RawSet sets a given LValue to a given index without the __newindex metamethod.
// It is recommended to use `RawSetString` or `RawSetInt` for performance
// if you already know the given LValue is a string or number.
func (tb *LTable) RawSet(key LValue, value LValue) {
	tb.checkWritable() // midnight: read-only tables
	switch v := key.(type) {
	case LNumber:
		if isArrayKey(v) {
			if tb.array == nil {
				tb.array = newArray()
			}
			index := int(v) - 1
			alen := len(tb.array)
			switch {
			case index == alen:
				tb.array = append(tb.array, ofLV(value))
			case index > alen:
				for i := 0; i < (index - alen); i++ {
					tb.array = append(tb.array, vNil)
				}
				tb.array = append(tb.array, ofLV(value))
			case index < alen:
				tb.array[index] = ofLV(value)
			}
			return
		}
	case LString:
		tb.RawSetString(string(v), value)
		return
	}

	tb.RawSetH(key, value)
}

// RawSetInt sets a given LValue at a position `key` without the __newindex metamethod.
func (tb *LTable) RawSetInt(key int, value LValue) {
	tb.checkWritable() // midnight: read-only tables
	if key < 1 || key >= MaxArrayIndex {
		tb.RawSetH(LNumber(key), value)
		return
	}
	if tb.array == nil {
		tb.array = newArray()
	}
	index := key - 1
	alen := len(tb.array)
	switch {
	case index == alen:
		tb.array = append(tb.array, ofLV(value))
	case index > alen:
		for i := 0; i < (index - alen); i++ {
			tb.array = append(tb.array, vNil)
		}
		tb.array = append(tb.array, ofLV(value))
	case index < alen:
		tb.array[index] = ofLV(value)
	}
}

// RawSetString sets a given LValue to a given string index without the __newindex metamethod.
func (tb *LTable) RawSetString(key string, value LValue) {
	tb.checkWritable() // midnight: read-only tables
	if i := tb.findField(key); i >= 0 {
		tb.fields[i].value = ofLV(value)
	} else if value != LNil {
		tb.addField(key, ofLV(value))
	}
}

// findField returns a string key's index in fields, or -1.
func (tb *LTable) findField(key string) int {
	if tb.stridx != nil {
		if i, ok := tb.stridx[key]; ok {
			return int(i)
		}
		return -1
	}
	for i := range tb.fields {
		if tb.fields[i].key == key {
			return i
		}
	}
	return -1
}

// addField adds a string key that isn't in fields.
func (tb *LTable) addField(key string, value value) {
	i := len(tb.fields)
	tb.fields = append(tb.fields, strField{key, value})
	if tb.stridx != nil {
		tb.stridx[key] = int32(i)
	} else if i >= smallKeys {
		tb.hash().stridx = make(map[string]int32, cap(tb.fields))
		for i := range tb.fields {
			tb.stridx[tb.fields[i].key] = int32(i)
		}
	}
	if tb.ordered {
		tb.addKey(LString(key))
	}
}

// orderKeys fills in keys, every key of the hash part in the order they were
// added, which Next iterates in. Tables with only string keys have that order in
// fields, so it waits until Next, or another type of key, needs it. Deleted keys
// keep their place, so a table can be cleared while iterating it.
func (tb *LTable) orderKeys() {
	if tb.ordered {
		return
	}
	tb.ordered = true
	if len(tb.fields) > 0 {
		tb.hash().keys = make([]LValue, len(tb.fields), cap(tb.fields))
		for i := range tb.fields {
			tb.keys[i] = LString(tb.fields[i].key)
		}
	}
}

func (tb *LTable) addKey(key LValue) {
	if tb.k2i != nil {
		tb.k2i[key] = len(tb.keys)
	}
	tb.hash().keys = append(tb.keys, key)
}

// keyIndex returns key's position in keys (0 if it isn't there).
func (tb *LTable) keyIndex(key LValue) int {
	if tb.dict == nil {
		// only string keys: keys is in the same order as fields
		if s, ok := key.(LString); ok {
			return max(tb.findField(string(s)), 0)
		}
		return 0
	}
	if tb.k2i == nil && len(tb.keys) <= smallKeys {
		for i, k := range tb.keys {
			if k == key {
				return i
			}
		}
		return 0
	}
	tb.indexKeys()
	return tb.k2i[key]
}

// hasKey returns whether Next can continue from key: it's in the table, or was
// until it was set to nil.
func (tb *LTable) hasKey(key LValue) bool {
	if n, ok := key.(LNumber); ok && isArrayKey(n) && int(n) <= len(tb.array) {
		return true
	}
	if tb.RawGet(key) != LNil {
		return true
	}
	tb.orderKeys()
	i := tb.keyIndex(key)
	return i < len(tb.keys) && tb.keys[i] == key
}

// indexKeys builds k2i, the index of each key in keys. It's only needed with
// keys that aren't strings, once Next needs it or one is deleted: until then
// every key in keys is in the table, so a key is new if the table doesn't have it.
func (tb *LTable) indexKeys() {
	if tb.k2i != nil {
		return
	}
	tb.hash().k2i = make(map[LValue]int, len(tb.keys))
	for i, key := range tb.keys {
		tb.k2i[key] = i
	}
}

// RawSetH sets a given LValue to a given index without the __newindex metamethod.
func (tb *LTable) RawSetH(key LValue, value LValue) {
	tb.checkWritable() // midnight: read-only tables
	if s, ok := key.(LString); ok {
		tb.RawSetString(string(s), value)
		return
	}
	if tb.dict == nil {
		if value == LNil {
			return
		}
		tb.orderKeys()
		tb.hash().dict = make(map[LValue]LValue)
	}

	if value == LNil {
		// TODO tb.keys and tb.k2i should also be removed
		if _, ok := tb.dict[key]; ok {
			tb.indexKeys() // (so a deleted key keeps its place in keys)
			delete(tb.dict, key)
		}
		return
	}
	if tb.k2i != nil {
		if _, ok := tb.k2i[key]; !ok {
			tb.addKey(key)
		}
	} else if _, ok := tb.dict[key]; !ok {
		tb.hash().keys = append(tb.keys, key)
	}
	tb.dict[key] = value
}

// RawGet returns an LValue associated with a given key without __index metamethod.
func (tb *LTable) RawGet(key LValue) LValue {
	switch v := key.(type) {
	case LNumber:
		if isArrayKey(v) {
			if tb.array == nil {
				return LNil
			}
			index := int(v) - 1
			if index >= len(tb.array) {
				return LNil
			}
			return tb.array[index].lv()
		}
	case LString:
		return tb.RawGetString(string(v))
	}
	if tb.dict == nil {
		return LNil
	}
	if v, ok := tb.dict[key]; ok {
		return v
	}
	return LNil
}

// RawGetInt returns an LValue at position `key` without __index metamethod.
func (tb *LTable) RawGetInt(key int) LValue {
	if tb.array == nil {
		return LNil
	}
	index := int(key) - 1
	if index >= len(tb.array) || index < 0 {
		return LNil
	}
	return tb.array[index].lv()
}

// RawGet returns an LValue associated with a given key without __index metamethod.
func (tb *LTable) RawGetH(key LValue) LValue {
	if s, sok := key.(LString); sok {
		return tb.RawGetString(string(s))
	}
	if tb.dict == nil {
		return LNil
	}
	if v, ok := tb.dict[key]; ok {
		return v
	}
	return LNil
}

// RawGetString returns an LValue associated with a given key without __index metamethod.
func (tb *LTable) RawGetString(key string) LValue {
	if i := tb.findField(key); i >= 0 {
		return tb.fields[i].value.lv()
	}
	return LNil
}

// ForEach iterates over this table of elements, yielding each in turn to a given function.
func (tb *LTable) ForEach(cb func(LValue, LValue)) {
	if tb.array != nil {
		for i, v := range tb.array {
			if !v.isNil() {
				cb(LNumber(i+1), v.lv())
			}
		}
	}
	// (by index: cb may change the table)
	for i := 0; i < len(tb.fields); i++ {
		if f := tb.fields[i]; !f.value.isNil() {
			cb(LString(f.key), f.value.lv())
		}
	}
	if tb.dict != nil {
		for k, v := range tb.dict {
			if v != LNil {
				cb(k, v)
			}
		}
	}
}

// This function is equivalent to lua_next ( http://www.lua.org/manual/5.1/manual.html#lua_next ).
func (tb *LTable) Next(key LValue) (LValue, LValue) {
	init := false
	if key == LNil {
		key = LNumber(0)
		init = true
	}

	if init || key != LNumber(0) {
		if kv, ok := key.(LNumber); ok && isInteger(kv) && int(kv) >= 0 && kv < LNumber(MaxArrayIndex) {
			index := int(kv)
			if tb.array != nil {
				for ; index < len(tb.array); index++ {
					if v := tb.array[index]; !v.isNil() {
						return LNumber(index + 1), v.lv()
					}
				}
			}
			if tb.array == nil || index == len(tb.array) {
				tb.orderKeys()
				if len(tb.keys) == 0 {
					return LNil, LNil
				}
				key = tb.keys[0]
				if v := tb.RawGetH(key); v != LNil {
					return key, v
				}
			}
		}
	}

	tb.orderKeys()
	for i := tb.keyIndex(key) + 1; i < len(tb.keys); i++ {
		key := tb.keys[i]
		if v := tb.RawGetH(key); v != LNil {
			return key, v
		}
	}
	return LNil, LNil
}
