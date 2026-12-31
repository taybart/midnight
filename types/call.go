package types

import (
	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Functions: their types, what they return, and calls.

// lazyReturns is what a function without a return type returns.
type lazyReturns struct {
	done *returns
	step int
	busy bool
}

func (f *File) function(e *ast.FunctionExpr) Type {
	info := f.info.Funcs[e]
	if info == nil {
		return Any
	}
	fn := &Func{TypeParams: info.TypeParams, HasSelf: info.HasSelf, HasOverloads: info.HasOverloads}
	for i, p := range info.Params {
		name := p.Name
		if name == "" {
			name = "{}"
		}
		param := Param{Name: name, Type: f.param(info, i), HasDefault: p.Default != nil, IsInferred: p.Type == nil}
		if p.Name == "" {
			f.destructured(&param, info, i)
		}
		fn.Params = append(fn.Params, param)
	}
	if info.VarargType != nil {
		fn.Vararg = f.convert(info.VarargType)
	} else if info.IsVararg {
		fn.Vararg = Any
	}
	fn.rets = func() returns { return f.funcReturns(e, info) }
	return fn
}

func (f *File) funcReturns(e *ast.FunctionExpr, info *parse.FuncInfo) returns {
	if info.Return != nil {
		return f.convertReturns(info.Return)
	}
	l := f.returns[info]
	if l == nil {
		l = &lazyReturns{}
		f.returns[info] = l
	}
	if l.done != nil && (l.step == final || l.step == f.world.step) {
		return *l.done
	}
	if l.busy {
		return returns{rest: pending}
	}
	l.busy = true
	defer func() { l.busy = false }()

	all := []returns{}
	count := 0
	out := returns{}
	for _, exprs := range info.Returns {
		r := f.values(exprs)
		all = append(all, r)
		count = max(count, len(r.list))
		if r.rest != nil && r.rest != Type(pending) {
			out.rest = r.rest
		}
	}
	if count > 0 && !exits(e.Stmts) {
		all = append(all, returns{})
	}
	for i := range count {
		types := []Type{}
		for _, r := range all {
			types = append(types, r.at(i))
		}
		out.list = append(out.list, union(types...))
	}
	if len(info.Returns) == 0 && len(e.Stmts) > 0 {
		if _, ok := f.flowOf().ends[e]; !ok { // (ex. it always calls `error`)
			out.list = []Type{Never}
		}
	}
	l.done, l.step = &out, f.world.currentStep()
	return out
}

// exits checks whether the end of stmts can't be reached.
func exits(stmts []ast.Stmt) bool {
	if len(stmts) == 0 {
		return false
	}
	switch stmt := stmts[len(stmts)-1].(type) {
	case *ast.ReturnStmt:
		return true
	case *ast.DoBlockStmt:
		return exits(stmt.Stmts)
	case *ast.IfStmt:
		return exits(stmt.Then) && exits(stmt.Else)
	case *ast.WhileStmt:
		_, ok := stmt.Condition.(*ast.TrueExpr)
		return ok
	case *ast.FuncCallStmt:
		call, ok := stmt.Expr.(*ast.FuncCallExpr)
		if !ok {
			return false
		}
		name, ok := call.Func.(*ast.IdentExpr)
		return ok && name.Value == "error"
	}
	return false
}

// values returns the types of a list of expressions, where the last one can be
// many values.
func (f *File) values(exprs []ast.Expr) returns {
	r := returns{}
	for i, e := range exprs {
		if i == len(exprs)-1 {
			if last, ok := f.multiple(e); ok {
				return returns{list: append(r.list, last.list...), rest: last.rest}
			}
		}
		r.list = append(r.list, f.expr(e))
	}
	return r
}

// multiple returns the values of an expression that can have more (or less) than
// one.
func (f *File) multiple(e ast.Expr) (returns, bool) {
	if f.info.Casts[e] != nil {
		return returns{}, false
	}
	switch e := e.(type) {
	case *ast.FuncCallExpr:
		if !e.AdjustRet {
			return f.callReturns(e), true
		}
	case *ast.Comma3Expr:
		if !e.AdjustRet {
			return returns{rest: Any}, true
		}
	}
	return returns{}, false
}

// valueAt returns the type of value i of a list of expressions.
func (f *File) valueAt(exprs []ast.Expr, i int) Type {
	last := len(exprs) - 1
	if i <= last {
		return f.expr(exprs[i])
	}
	if last >= 0 {
		if r, ok := f.multiple(exprs[last]); ok {
			return r.at(i - last)
		}
	}
	return Nil
}

// funcOf returns the function in t, or nil.
func funcOf(t Type) *Func {
	for _, part := range partsOf(t) {
		switch t := expand(part).(type) {
		case *Func:
			return t
		case *Table:
			if t.calls != nil {
				return t.calls
			}
		}
	}
	return nil
}

// callee returns the function a call calls (nil if it isn't known), and what to
// add to the index of an argument for its parameter.
func (f *File) callee(call *ast.FuncCallExpr) (fn *Func, shift int) {
	if call.Receiver != nil {
		fn, shift = funcOf(f.field(f.expr(call.Receiver), call.Method)), 1
	} else {
		fn = funcOf(f.expr(call.Func))
	}
	if fn != nil && fn.HasSelf {
		shift--
	}
	return fn, shift
}

func (f *File) callReturns(call *ast.FuncCallExpr) returns {
	one := func(t Type) returns { return returns{list: []Type{t}} }
	if call.Element {
		return one(&Named{Name: "Element", file: f.module("midnight.markup"), span: f.module("midnight.markup").typeSpan("Element")})
	}
	if name := f.calledGlobal(call); name != "" && len(call.Args) > 0 {
		switch name {
		case "require":
			if s, ok := call.Args[0].(*ast.StringExpr); ok {
				if m := f.module(s.Value); m != nil {
					return one(m.Exports())
				}
			}
			return one(Any)
		case "setmetatable":
			return one(f.setmetatable(call))
		case "pcall":
			if fn := funcOf(f.expr(call.Args[0])); fn != nil {
				r := fn.returns()
				return returns{list: append([]Type{Boolean}, r.list...), rest: r.rest}
			}
		}
	}

	fn, shift := f.callee(call)
	if fn == nil {
		return returns{rest: Any}
	}
	r := fn.returns()
	if len(r.list) > 0 && f.alwaysReturns(call) {
		r.list = append([]Type{withoutNil(r.list[0])}, r.list[1:]...)
	}
	if len(fn.TypeParams) == 0 {
		return r
	}
	vars := f.arguments(call, fn, shift, -1)
	for i, arg := range call.Args {
		if _, ok := arg.(*ast.FunctionExpr); ok {
			unify(fn.param(i+shift), f.expr(arg), vars, 0)
		}
	}
	list := make([]Type, len(r.list))
	for i, t := range r.list {
		list[i] = bind(t, vars)
	}
	if r.rest != nil {
		r.rest = bind(r.rest, vars)
	}
	return returns{list: list, rest: r.rest}
}

// calledGlobal returns the name of the standard function called, or "".
func (f *File) calledGlobal(call *ast.FuncCallExpr) string {
	name, ok := call.Func.(*ast.IdentExpr)
	if !ok {
		return ""
	}
	if ref, ok := f.info.Refs[name]; ok && f.Symbols.Refs[ref].Decl >= 0 {
		return ""
	}
	return name.Value
}

// arguments works out a function's type parameters from a call's arguments,
// except the one at index skip and functions (whose parameters depend on them).
func (f *File) arguments(call *ast.FuncCallExpr, fn *Func, shift, skip int) map[string]Type {
	vars := newVars(fn)
	if shift == 1 && call.Receiver != nil && len(fn.Params) > 0 {
		unify(fn.Params[0].Type, f.expr(call.Receiver), vars, 0)
	}
	for i, arg := range call.Args {
		if _, ok := arg.(*ast.FunctionExpr); !ok && i != skip {
			unify(fn.param(i+shift), f.expr(arg), vars, 0)
		}
	}
	return vars
}

func newVars(fn *Func) map[string]Type {
	vars := map[string]Type{}
	for _, name := range fn.TypeParams {
		vars[name] = nil
	}
	return vars
}

// bind replaces the type parameters in t. The ones that aren't known are any.
func bind(t Type, vars map[string]Type) Type {
	all := map[string]Type{}
	for name, v := range vars {
		if v == nil {
			v = Any
		}
		all[name] = v
	}
	return substitute(t, all)
}

// setmetatable makes a table inherit from the metatable's `__index`, and returns
// it.
func (f *File) setmetatable(call *ast.FuncCallExpr) Type {
	t := f.expr(call.Args[0])
	if len(call.Args) < 2 {
		return t
	}
	table, ok := t.(*Table)
	if !ok || !table.inferred {
		return t
	}
	if class, ok := f.expr(call.Args[1]).(*ClassTable); ok {
		return &Instance{class.Class}
	}
	if table.parent == nil {
		table.parent = func() Type {
			if m := Find(f.expr(call.Args[1]), "__index"); m != nil {
				return m.Type()
			}
			return Any
		}
	}
	return t
}
