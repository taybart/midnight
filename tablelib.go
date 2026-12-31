package lua

import (
	"sort"
	"strings"
)

func OpenTable(L *LState) int {
	tabmod := L.RegisterModule(TabLibName, tableFuncs)
	L.Push(tabmod)
	return 1
}

var tableFuncs = map[string]LGFunction{
	"foreach":  tableForeach,
	"foreachi": tableForeachI,
	"getn":     tableGetN,
	"concat":   tableConcat,
	"insert":   tableInsert,
	"maxn":     tableMaxN,
	"remove":   tableRemove,
	"sort":     tableSort,
	// midnight: read-only tables (see midnight_readonly.go)
	"freeze":   tableFreeze,
	"isfrozen": tableIsFrozen,
}

func tableSort(L *LState) int {
	tbl := L.CheckTable(1)
	if tbl.readOnly { // midnight: read-only tables (sort swaps the array in place)
		L.RaiseError(errReadOnlyTable)
	}
	sorter := lValueArraySorter{L, nil, tbl.array}
	if L.GetTop() != 1 {
		sorter.Fn = L.CheckFunction(2)
	}
	sort.Sort(sorter)
	return 0
}

func tableGetN(L *LState) int {
	L.pushNumber(LNumber(L.CheckTable(1).Len()))
	return 1
}

func tableMaxN(L *LState) int {
	tbl := L.CheckTable(1)
	n := LNumber(tbl.MaxN())
	for k := range tbl.dict { // (not only the integers)
		if k, ok := k.(LNumber); ok && k > n && tbl.RawGet(k) != LNil {
			n = k
		}
	}
	L.pushNumber(n)
	return 1
}

func tableRemove(L *LState) int {
	tbl := L.CheckTable(1)
	if tbl.Len() == 0 { // (nothing, not even nil)
		return 0
	}
	if L.GetTop() == 1 {
		L.Push(tbl.Remove(-1))
	} else {
		L.Push(tbl.Remove(L.CheckInt(2)))
	}
	return 1
}

func tableConcat(L *LState) int {
	tbl := L.CheckTable(1)
	sep := LString(L.OptString(2, ""))
	i := L.OptInt(3, 1)
	j := L.OptInt(4, tbl.Len())
	if L.GetTop() == 3 {
		if i > tbl.Len() || i < 1 {
			L.Push(emptyLString)
			return 1
		}
	}
	i = intMax(intMin(i, tbl.Len()), 1)
	j = intMin(intMin(j, tbl.Len()), tbl.Len())
	if i > j {
		L.Push(emptyLString)
		return 1
	}
	// Built in Go, not by pushing every piece on the stack (which overflows
	// the registry for tables of more than a few thousand pieces, ex. a
	// rendered page).
	size := len(sep) * (j - i)
	for k := i; k <= j; k++ {
		if s, ok := tbl.RawGetInt(k).(LString); ok {
			size += len(s)
		}
	}
	var b strings.Builder
	b.Grow(size)
	for ; i <= j; i++ {
		v := tbl.RawGetInt(i)
		if !LVCanConvToString(v) {
			L.RaiseError("invalid value (%s) at index %d in table for concat", v.Type().String(), i)
		}
		b.WriteString(LVAsString(v))
		if i != j {
			b.WriteString(string(sep))
		}
	}
	L.Push(LString(b.String()))
	return 1
}

func tableInsert(L *LState) int {
	tbl := L.CheckTable(1)
	nargs := L.GetTop()
	if nargs != 2 && nargs != 3 {
		L.RaiseError("wrong number of arguments to 'insert'")
	}

	if L.GetTop() == 2 {
		tbl.Append(L.Get(2))
		return 0
	}
	tbl.Insert(int(L.CheckInt(2)), L.CheckAny(3))
	return 0
}

//

// midnight: foreach and foreachi are deprecated in Lua 5.1, but it has them.

func tableForeach(L *LState) int {
	tbl := L.CheckTable(1)
	fn := L.CheckFunction(2)
	for k, v := tbl.Next(LNil); k != LNil; k, v = tbl.Next(k) {
		if callForeach(L, fn, k, v) {
			return 1
		}
	}
	return 0
}

func tableForeachI(L *LState) int {
	tbl := L.CheckTable(1)
	fn := L.CheckFunction(2)
	n := tbl.Len()
	if v, ok := tbl.RawGetString("n").(LNumber); ok { // as table.getn has it
		n = numberInt(v)
	}
	for i := 1; i <= n; i++ {
		if callForeach(L, fn, LNumber(i), tbl.RawGetInt(i)) {
			return 1
		}
	}
	return 0
}

// callForeach returns whether the function returned something, which stops the loop
// and is left on the stack.
func callForeach(L *LState, fn *LFunction, k, v LValue) bool {
	L.Push(fn)
	L.Push(k)
	L.Push(v)
	L.Call(2, 1)
	if L.Get(-1) != LNil {
		return true
	}
	L.Pop(1)
	return false
}
