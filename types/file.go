package types

import (
	"embed"
	"strings"
	"sync"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// World is a set of files that can use each other. What's worked out about a
// file depends on the ones it requires, so after any of them changes, use a new
// one.
type World struct {
	// Resolve finds the file `require(module)` loads in a file at path from, or
	// returns nil.
	Resolve func(module, from string) *Source
	// Global finds the file that declares `global name`, or returns nil.
	Global func(name, from string) *Source
	// Type finds the file with a type declared in comments (`---@class name`),
	// which every file can use, or returns nil.
	Type func(name, from string) *Source
	// What the program running the files gives them, or nil.
	Library *Library
	// For Check: types have to be certain, so a variable that's assigned different
	// things is all of them, instead of what it starts as.
	Check bool

	files map[string]*File
	// The number of files being set up, and of fields added while doing it (see
	// currentStep).
	building, step int
}

// Source is a parsed file. It's only read, so it can be used in many Worlds.
type Source struct {
	Path, Text string
	Symbols    *parse.Symbols
	Types      *parse.Types
	// The types declared in comments, which other files can use without
	// requiring this one.
	CommentTypes []string
	// It has a syntax error, so what's after it is missing.
	IsBroken bool

	chunk    []ast.Stmt
	flow     *flow
	flowOnce sync.Once
}

// Parse parses a file as far as it can: Source has what's before the first
// syntax error.
func Parse(path, text string, opts parse.MidnightOptions) (*Source, []ast.Stmt, error) {
	src := &Source{Path: path, Text: text, Symbols: &parse.Symbols{}, Types: &parse.Types{}}
	opts.Symbols, opts.Types = src.Symbols, src.Types
	chunk, err := parse.ParseMidnightWithOptions(strings.NewReader(text), path, opts)
	if src.Types.Info == nil { // (it doesn't tokenize)
		src.Types.Info = parse.NewInfo()
	}
	annotate(src)
	src.chunk, src.IsBroken = chunk, err != nil
	return src, chunk, err
}

// File is a file whose types can be asked for.
type File struct {
	*Source
	world *World
	info  *parse.Info

	decls   []lazy
	exprs   map[ast.Expr]*lazy
	aliases map[*parse.TypeSpan]*lazy
	returns map[*parse.FuncInfo]*lazyReturns

	tables  map[ast.Expr]*Table
	classes map[*parse.ClassInfo]*Class
	globals map[string]*Member
	// What's assigned to each declaration.
	assigned map[int][]func() Type
	funcs    map[*parse.FuncInfo]*ast.FunctionExpr
	fields   map[ast.Expr]*parse.FieldRef // by Expr
	typeVars map[string]bool
	// What an expression has to be, from where it's used (see expected.go).
	expected map[ast.Expr]func() Type
	exports  *Table
	// Classes declared in comments, by name.
	commentClasses map[string]*Table
}

// File returns a source to ask for types in.
func (w *World) File(src *Source) *File {
	if f, ok := w.files[src.Path]; ok {
		return f
	}
	if w.Library != nil && w.Library.world == w {
		// Files that add to the same global are loaded together, since what one adds can
		// be in what another does.
		for _, name := range w.Library.defines[src.Path] {
			w.Library.global(name)
		}
		if f, ok := w.files[src.Path]; ok {
			return f
		}
	}
	w.building++
	f := w.newFile(src)
	for _, a := range f.info.Assigns {
		f.assignField(a)
	}
	f.insertItems()
	w.building--
	return f
}

// newFile adds a file, without what's assigned to fields in it.
func (w *World) newFile(src *Source) *File {
	f := &File{Source: src, world: w, info: src.Types.Info}
	if w.files == nil {
		w.files = map[string]*File{}
	}
	w.files[src.Path] = f
	f.setup()
	f.assignNames()
	return f
}

const maxFieldDepth = 4

// fieldDepth is how many fields deep an expression is: 2 for `a.b.c`.
func fieldDepth(e ast.Expr) int {
	n := 0
	for {
		attr, ok := e.(*ast.AttrGetExpr)
		if !ok {
			return n
		}
		n++
		e = attr.Object
	}
}

func (f *File) lazy(eval func() Type) lazy { return lazy{world: f.world, eval: eval} }

func (f *File) setup() {
	f.exprs = map[ast.Expr]*lazy{}
	f.aliases = map[*parse.TypeSpan]*lazy{}
	f.returns = map[*parse.FuncInfo]*lazyReturns{}
	f.decls = make([]lazy, len(f.info.Decls))
	for i := range f.decls {
		f.decls[i] = f.lazy(func() Type { return f.declType(i) })
	}
	f.tables = map[ast.Expr]*Table{}
	f.classes = map[*parse.ClassInfo]*Class{}
	f.globals = map[string]*Member{}
	f.assigned = map[int][]func() Type{}
	f.funcs = map[*parse.FuncInfo]*ast.FunctionExpr{}
	f.typeVars = map[string]bool{}
	f.expected = map[ast.Expr]func() Type{}
	f.commentClasses = map[string]*Table{}

	for i := range f.Types.Spans {
		for _, name := range f.Types.Spans[i].Params {
			f.typeVars[name] = true
		}
	}
	f.fields = map[ast.Expr]*parse.FieldRef{}
	for i := range f.info.Fields {
		f.fields[f.info.Fields[i].Expr] = &f.info.Fields[i]
	}
	for expr, info := range f.info.Funcs {
		f.funcs[info] = expr
	}
	for _, info := range f.info.Classes {
		f.classes[info] = f.newClass(info)
	}
	for i, d := range f.Symbols.Decls {
		if d.Scope == "global" && f.globals[d.Name] == nil {
			f.globals[d.Name] = f.declMember(i)
		}
	}
	f.setExpected()

}

// assignNames adds what's assigned to variables: `x = 1`.
func (f *File) assignNames() {
	for _, a := range f.info.Assigns {
		ref, ok := f.info.Refs[a.Target]
		if !ok {
			continue
		}
		f.world.step++
		value := func() Type { return f.valueAt(a.Values, a.Index) }
		r := f.Symbols.Refs[ref]
		if r.Decl >= 0 {
			f.assigned[r.Decl] = append(f.assigned[r.Decl], value)
		} else if f.globals[r.Name] == nil {
			f.globals[r.Name] = &Member{Name: r.Name, File: f, Start: r.Start, End: r.End, value: f.lazy(value)}
		}
	}
}

// assignField adds a field or item to what it's assigned to: `t.x = 1`.
func (f *File) assignField(a parse.AssignInfo) {
	attr, ok := a.Target.(*ast.AttrGetExpr)
	if !ok {
		return
	}
	f.world.step++
	value := func() Type { return f.valueAt(a.Values, a.Index) }
	key, ok := attr.Key.(*ast.StringExpr)
	if !ok {
		f.world.addItem(f.expr(attr.Object), tableItem{key: func() Type { return f.expr(attr.Key) }, value: value})
		return
	}
	if strings.Contains(key.Value, parse.CursorMarker) {
		return
	}
	if ref, ok := f.info.Refs[attr.Object]; ok && f.Symbols.Refs[ref].Decl >= 0 {
		// (what a function adds to an argument isn't always there)
		if d := f.info.Decls[f.Symbols.Refs[ref].Decl]; d.Kind == parse.DeclParam {
			added := value
			value = func() Type { return union(Any, added()) }
		}
	}
	m := &Member{Name: key.Value, value: f.lazy(value)}
	if a.Index < len(a.Values) {
		m.IsMethod = f.hasSelf(a.Values[a.Index])
	}
	if at := f.fields[attr]; at != nil {
		m.File, m.Start, m.End = f, at.Start, at.End
	}
	f.world.addMember(f.expr(attr.Object), m)
}

// insertItems adds what `table.insert(list, value)` does.
func (f *File) insertItems() {
	for _, call := range f.info.Calls {
		f.world.step++
		if n := len(call.Args); n >= 2 && isLibCall(call, "table", "insert") {
			f.world.addItem(f.expr(call.Args[0]), tableItem{value: func() Type { return f.expr(call.Args[n-1]) }})
		}
	}
}

func isLibCall(call *ast.FuncCallExpr, lib, name string) bool {
	attr, ok := call.Func.(*ast.AttrGetExpr)
	if !ok {
		return false
	}
	object, isIdent := attr.Object.(*ast.IdentExpr)
	key, isString := attr.Key.(*ast.StringExpr)
	return isIdent && isString && object.Value == lib && key.Value == name
}

// declMember is a declared name as a member (of the globals, or a module).
func (f *File) declMember(i int) *Member {
	d := f.Symbols.Decls[i]
	return &Member{
		Name: d.Name, File: f, Start: d.Start, End: d.End,
		value: f.lazy(func() Type { return f.Decl(i) }),
	}
}

func (f *File) newClass(info *parse.ClassInfo) *Class {
	c := &Class{Name: info.Name, world: f.world, isOpen: f.IsBroken}
	if info.Parent != nil {
		c.parent = func() Type { return f.expr(info.Parent) }
	}
	hasNew := false
	for _, m := range info.Members {
		if strings.Contains(m.Name, parse.CursorMarker) {
			continue
		}
		member := &Member{Name: m.Name, IsStatic: m.IsStatic, File: f, Start: m.Start, End: m.End}
		member.IsMethod = f.hasSelf(m.Value)
		member.IsInstance = m.Value == nil
		member.value = f.lazy(func() Type {
			if m.Type != nil {
				return f.convert(m.Type)
			}
			t := f.expr(m.Value)
			if fn, ok := t.(*Func); ok && m.Name == "new" && !m.IsStatic {
				return constructor(c, fn)
			}
			return t
		})
		member.value.isDeclared = m.Type != nil
		hasNew = hasNew || m.Name == "new"
		if m.Name == "new" {
			member.IsStatic = true
		}
		c.Members = append(c.Members, member)
	}
	if !hasNew {
		c.Members = append(c.Members, &Member{Name: "new", IsStatic: true, value: f.lazy(func() Type {
			if c.parent != nil {
				if m := Find(c.parent(), "new"); m != nil {
					if fn, ok := m.Type().(*Func); ok {
						return constructor(c, fn)
					}
				}
			}
			return constructor(c, &Func{})
		})})
	}
	return c
}

// hasSelf checks for a function that's called with `:`.
func (f *File) hasSelf(value ast.Expr) bool {
	fn, ok := value.(*ast.FunctionExpr)
	return ok && f.info.Funcs[fn] != nil && f.info.Funcs[fn].HasSelf
}

func constructor(c *Class, fn *Func) *Func {
	made := *fn
	made.rets = func() returns { return returns{list: []Type{&Instance{c}}} }
	return &made
}

/* Modules and globals {{{ */

//go:embed lib/*.mn
var libFiles embed.FS

var libSources = map[string]func() *Source{}

func init() {
	for name, modules := range map[string][]string{
		"std":    {"std"},
		"markup": {"midnight.markup", "midnight.jsx"},
		"syntax": {"midnight.syntax"},
	} {
		load := sync.OnceValue(func() *Source {
			text, err := libFiles.ReadFile("lib/" + name + ".mn")
			if err != nil {
				panic(err)
			}
			src, _, err := Parse("midnight:"+name, string(text), parse.MidnightOptions{})
			if err != nil {
				panic(err)
			}
			return src
		})
		for _, module := range modules {
			libSources[module] = load
		}
	}
}

// IsBuiltin reports whether the file is one of midnight's own definitions,
// which isn't on disk.
func (f *File) IsBuiltin() bool { return strings.HasPrefix(f.Path, "midnight:") }

// BuiltinModules returns the names of the modules that come with midnight.
func BuiltinModules() []string { return []string{"midnight.markup", "midnight.syntax"} }

func (w *World) std() *File { return w.File(libSources["std"]()) }

// module returns the file `require(name)` loads, or nil.
func (f *File) module(name string) *File {
	if load := libSources[strings.ReplaceAll(name, "/", ".")]; load != nil && name != "std" {
		return f.world.File(load())
	}
	if f.world.Resolve != nil {
		if src := f.world.Resolve(name, f.Path); src != nil {
			return f.world.File(src)
		}
	}
	if lib := f.world.Library; lib != nil {
		return lib.module(name)
	}
	return nil
}

// global returns a global variable, or nil.
func (f *File) global(name string) *Member {
	lib := f.world.Library
	if lib != nil && lib.world == f.world { // (its files share theirs)
		if m := lib.global(name); m != nil {
			return m
		}
	}
	if m := f.globals[name]; m != nil {
		return m
	}
	if lib != nil && lib.world != f.world && !f.IsBuiltin() {
		if m := lib.global(name); m != nil {
			return m
		}
	}
	if m := f.world.std().globals[name]; m != nil {
		return m
	}
	if f.world.Global != nil && !f.IsBuiltin() {
		if src := f.world.Global(name, f.Path); src != nil {
			return f.world.File(src).globals[name]
		}
	}
	return nil
}

// Exports returns the type of what requiring the file returns.
func (f *File) Exports() Type {
	if n := len(f.info.Returns); n > 0 {
		return f.valueAt(f.info.Returns[n-1], 0)
	}
	if f.exports == nil {
		f.exports = &Table{}
		for i, d := range f.Symbols.Decls {
			if d.Scope == "module" {
				f.exports.Fields = append(f.exports.Fields, f.declMember(i))
			}
		}
	}
	return f.exports
}

/* }}} */
