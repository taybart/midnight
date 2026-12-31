package types

import (
	"slices"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// What annotations are on: the function, variable, or field on the line after
// them (see annotate.go).

func (a *annotator) index() {
	if a.funcs != nil {
		return
	}
	a.funcs = map[int][]*ast.FunctionExpr{}
	a.decls = map[int][]int{}
	a.assigns = map[int][]*parse.AssignInfo{}
	a.keys = map[int][]*parse.FieldRef{}
	a.members = map[int][]*parse.MemberInfo{}
	for fn := range a.info.Funcs {
		a.funcs[fn.Line()] = append(a.funcs[fn.Line()], fn)
	}
	for _, fns := range a.funcs { // (the outer one first)
		slices.SortFunc(fns, func(x, y *ast.FunctionExpr) int {
			if n := y.LastLine() - x.LastLine(); n != 0 {
				return n
			}
			return len(a.info.Funcs[y].Params) - len(a.info.Funcs[x].Params)
		})
	}
	for i, d := range a.src.Symbols.Decls {
		if i < len(a.info.Decls) && a.info.Decls[i].Kind == parse.DeclValue {
			a.decls[d.Line] = append(a.decls[d.Line], i)
		}
	}
	for i := range a.info.Assigns {
		if as := &a.info.Assigns[i]; as.Target != nil {
			a.assigns[as.Target.Line()] = append(a.assigns[as.Target.Line()], as)
		}
	}
	lines := newLineIndex(a.src.Text)
	for i := range a.info.Fields {
		if ref := &a.info.Fields[i]; ref.Object != nil {
			if _, ok := ref.Object.(*ast.TableExpr); ok {
				line := lines.line(ref.Start)
				a.keys[line] = append(a.keys[line], ref)
			}
		}
	}
	for _, class := range a.info.Classes {
		for i := range class.Members {
			m := &class.Members[i]
			line := lines.line(m.Start)
			a.members[line] = append(a.members[line], m)
		}
	}
}

// attach gives what's on line the types in the comments above it.
func (a *annotator) attach(b *block, line int) {
	isFunc := len(b.params)+len(b.returns)+len(b.generics) > 0 || b.calls != nil && b.class == nil
	if !isFunc && b.types == nil && b.class == nil && b.enum == nil {
		return
	}
	a.index()
	if isFunc {
		if fn := a.funcOn(line, b.params); fn != nil {
			a.signature(a.info.Funcs[fn], b)
		}
		return
	}
	types := b.types
	if b.class != nil && types == nil {
		b.class.calls = b.calls
		if value, ok := a.valueOn(line); ok {
			b.class.value, _ = value.(*ast.TableExpr)
			types = []parse.TypeExpr{&parse.TypeName{Name: b.class.name}}
		}
	} else if b.enum != nil {
		if value, _ := a.valueOn(line); value != nil {
			b.enum.value, _ = value.(*ast.TableExpr)
		}
		return
	}
	if types == nil {
		return
	}
	at := func(i int) parse.TypeExpr { return types[min(i, len(types)-1)] }

	cast := func(value ast.Expr, t parse.TypeExpr) {
		for _, e := range []ast.Expr{value, unfreeze(value)} {
			if a.info.Casts[e] == nil {
				a.info.Casts[e] = t
			}
		}
	}
	if ids := a.decls[line]; len(ids) > 0 {
		for n, i := range ids {
			if d := &a.info.Decls[i]; d.Type == nil && n < len(types) {
				d.Type = types[n]
			} else if d.Type == nil && (d.Key != "" || d.Item > 0) { // (a destructure)
				d.Type = types[0]
			}
		}
	} else if assigns := a.assigns[line]; len(assigns) > 0 {
		for n, as := range assigns {
			if n < len(types) && as.Index < len(as.Values) {
				cast(as.Values[as.Index], at(n))
			}
		}
	} else if members := a.members[line]; len(members) > 0 {
		if m := members[0]; m.Type == nil {
			m.Type = at(0)
		}
	} else if keys := a.keys[line]; len(keys) > 0 {
		cast(keys[0].Expr, at(0))
	}
}

// valueOn returns the value of the first variable or field set on line, unless
// it's a function.
func (a *annotator) valueOn(line int) (value ast.Expr, ok bool) {
	if ids := a.decls[line]; len(ids) > 0 {
		d := a.info.Decls[ids[0]]
		if d.Key != "" || d.Item > 0 {
			return nil, false
		}
		if d.Index >= 0 && d.Index < len(d.Values) {
			value = d.Values[d.Index]
		}
	} else if assigns := a.assigns[line]; len(assigns) > 0 && assigns[0].Index < len(assigns[0].Values) {
		value = assigns[0].Values[assigns[0].Index]
	} else {
		return nil, false
	}
	if value != nil {
		value = unfreeze(value)
	}
	if _, isFunc := value.(*ast.FunctionExpr); isFunc || a.info.Classes[value] != nil {
		return nil, false
	}
	return value, true
}

// funcOn returns the function on line, preferring one that has params.
func (a *annotator) funcOn(line int, params []parse.TypeParam) *ast.FunctionExpr {
	fns := a.funcs[line]
	for _, fn := range fns {
		for _, have := range a.info.Funcs[fn].Params {
			if slices.ContainsFunc(params, func(p parse.TypeParam) bool { return p.Name == have.Name }) {
				return fn
			}
		}
	}
	if len(fns) > 0 {
		return fns[0]
	}
	return nil
}

func (a *annotator) signature(fn *parse.FuncInfo, b *block) {
	fn.HasOverloads = b.calls != nil
	for _, param := range b.params {
		if param.IsVararg {
			if fn.VarargType == nil {
				fn.VarargType = param.Type
			}
			continue
		}
		for i := range fn.Params {
			p := &fn.Params[i]
			if p.Name != param.Name || p.Type != nil {
				continue
			}
			p.Type = param.Type
			// (it's never nil in the function)
			if t, ok := p.Type.(*parse.TypeOptional); ok && p.Default != nil {
				p.Type = t.Type
			}
		}
	}
	if fn.Return == nil && len(b.returns) > 0 {
		if len(b.returns) == 1 && !b.returns[0].IsVararg {
			fn.Return = b.returns[0].Type
		} else {
			fn.Return = &parse.TypePack{Types: b.returns}
		}
	}
	if len(b.generics) > 0 {
		fn.TypeParams = append(slices.Clone(fn.TypeParams), b.generics...)
		a.src.Types.Spans = append(a.src.Types.Spans, parse.TypeSpan{Params: b.generics})
	}
}

// cast gives a variable another type from offset on (`---@cast x T`).
func (a *annotator) cast(name string, t parse.TypeExpr, offset int) {
	refs := a.src.Symbols.Refs
	next := slices.IndexFunc(refs, func(r parse.SymbolRef) bool { return r.Name == name && r.Start > offset })
	if next < 0 || refs[next].Decl < 0 {
		return
	}
	for expr, i := range a.info.Refs {
		if r := refs[i]; r.Decl == refs[next].Decl && r.Start > offset {
			a.info.Casts[expr] = t
		}
	}
}
