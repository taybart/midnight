package types

import (
	"strconv"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

/* Declarations {{{ */

// Decl returns the type of the name declared at index i of the file's symbols.
func (f *File) Decl(i int) Type { return f.decls[i].get() }

func (f *File) declType(i int) Type {
	d := &f.info.Decls[i]
	if d.Key == "" && d.Item == 0 {
		t := f.declValue(d)
		if d.Type != nil {
			return t
		}
		return f.world.withAssigned(t, f.assigned[i])
	}
	t := f.declValue(d)
	if d.Key != "" {
		t = f.field(t, d.Key)
	} else {
		t = f.item(t, d.Item)
	}
	if f.world.Check {
		return f.world.withAssigned(t, f.assigned[i])
	}
	return t
}

// declValue returns the type of a declaration's value (for a destructure, all
// of it).
func (f *File) declValue(d *parse.DeclInfo) Type {
	if d.Type != nil && d.Kind != parse.DeclParam {
		return f.convert(d.Type)
	}
	switch d.Kind {
	case parse.DeclValue:
		return f.valueAt(d.Values, d.Index)
	case parse.DeclCount:
		return Number
	case parse.DeclLoop:
		return f.loopValue(d.Values, d.Index)
	case parse.DeclParam:
		if d.Index >= 0 {
			t := f.param(d.Func, d.Index)
			if d.Index < len(d.Func.Params) && d.Func.Params[d.Index].Default != nil {
				return withoutNil(t)
			}
			return t
		}
		if d.Func.VarargType != nil {
			return &Table{Key: Number, Value: f.convert(d.Func.VarargType)}
		}
		return &Table{Key: Number, Value: Any}
	}
	return Any
}

// loopValue returns the type of variable i of `for ... in values`.
func (f *File) loopValue(values []ast.Expr, i int) Type {
	fn := funcOf(f.valueAt(values, 0))
	if fn == nil {
		return Any
	}
	r := fn.returns()
	t := r.at(i)
	if len(fn.TypeParams) > 0 { // (`in next, t`)
		vars := newVars(fn)
		if len(fn.Params) > 0 {
			unify(fn.Params[0].Type, f.valueAt(values, 1), vars, 0)
		}
		t = bind(t, vars)
	}
	if i == 0 {
		return withoutNil(t) // (nil ends the loop)
	}
	return t
}

// param returns the type of a function's parameter.
func (f *File) param(fn *parse.FuncInfo, i int) Type {
	if i >= len(fn.Params) { // (still being parsed, before an error)
		return Any
	}
	p := fn.Params[i]
	if p.Type != nil {
		return f.convert(p.Type)
	}
	if expected := f.expected[f.funcs[fn]]; expected != nil {
		if want := funcOf(expected()); want != nil {
			if fn.HasSelf && !want.HasSelf {
				i++
			}
			if t := want.param(i); t != Type(Any) {
				return t
			}
		}
	}
	if p.Default != nil && !f.world.Check { // (a call can pass something else)
		if t := f.expr(p.Default); t != Type(Nil) {
			return t
		}
	}
	return Any
}

func (t *Func) param(i int) Type {
	switch {
	case i < 0:
		return Any
	case i < len(t.Params):
		return t.Params[i].Type
	case t.Vararg != nil:
		return t.Vararg
	}
	return Any
}

/* }}} */

/* Expressions {{{ */

// expr returns the type of an expression.
func (f *File) expr(e ast.Expr) Type {
	l := f.exprs[e]
	if l == nil {
		value := f.lazy(func() Type { return f.infer(e) })
		l = &value
		f.exprs[e] = l
	}
	return l.get()
}

func (f *File) infer(e ast.Expr) Type {
	if t := f.info.Casts[e]; t != nil {
		return f.convert(t)
	}
	if values, ok := f.info.Choices[e]; ok {
		types := make([]Type, len(values))
		for i, value := range values {
			types[i] = f.expr(value)
		}
		return union(types...)
	}
	if self := f.info.Selfs[e]; self != nil {
		return f.self(self)
	}
	if class := f.info.Supers[e]; class != nil {
		if class.Parent == nil {
			return Any
		}
		return f.expr(class.Parent)
	}
	if ref, ok := f.info.Refs[e]; ok {
		if r := f.Symbols.Refs[ref]; r.Decl >= 0 {
			return f.narrowed(e, f.Decl(r.Decl))
		} else if m := f.global(r.Name); m != nil {
			return f.narrowed(e, m.Type())
		}
		return Any
	}

	switch e := e.(type) {
	case *ast.NilExpr:
		return Nil
	case *ast.TrueExpr, *ast.FalseExpr, *ast.RelationalOpExpr, *ast.UnaryNotOpExpr:
		return Boolean
	case *ast.NumberExpr, *ast.UnaryLenOpExpr:
		return Number
	case *ast.StringExpr:
		return String
	case *ast.StringConcatOpExpr:
		return f.operator(String, e.Lhs, e.Rhs)
	case *ast.ArithmeticOpExpr:
		return f.operator(Number, e.Lhs, e.Rhs)
	case *ast.UnaryMinusOpExpr:
		return f.operator(Number, e.Expr)
	case *ast.LogicalOpExpr:
		lhs, rhs := f.expr(e.Lhs), f.expr(e.Rhs)
		if e.Operator == "and" {
			return union(falsy(lhs), rhs)
		}
		return union(truthy(lhs), rhs)
	case *ast.IdentExpr: // (made by the parser)
		if e.Value == "_MODULE" {
			return f.Exports()
		}
		if isTmp(e.Value) {
			if alias := f.flowOf().aliases[e.Value]; alias != nil {
				return f.expr(alias)
			}
			return Any
		}
		if m := f.world.std().globals[e.Value]; m != nil {
			return m.Type()
		}
	case *ast.AttrGetExpr:
		return f.narrowed(e, f.attr(e))
	case *ast.TableExpr:
		return f.table(e)
	case *ast.FunctionExpr:
		return f.function(e)
	case *ast.FuncCallExpr:
		return f.callReturns(e).at(0)
	}
	return Any
}

// operator returns the result of an operator, t, unless an operand could have a
// metamethod for it.
func (f *File) operator(t Type, operands ...ast.Expr) Type {
	for _, e := range operands {
		for _, part := range partsOf(f.expr(e)) {
			switch expand(part).(type) {
			case *Table, *Instance, *ClassTable:
				return Any
			}
		}
	}
	return t
}

func (f *File) self(self *parse.SelfInfo) Type {
	switch {
	case self.Class != nil:
		return &Instance{f.classes[self.Class]}
	case self.Receiver != nil:
		return f.expr(self.Receiver)
	}
	return instanceOf(f.expr(self.Table))
}

// attr returns the type of `object.key` or `object[key]`.
func (f *File) attr(e *ast.AttrGetExpr) Type {
	object := f.expr(e.Object)
	switch key := e.Key.(type) {
	case *ast.StringExpr:
		return f.field(object, key.Value)
	case *ast.NumberExpr:
		if n, err := strconv.Atoi(key.Value); err == nil {
			return f.item(object, n)
		}
	}
	if key := f.expr(e.Key); key == Type(String) || key == Type(Number) {
		var types []Type
		for _, part := range partsOf(object) {
			table, ok := expand(part).(*Table)
			if !ok || table.inferred {
				return f.item(object, 0)
			}
			if value := table.valueFor(key); value != nil {
				types = append(types, value)
			}
		}
		if len(types) > 0 {
			return union(types...)
		}
	}
	return f.item(object, 0)
}

// field returns the type of a field, in any of the types in t.
func (f *File) field(t Type, name string) Type {
	var types []Type
	for _, part := range partsOf(t) {
		if m := Find(part, name); m != nil {
			types = append(types, m.Type())
		} else if table, ok := expand(part).(*Table); ok {
			if value := table.valueFor(String); value != nil {
				types = append(types, value)
			}
		} else if part == Type(Any) {
			types = append(types, Any)
		}
	}
	if len(types) == 0 {
		return Any
	}
	return union(types...)
}

// item returns the type of the value at number n (or at a key that isn't known,
// for 0).
func (f *File) item(t Type, n int) Type {
	var types []Type
	for _, part := range partsOf(t) {
		table, ok := expand(part).(*Table)
		if !ok {
			continue
		}
		if value := positional(table, n); value != nil {
			types = append(types, value())
		} else if value := table.valueFor(&Literal{Value: strconv.Itoa(n)}); value != nil && n > 0 {
			types = append(types, value)
		} else if _, value := indexOf(table); value != nil {
			types = append(types, value)
		}
	}
	if len(types) == 0 {
		return Any
	}
	return union(types...)
}

// positional returns item n of a list made by a table constructor, or nil.
func positional(t *Table, n int) func() Type {
	for _, item := range t.items {
		if item.key == nil {
			if n--; n == 0 {
				return item.value
			}
		}
	}
	return nil
}

// unfreeze returns the table a const's table constructor was wrapped to freeze.
func unfreeze(e ast.Expr) ast.Expr {
	if call, ok := e.(*ast.FuncCallExpr); ok && len(call.Args) == 1 && isLibCall(call, "table", "freeze") {
		if table, ok := call.Args[0].(*ast.TableExpr); ok {
			return table
		}
	}
	return e
}

func (f *File) table(e *ast.TableExpr) Type {
	if class := f.info.Classes[e]; class != nil {
		return &ClassTable{f.classes[class]}
	}
	if t := f.tables[e]; t != nil {
		return t
	}
	t := &Table{inferred: true, world: f.world}
	f.tables[e] = t
	for _, field := range e.Fields {
		expr := unfreeze(field.Value)
		value := func() Type { return f.expr(expr) }
		if field.Key == nil {
			t.items = append(t.items, tableItem{value: value})
			continue
		}
		key, ok := field.Key.(*ast.StringExpr)
		if !ok {
			t.items = append(t.items, tableItem{key: func() Type { return f.expr(field.Key) }, value: value})
			continue
		}
		m := &Member{Name: key.Value, IsMethod: f.hasSelf(expr), value: f.lazy(value)}
		if at := f.fields[expr]; at != nil {
			m.File, m.Start, m.End = f, at.Start, at.End
		}
		t.Fields = append(t.Fields, m)
	}
	return t
}

/* }}} */
