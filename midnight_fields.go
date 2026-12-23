package lua

import (
	"sync/atomic"
	"unsafe"
)

// midnight: finding string keys without hashing them. An instruction like
// `x.name` usually finds name at the same index in fields every time, even in
// different tables (ex. objects made by the same code), so it remembers the
// index, its hint.

// sameString compares strings that are usually the same one in memory, since
// most keys are constants.
func sameString(a, b string) bool {
	return len(a) == len(b) && (unsafe.StringData(a) == unsafe.StringData(b) || a == b)
}

// fieldIndexAt is findField, trying the hint first.
func (tb *LTable) fieldIndexAt(key string, hint *uint32) int {
	if i := int(atomic.LoadUint32(hint)); i < len(tb.fields) && sameString(tb.fields[i].key, key) {
		return i
	}
	i := tb.findField(key)
	if i >= 0 {
		atomic.StoreUint32(hint, uint32(i))
	}
	return i
}

// fieldAt is RawGetString, trying the hint first.
func (tb *LTable) fieldAt(key string, hint *uint32) value {
	if i := tb.fieldIndexAt(key, hint); i >= 0 {
		return tb.fields[i].value
	}
	return vNil
}

// getFieldAt is getFieldString, trying the hint first. ok is false if it needs an
// __index function or an error: getFieldString does those.
func (ls *LState) getFieldAt(obj value, key string, hint *uint32) (v value, ok bool) {
	for i := 0; i < MaxTableGetLoop; i++ {
		tb := obj.table()
		if tb == nil {
			return value{}, false
		}
		if v := tb.fieldAt(key, hint); !v.isNil() {
			return v, true
		}
		if tb.Metatable == LNil {
			return vNil, true
		}
		mt, ok := tb.Metatable.(*LTable)
		if !ok {
			return vNil, true
		}
		j := mt.findField("__index")
		if j < 0 || mt.fields[j].value.isNil() {
			return vNil, true
		}
		obj = mt.fields[j].value
	}
	return value{}, false
}

// setFieldAt sets a string key if it can be done without a metamethod, trying
// the hint first. It returns whether it did.
func (tb *LTable) setFieldAt(key string, value value, hint *uint32) bool {
	if tb.readOnly {
		return false
	}
	if i := tb.fieldIndexAt(key, hint); i >= 0 {
		if tb.Metatable != LNil && tb.fields[i].value.isNil() {
			return false
		}
		tb.fields[i].value = value
		return true
	}
	if tb.Metatable != LNil {
		return false
	}
	if !value.isNil() {
		tb.addField(key, value)
	}
	return true
}
