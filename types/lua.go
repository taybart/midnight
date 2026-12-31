package types

import (
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Lua files: modules written in Lua, and definition files (`---@meta`). What
// the Midnight parser records while parsing (parse.Info) is found in the AST
// here, so everything else works the same.

// ParseLua parses a Lua file. With a syntax error, it only has the types
// declared in comments.
func ParseLua(path, text string) (*Source, error) {
	src := &Source{Path: path, Text: text, Symbols: &parse.Symbols{}, Types: &parse.Types{Info: parse.NewInfo()}}
	chunk, err := parse.Parse(strings.NewReader(text), path)
	if err == nil {
		w := &luaWalker{src: src, info: src.Types.Info, lines: newLineIndex(text)}
		w.block(chunk)
	}
	annotate(src)
	src.chunk, src.IsBroken = chunk, err != nil
	return src, err
}

type luaWalker struct {
	src    *Source
	info   *parse.Info
	lines  lineIndex
	scopes []map[string]int // declarations, by name
	fn     *parse.FuncInfo
	self   *parse.SelfInfo
}

// find returns where name is on a line, preferring one after `.` or `:` for a
// field. (The AST only has lines.)
func (w *luaWalker) find(name string, line int, isField bool) (start, end int) {
	if line < 1 || line > len(w.lines) {
		return 0, 0
	}
	start = w.lines[line-1]
	text, _, _ := strings.Cut(w.src.Text[start:], "\n")
	found := -1
	for i := 0; ; {
		n := strings.Index(text[i:], name)
		if n < 0 {
			break
		}
		at := i + n
		i = at + len(name)
		if at > 0 && isWordByte(text[at-1]) || i < len(text) && isWordByte(text[i]) {
			continue
		}
		if found < 0 {
			found = at
		}
		if !isField || at > 0 && (text[at-1] == '.' || text[at-1] == ':') {
			found = at
			break
		}
	}
	if found < 0 {
		return start, start
	}
	return start + found, start + found + len(name)
}

func (w *luaWalker) declare(name string, line int, info parse.DeclInfo) {
	start, end := w.find(name, line, false)
	w.src.Symbols.Decls = append(w.src.Symbols.Decls, parse.SymbolDecl{
		Name: name, Scope: "local", Line: line, Start: start, End: end,
	})
	w.info.Decls = append(w.info.Decls, info)
	w.scopes[len(w.scopes)-1][name] = len(w.info.Decls) - 1
	if info.Index == 0 && len(info.Values) == 1 {
		if call, ok := info.Values[0].(*ast.FuncCallExpr); ok && len(call.Args) == 1 {
			fn, _ := call.Func.(*ast.IdentExpr)
			module, _ := call.Args[0].(*ast.StringExpr)
			if fn != nil && module != nil && fn.Value == "require" {
				w.src.Symbols.Decls[len(w.info.Decls)-1].Require = module.Value
			}
		}
	}
}

func (w *luaWalker) scoped(fn func()) {
	w.scopes = append(w.scopes, map[string]int{})
	fn()
	w.scopes = w.scopes[:len(w.scopes)-1]
}

func (w *luaWalker) block(stmts []ast.Stmt) {
	w.scoped(func() {
		for _, stmt := range stmts {
			w.stmt(stmt)
		}
	})
}

func (w *luaWalker) stmt(stmt ast.Stmt) {
	switch stmt := stmt.(type) {
	case *ast.AssignStmt:
		w.exprs(stmt.Rhs)
		for i, target := range stmt.Lhs {
			w.assign(target, stmt.Rhs, i)
		}
	case *ast.LocalAssignStmt:
		declare := func() {
			for i, name := range stmt.Names {
				w.declare(name, stmt.Line(), parse.DeclInfo{Values: stmt.Exprs, Index: i})
			}
		}
		if len(stmt.Exprs) == 1 {
			if _, ok := stmt.Exprs[0].(*ast.FunctionExpr); ok { // (it can call itself)
				declare()
				w.exprs(stmt.Exprs)
				return
			}
		}
		w.exprs(stmt.Exprs)
		declare()
	case *ast.FuncDefStmt:
		target := stmt.Name.Func
		var self *parse.SelfInfo
		if stmt.Name.Receiver != nil {
			key := &ast.StringExpr{Value: stmt.Name.Method}
			key.SetLine(stmt.Line())
			attr := &ast.AttrGetExpr{Object: stmt.Name.Receiver, Key: key}
			attr.SetLine(stmt.Line())
			target, self = attr, &parse.SelfInfo{Receiver: stmt.Name.Receiver}
		}
		w.assign(target, []ast.Expr{stmt.Func}, 0)
		w.function(stmt.Func, self)
	case *ast.FuncCallStmt:
		w.expr(stmt.Expr)
	case *ast.DoBlockStmt:
		w.block(stmt.Stmts)
	case *ast.WhileStmt:
		w.expr(stmt.Condition)
		w.block(stmt.Stmts)
	case *ast.RepeatStmt:
		w.scoped(func() {
			for _, stmt := range stmt.Stmts {
				w.stmt(stmt)
			}
			w.expr(stmt.Condition)
		})
	case *ast.IfStmt:
		w.expr(stmt.Condition)
		w.block(stmt.Then)
		w.block(stmt.Else)
	case *ast.NumberForStmt:
		w.exprs([]ast.Expr{stmt.Init, stmt.Limit, stmt.Step})
		w.scoped(func() {
			w.declare(stmt.Name, stmt.Line(), parse.DeclInfo{Kind: parse.DeclCount})
			w.block(stmt.Stmts)
		})
	case *ast.GenericForStmt:
		w.exprs(stmt.Exprs)
		w.scoped(func() {
			for i, name := range stmt.Names {
				w.declare(name, stmt.Line(), parse.DeclInfo{Kind: parse.DeclLoop, Values: stmt.Exprs, Index: i})
			}
			w.block(stmt.Stmts)
		})
	case *ast.ReturnStmt:
		w.exprs(stmt.Exprs)
		if w.fn != nil {
			w.fn.Returns = append(w.fn.Returns, stmt.Exprs)
		} else {
			w.info.Returns = append(w.info.Returns, stmt.Exprs)
		}
	}
}

func (w *luaWalker) assign(target ast.Expr, values []ast.Expr, i int) {
	w.expr(target)
	w.info.Assigns = append(w.info.Assigns, parse.AssignInfo{Target: target, Values: values, Index: i})
	if attr, ok := target.(*ast.AttrGetExpr); ok {
		if key, ok := attr.Key.(*ast.StringExpr); ok {
			w.field(attr, attr.Object, key, true)
		}
	}
}

func (w *luaWalker) field(expr, object ast.Expr, key *ast.StringExpr, isField bool) {
	line := key.Line()
	if line == 0 {
		line = object.Line()
	}
	start, end := w.find(key.Value, line, isField)
	w.info.Fields = append(w.info.Fields, parse.FieldRef{Expr: expr, Object: object, Name: key.Value, Start: start, End: end})
}

func (w *luaWalker) function(fn *ast.FunctionExpr, self *parse.SelfInfo) {
	oldFn, oldSelf := w.fn, w.self
	info := &parse.FuncInfo{IsVararg: fn.ParList.HasVargs, HasSelf: self != nil}
	w.info.Funcs[fn] = info
	w.fn = info
	if self != nil {
		w.self = self
	}
	w.scoped(func() {
		for _, name := range fn.ParList.Names {
			if self != nil && name == "self" && len(info.Params) == 0 {
				continue
			}
			info.Params = append(info.Params, parse.ParamInfo{Name: name})
			w.declare(name, fn.Line(), parse.DeclInfo{Kind: parse.DeclParam, Func: info, Index: len(info.Params) - 1})
		}
		w.block(fn.Stmts)
	})
	w.fn, w.self = oldFn, oldSelf
}

func (w *luaWalker) exprs(exprs []ast.Expr) {
	for _, e := range exprs {
		w.expr(e)
	}
}

func (w *luaWalker) expr(e ast.Expr) {
	switch e := e.(type) {
	case *ast.IdentExpr:
		decl := -1
		for i := len(w.scopes) - 1; i >= 0 && decl < 0; i-- {
			if id, ok := w.scopes[i][e.Value]; ok {
				decl = id
			}
		}
		start, end := w.find(e.Value, e.Line(), false)
		w.src.Symbols.Refs = append(w.src.Symbols.Refs, parse.SymbolRef{
			Name: e.Value, Line: e.Line(), Start: start, End: end, Decl: decl,
		})
		w.info.Refs[e] = len(w.src.Symbols.Refs) - 1
		if decl < 0 && e.Value == "self" && w.self != nil {
			w.info.Selfs[e] = w.self
		}
	case *ast.AttrGetExpr:
		w.expr(e.Object)
		w.expr(e.Key)
	case *ast.TableExpr:
		for _, field := range e.Fields {
			if key, ok := field.Key.(*ast.StringExpr); ok {
				w.field(field.Value, e, key, false)
			} else if field.Key != nil {
				w.expr(field.Key)
			}
			w.expr(field.Value)
		}
	case *ast.FuncCallExpr:
		if e.Receiver != nil {
			w.expr(e.Receiver)
		} else {
			w.expr(e.Func)
		}
		w.exprs(e.Args)
		w.info.Calls = append(w.info.Calls, e)
	case *ast.LogicalOpExpr:
		w.exprs([]ast.Expr{e.Lhs, e.Rhs})
	case *ast.RelationalOpExpr:
		w.exprs([]ast.Expr{e.Lhs, e.Rhs})
	case *ast.StringConcatOpExpr:
		w.exprs([]ast.Expr{e.Lhs, e.Rhs})
	case *ast.ArithmeticOpExpr:
		w.exprs([]ast.Expr{e.Lhs, e.Rhs})
	case *ast.UnaryMinusOpExpr:
		w.expr(e.Expr)
	case *ast.UnaryNotOpExpr:
		w.expr(e.Expr)
	case *ast.UnaryLenOpExpr:
		w.expr(e.Expr)
	case *ast.FunctionExpr:
		w.function(e, nil)
	}
}
