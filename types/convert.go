package types

import (
	"fmt"
	"slices"
	"strings"

	"github.com/taybart/midnight/parse"
)

var basics = map[string]Type{
	"any": Any, "unknown": Unknown, "never": Never, "nil": Nil,
	"boolean": Boolean, "number": Number, "string": String, "true": True, "false": False,
}

// convert returns the type written as t in the file.
func (f *File) convert(t parse.TypeExpr) Type {
	switch t := t.(type) {
	case *parse.TypeName:
		args := make([]Type, len(t.Args))
		for i, arg := range t.Args {
			args[i] = f.convert(arg)
		}
		return f.namedType(t.Name, args)
	case *parse.TypeLiteral:
		return &Literal{Value: t.Value, IsString: t.IsString}
	case *parse.TypeOptional:
		return union(f.convert(t.Type), Nil)
	case *parse.TypeArray:
		return &Table{Key: Number, Value: f.convert(t.Elem)}
	case *parse.TypeUnion:
		types := make([]Type, len(t.Types))
		for i, t := range t.Types {
			types[i] = f.convert(t)
		}
		return union(types...)
	case *parse.TypeTable:
		table := &Table{}
		for _, field := range t.Fields {
			if field.Key != nil {
				table.addIndex(f.convert(field.Key), f.convert(field.Type))
				continue
			}
			if strings.Contains(field.Name, parse.CursorMarker) {
				continue
			}
			m := &Member{Name: field.Name, File: f, Start: field.Start, End: field.End}
			m.value = f.lazy(func() Type { return f.convert(field.Type) })
			m.value.isDeclared = true
			fn, ok := field.Type.(*parse.TypeFunction)
			m.IsMethod = ok && len(fn.Params) > 0 && fn.Params[0].Name == "self"
			table.Fields = append(table.Fields, m)
		}
		return table
	case *parse.TypeFunction:
		fn := &Func{TypeParams: t.TypeParams}
		for _, p := range t.Params {
			if p.IsVararg {
				fn.Vararg = f.convert(p.Type)
			} else {
				fn.Params = append(fn.Params, Param{Name: p.Name, Type: f.convert(p.Type)})
			}
		}
		fn.rets = func() returns { return f.convertReturns(t.Return) }
		return fn
	case *parse.TypePack:
		return f.convertReturns(t).at(0)
	case *luaClass:
		return f.commentClass(t.name)
	case *luaModule:
		if m := f.module(t.name); m != nil {
			return m.Exports()
		}
	case *luaEnum:
		if t.value != nil {
			_, value := indexOf(f.table(t.value))
			return value
		}
	}
	return Any
}

// addIndex adds `[key]: value`.
func (t *Table) addIndex(key, value Type) {
	t.indexes = append(t.indexes, [2]Type{key, value})
	if t.Value != nil {
		key, value = union(t.Key, key), union(t.Value, value)
	}
	t.Key, t.Value = key, value
}

// commentClass returns the table that's a class declared in comments. In a
// library, every file can add to it.
func (f *File) commentClass(name string) *Table {
	classes, files := f.commentClasses, []*File{f}
	if lib := f.world.Library; lib != nil && lib.world == f.world {
		classes = lib.classes
		if classes[name] == nil {
			files = lib.filesWithType(name)
		}
	}
	if t := classes[name]; t != nil {
		return t
	}
	t := &Table{isClass: true, world: f.world}
	classes[name] = t

	var parents []func() Type
	for _, f := range files {
		for i := range f.Types.Spans {
			class, ok := f.Types.Spans[i].Type.(*luaClass)
			if !ok || class.name != name {
				continue
			}
			for _, parent := range class.parents {
				parents = append(parents, func() Type { return f.convert(parent) })
			}
			if len(class.fields) > 0 {
				declared := f.convert(&parse.TypeTable{Fields: class.fields}).(*Table)
				t.Fields = append(t.Fields, declared.Fields...)
				if declared.Value != nil {
					for _, index := range declared.indexes {
						t.addIndex(index[0], index[1])
					}
				}
			}
			if class.value != nil {
				value := f.table(class.value).(*Table)
				for _, m := range value.Fields {
					if !slices.ContainsFunc(t.Fields, func(have *Member) bool { return have.Name == m.Name }) {
						t.Fields = append(t.Fields, m)
					}
				}
				t.items = append(t.items, value.items...)
			}
			for _, call := range class.calls {
				if fn, ok := f.convert(call).(*Func); ok && t.calls == nil {
					t.calls = fn
				}
			}
		}
	}
	if len(parents) > 0 {
		t.parent = func() Type {
			types := make([]Type, len(parents))
			for i, parent := range parents {
				types[i] = parent()
			}
			return union(types...)
		}
	}
	return t
}

// convertReturns returns what a function annotated with t returns.
func (f *File) convertReturns(t parse.TypeExpr) returns {
	pack, ok := t.(*parse.TypePack)
	if !ok {
		return returns{list: []Type{f.convert(t)}}
	}
	r := returns{}
	for _, t := range pack.Types {
		if t.IsVararg {
			r.rest = f.convert(t.Type)
		} else {
			r.list = append(r.list, f.convert(t.Type))
		}
	}
	return r
}

func (f *File) namedType(name string, args []Type) Type {
	if t := basics[name]; t != nil {
		return t
	}
	if t := f.ownType(name, args); t != nil {
		return t
	}
	if f.typeVars[name] {
		return &Var{name}
	}
	if t := f.typeNamed(name, args); t != nil {
		return t
	}
	return Any
}

// typeNamed returns the type called name that the file can use, or nil.
func (f *File) typeNamed(name string, args []Type) Type {
	if t := f.ownType(name, args); t != nil {
		return t
	}
	if from := f.fileWithType(name); from != nil {
		return from.ownType(name, args)
	}
	return nil
}

// fileWithType returns the file that declares a type which can be used without
// requiring it, or nil.
func (f *File) fileWithType(name string) *File {
	if isCursor(name) || f.IsBuiltin() {
		return nil
	}
	if std := f.world.std(); std.typeSpan(name) != nil {
		return std
	}
	if lib := f.world.Library; lib != nil {
		if files := lib.filesWithType(name); len(files) > 0 {
			return files[0]
		}
	}
	if f.world.Type != nil {
		if src := f.world.Type(name, f.Path); src != nil {
			return f.world.File(src)
		}
	}
	return nil
}

// ownType returns the type called name in the file: a declared type, a class,
// or one from a module (`http.Request`). nil if there isn't one.
func (f *File) ownType(name string, args []Type) Type {
	if span := f.typeSpan(name); span != nil {
		return &Named{Name: name, Args: args, file: f, span: span}
	}
	if module, rest, ok := strings.Cut(name, "."); ok {
		if m := f.moduleNamed(module); m != nil {
			return m.ownType(rest, args)
		}
		return nil
	}
	for i, d := range f.Symbols.Decls {
		if d.Name != name {
			continue
		}
		// `const { Todo } = require('todos')`, where Todo can be only a type
		if d.Require != "" && d.Key != "" {
			if m := f.module(d.Require); m != nil {
				if t := m.ownType(d.Key, args); t != nil {
					return t
				}
			}
		}
		for _, part := range partsOf(f.Decl(i)) {
			if class, ok := part.(*ClassTable); ok {
				return &Instance{class.Class}
			}
		}
	}
	if m := f.globals[name]; m != nil { // (`class A {}`, without `local`)
		if class, ok := m.Type().(*ClassTable); ok {
			return &Instance{class.Class}
		}
	}
	return nil
}

func (f *File) typeSpan(name string) *parse.TypeSpan {
	for i := range f.Types.Spans {
		if f.Types.Spans[i].Name == name {
			return &f.Types.Spans[i]
		}
	}
	return nil
}

// moduleNamed returns the file that `name` was required from, or nil.
func (f *File) moduleNamed(name string) *File {
	for _, d := range f.Symbols.Decls {
		if d.Name == name && d.Require != "" && d.Key == "" {
			return f.module(d.Require)
		}
	}
	return nil
}

// typeOf returns what the type declared at span is.
func (f *File) typeOf(span *parse.TypeSpan) Type {
	l := f.aliases[span]
	if l == nil {
		alias := f.lazy(func() Type { return f.convert(span.Type) })
		l = &alias
		f.aliases[span] = l
	}
	return l.get()
}

// typeName checks a name in a type: that there is one, and how many types it's given.
// (Not in comments, which often name types of a plugin that isn't there.)
func (c *checker) typeName(ref *parse.TypeNameRef) {
	if ref.IsDecl || ref.IsParam || ref.IsComment || basics[ref.Name] != nil {
		return
	}
	if t := c.typeNamed(ref.Name, nil); t != nil {
		named, ok := t.(*Named)
		if ok && named.span.Type == nil { // (not one that can be counted)
			return
		}
		want := 0
		if ok {
			want = len(named.span.Params)
		}
		if ref.Args > want {
			takes := fmt.Sprintf("takes %d type arguments", want)
			if want == 0 {
				takes = "doesn't take type arguments"
			} else if want == 1 {
				takes = "takes 1 type argument"
			}
			c.report(ref.Start, ref.End, RuleArguments, "'%s' %s, but got %d", ref.Name, takes, ref.Args)
		}
		return
	}

	if module, name, ok := strings.Cut(ref.Name, "."); ok {
		m := c.moduleNamed(module)
		if m == nil || m.IsBroken {
			return
		}
		c.report(ref.Start, ref.End, RuleTypeName, "no type '%s' in '%s'%s", name, module, suggestType(name, m.typeItems()))
		return
	}
	if c.global(ref.Name) != nil || slices.ContainsFunc(c.Symbols.Decls, func(d parse.SymbolDecl) bool { return d.Name == ref.Name && d.Require != "" }) {
		return // (from a file that isn't known)
	}
	// (`---@generic T` doesn't say where T can be used)
	if slices.ContainsFunc(c.Types.Spans, func(span parse.TypeSpan) bool { return span.End == 0 && slices.Contains(span.Params, ref.Name) }) {
		return
	}
	modules := []string{"midnight.markup"}
	for _, d := range c.Symbols.Decls {
		if d.Require != "" {
			modules = append(modules, d.Require)
		}
	}
	for _, module := range modules {
		if m := c.module(module); m != nil && m.ownType(ref.Name, nil) != nil {
			c.report(ref.Start, ref.End, RuleTypeName, "no type '%s' here (it's in '%s')", ref.Name, module)
			return
		}
	}
	if len(ref.Name) == 1 {
		c.report(ref.Start, ref.End, RuleTypeName, "no type '%s' (to make it a type parameter, put <%s> after the name of the function or type)", ref.Name, ref.Name)
		return
	}
	c.report(ref.Start, ref.End, RuleTypeName, "no type '%s'%s", ref.Name, suggestType(ref.Name, c.completeType("")))
}

func suggestType(name string, types []Item) string {
	members := []*Member{}
	for _, item := range types {
		if item.Kind != ItemVariable {
			members = append(members, &Member{Name: item.Name})
		}
	}
	return suggest(name, members)
}
