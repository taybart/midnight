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
func (tb *LTable) fieldAt(key string, hint *uint32) LValue {
	if i := tb.fieldIndexAt(key, hint); i >= 0 {
		return tb.fields[i].value
	}
	return LNil
}

// getFieldAt is getFieldString, trying the hint first. It returns nil (not
// LNil) if it needs an __index function or an error: getFieldString does those.
func (ls *LState) getFieldAt(obj LValue, key string, hint *uint32) LValue {
	for i := 0; i < MaxTableGetLoop; i++ {
		tb, ok := obj.(*LTable)
		if !ok {
			return nil
		}
		if v := tb.fieldAt(key, hint); v != LNil {
			return v
		}
		if tb.Metatable == LNil {
			return LNil
		}
		mt, ok := tb.Metatable.(*LTable)
		if !ok {
			return LNil
		}
		if obj = mt.RawGetString("__index"); obj == LNil {
			return LNil
		}
	}
	return nil
}

// setFieldAt sets a string key if it can be done without a metamethod, trying
// the hint first. It returns whether it did.
func (tb *LTable) setFieldAt(key string, value LValue, hint *uint32) bool {
	if tb.readOnly {
		return false
	}
	if i := tb.fieldIndexAt(key, hint); i >= 0 {
		if tb.fields[i].value == LNil && tb.Metatable != LNil {
			return false
		}
		tb.fields[i].value = value
		return true
	}
	if tb.Metatable != LNil {
		return false
	}
	if value != LNil {
		tb.addField(key, value)
	}
	return true
}
