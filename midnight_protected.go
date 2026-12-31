package lua

import (
	"fmt"
	"math"
)

// midnight: pcall and xpcall in a coroutine.
//
// Everywhere else they're LState.PCall: Go calls the function, and recovers from
// the error. A coroutine that yields returns from every Go function that's running
// its code though, so a PCall in between would be gone when it's resumed. So here
// they leave a frame on the call stack instead, with the function called on top of
// it, and it's threadRun that finishes them: when the function returns, or when it
// recovers from an error.
//
// The registers of such a frame are the handler (nil for pcall), the function,
// then its arguments. The function's results replace itself and its arguments, and
// the handler makes room for true or false.
//
// That's only possible for code run by threadRun itself. For what a Go function
// calls (ex. the function given to table.sort, or a metamethod) PCall is used, and
// it can't yield, see callGFunction.

// protectedCall is what pcall and xpcall return to have callGFunction do the call.
// (Any other negative number is a yield.)
const protectedCall = math.MinInt32

// canProtect returns whether the function that's running can return protectedCall.
func (ls *LState) canProtect() bool {
	return ls.nested == 0 && ls.Parent != nil
}

// isProtected returns whether a frame is one of these. Its Pc, which Go functions
// don't use, keeps the protectedBase to go back to.
func (cf *callFrame) isProtected() bool { return cf.Pc < 0 }

// callProtected calls the function pcall or xpcall was given, for the current
// frame. It returns true if execute has to return, as callGFunction does.
func callProtected(L *LState) bool {
	frame := L.currentFrame
	frame.Pc = -1 - L.protectedBase
	L.protectedBase = frame.LocalBase

	base := frame.LocalBase + 1
	lv := L.reg.Get(base)
	fn, meta := L.metaCall(lv)
	L.pushCallFrame(callFrame{
		Fn:         fn,
		Base:       base,
		LocalBase:  base + 1,
		ReturnBase: base,
		NArgs:      L.reg.Top() - base - 1,
		NRet:       MultRet,
		Parent:     frame,
	}, lv, meta)
	if fn.IsG && callGFunction(L, false) {
		return true
	}
	return L.currentFrame.Fn.IsG // (it has returned already)
}

// finishProtected returns from the pcall or xpcall of the current frame.
func finishProtected(L *LState) {
	frame := L.currentFrame
	L.protectedBase = -1 - frame.Pc
	frame.Pc = 0
	if L.reg.Get(frame.LocalBase) != LFalse { // (see catchProtected)
		L.reg.Set(frame.LocalBase, LTrue)
	}
	nret := frame.NRet
	if nret == MultRet {
		nret = L.reg.Top() - frame.LocalBase
	}
	L.reg.CopyRange(frame.ReturnBase, frame.LocalBase, -1, nret)
	L.popFrame()
}

// catchProtected unwinds to the innermost pcall or xpcall, with lv as the error. It
// returns false if there's none.
func catchProtected(L *LState, lv LValue) bool {
	if L.Parent == nil {
		return false
	}
	idx := L.stack.Sp() - 1
	for idx >= 0 && !L.stack.At(idx).isProtected() {
		idx--
	}
	if idx < 0 {
		return false
	}
	frame := L.stack.At(idx)
	if handler := L.reg.Get(frame.LocalBase); handler != LNil {
		// before unwinding, for debug.traceback
		L.currentFrame = L.stack.Last()
		L.Push(handler)
		L.Push(lv)
		if err := L.PCall(1, 1, nil); err == nil {
			lv = L.Get(-1)
		} else if aerr, ok := err.(*ApiError); ok {
			lv = aerr.Object
		}
	}
	L.closeUpvalues(frame.LocalBase)
	L.stack.SetSp(idx + 1)
	L.currentFrame = frame
	L.reg.SetTop(frame.LocalBase)
	L.reg.Push(LFalse)
	L.reg.Push(lv)
	return true
}

// threadRun runs a coroutine until it yields, returns or fails.
func threadRun(L *LState) {
	for threadStep(L) {
	}
}

// threadStep runs a coroutine up to where a pcall has to be finished. It returns
// false once the thread that resumed it continues.
func threadStep(L *LState) (again bool) {
	defer func() {
		if rcv := recover(); rcv != nil {
			again = threadError(L, rcv)
		}
	}()
	L.nested = 0
	L.currentFrame = L.stack.Last()
	switch {
	case L.currentFrame == nil:
		// the function has returned (it was a Go function, or `return pcall(f)`
		// or `return coroutine.yield()`), what's left is what it returned
		passToParent(L, L.reg.Top(), false)
		L.kill()
		return false
	case L.currentFrame.isProtected():
		finishProtected(L)
	default:
		L.mainLoop(L, nil)
	}
	return L.Parent != nil
}

func threadError(L *LState, rcv interface{}) (again bool) {
	var lv LValue
	if v, ok := rcv.(*ApiError); ok {
		lv = v.Object
	} else {
		lv = LString(fmt.Sprint(rcv))
	}
	if catchProtected(L, lv) {
		return true
	}
	parent := L.Parent
	if parent == nil {
		panic(rcv)
	}
	if L.wrapped {
		L.G.CurrentThread = parent
		L.Parent = nil
		L.kill()
		L.Push(lv)
		parent.Panic(L)
	} else {
		L.SetTop(0)
		L.Push(lv)
		switchToParentThread(L, 1, true, true)
	}
	return false
}

// passToParent goes back to the thread that resumed this one, with the top nargs
// values.
func passToParent(L *LState, nargs int, haserror bool) {
	parent := L.Parent
	if parent == nil {
		L.RaiseError("can not yield from outside of a coroutine")
	}
	L.G.CurrentThread = parent
	L.Parent = nil
	if !L.wrapped {
		parent.Push(LBool(!haserror))
	}
	L.XMoveTo(parent, nargs)
}

// resumeWith gives a coroutine that has yielded what the yield returns: as many
// values as the call wants.
func (ls *LState) resumeWith(push func()) {
	base := ls.reg.Top()
	push()
	if ls.yieldRet != MultRet {
		ls.reg.SetTop(base + ls.yieldRet)
	}
}
