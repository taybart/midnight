package types

import (
	"strconv"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Narrowing: what's known about a variable (or a field of one) where it's used,
// from the conditions and assignments before it. This walks the lowered AST,
// where every way to branch is an `if`, and the names are still the expressions
// that parse.Info has.
//
// Something that can't be followed (a closure that changes a variable, a check
// of something related) is taken to be fine: see factQuiet.

type flowWalker struct {
	flow
	info *parse.Info
	syms *parse.Symbols
	// Declarations, by the expression they get.
	decls map[ast.Expr]int
	// Paths that a check of this one also says something about: `value` for `err`
	// in `local value, err = f()`, and `x` for `ok` in `local ok = x != nil`.
	related map[string][]string
}

// flowOf returns the narrowing of a file.
func (src *Source) flowOf() *flow {
	src.flowOnce.Do(func() {
		w := &flowWalker{
			flow: flow{
				facts: map[ast.Expr]*fact{}, ends: map[*ast.FunctionExpr]funcEnd{}, aliases: map[string]ast.Expr{},
			},
			info: src.Types.Info, syms: src.Symbols, decls: map[ast.Expr]int{}, related: map[string][]string{},
		}
		for i := range w.info.Decls {
			w.relate(i)
		}
		w.block(src.chunk, &flowState{facts: map[string]*fact{}})
		src.flow = &w.flow
	})
	return src.flow
}

func declPath(i int) string { return "#" + strconv.Itoa(i) + ";" }

func (w *flowWalker) relate(i int) {
	d := &w.info.Decls[i]
	if d.Kind != parse.DeclValue || len(d.Values) == 0 {
		return
	}
	last := len(d.Values) - 1
	if d.Key == "" && d.Item == 0 && d.Index <= last {
		w.decls[d.Values[d.Index]] = i
	}
	if d.Index < last {
		w.related[declPath(i)] = w.pathsIn(d.Values[d.Index])
		return
	}
	w.related[declPath(i)] = w.pathsIn(d.Values[last])
	for j := range w.info.Decls {
		other := &w.info.Decls[j]
		if j != i && other.Kind == d.Kind && len(other.Values) > 0 && other.Values[0] == d.Values[0] && other.Index >= last {
			w.related[declPath(i)] = append(w.related[declPath(i)], declPath(j))
		}
	}
}

/* Paths {{{ */

// path returns a name for a variable, or a field of one, or "".
func (w *flowWalker) path(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.IdentExpr:
		if w.info.Selfs[e] != nil {
			return "self;"
		}
		if ref, ok := w.info.Refs[e]; ok {
			if r := w.syms.Refs[ref]; r.Decl >= 0 {
				return declPath(r.Decl)
			} else {
				return r.Name + ";"
			}
		}
		if alias := w.aliases[e.Value]; alias != nil {
			return w.path(alias)
		}
	case *ast.AttrGetExpr:
		object := w.path(e.Object)
		if object == "" {
			return ""
		}
		switch key := e.Key.(type) {
		case *ast.StringExpr:
			return object + "." + key.Value + ";"
		case *ast.NumberExpr:
			return object + "[" + key.Value + ";"
		}
		if key := w.path(e.Key); key != "" {
			return object + "[" + key + "];"
		}
	}
	return ""
}

// pathsIn returns the paths used in an expression (but not in functions).
func (w *flowWalker) pathsIn(e ast.Expr) []string {
	var paths []string
	walkExpr(e, func(e ast.Expr) bool {
		if path := w.path(e); path != "" {
			paths = append(paths, path)
		}
		_, isFunc := e.(*ast.FunctionExpr)
		return !isFunc
	})
	return paths
}

// assigned returns the paths assigned to in stmts, and in functions in them.
func (w *flowWalker) assigned(stmts []ast.Stmt) []string {
	var paths []string
	walkStmts(stmts, func(stmt ast.Stmt) {
		if a, ok := stmt.(*ast.AssignStmt); ok {
			for _, target := range a.Lhs {
				if path := w.path(target); path != "" {
					paths = append(paths, path)
				}
			}
		}
	})
	return paths
}

/* }}} */

/* Statements {{{ */

func dead() *flowState { return &flowState{facts: map[string]*fact{}, isDead: true, isUnknown: true} }

// block walks stmts, and returns what's known after them.
func (w *flowWalker) block(stmts []ast.Stmt, s *flowState) *flowState {
	for _, stmt := range stmts {
		s = w.stmt(stmt, s)
	}
	return s
}

func (w *flowWalker) stmt(stmt ast.Stmt, s *flowState) *flowState {
	switch stmt := stmt.(type) {
	case *ast.LocalAssignStmt:
		w.exprs(stmt.Exprs, s)
		for i, e := range stmt.Exprs {
			if d, ok := w.decls[e]; ok {
				s.facts[declPath(d)] = &fact{kind: factAssigned, values: stmt.Exprs, index: i}
			} else if i < len(stmt.Names) && len(stmt.Names) == len(stmt.Exprs) && isTmp(stmt.Names[i]) {
				w.aliases[stmt.Names[i]] = e
			}
		}
	case *ast.AssignStmt:
		w.exprs(stmt.Rhs, s)
		for _, target := range stmt.Lhs {
			if attr, ok := target.(*ast.AttrGetExpr); ok {
				// (`x.kind = 'b'` is fine where x.kind was 'a')
				if object := w.path(attr.Object); object != "" && s.facts[object].hasField() {
					s.facts[object] = &fact{}
				}
				w.attr(attr, s)
			}
		}
		for i, target := range stmt.Lhs {
			path := w.path(target)
			if path == "" {
				continue
			}
			s.forget(path)
			s.facts[path] = &fact{kind: factAssigned, values: stmt.Rhs, index: i}
			if i >= len(stmt.Rhs)-1 && len(stmt.Lhs) > len(stmt.Rhs) {
				for _, other := range stmt.Lhs[len(stmt.Rhs)-1:] {
					if p := w.path(other); p != "" && p != path {
						w.related[path] = append(w.related[path], p)
					}
				}
			}
		}
	case *ast.FuncCallStmt:
		w.expr(stmt.Expr, s)
		if isExit(stmt.Expr) {
			return dead()
		}
		s.reachedIf(reach{e: stmt.Expr})
	case *ast.DoBlockStmt:
		return w.block(stmt.Stmts, s)
	case *ast.IfStmt:
		yes, no := w.cond(stmt.Condition, s)
		if len(stmt.Else) == 0 {
			w.missedBy(stmt.Condition, no)
		}
		return merge(w.block(stmt.Then, yes), w.block(stmt.Else, no))
	case *ast.WhileStmt:
		w.loop(stmt.Stmts, s)
		yes, no := w.cond(stmt.Condition, s)
		after := s.clone()
		w.block(stmt.Stmts, yes)
		if hasBreak(stmt.Stmts) {
			return after
		}
		return no
	case *ast.RepeatStmt:
		w.loop(stmt.Stmts, s)
		after := s.clone()
		end := w.block(stmt.Stmts, s)
		w.cond(stmt.Condition, end)
		if end.isDead && !hasBreak(stmt.Stmts) {
			return dead()
		}
		return after
	case *ast.NumberForStmt:
		w.exprs([]ast.Expr{stmt.Init, stmt.Limit}, s)
		if stmt.Step != nil {
			w.expr(stmt.Step, s)
		}
		w.loop(stmt.Stmts, s)
		w.block(stmt.Stmts, s.clone())
	case *ast.GenericForStmt:
		w.exprs(stmt.Exprs, s)
		w.loop(stmt.Stmts, s)
		w.block(stmt.Stmts, s.clone())
	case *ast.FuncDefStmt:
		w.expr(stmt.Func, s)
	case *ast.ReturnStmt:
		w.exprs(stmt.Exprs, s)
		return dead()
	case *ast.BreakStmt, *ast.GotoStmt:
		return dead()
	case *ast.LabelStmt:
		return &flowState{facts: map[string]*fact{}, isUnknown: true}
	}
	return s
}

// loop forgets what a loop's body changes, since it can already have run.
func (w *flowWalker) loop(body []ast.Stmt, s *flowState) {
	for _, path := range w.assigned(body) {
		s.forget(path)
	}
}

func isTmp(name string) bool { return strings.HasPrefix(name, "(midnight ") }

func isExit(e ast.Expr) bool {
	call, ok := e.(*ast.FuncCallExpr)
	return ok && (isGlobalCall(call, "error") || isLibCall(call, "os", "exit"))
}

func isGlobalCall(call *ast.FuncCallExpr, name string) bool {
	fn, ok := call.Func.(*ast.IdentExpr)
	return ok && fn.Value == name
}

// hasBreak checks for a `break` of the loop that stmts are the body of.
func hasBreak(stmts []ast.Stmt) bool {
	for _, stmt := range stmts {
		switch stmt := stmt.(type) {
		case *ast.BreakStmt:
			return true
		case *ast.IfStmt:
			if hasBreak(stmt.Then) || hasBreak(stmt.Else) {
				return true
			}
		case *ast.DoBlockStmt:
			if hasBreak(stmt.Stmts) {
				return true
			}
		}
	}
	return false
}

/* }}} */

/* Expressions {{{ */

func (w *flowWalker) exprs(list []ast.Expr, s *flowState) {
	for _, e := range list {
		w.expr(e, s)
	}
}

// expr walks an expression, changing s to what's known after it.
func (w *flowWalker) expr(e ast.Expr, s *flowState) {
	switch e := e.(type) {
	case *ast.IdentExpr:
		w.record(e, s)
	case *ast.AttrGetExpr:
		w.attr(e, s)
		w.record(e, s)
	case *ast.TableExpr:
		for _, field := range e.Fields {
			if field.Key != nil {
				w.expr(field.Key, s)
			}
			w.expr(field.Value, s)
		}
	case *ast.FuncCallExpr:
		w.call(e, s)
	case *ast.LogicalOpExpr, *ast.UnaryNotOpExpr, *ast.RelationalOpExpr:
		yes, no := w.cond(e, s)
		*s = *merge(yes, no)
	case *ast.StringConcatOpExpr:
		w.operands(s, e.Lhs, e.Rhs)
	case *ast.ArithmeticOpExpr:
		w.operands(s, e.Lhs, e.Rhs)
	case *ast.UnaryMinusOpExpr:
		w.operands(s, e.Expr)
	case *ast.UnaryLenOpExpr:
		w.operands(s, e.Expr)
	case *ast.FunctionExpr:
		w.function(e, s)
	}
}

func (w *flowWalker) record(e ast.Expr, s *flowState) {
	path := w.path(e)
	if path == "" {
		return
	}
	now := s.get(path)
	if before, ok := w.facts[e]; ok { // (lowered to more than one place)
		now = eitherFact(before, now)
	}
	w.facts[e] = now
}

// attr walks `object[key]`. After it, object can't be nil.
func (w *flowWalker) attr(e *ast.AttrGetExpr, s *flowState) {
	w.expr(e.Object, s)
	w.expr(e.Key, s)
	w.use(e.Object, e, s)
}

func (w *flowWalker) use(object, e ast.Expr, s *flowState) {
	w.uses = append(w.uses, use{object, e})
	w.notNil(object, s)
}

func (w *flowWalker) notNil(e ast.Expr, s *flowState) {
	if path := w.path(e); path != "" {
		s.add(path, factNotNil)
	}
}

func (w *flowWalker) operands(s *flowState, list ...ast.Expr) {
	w.exprs(list, s)
	for _, e := range list {
		w.notNil(e, s)
	}
}

func (w *flowWalker) call(e *ast.FuncCallExpr, s *flowState) {
	if e.Receiver != nil {
		w.expr(e.Receiver, s)
		w.use(e.Receiver, e, s)
	} else {
		w.expr(e.Func, s)
	}
	isAssert := isGlobalCall(e, "assert") && len(e.Args) > 0
	for i, arg := range e.Args {
		if i == 0 && isAssert {
			yes, _ := w.cond(arg, s)
			*s = *yes
			continue
		}
		w.expr(arg, s)
	}
	if e.Receiver == nil {
		w.use(e.Func, e, s)
	}
}

// function walks a function. It can run later, but what was checked before it is
// taken to still be true.
func (w *flowWalker) function(e *ast.FunctionExpr, s *flowState) {
	inside := s.clone()
	inside.isDead, inside.funcEnd = false, funcEnd{}
	info := w.info.Funcs[e]
	if info != nil && info.HasSelf {
		inside.forget("self;")
	}
	if end := w.block(e.Stmts, inside); !end.isDead {
		end.isMaybe = end.isMaybe || end.isUnknown
		w.ends[e] = end.funcEnd
	}
	for _, path := range w.assigned(e.Stmts) {
		s.forget(path)
		s.facts[path] = &fact{}
	}
}

// cond walks a condition, and returns what's known when it's true and when it's
// false.
func (w *flowWalker) cond(e ast.Expr, s *flowState) (yes, no *flowState) {
	switch e := e.(type) {
	case *ast.UnaryNotOpExpr:
		yes, no = w.cond(e.Expr, s)
		return no, yes
	case *ast.LogicalOpExpr:
		yes, no = w.cond(e.Lhs, s)
		if e.Operator == "and" {
			rhsYes, rhsNo := w.cond(e.Rhs, yes)
			return rhsYes, merge(no, rhsNo)
		}
		rhsYes, rhsNo := w.cond(e.Rhs, no)
		return merge(yes, rhsYes), rhsNo
	case *ast.TrueExpr:
		return s.clone(), dead()
	case *ast.RelationalOpExpr:
		w.exprs([]ast.Expr{e.Lhs, e.Rhs}, s)
		yes, no = s.clone(), s.clone()
		switch e.Operator {
		case "==":
			w.equal(e.Lhs, e.Rhs, yes, no)
			w.equal(e.Rhs, e.Lhs, yes, no)
		case "~=":
			w.equal(e.Lhs, e.Rhs, no, yes)
			w.equal(e.Rhs, e.Lhs, no, yes)
		default:
			for _, s := range []*flowState{yes, no} {
				w.notNil(e.Lhs, s)
				w.notNil(e.Rhs, s)
			}
		}
		return yes, no
	}

	w.expr(e, s)
	yes, no = s.clone(), s.clone()
	if path := w.path(e); path != "" {
		yes.add(path, factTruthy)
		no.add(path, factFalsy)
		w.onField(e, yes, &fact{kind: factTruthy})
		w.onField(e, no, &fact{kind: factFalsy})
		w.checked(path, yes, no)
	} else if call, ok := e.(*ast.FuncCallExpr); ok { // (`if is_valid(x)`)
		for _, arg := range call.Args {
			w.quiet(w.pathsIn(arg), yes, no)
		}
	}
	return yes, no
}

// checked is after a check of path.
func (w *flowWalker) checked(path string, states ...*flowState) {
	w.quiet(w.related[path], states...)
}

func (w *flowWalker) quiet(paths []string, states ...*flowState) {
	for _, s := range states {
		for _, path := range paths {
			s.facts[path] = &fact{}
		}
	}
}

// onField adds what's known about e, `object.name`, to what object is: which types of a
// union have a field like that.
func (w *flowWalker) onField(e ast.Expr, s *flowState, field *fact) {
	attr, ok := w.unaliased(e).(*ast.AttrGetExpr)
	if !ok {
		return
	}
	key, ok := attr.Key.(*ast.StringExpr)
	path := w.path(attr.Object)
	if !ok || path == "" {
		return
	}
	if prev := s.get(path); prev == nil || prev.kind != factQuiet {
		s.facts[path] = &fact{kind: factField, prev: prev, name: key.Value, field: field}
	}
}

// unaliased returns what a variable of the parser is, or e.
func (w *flowWalker) unaliased(e ast.Expr) ast.Expr {
	for range 5 {
		name, ok := e.(*ast.IdentExpr)
		if !ok || w.aliases[name.Value] == nil {
			break
		}
		e = w.aliases[name.Value]
	}
	return e
}

// typeArg returns x in `type(x)`, or nil.
func typeArg(e ast.Expr) ast.Expr {
	if call, ok := e.(*ast.FuncCallExpr); ok && isGlobalCall(call, "type") && len(call.Args) == 1 {
		return call.Args[0]
	}
	return nil
}

// equal is after `a == b`.
func (w *flowWalker) equal(a, b ast.Expr, yes, no *flowState) {
	a = w.unaliased(a)
	if x := typeArg(a); x != nil {
		name, ok := b.(*ast.StringExpr)
		if path := w.path(x); path != "" && ok {
			yes.facts[path] = &fact{kind: factType, prev: yes.get(path), name: name.Value}
			no.facts[path] = &fact{kind: factNotType, prev: no.get(path), name: name.Value}
			w.checked(path, yes, no)
		}
		return
	}
	path := w.path(a)
	if path == "" {
		return
	}
	switch b.(type) {
	case *ast.NilExpr:
		yes.add(path, factNil)
		no.add(path, factNotNil)
		w.onField(a, yes, &fact{kind: factNil})
		w.onField(a, no, &fact{kind: factNotNil})
	case *ast.StringExpr, *ast.NumberExpr, *ast.TrueExpr, *ast.FalseExpr:
		yes.add(path, factNotNil)
		literal := literalOf(b)
		for s, kind := range map[*flowState]factKind{yes: factValue, no: factNotValue} {
			w.onField(a, s, &fact{kind: kind, name: literal.Value, isString: literal.IsString})
			if prev := s.get(path); prev == nil || prev.kind != factQuiet {
				s.facts[path] = &fact{
					kind: kind, prev: prev, name: literal.Value, isString: literal.IsString,
					isField: strings.ContainsAny(path, ".["),
				}
			}
		}
	default: // (what b is isn't followed)
		yes.facts[path] = &fact{}
	}
	w.checked(path, yes, no)
}

/* }}} */
