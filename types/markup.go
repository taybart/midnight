package types

import (
	"slices"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Components: what they take as props, and whether they get it. (`match` is here
// too, since both came with step 7 of the plan.)

// props returns the parameter that a component gets its props as, or nil. When it isn't
// annotated, its type is what it destructures. What it's given says what its type
// parameters are.
func (f *File) props(tag ast.Expr, given *ast.TableExpr) *Param {
	fn := onlyFunc(f.expr(tag))
	if fn == nil || fn.HasSelf || fn.HasOverloads || len(fn.Params) == 0 {
		return nil
	}
	p := fn.Params[0]
	if len(fn.TypeParams) > 0 {
		vars := newVars(fn)
		f.inferValues(p.Type, given, vars)
		p.Type = bind(p.Type, vars)
	}
	if p.IsInferred && isAny(p.Type) {
		if p.names == nil {
			return nil
		}
		p.Type = p.names
	}
	return &p
}

// destructured sets what's in a parameter that's `{ a, b = 1 }`.
func (f *File) destructured(param *Param, fn *parse.FuncInfo, index int) {
	names := &Table{}
	for i := range f.info.Decls {
		d := &f.info.Decls[i]
		if d.Kind != parse.DeclParam || d.Func != fn || d.Index != index || d.Key == "" {
			continue
		}
		if d.HasDefault {
			if param.defaults == nil {
				param.defaults = map[string]bool{}
			}
			param.defaults[d.Key] = true
		}
		symbol := f.Symbols.Decls[i]
		names.Fields = append(names.Fields, &Member{
			Name: d.Key, File: f, Start: symbol.Start, End: symbol.End, value: f.lazy(func() Type { return Any }),
		})
	}
	if param.IsInferred && len(names.Fields) > 0 {
		param.names = names
	}
}

// completeProp returns the props a component can still be given.
func (f *File) completeProp(e ast.Expr) []Item {
	props, ok := e.(*ast.TableExpr)
	if !ok || f.expected[props] == nil {
		return nil
	}
	has := map[string]bool{"children": true}
	for _, field := range props.Fields {
		has[field.Key.(*ast.StringExpr).Value] = true
	}
	var items []Item
	for _, m := range Members(f.expected[props]()) {
		if has[m.Name] {
			continue
		}
		item := memberItem(m)
		item.Kind = ItemField
		if withoutNil(item.Type) != Type(Boolean) {
			item.Insert = m.Name + "="
		}
		items = append(items, item)
	}
	return items
}

// element checks the props of a component.
func (c *checker) element(e *parse.ElementInfo) {
	p := c.props(e.Tag, e.Props)
	if p == nil {
		return
	}
	var table *Table
	for _, part := range partsOf(withoutNil(p.Type)) {
		t, ok := expand(part).(*Table)
		if !ok || table != nil { // (one of many: which isn't known)
			return
		}
		table = t
	}
	if table == nil || table.inferred {
		return
	}

	isClosed, isUnknown := c.isClosed(table, nil), false
	has := map[string]bool{"children": e.HasChildren}
	for _, field := range e.Props.Fields {
		name := field.Key.(*ast.StringExpr).Value
		has[name] = true
		if m := Find(table, name); m != nil {
			c.nilIsFine = p.defaults[name]
			c.value(field.Value, m.Type(), "'"+name+"'")
			c.nilIsFine = false
		} else if value := table.valueFor(String); value != nil && table.Key != Type(Number) {
			c.value(field.Value, value, "'"+name+"'")
		} else if isClosed && name != "key" && !strings.ContainsAny(name, "-:") { // (`key` is for the runtime)
			isUnknown = true
			start, end := c.keySpan(e.Props, field.Value, name)
			c.report(start, end, RuleField, "<%s> has no prop '%s'%s", e.Name, name, suggest(name, Members(table)))
		}
	}
	if e.HasChildren && isClosed && Find(table, "children") == nil {
		c.report(e.Start, e.End, RuleField, "<%s> doesn't take children (it has no 'children' prop)", e.Name)
	}
	if e.HasSpread || isUnknown { // (a misspelled one is only one mistake)
		return
	}
	for _, m := range Members(table) {
		if !has[m.Name] && !p.defaults[m.Name] && !acceptsNil(m.Type()) {
			c.report(e.Start, e.End, RuleMissing, "<%s> is missing '%s' (%s)", e.Name, m.Name, m.Type())
			return
		}
	}
}

// match checks that a `match` on one of a few strings or numbers has all of them.
func (c *checker) match(m *parse.MatchInfo) {
	if m.HasFallback {
		return
	}
	rest := c.expr(m.Subject)
	if x := typeArg(m.Subject); x != nil {
		names := []Type{}
		for _, part := range partsOf(c.expr(x)) {
			name := luaType(part)
			if name == "" {
				return
			}
			names = append(names, &Literal{Value: name, IsString: true})
		}
		rest = union(names...)
	}
	parts := partsOf(withoutNil(rest))
	if len(parts) < 2 || slices.ContainsFunc(parts, func(t Type) bool {
		l, ok := expand(t).(*Literal)
		return !ok || l.base() == Type(Boolean) // (`true => {}` alone is like an `if`)
	}) {
		return
	}
	for _, pattern := range m.Patterns {
		if _, isNil := pattern.(*ast.NilExpr); isNil {
			continue
		}
		l := literalOf(pattern)
		if l == nil {
			return
		}
		rest = ofValue(rest, l, false)
	}
	if rest = withoutNil(rest); rest != Type(Never) && rest != Type(Nil) {
		c.at(m.Subject, RuleMatch, "this match is missing %s (or a '_ =>')", rest)
	}
}
