package lua

import (
	"math"
	"unsafe"
)

// midnight: value is how values are stored in registers, tables, upvalues, and
// constants. It's the two words of an LValue, except for numbers: those are right
// in it, w/ a nil pointer, so math doesn't allocate or follow pointers. Converting
// anything else to or from an LValue is free.
//
// This relies on how Go lays out interfaces (like allocator does), see
// TestValueLayout.
type value struct {
	p unsafe.Pointer // nil for numbers
	n uint64         // the number's bits, or the LValue's type word
}

type lvWords struct {
	tab uintptr // (always static data, the GC doesn't need to see it)
	p   unsafe.Pointer
}

func tabOf(v LValue) uint64 { return uint64((*lvWords)(unsafe.Pointer(&v)).tab) }

var (
	tabNumber = tabOf(LNumber(0))
	tabString = tabOf(LString(""))
	tabBool   = tabOf(LTrue)
	tabTable  = tabOf((*LTable)(nil))
	tabFunc   = tabOf((*LFunction)(nil))
	vNil      = value{(*lvWords)(unsafe.Pointer(&LNil)).p, tabOf(LNil)}
	vTrue     = ofLV(LTrue)
	vFalse    = ofLV(LFalse)
)

func ofLV(v LValue) value {
	w := (*lvWords)(unsafe.Pointer(&v))
	if w.p == nil { // a nil interface or pointer
		return vNil
	}
	if uint64(w.tab) == tabNumber {
		return value{nil, *(*uint64)(w.p)}
	}
	return value{w.p, uint64(w.tab)}
}

func ofNum(n LNumber) value    { return value{nil, math.Float64bits(float64(n))} }
func ofTable(tb *LTable) value { return value{unsafe.Pointer(tb), tabTable} }
func (v value) isNum() bool    { return v.p == nil }
func (v value) num() LNumber   { return LNumber(math.Float64frombits(v.n)) }
func (v value) isNil() bool    { return v.p == vNil.p }
func (v value) isString() bool { return v.n == tabString && v.p != nil }
func (v value) str() string    { return *(*string)(v.p) }

// box is lv for anything but a number.
func (v value) box() (l LValue) { *(*lvWords)(unsafe.Pointer(&l)) = lvWords{uintptr(v.n), v.p}; return }

func (v value) table() *LTable {
	if v.n == tabTable && v.p != nil {
		return (*LTable)(v.p)
	}
	return nil
}

func (v value) function() *LFunction {
	if v.n == tabFunc && v.p != nil {
		return (*LFunction)(v.p)
	}
	return nil
}

func (v value) truthy() bool {
	if v.p == nil {
		return true
	}
	if v.p == vNil.p {
		return false
	}
	return v.n != tabBool || *(*bool)(v.p)
}

// lv returns it as an LValue, which allocates for most numbers.
func (v value) lv() LValue {
	if v.p == nil {
		return numLV(v.num())
	}
	return v.box()
}

func numLV(n LNumber) LValue {
	if n >= 0 && n < preloadLimit && math.Float64bits(float64(n)) == math.Float64bits(float64(int64(n))) { // (not -0)
		return preloads[int(n)]
	}
	return n
}

// lvA is lv, w/ the state's allocator.
func (v value) lvA(al *allocator) LValue {
	if v.p == nil {
		return al.LNumber2I(v.num())
	}
	return v.box()
}

// numArg returns a function's argument if it's a number.
func (ls *LState) numArg(idx int) (LNumber, bool) {
	if idx > 0 {
		if reg := ls.currentLocalBase() + idx - 1; reg < ls.reg.top {
			if v := ls.reg.array[reg]; v.p == nil {
				return v.num(), true
			}
		}
	}
	return 0, false
}

func (tb *LTable) rawGetV(key value) value {
	if key.p == nil {
		n := key.num()
		if i := int(n); LNumber(i) == n && i > 0 && i < MaxArrayIndex {
			if i <= len(tb.array) {
				return tb.array[i-1]
			}
			return vNil
		}
	} else if key.n == tabString {
		if i := tb.findField(key.str()); i >= 0 {
			return tb.fields[i].value
		}
		return vNil
	}
	if tb.dict == nil {
		return vNil
	}
	if v, ok := tb.dict[key.lv()]; ok {
		return ofLV(v)
	}
	return vNil
}

func (tb *LTable) rawSetV(key, v value) {
	tb.checkWritable()
	if key.p == nil {
		n := key.num()
		if i := int(n); LNumber(i) == n && i > 0 && i < MaxArrayIndex {
			tb.setIndexV(i, v)
			return
		}
	} else if key.n == tabString {
		tb.setStringV(key.str(), v)
		return
	}
	tb.RawSetH(key.lv(), v.lv())
}

// setIndexV sets a key that belongs in the array.
func (tb *LTable) setIndexV(i int, v value) {
	if i <= len(tb.array) {
		tb.array[i-1] = v
		return
	}
	if tb.array == nil {
		tb.array = make([]value, 0, defaultArrayCap)
	}
	for len(tb.array) < i-1 {
		tb.array = append(tb.array, vNil)
	}
	tb.array = append(tb.array, v)
}

func (tb *LTable) setStringV(key string, v value) {
	if i := tb.findField(key); i >= 0 {
		tb.fields[i].value = v
	} else if !v.isNil() {
		tb.addField(key, v)
	}
}

// getFieldV is getField, for the VM.
func (ls *LState) getFieldV(obj, key value) value {
	for i := 0; i < MaxTableGetLoop; i++ {
		tb := obj.table()
		if tb == nil {
			break
		}
		if v := tb.rawGetV(key); !v.isNil() {
			return v
		}
		if tb.Metatable == LNil {
			return vNil
		}
		mt, ok := tb.Metatable.(*LTable)
		if !ok {
			return vNil
		}
		j := mt.findField("__index")
		if j < 0 || mt.fields[j].value.isNil() {
			return vNil
		}
		if mt.fields[j].value.function() != nil {
			break
		}
		obj = mt.fields[j].value
	}
	return ofLV(ls.getField(obj.lvA(ls.alloc), key.lvA(ls.alloc)))
}

func (ls *LState) setFieldV(obj, key, v value) {
	if tb := obj.table(); tb != nil && !tb.readOnly && (tb.Metatable == LNil || !tb.rawGetV(key).isNil()) &&
		(key.p == nil && key.num() == key.num() || key.isString()) {
		tb.rawSetV(key, v)
		return
	}
	ls.setField(obj.lvA(ls.alloc), key.lvA(ls.alloc), v.lvA(ls.alloc))
}

// nextV is Next, after the array part.
func (tb *LTable) nextV(key value) (value, value) {
	if tb.dict == nil && (key.p == nil || key.isNil() || key.n == tabString) {
		tb.orderKeys()
		i := 0
		if key.p != nil && !key.isNil() {
			i = tb.keyIndex(key.box()) + 1
		}
		for ; i < len(tb.fields); i++ {
			if v := tb.fields[i].value; !v.isNil() {
				return ofLV(tb.keys[i]), v
			}
		}
		return vNil, vNil
	}
	k, v := tb.Next(key.lv())
	return ofLV(k), ofLV(v)
}
func newArray() []value { return make([]value, 0, defaultArrayCap) }
