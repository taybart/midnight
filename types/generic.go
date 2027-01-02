package types

import (
	"maps"
	"slices"
	"strings"

	"github.com/taybart/midnight/ast"
)

// Type parameters: working out what they are from a call's arguments (unify),
// and replacing them (substitute).

// expand returns what a named type is declared as (and other types as they
// are).
func expand(t Type) Type {
	for range 20 { // (`type A = A`)
		n, ok := t.(*Named)
		if !ok {
			return t
		}
		if n.Name == "ClassNames" && n.file.IsBuiltin() && len(n.Args) == 1 {
			return classNames(n.Args[0])
		}
		t = n.file.typeOf(n.span)
		if len(n.span.Params) > 0 {
			vars := map[string]Type{}
			for i, name := range n.span.Params {
				vars[name] = Any
				if i < len(n.Args) {
					vars[name] = n.Args[i]
				}
			}
			t = substitute(t, vars)
		}
	}
	return Any
}

// classNames returns what `css(rules)` does: a string for each key of rules,
// except for at-rules (`['@keyframes x']`).
func classNames(rules Type) Type {
	t := &Table{}
	for _, m := range Members(rules) {
		if !strings.HasPrefix(m.Name, "@") {
			class := *m
			class.IsMethod = false
			class.value = lazy{world: m.value.world, eval: func() Type { return String }}
			t.Fields = append(t.Fields, &class)
		}
	}
	return t
}

// substitute replaces the type parameters in t.
func substitute(t Type, vars map[string]Type) Type {
	if len(vars) == 0 || t == nil {
		return t
	}
	each := func(types []Type) []Type {
		out := make([]Type, len(types))
		for i, t := range types {
			out[i] = substitute(t, vars)
		}
		return out
	}
	switch t := t.(type) {
	case *Var:
		if v, ok := vars[t.Name]; ok {
			return v
		}
	case *Union:
		return union(each(t.Types)...)
	case *Named:
		if len(t.Args) > 0 {
			return &Named{Name: t.Name, Args: each(t.Args), file: t.file, span: t.span}
		}
	case *Func:
		if slices.ContainsFunc(t.TypeParams, func(name string) bool { return vars[name] != nil }) {
			vars = maps.Clone(vars) // (its own ones, with the same name)
			for _, name := range t.TypeParams {
				delete(vars, name)
			}
		}
		out := *t
		out.Params = make([]Param, len(t.Params))
		for i, p := range t.Params {
			p.Type = substitute(p.Type, vars)
			out.Params[i] = p
		}
		out.Vararg = substitute(t.Vararg, vars)
		out.rets = func() returns {
			r := t.returns()
			return returns{list: each(r.list), rest: substitute(r.rest, vars)}
		}
		return &out
	case *Table:
		if t.inferred { // (can't have any)
			return t
		}
		out := &Table{Key: substitute(t.Key, vars), Value: substitute(t.Value, vars), isClass: t.isClass}
		for _, index := range t.indexes {
			out.indexes = append(out.indexes, [2]Type{substitute(index[0], vars), substitute(index[1], vars)})
		}
		if t.parent != nil {
			out.parent = func() Type { return substitute(t.parent(), vars) }
		}
		if t.calls != nil {
			out.calls = substitute(t.calls, vars).(*Func)
		}
		for _, m := range t.Fields {
			field := *m
			field.value = lazy{world: m.value.world, eval: func() Type { return substitute(m.Type(), vars) }}
			out.Fields = append(out.Fields, &field)
		}
		return out
	}
	return t
}

// unify finds the type parameters (the keys of vars) in param, given a value
// for it of type arg.
func unify(param, arg Type, vars map[string]Type, depth int) {
	if param == nil || arg == nil || depth > 6 {
		return
	}
	switch param := param.(type) {
	case *Var:
		if old, ok := vars[param.Name]; ok {
			if old == nil {
				vars[param.Name] = arg
			} else { // (with an any in it, it could be anything)
				vars[param.Name] = union(old, arg)
			}
		}
	case *Union: // (`T?`)
		arg = withoutNil(arg)
		for _, p := range param.Types {
			if p != Type(Nil) {
				unify(p, arg, vars, depth+1)
			}
		}
	case *Named:
		if n, ok := arg.(*Named); ok && n.span == param.span {
			for i := range min(len(n.Args), len(param.Args)) {
				unify(param.Args[i], n.Args[i], vars, depth+1)
			}
		} else if len(param.Args) > 0 {
			unify(expand(param), arg, vars, depth+1)
		}
	case *Func:
		if fn, ok := expand(arg).(*Func); ok {
			if len(fn.TypeParams) > 0 { // (`map(list, first)`: what first's are here)
				own := newVars(fn)
				for i := range min(len(fn.Params), len(param.Params)) {
					unify(fn.Params[i].Type, bind(param.Params[i].Type, vars), own, depth+1)
				}
				fn = bind(&Func{Params: fn.Params, rets: fn.rets}, own).(*Func)
			}
			for i := range min(len(fn.Params), len(param.Params)) {
				if fn.Params[i].Type != Type(Any) {
					unify(param.Params[i].Type, fn.Params[i].Type, vars, depth+1)
				}
			}
			got := fn.returns()
			for i, r := range param.returns().list {
				unify(r, got.at(i), vars, depth+1)
			}
		}
	case *Table:
		for _, part := range partsOf(arg) {
			if param.Value != nil {
				key, value := indexOf(part)
				if key != nil && param.Key != nil {
					unify(param.Key, key, vars, depth+1)
				}
				unify(param.Value, value, vars, depth+1)
			}
			for _, field := range param.Fields {
				if m := Find(part, field.Name); m != nil {
					unify(field.Type(), m.Type(), vars, depth+1)
				}
			}
		}
	}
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

/* Calls {{{ */

// What a function written in an argument takes depends on the type parameters, and
// what it returns can say what they are. So they're worked out from everything else
// first (inferValues), and then from functions, from left to right (inferFuncs).

// arguments works out a function's type parameters from a call's arguments, for the one
// at index skip (or -1 for all of them, without what functions return).
func (f *File) arguments(call *ast.FuncCallExpr, fn *Func, shift, skip int) map[string]Type {
	vars := newVars(fn)
	if shift == 1 && call.Receiver != nil && len(fn.Params) > 0 {
		unify(fn.Params[0].Type, f.expr(call.Receiver), vars, 0)
	}
	for i, arg := range call.Args {
		_, isTable := arg.(*ast.TableExpr)
		if i != skip || isTable && hasFunc(f, arg) {
			f.inferValues(fn.param(i+shift), arg, vars)
		}
		if r, ok := f.multiple(arg); ok && i == len(call.Args)-1 && i != skip { // (`f(g())`)
			for n := 1; n < len(r.list); n++ {
				unify(fn.param(i+shift+n), r.list[n], vars, 0)
			}
		}
	}
	for i := range max(skip, 0) {
		f.inferFuncs(fn.param(i+shift), call.Args[i], vars)
	}
	return vars
}

// inferValues finds type parameters in param from e, without the functions in it.
func (f *File) inferValues(param Type, e ast.Expr, vars map[string]Type) {
	e = unfreeze(e)
	if !hasFunc(f, e) {
		unify(param, f.expr(e), vars, 0)
	} else if table, ok := e.(*ast.TableExpr); ok {
		eachField(param, table, func(t Type, value ast.Expr) { f.inferValues(t, value, vars) })
	}
}

// inferFuncs finds the rest of them, from the functions in e.
func (f *File) inferFuncs(param Type, e ast.Expr, vars map[string]Type) {
	e = unfreeze(e)
	if !hasFunc(f, e) {
		return
	}
	table, ok := e.(*ast.TableExpr)
	if _, isVar := param.(*Var); !ok || isVar {
		unify(param, f.expr(e), vars, 0)
		return
	}
	eachField(param, table, func(t Type, value ast.Expr) { f.inferFuncs(t, value, vars) })
}

// eachField calls do with each value in a table constructor, and its type in t.
func eachField(t Type, e *ast.TableExpr, do func(Type, ast.Expr)) {
	for _, part := range partsOf(t) {
		table, ok := expand(part).(*Table)
		if !ok {
			continue
		}
		for _, field := range e.Fields {
			if field.Key == nil {
				do(table.valueFor(Number), field.Value)
			} else if key, ok := field.Key.(*ast.StringExpr); !ok {
				do(table.Value, field.Value)
			} else if m := Find(table, key.Value); m != nil {
				do(m.Type(), field.Value)
			} else {
				do(table.valueFor(String), field.Value)
			}
		}
	}
}

// hasFunc reports whether e is a function, or has one in it that e's type depends on.
func hasFunc(f *File, e ast.Expr) bool {
	if f.info.Casts[e] != nil {
		return false
	}
	has := func(e ast.Expr) bool { return hasFunc(f, unfreeze(e)) }
	if slices.ContainsFunc(f.info.Choices[e], has) {
		return true
	}
	switch e := e.(type) {
	case *ast.FunctionExpr:
		return true
	case *ast.LogicalOpExpr:
		return has(e.Lhs) || has(e.Rhs)
	case *ast.TableExpr:
		return f.info.Classes[e] == nil && slices.ContainsFunc(e.Fields, func(field *ast.Field) bool { return has(field.Value) })
	}
	return false
}

/* }}} */
