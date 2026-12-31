package types

import (
	"fmt"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Hover is what's at a place in a file: Code is Midnight source that describes
// it, and Doc its comment.
type Hover struct {
	Code, Doc  string
	Start, End int
}

// Location is a name in a file.
type Location struct {
	File       *File
	Start, End int
}

// Hover returns what the name at offset is, or nil.
func (f *File) Hover(offset int) *Hover {
	if ref := f.fieldAt(offset); ref != nil {
		name := ref.Name
		h := &Hover{Start: ref.Start, End: ref.End}
		m := f.fieldMember(ref)
		t := f.narrowed(ref.Expr, f.field(f.expr(ref.Object), name))
		if m != nil {
			h.Doc = m.File.doc(m.Start)
			if _, isKey := ref.Object.(*ast.TableExpr); isKey {
				t = m.Type()
			}
		}
		if fn := funcOf(t); fn != nil {
			h.Code = "function " + Signature(name, fn)
		} else {
			h.Code = describe("(field) "+name, t)
		}
		return h
	}
	if ref := f.typeNameAt(offset); ref != nil {
		return f.hoverType(ref)
	}
	if i := f.declAt(offset); i >= 0 {
		d := f.Symbols.Decls[i]
		t := f.Decl(i)
		h := &Hover{Doc: f.doc(d.Start), Start: d.Start, End: d.End}
		if r := f.Symbols.RefAt(offset); r != nil {
			h.Start, h.End = r.Start, r.End
			for e, i := range f.info.Refs {
				if r == &f.Symbols.Refs[i] {
					t = f.narrowed(e, t)
				}
			}
		}
		h.Code = describeName(d.Scope, d.Name, t)
		return h
	}
	if r := f.Symbols.RefAt(offset); r != nil {
		for e, i := range f.info.Refs { // (`self`)
			if self := f.info.Selfs[e]; self != nil && r == &f.Symbols.Refs[i] {
				return &Hover{Code: describe("self", f.self(self)), Start: r.Start, End: r.End}
			}
		}
		if m := f.global(r.Name); m != nil {
			return &Hover{Code: describeName("global", r.Name, m.Type()), Doc: m.File.doc(m.Start), Start: r.Start, End: r.End}
		}
	}
	return nil
}

func (f *File) hoverType(ref *parse.TypeNameRef) *Hover {
	h := &Hover{Start: ref.Start, End: ref.End}
	t := f.typeNamed(ref.Name, nil)
	if t == nil {
		return nil
	}
	h.Code = declaration(t)
	if loc := f.typeLocation(ref.Name); loc != nil {
		h.Doc = loc.File.doc(loc.Start)
	}
	return h
}

func describeName(scope, name string, t Type) string {
	if class, ok := t.(*ClassTable); ok {
		return declaration(&Instance{class.Class})
	}
	if fn, ok := t.(*Func); ok {
		return scope + " function " + Signature(name, fn)
	}
	return describe(scope+" "+name, t)
}

// describe returns `name: T`, with the declaration of T when it's named.
func describe(name string, t Type) string {
	s := name + ": " + t.String()
	if table, ok := t.(*Table); ok && len(table.Fields) > 0 {
		s = name + ": " + members(table.Fields, nil)
	}
	for _, part := range partsOf(withoutNil(t)) {
		if d := declaration(part); d != "" {
			s += "\n\n" + d
		}
	}
	return s
}

const maxDescribed = 30

// declaration returns how a named type or class is declared, or "".
func declaration(t Type) string {
	switch t := t.(type) {
	case *Named:
		name := t.Name
		if len(t.span.Params) > 0 {
			name += "<" + strings.Join(t.span.Params, ", ") + ">"
		}
		switch d := t.file.typeOf(t.span).(type) {
		case *Table:
			if len(d.Fields) > 0 {
				return "type " + name + " = " + members(d.Fields, d)
			}
			return "type " + name + " = " + d.String()
		default:
			return "type " + name + " = " + d.String()
		}
	case *Instance:
		s := "class " + t.Class.Name
		if t.Class.parent != nil {
			if parent, ok := t.Class.parent().(*ClassTable); ok {
				s += " : " + parent.Class.Name
			}
		}
		return s + " " + members(t.Class.Members, nil)
	}
	return ""
}

// members returns fields on a line each, in braces.
func members(fields []*Member, t *Table) string {
	var b strings.Builder
	b.WriteString("{\n")
	for i, m := range fields {
		if i == maxDescribed {
			fmt.Fprintf(&b, "  -- and %d more\n", len(fields)-i)
			break
		}
		if fn, ok := m.Type().(*Func); ok && t == nil {
			fmt.Fprintf(&b, "  %s,\n", Signature(m.Name, fn))
		} else {
			fmt.Fprintf(&b, "  %s: %s,\n", m.Name, format(m.Type(), 1))
		}
	}
	if t != nil && t.Value != nil {
		fmt.Fprintf(&b, "  [%s]: %s,\n", format(t.Key, 1), format(t.Value, 1))
	}
	return b.String() + "}"
}

/* Finding what's at an offset {{{ */

func (f *File) fieldAt(offset int) *parse.FieldRef {
	for i := range f.info.Fields {
		if ref := &f.info.Fields[i]; ref.Start <= offset && offset < ref.End {
			return ref
		}
	}
	return nil
}

func (f *File) typeNameAt(offset int) *parse.TypeNameRef {
	for i := range f.info.TypeNames {
		if ref := &f.info.TypeNames[i]; ref.Start <= offset && offset < ref.End {
			return ref
		}
	}
	return nil
}

func (f *File) declAt(offset int) int {
	for i, d := range f.Symbols.Decls {
		if d.Start <= offset && offset < d.End {
			return i
		}
	}
	if r := f.Symbols.RefAt(offset); r != nil {
		return r.Decl
	}
	return -1
}

// fieldMember returns the field ref refers to, or nil. For a key in a table
// constructor, it's the field in the type the table has to be, if there is one.
func (f *File) fieldMember(ref *parse.FieldRef) *Member {
	if _, isKey := ref.Object.(*ast.TableExpr); isKey && f.expected[ref.Object] != nil {
		if m := Find(f.expected[ref.Object](), ref.Name); m != nil && m.File != nil {
			return m
		}
	}
	if m := Find(f.expr(ref.Object), ref.Name); m != nil && m.File != nil {
		return m
	}
	return nil
}

// Definition returns where the field or type at offset is defined, or nil.
func (f *File) Definition(offset int) *Location {
	if ref := f.fieldAt(offset); ref != nil {
		if m := f.fieldMember(ref); m != nil && !m.File.IsBuiltin() {
			return &Location{m.File, m.Start, m.End}
		}
	} else if ref := f.typeNameAt(offset); ref != nil {
		if loc := f.typeLocation(ref.Name); loc != nil && !loc.File.IsBuiltin() {
			return loc
		}
	} else if r := f.Symbols.RefAt(offset); r != nil && r.Decl < 0 && f.world.Library != nil {
		if m := f.world.Library.global(r.Name); m != nil && m.File != nil {
			return &Location{m.File, m.Start, m.End}
		}
	}
	return nil
}

func (f *File) typeNamePos(name string) (start, end int) {
	for _, ref := range f.info.TypeNames {
		if ref.IsDecl && ref.Name == name {
			return ref.Start, ref.End
		}
	}
	return 0, 0
}

// typeLocation returns where the type called name is declared, or nil.
func (f *File) typeLocation(name string) *Location {
	if loc := f.ownTypeLocation(name); loc != nil {
		return loc
	}
	if from := f.fileWithType(name); from != nil {
		return from.ownTypeLocation(name)
	}
	return nil
}

func (f *File) ownTypeLocation(name string) *Location {
	if start, end := f.typeNamePos(name); end > 0 {
		return &Location{f, start, end}
	}
	if module, rest, ok := strings.Cut(name, "."); ok {
		if m := f.moduleNamed(module); m != nil {
			return m.ownTypeLocation(rest)
		}
		return nil
	}
	for _, d := range f.Symbols.Decls {
		if d.Name != name {
			continue
		}
		if d.Require != "" && d.Key != "" {
			if m := f.module(d.Require); m != nil {
				if loc := m.ownTypeLocation(d.Key); loc != nil {
					return loc
				}
			}
		}
		return &Location{f, d.Start, d.End}
	}
	if m := f.globals[name]; m != nil {
		if _, ok := m.Type().(*ClassTable); ok {
			return &Location{f, m.Start, m.End}
		}
	}
	return nil
}

/* }}} */
