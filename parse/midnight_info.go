// Midnight parser: what the types package needs to work out types (see
// Types). The AST can't be used alone: it's lowered (an `if` expression is
// already statements, a class is a table), and only has line numbers. So this
// records expressions as they were parsed, before they're lowered.

package parse

import (
	"slices"
	"strings"

	"github.com/taybart/midnight/ast"
)

// CursorMarker is put in the source where the cursor is, to complete the name
// it's then part of (see Types.Cursor).
const CursorMarker = "__midnight_cursor__"

// Info is what a file's names and expressions are, for working out their types.
// It's only collected along with Symbols, since it refers to them.
type Info struct {
	Decls []DeclInfo // parallel to Symbols.Decls
	// The index in Symbols.Refs of each expression that's a name.
	Refs map[ast.Expr]int
	// `x as T`, by x.
	Casts map[ast.Expr]TypeExpr
	// if / match / catch expressions: the values they can have.
	Choices map[ast.Expr][]ast.Expr
	Funcs   map[*ast.FunctionExpr]*FuncInfo
	// Classes, by the table they're lowered to.
	Classes map[ast.Expr]*ClassInfo
	// `self` where it's implicit, and `super`.
	Selfs  map[ast.Expr]*SelfInfo
	Supers map[ast.Expr]*ClassInfo
	// Assignments, including `function a.b() {}`.
	Assigns []AssignInfo
	Fields  []FieldRef
	// Where expressions are (byte offsets): arguments, values, ...
	Spans map[ast.Expr][2]int
	Calls []*ast.FuncCallExpr
	// Values compared with `==` or `!=`, and match subjects with their patterns.
	Compares  [][2]ast.Expr
	Operators []OperatorInfo
	Matches   []MatchInfo   // `match` statements
	Elements  []ElementInfo // components used in markup
	// Names in types, and the names of the types declared.
	TypeNames []TypeNameRef
	// What the file returns.
	Returns [][]ast.Expr
	Cursor  *Cursor
}

// DeclKind says how a declaration gets its value.
type DeclKind int

const (
	DeclValue DeclKind = iota // Values[Index]
	DeclParam                 // parameter Index of Func (or its named varargs, for -1)
	DeclLoop                  // variable Index of `for ... in Values`
	DeclCount                 // `for i = 1, 3`
	DeclError                 // `catch e { ... }`
)

// DeclInfo is what a declared name is.
type DeclInfo struct {
	Kind   DeclKind
	Type   TypeExpr // the annotation, or nil
	Values []ast.Expr
	Index  int
	Func   *FuncInfo
	// For a destructure, what the name is in the value: the field Key, or the
	// item Item (from 1). Type is then the type of the whole pattern.
	Key  string
	Item int
	// The name in the destructure has a default.
	HasDefault bool
}

// OperatorInfo is `Lhs Op Rhs`, or `Op Rhs` when Lhs is nil, as it's written: `//` and
// the bit operators are lowered to calls. `==` and `!=` are in Compares instead, and
// `&&`, `||`, and `!` take anything.
type OperatorInfo struct {
	Op       string
	Lhs, Rhs ast.Expr
	IsAssign bool // `Lhs Op= Rhs`
}

// MatchInfo is a `match` statement.
type MatchInfo struct {
	Subject ast.Expr
	// Those of arms without an `if`.
	Patterns    []ast.Expr
	HasFallback bool // `_ =>`
}

// ElementInfo is a component in markup: `<Tag a={b}/>`.
type ElementInfo struct {
	Tag        ast.Expr
	Name       string
	Start, End int // of the name
	// Its attributes. The value of one without `=` is `true`.
	Props                  *ast.TableExpr
	HasSpread, HasChildren bool
}

// FuncInfo is a function's signature, and what it returns.
type FuncInfo struct {
	TypeParams []string
	Params     []ParamInfo
	IsVararg   bool
	VarargType TypeExpr
	Return     TypeExpr
	Returns    [][]ast.Expr
	// Where the return type is (the `:` and the type), or the end of the function if
	// it doesn't have one.
	ReturnStart, ReturnEnd int
	// It has a `self` that isn't in Params: a class's method, `function a:b() {}`,
	// or a `=>` function.
	HasSelf bool
	// It can be called in other ways too (`---@overload`).
	HasOverloads bool
}

type ParamInfo struct {
	Name    string // "" for a destructure
	Type    TypeExpr
	Default ast.Expr
}

type ClassInfo struct {
	Name    string
	Table   ast.Expr // what it's lowered to
	Parent  ast.Expr // or nil
	Members []MemberInfo
}

type MemberInfo struct {
	Name       string
	Type       TypeExpr
	Value      ast.Expr // or nil, for `name: T`
	IsStatic   bool     // `static f() {}`
	Start, End int
}

// SelfInfo is what `self` is: an instance of Class, Receiver in
// `function Receiver:f() {}`, or Table in `{ f = () => ... }`.
type SelfInfo struct {
	Class    *ClassInfo
	Receiver ast.Expr
	Table    ast.Expr
}

// AssignInfo is `Target = Values[Index]`.
type AssignInfo struct {
	Target ast.Expr
	Values []ast.Expr
	Index  int
}

// FieldRef is a field used in the source: `Object.Name`, or `Object:Name()`.
// Expr is the whole expression. For a key in a table constructor (`{ Name = x }`),
// Object is the table and Expr is the value.
type FieldRef struct {
	Expr, Object ast.Expr
	Name         string
	Start, End   int
}

type TypeNameRef struct {
	Name       string // (dotted, ex. `http.Request`)
	Start, End int
	IsDecl     bool
	// It's a type parameter of a function or type that it's in.
	IsParam bool
	// It's in a `---@` comment.
	IsComment bool
	// How many types it's given: 2 for `Map<K, V>`.
	Args int
}

type CursorKind int

const (
	CursorName   CursorKind = iota // where a variable can be
	CursorField                    // after `Object.`
	CursorMethod                   // after `Object:`
	CursorType                     // in a type (after `Module.`, if it's set)
	CursorProp                     // an attribute of the component whose props are Table
)

// Cursor is what's at the CursorMarker.
type Cursor struct {
	Kind   CursorKind
	Object ast.Expr
	Module string
	// For a name: its expression, the table constructor it's in (or nil), the
	// declarations in scope (indexes in Symbols.Decls, the innermost first), and
	// what `self` is.
	Expr    ast.Expr
	Table   ast.Expr
	InScope []int
	Self    *SelfInfo
	Super   *ClassInfo
}

// NewInfo returns an empty Info.
func NewInfo() *Info {
	return &Info{
		Refs:    map[ast.Expr]int{},
		Casts:   map[ast.Expr]TypeExpr{},
		Choices: map[ast.Expr][]ast.Expr{},
		Funcs:   map[*ast.FunctionExpr]*FuncInfo{},
		Classes: map[ast.Expr]*ClassInfo{},
		Selfs:   map[ast.Expr]*SelfInfo{},
		Supers:  map[ast.Expr]*ClassInfo{},
		Spans:   map[ast.Expr][2]int{},
	}
}

func isCursor(name string) bool { return strings.Contains(name, CursorMarker) }

/* Recording (no-ops unless p.info is set) {{{ */

// infoDecl is a name or destructure being declared: the declarations from
// first to last.
type infoDecl struct {
	first, last int
	destructure *midnightDestructure
	typ         TypeExpr
}

func (p *midnightParser) declCount() int {
	if p.info == nil {
		return 0
	}
	return len(p.info.Decls)
}

// recordDecl sets what the declarations in d are (info's Kind, Values, Index,
// and Func).
func (p *midnightParser) recordDecl(d infoDecl, info DeclInfo) {
	if p.info == nil {
		return
	}
	info.Type = d.typ
	for i := d.first; i < d.last; i++ {
		if d.destructure != nil {
			if n := i - d.first; d.destructure.keys != nil {
				info.Key = d.destructure.keys[n]
			} else {
				info.Item = n + 1
			}
			info.HasDefault = slices.Contains(d.destructure.defaults, i-d.first)
		}
		p.info.Decls[i] = info
	}
}

// recordName records that expr is the name last passed to ref.
func (p *midnightParser) recordName(expr ast.Expr, name string) {
	if p.info == nil {
		return
	}
	last := len(p.syms.Refs) - 1
	p.info.Refs[expr] = last
	if p.syms.Refs[last].Decl < 0 && p.self != nil && name == "self" {
		p.info.Selfs[expr] = p.self
	}
	if name == "super" && p.class != nil && p.lookup(name) == "" {
		p.info.Supers[expr] = p.class
	}
	if isCursor(name) {
		p.info.Cursor = &Cursor{Kind: CursorName, Expr: expr, Table: p.table, InScope: p.declsInScope(), Self: p.self, Super: p.class}
	}
}

func (p *midnightParser) declsInScope() []int {
	var ids []int
	seen := map[string]bool{}
	for i := len(p.scopes) - 1; i >= 0; i-- {
		for name := range p.scopes[i] {
			if id, ok := p.declIDs[i][name]; ok && !seen[name] {
				ids = append(ids, id)
			}
			seen[name] = true
		}
	}
	return ids
}

// recordField records expr, `object.name` or `object:name()`, whose name was
// just parsed.
func (p *midnightParser) recordField(expr, object ast.Expr, name string) {
	p.recordFieldAt(expr, object, name, p.lastName)
}

func (p *midnightParser) recordFieldAt(expr, object ast.Expr, name string, tok int) {
	if p.info == nil {
		return
	}
	start, end := p.tokenSpan(tok)
	p.info.Fields = append(p.info.Fields, FieldRef{Expr: expr, Object: object, Name: name, Start: start, End: end})
}

// fieldName parses the name after `object.`, or `object:`.
func (p *midnightParser) fieldName(object ast.Expr, isMethod bool) string {
	name := p.name()
	if p.info != nil && isCursor(name) {
		p.info.Cursor = &Cursor{Kind: CursorField, Object: object}
		if isMethod {
			p.info.Cursor.Kind = CursorMethod
		}
	}
	return name
}

func (p *midnightParser) recordTypeName(name string, start int, isDecl bool) {
	if p.info == nil {
		return
	}
	if isCursor(name) {
		module := ""
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			module = name[:i]
		}
		p.info.Cursor = &Cursor{Kind: CursorType, Module: module}
	}
	p.info.TypeNames = append(p.info.TypeNames, TypeNameRef{
		Name: name, Start: start, End: p.tokens[p.index-1].End, IsDecl: isDecl,
		IsParam: slices.Contains(p.typeScope, name),
	})
}

func (p *midnightParser) recordAssign(target ast.Expr, values []ast.Expr, index int) {
	if p.info != nil {
		p.info.Assigns = append(p.info.Assigns, AssignInfo{Target: target, Values: values, Index: index})
	}
}

func (p *midnightParser) recordFunc(fn *ast.FunctionExpr) {
	if p.info != nil {
		p.info.Funcs[fn] = p.fn
		if p.fn.ReturnEnd == 0 {
			p.fn.ReturnStart, p.fn.ReturnEnd = p.tokenSpan(p.index - 1)
		}
	}
}

func (p *midnightParser) recordReturn(exprs []ast.Expr) {
	switch {
	case p.info == nil:
	case p.fn != nil:
		p.fn.Returns = append(p.fn.Returns, exprs)
	default:
		p.info.Returns = append(p.info.Returns, exprs)
	}
}

func (p *midnightParser) recordCall(call *ast.FuncCallExpr) {
	if p.info != nil {
		p.info.Calls = append(p.info.Calls, call)
	}
}

// recordSpan records that expr is the tokens from first to the last one parsed.
func (p *midnightParser) recordSpan(expr ast.Expr, first int) {
	if p.info != nil {
		start, _ := p.tokenSpan(first)
		p.info.Spans[expr] = [2]int{start, p.tokens[p.index-1].End}
	}
}

func (p *midnightParser) recordCompare(a, b ast.Expr) {
	if p.info != nil {
		p.info.Compares = append(p.info.Compares, [2]ast.Expr{a, b})
	}
}

func (p *midnightParser) recordOperator(op string, lhs, rhs ast.Expr, isAssign bool) {
	if p.info == nil {
		return
	}
	switch op {
	case "==", "!=", "&&", "||", "!":
		return
	}
	p.info.Operators = append(p.info.Operators, OperatorInfo{Op: op, Lhs: lhs, Rhs: rhs, IsAssign: isAssign})
}

// recordTagField records expr, `object.name` in a component's tag, which is the last
// token. name is at offset in it.
func (p *midnightParser) recordTagField(expr, object ast.Expr, name string, offset int) {
	if p.info == nil {
		return
	}
	start, _ := p.tokenSpan(p.index - 1)
	start += offset
	p.info.Fields = append(p.info.Fields, FieldRef{Expr: expr, Object: object, Name: name, Start: start, End: start + len(name)})
	if isCursor(name) {
		p.info.Cursor = &Cursor{Kind: CursorField, Object: object}
	}
}

func (p *midnightParser) recordMember(m MemberInfo, tok int) {
	if p.info != nil {
		m.Start, m.End = p.tokenSpan(tok)
		p.class.Members = append(p.class.Members, m)
	}
}

/* }}} */
