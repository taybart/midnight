package types

import (
	"slices"

	"github.com/taybart/midnight/ast"
)

// Whether a value can be used as a type (see check.go).

// value checks that e can be a want, for something called what.
func (c *checker) value(e ast.Expr, want Type, what string) {
	e = unfreeze(e)
	if isAny(want) {
		return
	}
	if c.info.Casts[e] == nil {
		if values, ok := c.info.Choices[e]; ok {
			for _, value := range values {
				if _, ok := c.info.Spans[value]; ok {
					c.value(value, want, what)
				}
			}
			return
		}
		if table, ok := e.(*ast.TableExpr); ok {
			c.table(table, want, what)
			return
		}
	}
	got := c.literalType(e)
	if got == Type(Nil) && isPath(e) && c.info.Casts[e] == nil {
		return // (`{ option = nil }`: its value is set somewhere else)
	}
	if !canBe(got, want, 0) {
		c.at(e, RuleType, "%s should be %s, not %s", what, want, got)
	} else if !c.nilIsFine && !acceptsNil(want) && c.canBeNil(e) {
		c.atNil(e, func() { c.at(e, RuleNil, "%s should be %s, but this can be nil", what, want) }, false)
	}
}

func isPath(e ast.Expr) bool {
	switch e.(type) {
	case *ast.IdentExpr, *ast.AttrGetExpr:
		return true
	}
	return false
}

// literalType is expr, but keeps which string or number a literal is.
func (c *checker) literalType(e ast.Expr) Type {
	if c.info.Casts[e] == nil {
		if l := literalOf(e); l != nil {
			return l
		}
	}
	return c.expr(e)
}

// table checks a table constructor.
func (c *checker) table(e *ast.TableExpr, want Type, what string) {
	defaults := c.defaults
	c.defaults = nil
	var table *Table
	for _, part := range partsOf(want) {
		switch t := expand(part).(type) {
		case *Table:
			if table != nil { // (one of many: which isn't known)
				return
			}
			table = t
			if n, ok := part.(*Named); ok {
				// (what the class is made from)
				if class, ok := n.span.Type.(*luaClass); ok && class.value == e {
					return
				}
			}
		case *Basic, *Literal:
			if isAny(t) {
				return
			}
		case *Func:
		default:
			return
		}
	}
	if table == nil {
		c.at(e, RuleType, "%s should be %s, not a table", what, want)
		return
	}
	if table.inferred {
		return
	}

	has := map[string]bool{}
	isClosed := c.isClosed(table, nil)
	for _, field := range e.Fields {
		if field.Key == nil {
			if value := table.valueFor(Number); value != nil && table.Key != Type(String) {
				c.value(field.Value, value, "an item")
			}
			continue
		}
		key, ok := field.Key.(*ast.StringExpr)
		if !ok {
			has[""] = true // (it could be any of them)
			continue
		}
		has[key.Value] = true
		if m := Find(table, key.Value); m != nil {
			c.value(field.Value, m.Type(), "'"+key.Value+"'")
		} else if value := table.valueFor(String); value != nil && table.Key != Type(Number) {
			c.value(field.Value, value, "'"+key.Value+"'")
		} else if isClosed {
			if start, end := c.keySpan(e, field.Value, key.Value); end > 0 {
				c.report(start, end, RuleField, "no field '%s' in %s%s", key.Value, withoutNil(want), suggest(key.Value, Members(table)))
			}
		}
	}
	if len(e.Fields) == 0 || has[""] { // (`{}` is filled in later)
		return
	}
	for _, m := range Members(table) {
		if !has[m.Name] && !defaults[m.Name] && !acceptsNil(m.Type()) {
			c.at(e, RuleMissing, "missing field '%s' (%s) of %s", m.Name, m.Type(), withoutNil(want))
			return
		}
	}
}

func (c *checker) keySpan(table *ast.TableExpr, value ast.Expr, name string) (start, end int) {
	for i := range c.info.Fields {
		if ref := &c.info.Fields[i]; ref.Object == ast.Expr(table) && ref.Expr == value && ref.Name == name {
			return ref.Start, ref.End
		}
	}
	return 0, 0
}

// canBe reports whether some value of type from can be used as a to. It's true
// when that isn't known.
func canBe(from, to Type, depth int) bool {
	if depth > 5 || isAny(from) || isAny(to) {
		return true
	}
	if a, ok := from.(*Named); ok && len(a.Args) > 0 {
		// (`Box<string>` isn't a `Box<number>`, even where that's only in functions)
		b, ok := to.(*Named)
		if _, isUnion := expand(a).(*Union); ok && !isUnion && a.span == b.span {
			for i := range min(len(a.Args), len(b.Args)) {
				if !canBe(a.Args[i], b.Args[i], depth+1) {
					return false
				}
			}
		}
	}
	from, to = expand(from), expand(to)
	if from == to || from == Type(Never) {
		return true
	}
	if u, ok := from.(*Union); ok {
		return slices.ContainsFunc(u.Types, func(t Type) bool { return canBe(t, to, depth+1) })
	}
	if u, ok := to.(*Union); ok {
		return slices.ContainsFunc(u.Types, func(t Type) bool { return canBe(from, t, depth+1) })
	}

	switch to := to.(type) {
	case *Basic:
		if l, ok := from.(*Literal); ok {
			return l.base() == Type(to)
		}
		return false
	case *Literal:
		if l, ok := from.(*Literal); ok {
			return l.Value == to.Value && l.IsString == to.IsString
		}
		return from == to.base()
	case *Func:
		return callable(from)
	case *Table:
		switch from := from.(type) {
		case *Basic, *Literal, *Func:
			return false
		case *Table:
			return tableCanBe(from, to, depth)
		}
		return true
	case *Instance:
		switch from := from.(type) {
		case *Basic, *Literal, *Func:
			return false
		case *Instance:
			return isKindOf(from.Class, to.Class) || isKindOf(to.Class, from.Class)
		}
		return true
	}
	return true
}

func callable(t Type) bool {
	switch t := t.(type) {
	case *Basic, *Literal:
		return false
	case *Table: // (one with a metatable could be)
		return !t.inferred || t.parent != nil || t.calls != nil
	}
	return true
}

func tableCanBe(from, to *Table, depth int) bool {
	if from.parent != nil || from.isClass != to.isClass && from.inferred {
		return true
	}
	for _, m := range to.Fields {
		have := Find(from, m.Name)
		if have != nil {
			if !canBe(have.Type(), m.Type(), depth+1) {
				return false
			}
		} else if !from.inferred && from.Value == nil && !acceptsNil(m.Type()) {
			return false
		}
	}
	if len(to.Fields) == 0 && len(from.Fields) == 0 {
		_, fromValue := from.index()
		_, toValue := to.index()
		if fromValue != nil && toValue != nil {
			return canBe(fromValue, toValue, depth+1)
		}
	}
	return true
}

func isKindOf(class, parent *Class) bool {
	for range 10 {
		if class == parent {
			return true
		}
		if class.parent == nil {
			return false
		}
		t, ok := expand(class.parent()).(*ClassTable)
		if !ok {
			return true // (not known)
		}
		class = t.Class
	}
	return true
}
