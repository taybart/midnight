package types

import (
	"github.com/taybart/midnight/ast"
)

// setExpected finds what expressions have to be, from where they're used: an
// argument is the parameter's type, for example. It says what the parameters of
// a function without annotations are, and what can be completed in a table
// constructor or string.
func (f *File) setExpected() {
	for _, d := range f.info.Decls {
		if d.Type != nil && d.Index >= 0 && d.Index < len(d.Values) {
			f.expect(d.Values[d.Index], func() Type { return f.convert(d.Type) })
		}
	}
	for expr, t := range f.info.Casts {
		f.expect(expr, func() Type { return f.convert(t) })
	}
	for _, a := range f.info.Assigns {
		if a.Index < len(a.Values) {
			f.expect(a.Values[a.Index], func() Type { return f.expr(a.Target) })
		}
	}
	for _, class := range f.info.Classes {
		for _, m := range class.Members {
			if m.Type != nil && m.Value != nil {
				f.expect(m.Value, func() Type { return f.convert(m.Type) })
			}
		}
	}
	for expr, info := range f.info.Funcs {
		for _, p := range info.Params {
			if p.Type != nil && p.Default != nil {
				f.expect(p.Default, func() Type { return f.convert(p.Type) })
			}
		}
		for _, exprs := range info.Returns {
			for i, e := range exprs {
				f.expect(e, func() Type { return f.expectedReturn(expr, i) })
			}
		}
	}
	for _, call := range f.info.Calls {
		for i, arg := range call.Args {
			f.expect(arg, func() Type { return f.expectedArg(call, i) })
		}
	}
	for _, element := range f.info.Elements {
		f.expect(element.Props, func() Type {
			if p := f.props(element.Tag, element.Props); p != nil {
				return p.Type
			}
			return Any
		})
	}
	for _, c := range f.info.Compares {
		f.expect(c[0], func() Type { return f.expr(c[1]) })
		f.expect(c[1], func() Type { return f.expr(c[0]) })
	}
}

// expect records that e has to be type t, and what that makes the expressions in
// it.
func (f *File) expect(e ast.Expr, t func() Type) {
	e = unfreeze(e)
	if f.expected[e] != nil {
		return
	}
	f.expected[e] = t
	for _, value := range f.info.Choices[e] {
		f.expect(value, t)
	}
	switch e := e.(type) {
	case *ast.LogicalOpExpr:
		f.expect(e.Rhs, t)
		if e.Operator == "or" {
			f.expect(e.Lhs, t)
		}
	case *ast.TableExpr:
		for _, field := range e.Fields {
			if key, ok := field.Key.(*ast.StringExpr); ok {
				f.expect(field.Value, func() Type { return f.field(t(), key.Value) })
			} else {
				f.expect(field.Value, func() Type { return f.item(t(), 0) })
			}
		}
	}
}

func (f *File) expectedReturn(fn *ast.FunctionExpr, i int) Type {
	if t := f.info.Funcs[fn].Return; t != nil {
		return f.convertReturns(t).at(i)
	}
	if t := f.expected[fn]; t != nil {
		if want := funcOf(t()); want != nil {
			return want.returns().at(i)
		}
	}
	return Any
}

func (f *File) expectedArg(call *ast.FuncCallExpr, i int) Type {
	fn, shift := f.callee(call)
	if fn == nil {
		return Any
	}
	t := fn.param(i + shift)
	if len(fn.TypeParams) > 0 {
		t = bind(t, f.arguments(call, fn, shift, i))
	}
	return t
}
