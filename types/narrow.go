package types

import (
	"slices"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// What the facts from flow.go make of a type, and whether a value can be nil.

// narrowed returns t, the type of e, with what's known where e is.
func (f *File) narrowed(e ast.Expr, t Type) Type {
	n := narrowing{File: f, done: map[*fact]Type{}}
	return n.withFact(f.flowOf().facts[e], t)
}

type narrowing struct {
	*File
	done map[*fact]Type
	// Fields still have the value they were compared with.
	isNow bool
}

func (f *narrowing) withFact(known *fact, t Type) Type {
	if known == nil || t == Type(pending) {
		return t
	}
	if t, ok := f.done[known]; ok {
		return t
	}
	f.done[known] = t
	out := t
	switch known.kind {
	case factQuiet:
		out = withoutNil(t)
	case factAssigned:
		if hasNil(t) && !hasNil(f.valueAt(known.values, known.index)) {
			out = withoutNil(t)
		}
	case factEither:
		out = union(f.withFact(known.prev, t), f.withFact(known.other, t))
	default:
		out = f.withFact(known.prev, t)
		switch known.kind {
		case factTruthy:
			out = truthy(out)
		case factFalsy:
			out = filter(out, func(t Type) Type {
				if isAny(t) {
					return t
				} else if t = falsy(t); t == Type(Never) {
					return nil
				}
				return t
			})
		case factNotNil:
			out = withoutNil(out)
		case factNil:
			if hasNil(out) {
				out = Nil
			}
		case factType:
			out = ofLuaType(out, known.name)
		case factValue, factNotValue:
			if !known.isField || f.isNow {
				out = ofValue(out, &Literal{Value: known.name, IsString: known.isString}, known.kind == factValue)
			}
		case factField:
			if len(partsOf(out)) > 1 {
				out = filter(out, func(t Type) Type {
					if f.fieldCanBe(t, known.name, known.field) {
						return t
					}
					return nil
				})
			}
		case factNotType:
			out = filter(out, func(t Type) Type {
				if luaType(t) == known.name {
					return nil
				}
				return t
			})
		}
	}
	f.done[known] = out
	return out
}

// fieldCanBe reports whether field can be true for t's field called name.
func (f *narrowing) fieldCanBe(t Type, name string, field *fact) bool {
	table, ok := expand(t).(*Table)
	if !ok || table.inferred {
		return true
	}
	of := Type(Nil)
	if m := Find(table, name); m != nil {
		of = m.Type()
	} else if table.parent != nil || table.isClass || table.Value != nil {
		return true
	}
	n := narrowing{File: f.File, done: map[*fact]Type{}, isNow: true}
	return n.withFact(field, of) != Type(Never)
}

func hasNil(t Type) bool { return slices.Contains(partsOf(t), Type(Nil)) }

// ofLuaType returns the parts of t that `type(x) == name` is true for.
func ofLuaType(t Type, name string) Type {
	return filter(t, func(t Type) Type {
		if isAny(t) {
			for _, basic := range []*Basic{Nil, Number, String, Boolean} {
				if basic.Name == name {
					return basic
				}
			}
			return t
		}
		if is := luaType(t); is != "" && is != name {
			return nil
		}
		return t
	})
}

// ofValue returns the parts of t that `x == value` can be true for, or false when is
// isn't set.
func ofValue(t Type, value *Literal, is bool) Type {
	return filter(t, func(t Type) Type {
		l, ok := expand(t).(*Literal)
		switch {
		case ok && (*l == *value) != is:
			return nil
		case t == Type(Boolean) && value.base() == Type(Boolean):
			if (value.Value == "true") == is {
				return True
			}
			return False
		}
		return t
	})
}

func literalOf(e ast.Expr) *Literal {
	switch e := e.(type) {
	case *ast.StringExpr:
		return &Literal{Value: e.Value, IsString: true}
	case *ast.NumberExpr:
		return &Literal{Value: e.Value}
	case *ast.TrueExpr:
		return True
	case *ast.FalseExpr:
		return False
	}
	return nil
}

// luaType returns what `type(x)` is for a t, or "" when it could be a few.
func luaType(t Type) string {
	switch t := expand(t).(type) {
	case *Basic:
		if t == Nil || t == Number || t == String || t == Boolean {
			return t.Name
		}
	case *Literal:
		return luaType(t.base())
	case *Func:
		return "function"
	case *Table:
		if !t.isClass { // (one can be userdata)
			return "table"
		}
	case *Instance, *ClassTable:
		return "table"
	}
	return ""
}

// alwaysReturns checks for calls that only return nil for other arguments:
// `s:match('^%s*(.-)%s*$')`, and `file:read('*a')`.
func (f *File) alwaysReturns(call *ast.FuncCallExpr) bool {
	args, name := call.Args, call.Method
	if call.Receiver == nil && isLibCall(call, "string", "match") && len(args) > 0 {
		args, name = args[1:], "match"
	}
	if len(args) != 1 {
		return false
	}
	arg, ok := args[0].(*ast.StringExpr)
	switch {
	case !ok:
		return false
	case name == "match":
		return matchesAll(arg.Value) && (call.Receiver == nil || luaType(withoutNil(f.expr(call.Receiver))) == "string")
	case name == "read":
		return arg.Value == "*a" || arg.Value == "a"
	}
	return false
}

// matchesAll reports whether a Lua pattern matches every string: everything in
// it is optional, and it can reach the end if it has to.
func matchesAll(pattern string) bool {
	pattern = strings.TrimPrefix(pattern, "^")
	reachesEnd := false
	for i := 0; i < len(pattern); {
		switch c := pattern[i]; {
		case c == '(' || c == ')':
			i++
			continue
		case c == '$' && i == len(pattern)-1:
			return reachesEnd
		case c == '[' || c == '%' && i+1 < len(pattern) && strings.IndexByte("bf0123456789", pattern[i+1]) >= 0:
			return false // (not worth reading)
		case c == '%':
			i++
		}
		isAny := pattern[min(i, len(pattern)-1)] == '.' && (i == 0 || pattern[i-1] != '%')
		i++
		if i >= len(pattern) || strings.IndexByte("*-?", pattern[i]) < 0 {
			return false
		}
		reachesEnd = reachesEnd || isAny && pattern[i] != '?'
		i++
	}
	return true
}

/* Checking {{{ */

// nilUse checks that what's used is there.
func (c *checker) nilUse(u use) {
	if !c.canBeNil(u.object) {
		return
	}
	c.atNil(u.object, func() { c.nilObject(u.object) }, true)
}

func (c *checker) nilObject(e ast.Expr) {
	name := dottedName(e)
	if call, ok := e.(*ast.FuncCallExpr); ok {
		c.atCall(call, RuleNil, "%s can return nil here", c.callName(call))
	} else if at := c.fieldOf(e); at != nil {
		c.report(at.Start, at.End, RuleNil, "%s can be nil", name)
	} else if ref, ok := c.info.Refs[e]; ok {
		r := c.Symbols.Refs[ref]
		c.report(r.Start, r.End, RuleNil, "%s can be nil", name)
	}
}

// atNil reports a problem with e, which can be nil, and how to say that it isn't.
// (isObject is for `e.x`, where it goes in parentheses.)
func (c *checker) atNil(e ast.Expr, report func(), isObject bool) {
	n := len(c.problems)
	report()
	span, ok := c.info.Spans[e]
	if len(c.problems) == n || !ok {
		return
	}
	cast := &Cast{Start: span[0], End: span[1], Type: withoutNil(c.expr(e)).String()}
	cast.After = " as " + cast.Type
	if isObject { // (its span has any parentheses that it needs)
		cast.Before, cast.After = "(", cast.After+")"
	} else if !c.isChain(e) {
		cast.Before, cast.After = "(", ")"+cast.After
	}
	c.problems[n].Cast = cast
}

// isChain checks for a name, with any fields and calls after it.
func (c *checker) isChain(e ast.Expr) bool {
	if _, ok := c.info.Choices[e]; ok {
		return false
	}
	switch e := e.(type) {
	case *ast.IdentExpr, *ast.AttrGetExpr:
		return true
	case *ast.FuncCallExpr:
		return slices.Contains(c.info.Calls, e)
	}
	return false
}

// HasTypes reports whether the names used as types in Text[start:end] are types.
func (f *File) HasTypes(start, end int) bool {
	for _, ref := range f.info.TypeNames {
		if start <= ref.Start && ref.End <= end && f.typeNamed(ref.Name, nil) == nil && basics[ref.Name] == nil {
			return false
		}
	}
	return true
}

// canBeNil reports whether e can be nil because something says so: a type, or a
// function that returns it. A variable that's only declared before it gets its
// value isn't.
func (c *checker) canBeNil(e ast.Expr) bool {
	t := c.expr(e)
	return hasNil(t) && t != Type(Nil) && c.saysNil(e, 0) && !slices.ContainsFunc(partsOf(t), func(t Type) bool {
		_, isVar := t.(*Var)
		return isAny(t) && !isVar // (`T?` does say it)
	})
}

func (c *checker) saysNil(e ast.Expr, depth int) bool {
	if depth > 8 || !hasNil(c.expr(e)) {
		return false
	}
	if c.info.Casts[e] != nil {
		return true
	}
	if values, ok := c.info.Choices[e]; ok {
		return slices.ContainsFunc(values, func(e ast.Expr) bool { return c.saysNil(e, depth+1) })
	}
	if ref, ok := c.info.Refs[e]; ok {
		if _, isReached := c.flowOf().facts[e]; !isReached {
			return false
		}
		i := c.Symbols.Refs[ref].Decl
		return i >= 0 && c.declSaysNil(i, depth)
	}
	switch e := e.(type) {
	case *ast.LogicalOpExpr:
		return c.saysNil(e.Rhs, depth+1) || e.Operator == "and" && c.saysNil(e.Lhs, depth+1)
	case *ast.FuncCallExpr:
		return !e.Element
	case *ast.AttrGetExpr:
		if _, isReached := c.flowOf().facts[e]; !isReached && c.fieldOf(e) == nil {
			return false
		}
		key, ok := e.Key.(*ast.StringExpr)
		if !ok {
			return false
		}
		return slices.ContainsFunc(partsOf(withoutNil(c.expr(e.Object))), func(t Type) bool {
			m := Find(t, key.Value)
			return m != nil && m.value.isDeclared && hasNil(m.Type())
		})
	}
	return false
}

func (c *checker) declSaysNil(i, depth int) bool {
	d := &c.info.Decls[i]
	switch {
	case d.Type != nil:
		return d.Key == "" && d.Item == 0
	case d.Kind == parse.DeclParam:
		return d.Index >= 0 && d.Key == "" && d.Item == 0
	case d.Kind != parse.DeclValue || d.Key != "" || d.Item != 0 || len(d.Values) == 0:
		return false
	}
	last := len(d.Values) - 1
	if d.Index <= last {
		return c.saysNil(d.Values[d.Index], depth+1)
	}
	_, isMultiple := c.multiple(d.Values[last])
	return isMultiple
}

/* }}} */
